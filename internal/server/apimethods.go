package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/techdev-ortiz/zdl/internal/methods"
	"github.com/techdev-ortiz/zdl/internal/protocol"
	"github.com/techdev-ortiz/zdl/internal/store"
)

type fieldJSON struct {
	Clave       string `json:"clave"`
	Etiqueta    string `json:"etiqueta"`
	Tipo        string `json:"tipo"`
	Ayuda       string `json:"ayuda"`
	Obligatorio bool   `json:"obligatorio"`
	Secreto     bool   `json:"secreto"`
}

type typeJSON struct {
	Nombre      string      `json:"nombre"`
	Descripcion string      `json:"descripcion"`
	Limite      int64       `json:"limite_parte"`
	MultiParte  bool        `json:"multiparte"`
	Campos      []fieldJSON `json:"campos"`
}

func toFieldJSON(f methods.Field) fieldJSON {
	kind := f.Kind
	if kind == "" {
		kind = "texto"
	}
	return fieldJSON{Clave: f.Key, Etiqueta: f.Label, Tipo: kind, Ayuda: f.Help, Obligatorio: f.Required, Secreto: f.Secret}
}

type accountJSON struct {
	ID         int64             `json:"id"`
	Metodo     string            `json:"metodo"`
	Cuenta     string            `json:"cuenta"`
	Estado     string            `json:"estado"`
	Habilitado bool              `json:"habilitado"`
	LatenciaMs int64             `json:"latencia_ms"`
	Velocidad  int64             `json:"velocidad_bps"`
	Limite     int64             `json:"limite_parte"`
	Peso       int64             `json:"peso"`
	Fallos     int64             `json:"fallos"`
	Ultima     string            `json:"ultima_prueba"`
	Config     map[string]string `json:"config"`
	Falta      []string          `json:"falta"`
}

// handleMethodTypes devuelve la configuración de cada método registrado.
func (s *Server) handleMethodTypes(w http.ResponseWriter, r *http.Request) {
	desc := s.methods.Descriptors()
	out := make([]typeJSON, 0, len(desc))
	for _, d := range desc {
		campos := make([]fieldJSON, 0, len(d.Fields))
		for _, f := range d.Fields {
			campos = append(campos, toFieldJSON(f))
		}
		out = append(out, typeJSON{Nombre: d.Name, Descripcion: d.Description, Limite: d.PartLimit, MultiParte: d.MultiPart, Campos: campos})
	}
	writeJSON(w, http.StatusOK, map[string]any{"tipos": out})
}

func (s *Server) toAccountJSON(acc store.Account) accountJSON {
	cfg := map[string]string{}
	if strings.TrimSpace(acc.Config) != "" {
		_ = json.Unmarshal([]byte(acc.Config), &cfg)
	}
	label := acc.Label
	if label == "" {
		label = "principal"
	}
	out := accountJSON{
		ID: acc.ID, Metodo: acc.Method, Cuenta: label, Estado: acc.State, Habilitado: acc.Enabled,
		LatenciaMs: acc.LatencyMs, Velocidad: acc.SpeedBps, Limite: acc.PartLimit, Peso: acc.Weight,
		Fallos: acc.Failures, Ultima: acc.LastTest, Config: map[string]string{}, Falta: []string{},
	}
	descriptor, ok := s.descriptorFor(acc.Method)
	for key, value := range cfg {
		secret := false
		if ok {
			for _, f := range descriptor.Fields {
				if f.Key == key && f.Secret {
					secret = true
				}
			}
		}
		if secret && value != "" {
			out.Config[key] = "••••"
			continue
		}
		out.Config[key] = value
	}
	if ok {
		for _, f := range descriptor.Fields {
			if f.Required && cfg[f.Key] == "" {
				out.Falta = append(out.Falta, f.Key)
			}
		}
	}
	return out
}

func (s *Server) descriptorFor(name string) (methods.Descriptor, bool) {
	for _, d := range s.methods.Descriptors() {
		if d.Name == name {
			return d, true
		}
	}
	return methods.Descriptor{}, false
}

// handleAccounts lista los métodos con sus cuentas.
func (s *Server) handleAccounts(w http.ResponseWriter, r *http.Request) {
	accounts, err := s.store.Accounts()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	type groupJSON struct {
		Nombre      string        `json:"nombre"`
		Descripcion string        `json:"descripcion"`
		Demo        bool          `json:"demo"`
		Limite      int64         `json:"limite_parte"`
		Cuentas     []accountJSON `json:"cuentas"`
	}
	order := []string{}
	groups := map[string]*groupJSON{}
	for _, acc := range accounts {
		g, ok := groups[acc.Method]
		if !ok {
			desc, known := s.descriptorFor(acc.Method)
			g = &groupJSON{Nombre: acc.Method, Demo: !known, Limite: desc.PartLimit}
			if known {
				g.Descripcion = desc.Description
			}
			groups[acc.Method] = g
			order = append(order, acc.Method)
		}
		if acc.Method == "local" && g.Descripcion == "" {
			g.Descripcion = "Método de prueba en memoria (solo desarrollo)."
		}
		g.Cuentas = append(g.Cuentas, s.toAccountJSON(acc))
	}
	out := make([]groupJSON, 0, len(order))
	for _, name := range order {
		out = append(out, *groups[name])
	}
	writeJSON(w, http.StatusOK, map[string]any{"metodos": out})
}

type accountBody struct {
	Metodo     string            `json:"metodo"`
	Cuenta     string            `json:"cuenta"`
	Config     map[string]string `json:"config"`
	Peso       int64             `json:"peso"`
	Limite     int64             `json:"limite_parte"`
	Habilitado *bool             `json:"habilitado"`
}

func (s *Server) validAccount(method string, cfg map[string]string, limit int64) (map[string]string, int64, error) {
	desc, ok := s.descriptorFor(method)
	if !ok {
		return nil, 0, fmt.Errorf("método no registrado")
	}
	out := map[string]string{}
	for _, f := range desc.Fields {
		value := strings.TrimSpace(cfg[f.Key])
		if f.Required && value == "" {
			return nil, 0, fmt.Errorf("falta el campo %s", f.Label)
		}
		if value != "" {
			out[f.Key] = value
		}
	}
	if limit <= 0 {
		limit = desc.PartLimit
	}
	if limit > maxPartSize {
		limit = maxPartSize
	}
	return out, limit, nil
}

// passwordMask detecta los formularios que repiten la clave ya guardada.
func passwordMask(current map[string]string, incoming map[string]string) {
	for key, value := range incoming {
		if value == "••••" {
			incoming[key] = current[key]
		}
	}
}

func (s *Server) handleAccountCreate(w http.ResponseWriter, r *http.Request) {
	var body accountBody
	if err := readJSON(r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "petición no válida"})
		return
	}
	cfg, limit, err := s.validAccount(body.Metodo, body.Config, body.Limite)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	peso := body.Peso
	if peso <= 0 {
		peso = 1
	}
	if peso > 10 {
		peso = 10
	}
	label := strings.TrimSpace(body.Cuenta)
	if label == "" {
		label = "cuenta"
	}
	id, err := s.store.SaveAccount(store.Account{
		Method: body.Metodo, Label: label, Config: jsonConfig(cfg), PartLimit: limit,
		Enabled: true, State: "rojo", Weight: peso,
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	acc, err := s.store.AccountByID(id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	// Se prueba al guardar: así el panel dice si la cuenta sirve.
	probe, perr := s.probeAccount(r.Context(), acc)
	acc, _ = s.store.AccountByID(id)
	_ = s.store.AddEventIP(0, "cuenta_nueva", body.Metodo+" "+label, "", "")
	if perr != nil {
		_ = probe
	}
	writeJSON(w, http.StatusOK, map[string]any{"cuenta": s.toAccountJSON(acc), "error_prueba": errText(perr)})
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// probeAccount abre la cuenta y mide velocidad y latencia de verdad.
func (s *Server) probeAccount(ctx context.Context, acc store.Account) (methods.Probe, error) {
	run, err := s.openMethod(ctx, acc)
	if err != nil {
		_ = s.store.SetAccountProbe(acc.ID, 0, 0, "rojo")
		_ = s.store.AddAccountFailure(acc.ID)
		return methods.Probe{}, err
	}
	ctxProbe, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	probe, err := run.im.Probe(ctxProbe, run.ses)
	if err != nil {
		_ = s.store.SetAccountProbe(acc.ID, 0, 0, "rojo")
		_ = s.store.AddAccountFailure(acc.ID)
		return methods.Probe{}, err
	}
	_ = s.store.SetAccountProbe(acc.ID, probe.Latency.Milliseconds(), probe.Speed, "verde")
	return probe, nil
}

func (s *Server) handleAccountUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "identificador no válido"})
		return
	}
	acc, err := s.store.AccountByID(id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "cuenta no encontrada"})
		return
	}
	var body accountBody
	if err := readJSON(r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "petición no válida"})
		return
	}
	if body.Config == nil {
		body.Config = map[string]string{}
	}
	current := map[string]string{}
	_ = json.Unmarshal([]byte(acc.Config), &current)
	passwordMask(current, body.Config)
	cfg, limit, err := s.validAccount(acc.Method, body.Config, body.Limite)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if body.Cuenta != "" {
		acc.Label = strings.TrimSpace(body.Cuenta)
	}
	if body.Peso > 0 {
		acc.Weight = body.Peso
		if acc.Weight > 10 {
			acc.Weight = 10
		}
	}
	acc.Config = jsonConfig(cfg)
	acc.PartLimit = limit
	if body.Habilitado != nil {
		acc.Enabled = *body.Habilitado
	}
	if _, err := s.store.SaveAccount(acc); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	probe, perr := s.probeAccount(r.Context(), acc)
	updated, _ := s.store.AccountByID(id)
	writeJSON(w, http.StatusOK, map[string]any{
		"cuenta":       s.toAccountJSON(updated),
		"error_prueba": errText(perr),
		"latencia_ms":  probe.Latency.Milliseconds(),
		"velocidad":    probe.Speed,
	})
}

func (s *Server) handleAccountDelete(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "identificador no válido"})
		return
	}
	acc, err := s.store.AccountByID(id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "cuenta no encontrada"})
		return
	}
	if err := s.store.DeleteAccount(id); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	_ = s.store.AddEventIP(0, "cuenta_borrada", acc.Method+" "+acc.Label, "", "")
	writeJSON(w, http.StatusOK, map[string]string{"estado": "borrada"})
}

func (s *Server) handleAccountProbe(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "identificador no válido"})
		return
	}
	acc, err := s.store.AccountByID(id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "cuenta no encontrada"})
		return
	}
	probe, perr := s.probeAccount(r.Context(), acc)
	result := "correcta"
	if perr != nil {
		result = "fallo: " + perr.Error()
	}
	_ = s.store.AddEventIP(0, "metodo_prueba", acc.Method+" "+acc.Label+": "+result, "", "")
	updated, _ := s.store.AccountByID(id)
	writeJSON(w, http.StatusOK, map[string]any{
		"cuenta":       s.toAccountJSON(updated),
		"error_prueba": errText(perr),
		"latencia_ms":  probe.Latency.Milliseconds(),
		"velocidad":    probe.Speed,
	})
}

// handleAccountUsage devuelve la gráfica de uso de un método.
func (s *Server) handleAccountUsage(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "identificador no válido"})
		return
	}
	acc, err := s.store.AccountByID(id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "cuenta no encontrada"})
		return
	}
	usage, err := s.store.AccountUsage(acc.Method, 7)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	type dayJSON struct {
		Dia string `json:"dia"`
		Uso int64  `json:"uso"`
	}
	out := make([]dayJSON, 0, len(usage))
	for _, u := range usage {
		out = append(out, dayJSON{u.Label, u.Count})
	}
	writeJSON(w, http.StatusOK, map[string]any{"cuenta": s.toAccountJSON(acc), "uso": out})
}

type downloadJSON struct {
	ID           int64  `json:"id"`
	UID          string `json:"uid"`
	Archivo      string `json:"archivo"`
	Enlace       string `json:"enlace"`
	Licencia     string `json:"licencia"`
	Tamano       int64  `json:"tamano"`
	Estado       string `json:"estado"`
	Mensaje      string `json:"mensaje"`
	Revision     int    `json:"revision"`
	PartesTotal  int    `json:"partes_total"`
	PartesListas int    `json:"partes_listas"`
	BytesListos  int64  `json:"bytes_listos"`
	CreadoEn     string `json:"creado_en"`
	Actualizado  string `json:"actualizado_en"`
}

func (s *Server) toDownloadJSON(j store.Job, license string) downloadJSON {
	name := j.Name
	if name == "" {
		name = j.Link
	}
	return downloadJSON{
		ID: j.ID, UID: j.UID, Archivo: name, Enlace: j.Link, Licencia: license,
		Tamano: j.Size, Estado: j.State, Mensaje: j.Message, Revision: j.Revision,
		PartesTotal: j.PartsTotal, PartesListas: j.PartsReady, BytesListos: j.BytesReady,
		CreadoEn:    j.CreatedAt.UTC().Format(time.RFC3339),
		Actualizado: j.UpdatedAt.UTC().Format(time.RFC3339),
	}
}

func (s *Server) licenseLabel(id int64) string {
	if id == 0 {
		return "(sin licencia)"
	}
	row, err := s.store.LicenseRowByID(id)
	if err != nil {
		return "(sin licencia)"
	}
	return protocol.Mask(row.Key)
}

// handleJobs lista los trabajos reales.
func (s *Server) handleJobs(w http.ResponseWriter, r *http.Request) {
	jobs, err := s.store.ListJobs(50)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	out := make([]downloadJSON, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, s.toDownloadJSON(j, s.licenseLabel(j.LicenseID)))
	}
	writeJSON(w, http.StatusOK, map[string]any{"descargas": out})
}

// handleJobDetail muestra un trabajo con sus partes.
func (s *Server) handleJobDetail(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "identificador no válido"})
		return
	}
	job, err := s.store.JobByID(id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "trabajo no encontrado"})
		return
	}
	rows, err := s.store.JobParts(id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	type partJSON struct {
		Numero   int    `json:"numero"`
		Metodo   string `json:"metodo"`
		Estado   string `json:"estado"`
		Tamano   int64  `json:"tamano"`
		Intentos int    `json:"intentos"`
	}
	parts := make([]partJSON, 0, len(rows))
	for _, p := range rows {
		parts = append(parts, partJSON{p.Index, p.Method, p.State, p.Size, p.Retries})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"descarga": s.toDownloadJSON(job, s.licenseLabel(job.LicenseID)),
		"partes":   parts,
	})
}

// handleJobCancel cancela un trabajo y borra sus partes.
func (s *Server) handleJobCancel(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "identificador no válido"})
		return
	}
	job, err := s.store.JobByID(id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "trabajo no encontrado"})
		return
	}
	if err := s.CancelJob(r.Context(), job.UID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	updated, _ := s.store.JobByID(id)
	writeJSON(w, http.StatusOK, map[string]any{"descarga": s.toDownloadJSON(updated, s.licenseLabel(updated.LicenseID))})
}
