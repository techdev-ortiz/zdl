package server

import (
	"errors"
	"math/rand"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/techdev-ortiz/zdl/internal/protocol"
	"github.com/techdev-ortiz/zdl/internal/store"
	"github.com/techdev-ortiz/zdl/internal/version"
)

// Claves de los ajustes.
const (
	setEmail     = "correo_permitido"
	setPartSize  = "tamano_parte"
	setTopCount  = "top_metodos"
	setTimeout   = "tiempo_espera_ms"
	setMinClient = "version_minima"
)

// PreparePanel deja lista la base y los ajustes del panel.
func (s *Server) PreparePanel() error {
	if err := s.store.SeedDemo(); err != nil {
		return err
	}
	settings, err := s.store.Settings()
	if err != nil {
		return err
	}
	defaults := map[string]string{
		setPartSize:  strconv.Itoa(2 << 20),
		setTopCount:  "5",
		setTimeout:   "8000",
		setMinClient: "0.1.0",
	}
	if s.cfg.PanelEmail != "" {
		defaults[setEmail] = strings.ToLower(strings.TrimSpace(s.cfg.PanelEmail))
	}
	for k, v := range defaults {
		if _, ok := settings[k]; !ok {
			if err := s.store.SetSetting(k, v); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Server) handleResumen(w http.ResponseWriter, r *http.Request) {
	active, total, mOK, mBad, err := s.store.PanelCounts()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	descargas, bytes, err := s.store.TodayStats()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	totalBytes, err := s.store.TotalBytes()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	versions, err := s.store.ClientVersions(5)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	type versionJSON struct {
		Version string `json:"version"`
		Usos    int64  `json:"usos"`
	}
	out := struct {
		LicenciasActivas int           `json:"licencias_activas"`
		LicenciasTotal   int           `json:"licencias_total"`
		MetodosOK        int           `json:"metodos_ok"`
		MetodosFallo     int           `json:"metodos_fallo"`
		DescargasHoy     int64         `json:"descargas_hoy"`
		BytesHoy         int64         `json:"bytes_hoy"`
		TraficoTotal     int64         `json:"trafico_total"`
		VersionServidor  string        `json:"version_servidor"`
		VersionCliente   string        `json:"version_cliente"`
		Versiones        []versionJSON `json:"versiones"`
		Generado         string        `json:"generado"`
	}{active, total, mOK, mBad, descargas, bytes, totalBytes, version.Version, "", nil, time.Now().UTC().Format(time.RFC3339)}
	for _, v := range versions {
		out.Versiones = append(out.Versiones, versionJSON{Version: v.Label, Usos: v.Count})
	}
	if len(out.Versiones) > 0 {
		out.VersionCliente = out.Versiones[0].Version
	}
	writeJSON(w, http.StatusOK, out)
}

type licenseJSON struct {
	ID        int64  `json:"id"`
	Nombre    string `json:"nombre"`
	Nota      string `json:"nota"`
	Clave     string `json:"clave"`
	Huella    string `json:"huella"`
	Estado    string `json:"estado"`
	UltimoUso string `json:"ultimo_uso"`
	Descargas int64  `json:"descargas"`
	CreadaEn  string `json:"creada_en"`
}

func toLicenseJSON(row store.LicenseRow) licenseJSON {
	last := ""
	if row.LastUse != nil {
		last = row.LastUse.UTC().Format(time.RFC3339)
	}
	return licenseJSON{
		ID:        row.ID,
		Nombre:    row.Name,
		Nota:      row.Note,
		Clave:     protocol.Mask(row.Key),
		Huella:    row.Device,
		Estado:    row.State,
		UltimoUso: last,
		Descargas: row.Downloads,
		CreadaEn:  row.CreatedAt.UTC().Format(time.RFC3339),
	}
}

func (s *Server) handleLicenses(w http.ResponseWriter, r *http.Request) {
	rows, err := s.store.PanelLicenses()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	out := make([]licenseJSON, 0, len(rows))
	for _, row := range rows {
		out = append(out, toLicenseJSON(row))
	}
	writeJSON(w, http.StatusOK, map[string]any{"licencias": out})
}

func (s *Server) handleLicenseCreate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Nombre string `json:"nombre"`
		Nota   string `json:"nota"`
	}
	if err := readJSON(r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "petición no válida"})
		return
	}
	body.Nombre = strings.TrimSpace(body.Nombre)
	if body.Nombre == "" || len([]rune(body.Nombre)) > 80 || len([]rune(body.Nota)) > 200 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "nombre obligatorio (máximo 80) y nota de máximo 200"})
		return
	}
	lic, err := s.store.CreateLicenseNote(body.Nombre, body.Nota)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	_ = s.store.AddEventIP(lic.ID, "licencia_nueva", body.Nombre, "", "")
	writeJSON(w, http.StatusCreated, map[string]any{"id": lic.ID, "clave": lic.Key})
}

func (s *Server) handleLicenseDetail(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "identificador no válido"})
		return
	}
	row, err := s.store.LicenseRowByID(id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "licencia no encontrada"})
		return
	}
	history, err := s.store.LicenseHistory(id, 100)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	methods, err := s.store.LicenseMethods(id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	ips, err := s.store.LicenseIPs(id, 20)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	downloads, err := s.store.LicenseDownloads(id, 50)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	type eventJSON struct {
		Tipo     string `json:"tipo"`
		Detalle  string `json:"detalle"`
		Sujeto   string `json:"sujeto"`
		IP       string `json:"ip"`
		CreadoEn string `json:"creado_en"`
	}
	type methodJSON struct {
		Nombre string `json:"nombre"`
		Usos   int64  `json:"usos"`
	}
	type jobJSON struct {
		Enlace   string `json:"enlace"`
		Archivo  string `json:"archivo"`
		Tamano   int64  `json:"tamano"`
		Estado   string `json:"estado"`
		CreadoEn string `json:"creado_en"`
	}

	h := make([]eventJSON, 0, len(history))
	for _, e := range history {
		h = append(h, eventJSON{e.Kind, e.Detail, e.Subject, e.IP, e.CreatedAt.UTC().Format(time.RFC3339)})
	}
	m := make([]methodJSON, 0, len(methods))
	for _, c := range methods {
		m = append(m, methodJSON{c.Label, c.Count})
	}
	j := make([]jobJSON, 0, len(downloads))
	for _, d := range downloads {
		j = append(j, jobJSON{d.Link, d.FileName, d.Size, d.State, d.CreatedAt.UTC().Format(time.RFC3339)})
	}
	ipList := make([]string, 0, len(ips))
	ipList = append(ipList, ips...)
	writeJSON(w, http.StatusOK, map[string]any{
		"licencia":  toLicenseJSON(row),
		"historial": h,
		"metodos":   m,
		"ips":       ipList,
		"descargas": j,
	})
}

func (s *Server) handleLicenseUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "identificador no válido"})
		return
	}
	var body struct {
		Nombre *string `json:"nombre"`
		Nota   *string `json:"nota"`
		Estado *string `json:"estado"`
	}
	if err := readJSON(r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "petición no válida"})
		return
	}
	if body.Nombre != nil {
		name := strings.TrimSpace(*body.Nombre)
		if name == "" || len([]rune(name)) > 80 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "nombre no válido"})
			return
		}
		body.Nombre = &name
	}
	if body.Nota != nil && len([]rune(*body.Nota)) > 200 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "nota demasiado larga"})
		return
	}
	if body.Estado != nil {
		state := strings.ToLower(strings.TrimSpace(*body.Estado))
		if state != store.StateActive && state != store.StateRevoked {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "estado no válido"})
			return
		}
		body.Estado = &state
	}
	if err := s.store.UpdateLicense(id, body.Nombre, body.Nota, body.Estado); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "licencia no encontrada"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if body.Estado != nil {
		kind := "licencia_reactivada"
		if *body.Estado == store.StateRevoked {
			kind = "licencia_revocada"
		}
		_ = s.store.AddEventIP(id, kind, "", "", "")
	}
	row, err := s.store.LicenseRowByID(id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, toLicenseJSON(row))
}

type methodJSON struct {
	ID         int64  `json:"id"`
	Nombre     string `json:"nombre"`
	Tipo       string `json:"tipo"`
	Estado     string `json:"estado"`
	Habilitado bool   `json:"habilitado"`
	LatenciaMs int64  `json:"latencia_ms"`
	Velocidad  int64  `json:"velocidad_bps"`
	Limite     int64  `json:"limite_parte"`
	Peso       int64  `json:"peso"`
	Cuentas    int64  `json:"cuentas"`
	Fallos     int64  `json:"fallos"`
	Demo       bool   `json:"demo"`
	Ultima     string `json:"ultima_prueba"`
}

func toMethodJSON(m store.MethodRow) methodJSON {
	return methodJSON{
		ID: m.ID, Nombre: m.Name, Tipo: m.Kind, Estado: m.State, Habilitado: m.Enabled,
		LatenciaMs: m.LatencyMs, Velocidad: m.SpeedBps, Limite: m.PartLimit, Peso: m.Weight,
		Cuentas: m.Accounts, Fallos: m.Failures, Demo: m.Demo, Ultima: m.LastTest,
	}
}

func (s *Server) handleMethods(w http.ResponseWriter, r *http.Request) {
	rows, err := s.store.PanelMethods()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	out := make([]methodJSON, 0, len(rows))
	for _, m := range rows {
		out = append(out, toMethodJSON(m))
	}
	writeJSON(w, http.StatusOK, map[string]any{"metodos": out})
}

func (s *Server) handleMethodDetail(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "identificador no válido"})
		return
	}
	m, err := s.store.MethodRowByID(id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "método no encontrado"})
		return
	}
	usage, err := s.store.MethodUsage(id)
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
	writeJSON(w, http.StatusOK, map[string]any{"metodo": toMethodJSON(m), "uso": out})
}

func (s *Server) handleMethodState(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "identificador no válido"})
		return
	}
	var body struct {
		Habilitado bool `json:"habilitado"`
	}
	if err := readJSON(r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "petición no válida"})
		return
	}
	if err := s.store.SetMethodEnabled(id, body.Habilitado); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "método no encontrado"})
		return
	}
	m, err := s.store.MethodRowByID(id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	action := "desactivado"
	if body.Habilitado {
		action = "activado"
	}
	_ = s.store.AddEventIP(0, "metodo_estado", m.Name+" "+action, "", "")
	writeJSON(w, http.StatusOK, toMethodJSON(m))
}

func (s *Server) handleMethodTest(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "identificador no válido"})
		return
	}
	m, err := s.store.MethodRowByID(id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "método no encontrado"})
		return
	}
	ok := m.Enabled
	latency := int64(0)
	speed := int64(0)
	if ok {
		latency = int64(120 + rand.Intn(680))
		speed = int64(2_000_000 + rand.Intn(9_000_000))
	}
	if err := s.store.SetMethodTest(id, latency, speed, ok); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	result := "fallo"
	if ok {
		result = "correcta"
	}
	_ = s.store.AddEventIP(0, "metodo_prueba", m.Name+": "+result, "", "")
	updated, err := s.store.MethodRowByID(id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, toMethodJSON(updated))
}

func (s *Server) handleDownloads(w http.ResponseWriter, r *http.Request) {
	rows, err := s.store.PanelJobs(100)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	type jobJSON struct {
		ID       int64  `json:"id"`
		Licencia string `json:"licencia"`
		Enlace   string `json:"enlace"`
		Archivo  string `json:"archivo"`
		Tamano   int64  `json:"tamano"`
		Estado   string `json:"estado"`
		CreadoEn string `json:"creado_en"`
	}
	out := make([]jobJSON, 0, len(rows))
	for _, j := range rows {
		name := j.LicenseName
		if name == "" {
			name = "(sin licencia)"
		}
		out = append(out, jobJSON{j.ID, name, j.Link, j.FileName, j.Size, j.State, j.CreatedAt.UTC().Format(time.RFC3339)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"descargas": out})
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	rows, err := s.store.PanelEvents(200)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	type eventJSON struct {
		ID       int64  `json:"id"`
		Tipo     string `json:"tipo"`
		Detalle  string `json:"detalle"`
		Sujeto   string `json:"sujeto"`
		IP       string `json:"ip"`
		CreadoEn string `json:"creado_en"`
	}
	out := make([]eventJSON, 0, len(rows))
	for _, e := range rows {
		out = append(out, eventJSON{e.ID, e.Kind, e.Detail, e.Subject, e.IP, e.CreatedAt.UTC().Format(time.RFC3339)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"eventos": out})
}

func (s *Server) settingsMap() (map[string]string, error) {
	settings, err := s.store.Settings()
	if err != nil {
		return nil, err
	}
	out := map[string]string{
		setEmail:     s.allowedEmail(),
		setPartSize:  "2097152",
		setTopCount:  "5",
		setTimeout:   "8000",
		setMinClient: "0.1.0",
	}
	for k := range out {
		if v, ok := settings[k]; ok && v != "" {
			out[k] = v
		}
	}
	return out, nil
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := s.settingsMap()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"correo_permitido": settings[setEmail],
		"tamano_parte":     settings[setPartSize],
		"top_metodos":      settings[setTopCount],
		"tiempo_espera_ms": settings[setTimeout],
		"version_minima":   settings[setMinClient],
		"smtp_configurado": s.cfg.SMTPPass != "",
	})
}

func (s *Server) handleSettingsSave(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Correo        string `json:"correo_permitido"`
		TamanoParte   int64  `json:"tamano_parte"`
		TopMetodos    int    `json:"top_metodos"`
		TiempoEspera  int    `json:"tiempo_espera_ms"`
		VersionMinima string `json:"version_minima"`
	}
	if err := readJSON(r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "petición no válida"})
		return
	}
	email := strings.ToLower(strings.TrimSpace(body.Correo))
	if !strings.Contains(email, "@") || strings.ContainsAny(email, " \t\n") || len(email) > 120 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "correo no válido"})
		return
	}
	if body.TamanoParte < 64<<10 || body.TamanoParte > 512<<20 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "tamaño de parte fuera de rango (64 KB a 512 MB)"})
		return
	}
	if body.TopMetodos < 1 || body.TopMetodos > 10 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "métodos en el top entre 1 y 10"})
		return
	}
	if body.TiempoEspera < 1000 || body.TiempoEspera > 60000 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "tiempo de espera entre 1000 y 60000 ms"})
		return
	}
	version := strings.TrimSpace(body.VersionMinima)
	if version == "" || len(version) > 20 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "versión mínima no válida"})
		return
	}
	for k, v := range map[string]string{
		setEmail:     email,
		setPartSize:  strconv.FormatInt(body.TamanoParte, 10),
		setTopCount:  strconv.Itoa(body.TopMetodos),
		setTimeout:   strconv.Itoa(body.TiempoEspera),
		setMinClient: version,
	} {
		if err := s.store.SetSetting(k, v); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
	}
	_ = s.store.AddEventIP(0, "ajustes", "ajustes guardados", "", "")
	s.handleSettings(w, r)
}
