package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/techdev-ortiz/zdl/internal/crypto"
	"github.com/techdev-ortiz/zdl/internal/methods"
	"github.com/techdev-ortiz/zdl/internal/protocol"
	"github.com/techdev-ortiz/zdl/internal/store"
)

// Errores de los trabajos.
var (
	// ErrNoMethods indica que no hay ningún método en pie.
	ErrNoMethods = errors.New("server: no method available")
	// ErrBadLink indica un enlace no admitido.
	ErrBadLink = errors.New("server: bad link")
	// ErrJobDone indica un trabajo ya cerrado.
	ErrJobDone = errors.New("server: job finished")
)

const (
	minPartSize     = 64 << 10
	maxPartSize     = 8 << 20
	defaultPartSize = 2 << 20
	downloadTimeout = 30 * time.Minute
)

// jobRun guarda cómo cancelar la preparación de un trabajo.
type jobRun struct {
	cancel context.CancelFunc
}

// methodRun es una cuenta ya abierta y lista para publicar.
type methodRun struct {
	acc store.Account
	im  methods.Method
	ses *methods.Session
}

// methodSession es la sesión exportada de una cuenta, lista para el plan.
type methodSession struct {
	Base   string
	Cookie string
	At     time.Time
}

// rememberSession guarda lo que un método exporta para bajar sus partes.
func (s *Server) rememberSession(accID int64, im methods.Method, ses *methods.Session) {
	if accID == 0 {
		return
	}
	ex, ok := im.(methods.SessionExporter)
	if !ok {
		return
	}
	base, cookie, ok := ex.ExportSession(ses)
	if !ok || cookie == "" {
		return
	}
	s.sessMu.Lock()
	s.sessCache[accID] = methodSession{Base: base, Cookie: cookie, At: time.Now()}
	s.sessMu.Unlock()
}

// sessionFor devuelve la sesión guardada de una cuenta.
func (s *Server) sessionFor(accID int64) (methodSession, bool) {
	s.sessMu.Lock()
	defer s.sessMu.Unlock()
	ses, ok := s.sessCache[accID]
	return ses, ok
}

// forgetSession tira la sesión guardada de una cuenta que ya no abre.
func (s *Server) forgetSession(accID int64) {
	if accID == 0 {
		return
	}
	s.sessMu.Lock()
	delete(s.sessCache, accID)
	s.sessMu.Unlock()
}

func (m *methodRun) limit() int64 {
	if m.acc.PartLimit > 0 {
		return m.acc.PartLimit
	}
	return m.im.PartLimit()
}

func (s *Server) httpClient() *http.Client {
	return &http.Client{Timeout: downloadTimeout}
}

// openMethod abre una cuenta configurada.
func (s *Server) openMethod(ctx context.Context, acc store.Account) (*methodRun, error) {
	im, ok := s.methods.New(acc.Method)
	if !ok {
		return nil, fmt.Errorf("método %q no registrado", acc.Method)
	}
	account := methods.Account{}
	if strings.TrimSpace(acc.Config) != "" {
		if err := json.Unmarshal([]byte(acc.Config), &account); err != nil {
			return nil, fmt.Errorf("cuenta con datos dañados: %w", err)
		}
	}
	ses, err := im.Login(ctx, account)
	if err != nil {
		return nil, err
	}
	s.rememberSession(acc.ID, im, ses)
	return &methodRun{acc: acc, im: im, ses: ses}, nil
}

// topMethods devuelve las cuentas en pie ordenadas por velocidad, hasta el top.
func (s *Server) topMethods(ctx context.Context) []*methodRun {
	accounts, err := s.store.Accounts()
	if err != nil {
		return nil
	}
	top := 5
	if settings, err := s.store.Settings(); err == nil {
		if n := atoiDefault(settings[setTopCount], 5); n > 0 {
			top = n
		}
	}

	var runs []*methodRun
	for _, acc := range accounts {
		if !acc.Enabled || acc.State != "verde" || !s.methods.Has(acc.Method) {
			continue
		}
		run, err := s.openMethod(ctx, acc)
		if err != nil {
			_ = s.store.SetAccountProbe(acc.ID, acc.LatencyMs, acc.SpeedBps, "rojo")
			_ = s.store.AddAccountFailure(acc.ID)
			continue
		}
		runs = append(runs, run)
	}
	sort.SliceStable(runs, func(i, j int) bool { return runs[i].acc.SpeedBps > runs[j].acc.SpeedBps })
	if len(runs) > top {
		runs = runs[:top]
	}
	return runs
}

// partSize devuelve el tamaño de parte del plan.
func (s *Server) partSize(runs []*methodRun) int64 {
	size := int64(defaultPartSize)
	if settings, err := s.store.Settings(); err == nil {
		if v := atoiDefault(settings[setPartSize], 0); v > 0 {
			size = int64(v)
		}
	}
	if size < minPartSize {
		size = minPartSize
	}
	if size > maxPartSize {
		size = maxPartSize
	}
	for _, r := range runs {
		if l := r.limit(); l > 0 && l < size {
			size = l
		}
	}
	return size
}

func atoiDefault(s string, fallback int) int {
	n := 0
	if s == "" {
		return fallback
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return fallback
		}
		n = n*10 + int(c-'0')
	}
	return n
}

// planFor arma el plan que ve el cliente.
func (s *Server) planFor(j store.Job) (protocol.JobPlan, error) {
	rows, err := s.store.JobParts(j.ID)
	if err != nil {
		return protocol.JobPlan{}, err
	}
	plan := protocol.JobPlan{
		UID:      j.UID,
		Name:     j.Name,
		Hash:     j.Hash,
		State:    j.State,
		Message:  j.Message,
		Revision: j.Revision,
		Size:     j.Size,
		PartSize: j.PartSize,
		Parts:    make([]protocol.JobPart, 0, len(rows)),
	}
	offset := int64(0)
	for _, r := range rows {
		plan.Parts = append(plan.Parts, protocol.JobPart{
			Index:  r.Index,
			Offset: offset,
			Size:   r.Size,
			SHA256: r.Hash,
			Method: r.Method,
			URL:    r.URL,
			State:  r.State,
		})
		offset += r.Size
	}

	// Una sesión por método para que el cliente baje las partes directo.
	seen := make(map[int64]bool, len(rows))
	for _, r := range rows {
		if r.MethodID == 0 || seen[r.MethodID] {
			continue
		}
		seen[r.MethodID] = true
		ses, ok := s.sessionFor(r.MethodID)
		if !ok {
			continue
		}
		plan.Sessions = append(plan.Sessions, protocol.MethodSession{
			Method: r.Method,
			Base:   ses.Base,
			Cookie: ses.Cookie,
		})
	}
	return plan, nil
}

// StartJob crea un trabajo nuevo o retoma uno empezado.
func (s *Server) StartJob(ctx context.Context, license store.License, req protocol.JobStart) (protocol.JobPlan, error) {
	if req.Resume != "" {
		if j, err := s.store.JobByUID(req.Resume); err == nil {
			switch j.State {
			case protocol.JobPreparing, protocol.JobReady, protocol.JobDownloading:
				_ = s.store.TouchJob(j.ID)
				return s.planFor(j)
			}
		}
	}

	link, err := url.Parse(strings.TrimSpace(req.Link))
	if err != nil || (link.Scheme != "http" && link.Scheme != "https") || link.Host == "" {
		return protocol.JobPlan{}, ErrBadLink
	}

	runs := s.topMethods(ctx)
	if len(runs) == 0 {
		return protocol.JobPlan{}, ErrNoMethods
	}

	uid := hex.EncodeToString(crypto.RandomBytes(8))
	job := store.Job{
		UID:       uid,
		LicenseID: license.ID,
		Link:      link.String(),
		Name:      fileFromLink(link),
		State:     protocol.JobPreparing,
		Message:   "el servidor baja el archivo y publica las partes",
		PartSize:  s.partSize(runs),
	}
	id, err := s.store.CreateJob(job)
	if err != nil {
		return protocol.JobPlan{}, err
	}
	job.ID = id

	_ = s.store.AddEventIP(license.ID, "descarga_inicio", link.String(), uid, "")

	ctxPrep, cancel := context.WithTimeout(context.Background(), downloadTimeout)
	s.runMu.Lock()
	s.runs[uid] = &jobRun{cancel: cancel}
	s.runMu.Unlock()

	go func() {
		defer cancel()
		s.prepareJob(ctxPrep, job, runs)
		s.runMu.Lock()
		delete(s.runs, uid)
		s.runMu.Unlock()
	}()

	return s.planFor(job)
}

func fileFromLink(u *url.URL) string {
	base := path.Base(u.Path)
	if base == "" || base == "/" || base == "." {
		return "archivo.bin"
	}
	return base
}

// prepareJob baja el archivo de internet, lo parte y publica las partes.
func (s *Server) prepareJob(ctx context.Context, job store.Job, runs []*methodRun) {
	tmp, size, hash, name, err := s.fetchSource(ctx, job.Link)
	if err != nil {
		_ = s.store.SetJobState(job.ID, protocol.JobFailed, "no se pudo bajar el archivo del enlace")
		_ = s.store.AddEventIP(job.LicenseID, "descarga_error", err.Error(), job.UID, "")
		return
	}
	defer os.Remove(tmp)

	if name == "" {
		name = job.Name
	}
	partSize := job.PartSize
	if partSize <= 0 {
		partSize = defaultPartSize
	}
	total := int((size + partSize - 1) / partSize)
	_ = s.store.SetJobSource(job.ID, name, size, hash, partSize, total)
	job.Name, job.Size, job.Hash, job.PartSize = name, size, hash, partSize

	file, err := os.Open(tmp)
	if err != nil {
		_ = s.store.SetJobState(job.ID, protocol.JobFailed, err.Error())
		return
	}
	defer file.Close()

	assigned := make([]int64, len(runs))
	ready := 0
	var readyBytes int64
	revision := 0

	buf := make([]byte, partSize)
	for index := 0; index < total; index++ {
		if ctx.Err() != nil {
			_ = s.store.SetJobState(job.ID, protocol.JobFailed, "preparación cancelada")
			return
		}
		n, readErr := io.ReadFull(file, buf)
		if readErr != nil && readErr != io.ErrUnexpectedEOF && readErr != io.EOF {
			_ = s.store.SetJobState(job.ID, protocol.JobFailed, "error al leer el archivo")
			return
		}
		if n == 0 {
			break
		}
		chunk := buf[:n]
		sum := sha256.Sum256(chunk)

		part, run, err := s.publishPart(ctx, job, runs, assigned, index, chunk, hex.EncodeToString(sum[:]))
		if err != nil {
			_ = s.store.SetJobState(job.ID, protocol.JobFailed, "ningún método pudo publicar la parte "+strconv.Itoa(index+1))
			_ = s.store.AddEventIP(job.LicenseID, "descarga_error", err.Error(), job.UID, "")
			return
		}
		assigned[run] += int64(n)
		ready++
		readyBytes += int64(n)
		revision++
		_ = s.store.SaveJobPart(job.ID, part)
		_ = s.store.UpdateJobProgress(job.ID, ready, readyBytes, revision)
	}

	_ = s.store.SetJobState(job.ID, protocol.JobReady, "todas las partes están publicadas")
	_ = s.store.AddEventIP(job.LicenseID, "descarga_lista", fmt.Sprintf("%d partes de %s", ready, name), job.UID, "")
}

// publishPart publica una parte con el método que menos carga lleva.
func (s *Server) publishPart(ctx context.Context, job store.Job, runs []*methodRun, assigned []int64, index int, data []byte, hash string) (store.JobPartRow, int, error) {
	var lastErr error
	tried := make(map[int]bool)
	for attempt := 0; attempt < len(runs); attempt++ {
		pick := -1
		for i, r := range runs {
			if tried[i] {
				continue
			}
			if int64(len(data)) > r.limit() {
				continue
			}
			if pick < 0 {
				pick = i
				continue
			}
			w := runs[pick].acc.Weight
			if w <= 0 {
				w = 1
			}
			cw := r.acc.Weight
			if cw <= 0 {
				cw = 1
			}
			if float64(assigned[i])/float64(cw) < float64(assigned[pick])/float64(w) {
				pick = i
			}
		}
		if pick < 0 {
			break
		}
		tried[pick] = true
		run := runs[pick]
		name := fmt.Sprintf("%s.part%d", job.UID, index)
		up, err := run.im.Upload(ctx, run.ses, name, int64(len(data)), bytesFrom(data))
		if err != nil {
			lastErr = err
			_ = s.store.AddAccountFailure(run.acc.ID)
			continue
		}
		return store.JobPartRow{
			Index:    index,
			Size:     int64(len(data)),
			Hash:     hash,
			Method:   run.acc.Method,
			MethodID: run.acc.ID,
			Ref:      up.Ref,
			URL:      up.URL,
			State:    protocol.PartReady,
		}, pick, nil
	}
	if lastErr == nil {
		lastErr = ErrNoMethods
	}
	return store.JobPartRow{}, 0, lastErr
}

// fetchSource baja el archivo a un archivo temporal y calcula su hash.
func (s *Server) fetchSource(ctx context.Context, link string) (tmpPath string, size int64, hash, name string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return "", 0, "", "", err
	}
	resp, err := s.httpClient().Do(req)
	if err != nil {
		return "", 0, "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", 0, "", "", fmt.Errorf("el enlace respondió %s", resp.Status)
	}

	file, err := os.CreateTemp("", "zdl-*.part")
	if err != nil {
		return "", 0, "", "", err
	}
	sum := sha256.New()
	size, err = io.Copy(io.MultiWriter(file, sum), resp.Body)
	closeErr := file.Close()
	if err != nil {
		os.Remove(file.Name())
		return "", 0, "", "", err
	}
	if closeErr != nil {
		os.Remove(file.Name())
		return "", 0, "", "", closeErr
	}

	name = fileNameFromHeader(resp.Header.Get("Content-Disposition"))
	return file.Name(), size, hex.EncodeToString(sum.Sum(nil)), name, nil
}

func fileNameFromHeader(v string) string {
	if v == "" {
		return ""
	}
	const marker = "filename="
	i := strings.Index(v, marker)
	if i < 0 {
		return ""
	}
	name := strings.TrimSpace(v[i+len(marker):])
	name = strings.Trim(name, `"';`)
	if j := strings.IndexAny(name, `;"`); j >= 0 {
		name = name[:j]
	}
	return path.Base(name)
}

// ReportJob actualiza el plan: reintenta partes fallidas y cierra el trabajo.
func (s *Server) ReportJob(ctx context.Context, report protocol.JobReport) (protocol.JobPlan, error) {
	job, err := s.store.JobByUID(report.UID)
	if err != nil {
		return protocol.JobPlan{}, err
	}
	switch job.State {
	case protocol.JobCancelled, protocol.JobExpired:
		return s.planFor(job)
	}

	if report.Done {
		return s.finishJob(ctx, job)
	}

	if len(report.Failed) > 0 {
		if err := s.republishParts(ctx, job, report.Failed); err != nil {
			return protocol.JobPlan{}, err
		}
		_ = s.store.TouchJob(job.ID)
		if job.State == protocol.JobReady {
			_ = s.store.SetJobState(job.ID, protocol.JobDownloading, "el cliente está bajando las partes")
		}
	}
	if j, err := s.store.JobByID(job.ID); err == nil {
		job = j
	}
	return s.planFor(job)
}

// republishParts vuelve a subir partes perdidas con otro método.
func (s *Server) republishParts(ctx context.Context, job store.Job, failed []int) error {
	runs := s.topMethods(ctx)
	if len(runs) == 0 {
		return ErrNoMethods
	}
	rows, err := s.store.JobParts(job.ID)
	if err != nil {
		return err
	}
	byIndex := make(map[int]store.JobPartRow, len(rows))
	for _, r := range rows {
		byIndex[r.Index] = r
	}

	tmp, _, _, _, err := s.fetchSource(ctx, job.Link)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)

	assigned := make([]int64, len(runs))
	for _, index := range failed {
		row, ok := byIndex[index]
		if !ok {
			continue
		}
		data, err := readRange(tmp, row.Index, row.Size, job.PartSize)
		if err != nil {
			return err
		}
		// Se retira la parte vieja y se publica otra vez en otro método.
		if old, ok := s.methodByAccount(ctx, row.MethodID); ok {
			_ = old.im.Delete(ctx, old.ses, methods.Upload{Ref: row.Ref, URL: row.URL, Size: row.Size})
		}
		part, _, err := s.publishPart(ctx, job, runs, assigned, row.Index, data, row.Hash)
		if err != nil {
			return err
		}
		part.Retries = row.Retries + 1
		if err := s.store.SaveJobPart(job.ID, part); err != nil {
			return err
		}
	}
	revision := job.Revision + 1
	return s.store.UpdateJobProgress(job.ID, job.PartsReady, job.BytesReady, revision)
}

func readRange(file string, index int, size, partSize int64) ([]byte, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	offset := int64(index) * partSize
	buf := make([]byte, size)
	_, err = f.ReadAt(buf, offset)
	if err != nil && err != io.EOF {
		return nil, err
	}
	return buf, nil
}

func (s *Server) methodByAccount(ctx context.Context, id int64) (*methodRun, bool) {
	if id == 0 {
		return nil, false
	}
	acc, err := s.store.AccountByID(id)
	if err != nil {
		return nil, false
	}
	run, err := s.openMethod(ctx, acc)
	if err != nil {
		return nil, false
	}
	return run, true
}

// finishJob borra las partes de las páginas y cierra el trabajo.
func (s *Server) finishJob(ctx context.Context, job store.Job) (protocol.JobPlan, error) {
	rows, err := s.store.JobParts(job.ID)
	if err != nil {
		return protocol.JobPlan{}, err
	}
	s.deleteParts(ctx, job, rows)
	_ = s.store.SetJobState(job.ID, protocol.JobDone, "archivo completo; partes borradas")
	_ = s.store.AddEventIP(job.LicenseID, "descarga_completada", job.Name, job.UID, "")
	j, err := s.store.JobByID(job.ID)
	if err != nil {
		return protocol.JobPlan{}, err
	}
	return s.planFor(j)
}

// deleteParts borra de las páginas las partes publicadas.
func (s *Server) deleteParts(ctx context.Context, job store.Job, rows []store.JobPartRow) {
	for _, row := range rows {
		if row.Ref == "" {
			continue
		}
		run, ok := s.methodByAccount(ctx, row.MethodID)
		if !ok {
			continue
		}
		_ = run.im.Delete(ctx, run.ses, methods.Upload{Ref: row.Ref, URL: row.URL, Size: row.Size})
	}
	_ = s.store.MarkJobPartsDeleted(job.ID)
}

// CancelJob cancela un trabajo y borra sus partes.
func (s *Server) CancelJob(ctx context.Context, uid string) error {
	job, err := s.store.JobByUID(uid)
	if err != nil {
		return err
	}
	s.runMu.Lock()
	if run, ok := s.runs[uid]; ok {
		run.cancel()
	}
	s.runMu.Unlock()

	rows, err := s.store.JobParts(job.ID)
	if err != nil {
		return err
	}
	s.deleteParts(ctx, job, rows)
	if err := s.store.SetJobState(job.ID, protocol.JobCancelled, "cancelado desde el panel"); err != nil {
		return err
	}
	_ = s.store.AddEventIP(job.LicenseID, "descarga_cancelada", job.Name, job.UID, "")
	return nil
}

// ExpireJobs borra las partes de los trabajos sin actividad.
func (s *Server) ExpireJobs(ctx context.Context, now time.Time) int {
	jobs, err := s.store.ExpiredJobs(now.Add(-protocol.JobExpiry))
	if err != nil {
		return 0
	}
	for _, job := range jobs {
		rows, err := s.store.JobParts(job.ID)
		if err != nil {
			continue
		}
		s.deleteParts(ctx, job, rows)
		_ = s.store.SetJobState(job.ID, protocol.JobExpired, "caducó sin terminar")
		_ = s.store.AddEventIP(job.LicenseID, "descarga_caducada", job.Name, job.UID, "")
	}
	return len(jobs)
}

// runJanitor limpia trabajos caducados mientras el servidor está en marcha.
func (s *Server) runJanitor(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			s.ExpireJobs(context.Background(), now)
		}
	}
}

// bytesFrom devuelve un lector sobre los bytes dados.
func bytesFrom(b []byte) io.Reader { return bytes.NewReader(b) }

// jsonConfig convierte una cuenta en texto para la base.
func jsonConfig(values map[string]string) string {
	data, err := json.Marshal(values)
	if err != nil {
		return "{}"
	}
	return string(data)
}
