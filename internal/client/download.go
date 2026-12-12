package client

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/techdev-ortiz/zdl/internal/protocol"
)

// Errores de la descarga.
var (
	// ErrNoMethods indica que ningún método del servidor responde.
	ErrNoMethods = errors.New("ningún método responde")
	// ErrJobFailed indica que el servidor no pudo preparar la descarga.
	ErrJobFailed = errors.New("el servidor no pudo preparar la descarga")
	// ErrPart indica que una parte no se pudo bajar.
	ErrPart = errors.New("no se pudo bajar una parte")
)

// DownloadOptions son las opciones de `zdl <enlace>`.
type DownloadOptions struct {
	// Output es el archivo de salida.
	Output string
	// Parts es el número de partes en paralelo.
	Parts int
	// Resume continúa un trabajo empezado.
	Resume bool
	// Verbose muestra el detalle por parte y método.
	Verbose bool
}

// DownloadResult resume la descarga terminada.
type DownloadResult struct {
	Path    string
	Size    int64
	Elapsed time.Duration
	AvgBps  float64
	Parts   int
}

// resumeState es lo que se guarda al lado del archivo para continuar.
type resumeState struct {
	UID  string `json:"trabajo"`
	Size int64  `json:"tamano"`
	Hash string `json:"hash"`
	Done []int  `json:"partes"`
}

// StartJob pide un trabajo de descarga al servidor.
func (c *Conn) StartJob(ctx context.Context, link, resume string, parallel int) (protocol.JobPlan, error) {
	body, err := protocol.EncodeJobStart(protocol.JobStart{Link: link, Resume: resume, Parallel: parallel})
	if err != nil {
		return protocol.JobPlan{}, err
	}
	kind, resp, err := c.request(ctx, protocol.KindJobStart, body)
	if err != nil {
		return protocol.JobPlan{}, err
	}
	return decodePlan(kind, resp)
}

// ReportJob informa de partes fallidas o del final y recibe el plan nuevo.
func (c *Conn) ReportJob(ctx context.Context, report protocol.JobReport) (protocol.JobPlan, error) {
	body, err := protocol.EncodeJobReport(report)
	if err != nil {
		return protocol.JobPlan{}, err
	}
	kind, resp, err := c.request(ctx, protocol.KindJobReport, body)
	if err != nil {
		return protocol.JobPlan{}, err
	}
	return decodePlan(kind, resp)
}

// FinishJob avisa de que el archivo está completo.
func (c *Conn) FinishJob(ctx context.Context, uid string) (protocol.JobPlan, error) {
	body, err := protocol.EncodeJobReport(protocol.JobReport{UID: uid, Done: true})
	if err != nil {
		return protocol.JobPlan{}, err
	}
	kind, resp, err := c.request(ctx, protocol.KindJobDone, body)
	if err != nil {
		return protocol.JobPlan{}, err
	}
	return decodePlan(kind, resp)
}

func decodePlan(kind protocol.Kind, resp []byte) (protocol.JobPlan, error) {
	if kind == protocol.KindError {
		e, err := protocol.DecodeError(resp)
		if err != nil {
			return protocol.JobPlan{}, fmt.Errorf("%w: %v", ErrDamaged, err)
		}
		switch e.Code {
		case protocol.ErrCodeNoMethods:
			return protocol.JobPlan{}, ErrNoMethods
		case protocol.ErrCodeUnauthorized:
			return protocol.JobPlan{}, &LicenseError{Message: e.Message}
		default:
			return protocol.JobPlan{}, fmt.Errorf("servidor: %s", e.Message)
		}
	}
	if kind != protocol.KindJobPlan {
		return protocol.JobPlan{}, fmt.Errorf("%w: respuesta inesperada", ErrDamaged)
	}
	plan, err := protocol.DecodeJobPlan(resp)
	if err != nil {
		return protocol.JobPlan{}, fmt.Errorf("%w: %v", ErrDamaged, err)
	}
	return plan, nil
}

// Download baja un enlace con el plan del servidor.
func Download(ctx context.Context, conn *Conn, link string, opts DownloadOptions, out io.Writer) (DownloadResult, error) {
	var result DownloadResult
	workers := opts.Parts
	if workers < 1 {
		workers = 5
	}
	if workers > 64 {
		workers = 64
	}

	output := opts.Output
	statePath := ""
	var done []int
	resumeUID := ""
	if opts.Resume && output != "" {
		statePath = output + ".zdl"
		if st, err := loadResume(statePath); err == nil {
			resumeUID = st.UID
			done = st.Done
		}
	}

	plan, err := conn.StartJob(ctx, link, resumeUID, workers)
	if err != nil {
		return result, err
	}
	if output == "" {
		output = safeName(plan.Name)
	}
	if statePath == "" {
		statePath = output + ".zdl"
	}

	// El servidor publica las partes poco a poco: se espera con el plan.
	for plan.State == protocol.JobPreparing {
		select {
		case <-ctx.Done():
			return result, fmt.Errorf("%w: %v", ErrNoResponse, ctx.Err())
		case <-time.After(200 * time.Millisecond):
		}
		next, err := conn.ReportJob(ctx, protocol.JobReport{UID: plan.UID})
		if err != nil {
			return result, err
		}
		plan = next
	}
	if plan.State == protocol.JobFailed || plan.State == protocol.JobCancelled || plan.State == protocol.JobExpired {
		msg := plan.Message
		if msg == "" {
			msg = "el servidor no pudo preparar el archivo"
		}
		return result, fmt.Errorf("%w: %s", ErrJobFailed, msg)
	}
	if len(plan.Parts) == 0 {
		return result, fmt.Errorf("%w: el plan no trae partes", ErrJobFailed)
	}

	if dir := filepath.Dir(output); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return result, err
		}
	}
	file, err := os.OpenFile(output, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return result, err
	}
	defer file.Close()
	if err := file.Truncate(plan.Size); err != nil {
		return result, err
	}

	doneSet := make(map[int]bool, len(done))
	var bytesDone int64
	for _, p := range plan.Parts {
		if contains(done, p.Index) {
			doneSet[p.Index] = true
			bytesDone += p.Size
		}
	}
	totalBytes := plan.Size
	if totalBytes <= 0 {
		for _, p := range plan.Parts {
			totalBytes += p.Size
		}
	}
	methods := map[string]bool{}
	for _, p := range plan.Parts {
		methods[p.Method] = true
	}

	start := time.Now()
	var partsDone atomic.Int64
	var bytesNow atomic.Int64
	partsDone.Store(int64(len(doneSet)))
	bytesNow.Store(bytesDone)

	stop := make(chan struct{})
	progressDone := make(chan struct{})
	go func() {
		defer close(progressDone)
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		width := TerminalWidth(out)
		colored := IsTerminal(out) && os.Getenv("NO_COLOR") == ""
		lastBytes := bytesDone
		lastAt := time.Now()
		for {
			select {
			case <-stop:
				return
			case now := <-ticker.C:
				done := bytesNow.Load()
				elapsed := now.Sub(start).Seconds()
				avg := 0.0
				if elapsed > 0 {
					avg = float64(done) / elapsed
				}
				cur := 0.0
				if d := now.Sub(lastAt).Seconds(); d > 0 {
					cur = float64(done-lastBytes) / d
				}
				lastBytes, lastAt = done, now
				p := Progress{
					Percent: percentOf(done, totalBytes),
					AvgBps:  avg,
					CurBps:  cur,
					Ready:   int(partsDone.Load()),
					Total:   len(plan.Parts),
					Methods: len(methods),
					ETA:     etaOf(done, totalBytes, avg),
				}
				if IsTerminal(out) {
					fmt.Fprint(out, "\r"+clip(p.Line(width, colored), width))
				}
			}
		}
	}()

	err = runWorkers(ctx, conn, &plan, file, opts, doneSet, statePath, &partsDone, &bytesNow, workers, out)
	close(stop)
	<-progressDone
	elapsed := time.Since(start)
	if IsTerminal(out) {
		fmt.Fprint(out, "\r\x1b[K")
	}
	if err != nil {
		return result, err
	}

	sum, size, err := hashFile(output)
	if err != nil {
		return result, err
	}
	if plan.Hash != "" && sum != plan.Hash {
		os.Remove(output)
		os.Remove(statePath)
		return result, fmt.Errorf("%w: el archivo completo no coincide con su hash", ErrDamaged)
	}

	if plan.UID != "" {
		if _, err := conn.FinishJob(ctx, plan.UID); err != nil {
			return result, err
		}
	}
	os.Remove(statePath)

	result.Path = output
	result.Size = size
	result.Elapsed = elapsed
	if elapsed > 0 {
		result.AvgBps = float64(size) / elapsed.Seconds()
	}
	result.Parts = len(plan.Parts)
	return result, nil
}

// runWorkers baja las partes que faltan en paralelo y repite las perdidas.
func runWorkers(ctx context.Context, conn *Conn, plan *protocol.JobPlan, file *os.File, opts DownloadOptions, doneSet map[int]bool, statePath string, partsDone, bytesNow *atomic.Int64, workers int, out io.Writer) error {
	client := &http.Client{Timeout: 5 * time.Minute}

	for round := 0; round < 5; round++ {
		var pending []protocol.JobPart
		for _, part := range plan.Parts {
			if part.State != protocol.PartReady || doneSet[part.Index] {
				continue
			}
			pending = append(pending, part)
		}
		if len(pending) == 0 {
			return nil
		}

		queue := make(chan protocol.JobPart)
		var mu sync.Mutex
		var failed []int

		var wg sync.WaitGroup
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for part := range queue {
					if err := downloadPart(ctx, client, part, file); err != nil {
						mu.Lock()
						failed = append(failed, part.Index)
						mu.Unlock()
						if opts.Verbose {
							fmt.Fprintf(out, "parte %d falló (%s): %v\n", part.Index+1, part.Method, err)
						}
						continue
					}
					doneSet[part.Index] = true
					partsDone.Add(1)
					bytesNow.Add(part.Size)
					mu.Lock()
					saveResume(statePath, resumeState{UID: plan.UID, Size: plan.Size, Hash: plan.Hash, Done: doneIndexes(doneSet)})
					mu.Unlock()
					if opts.Verbose {
						fmt.Fprintf(out, "parte %d de %d · %s · %s\n", part.Index+1, len(plan.Parts), part.Method, HumanBytes(float64(part.Size)))
					}
				}
			}()
		}
		for _, p := range pending {
			select {
			case <-ctx.Done():
				close(queue)
				wg.Wait()
				return fmt.Errorf("%w: %v", ErrNoResponse, ctx.Err())
			case queue <- p:
			}
		}
		close(queue)
		wg.Wait()

		if len(failed) == 0 {
			return nil
		}
		// Se pide al servidor que publique otra vez las partes perdidas.
		next, err := conn.ReportJob(ctx, protocol.JobReport{UID: plan.UID, Failed: failed})
		if err != nil {
			return err
		}
		*plan = next
		if plan.State == protocol.JobCancelled || plan.State == protocol.JobExpired {
			return fmt.Errorf("%w: %s", ErrJobFailed, plan.Message)
		}
	}
	return fmt.Errorf("%w: quedan partes sin bajar", ErrPart)
}

// downloadPart baja una parte, comprueba su hash y la escribe en su sitio.
func downloadPart(ctx context.Context, client *http.Client, part protocol.JobPart, file *os.File) error {
	if part.URL == "" {
		return ErrPart
	}
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, part.URL, nil)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != http.StatusOK {
			lastErr = fmt.Errorf("%w: %s", ErrPart, resp.Status)
			continue
		}
		if part.SHA256 != "" {
			sum := sha256.Sum256(body)
			if hex.EncodeToString(sum[:]) != part.SHA256 {
				lastErr = fmt.Errorf("%w: el hash de la parte %d no coincide", ErrDamaged, part.Index+1)
				continue
			}
		}
		if _, err := file.WriteAt(body, part.Offset); err != nil {
			lastErr = err
			continue
		}
		return nil
	}
	if lastErr == nil {
		lastErr = ErrPart
	}
	return lastErr
}

func percentOf(done, total int64) float64 {
	if total <= 0 {
		return 0
	}
	p := float64(done) * 100 / float64(total)
	if p > 100 {
		p = 100
	}
	return p
}

func etaOf(done, total int64, avg float64) time.Duration {
	if avg <= 0 || done >= total {
		return 0
	}
	return time.Duration(float64(total-done)/avg) * time.Second
}

func loadResume(path string) (resumeState, error) {
	var st resumeState
	data, err := os.ReadFile(path)
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return st, err
	}
	return st, nil
}

func saveResume(path string, st resumeState) {
	if path == "" {
		return
	}
	data, err := json.Marshal(st)
	if err != nil {
		return
	}
	_ = os.WriteFile(path, data, 0o600)
}

func doneIndexes(set map[int]bool) []int {
	out := make([]int, 0, len(set))
	for i, ok := range set {
		if ok {
			out = append(out, i)
		}
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

func contains(v []int, x int) bool {
	for _, i := range v {
		if i == x {
			return true
		}
	}
	return false
}

func safeName(name string) string {
	name = filepath.Base(name)
	if name == "" || name == "." || name == ".." || name == "/" {
		return "archivo.bin"
	}
	return name
}

func hashFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	sum := sha256.New()
	n, err := io.Copy(sum, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(sum.Sum(nil)), n, nil
}
