package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/techdev-ortiz/zdl/internal/methods/httpfile/testserver"
	"github.com/techdev-ortiz/zdl/internal/store"
)

const testEmail = "alejandro@example.com"

type fixture struct {
	srv    *Server
	st     *store.Store
	mail   *LogMailer
	ts     *httptest.Server
	client *http.Client
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "zdl.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })

	cfg := Config{
		DBPath:     filepath.Join(dir, "zdl.db"),
		KeyPath:    filepath.Join(dir, "key.txt"),
		WebDir:     filepath.Join(dir, "web"),
		PanelEmail: testEmail,
	}
	srv, err := New(cfg, st)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	mail := &LogMailer{}
	srv.SetMailer(mail)
	if err := srv.PreparePanel(); err != nil {
		t.Fatalf("PreparePanel: %v", err)
	}

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.HTTPHandler())
	t.Cleanup(ts.Close)

	return &fixture{
		srv:    srv,
		st:     st,
		mail:   mail,
		ts:     ts,
		client: &http.Client{Jar: jar},
	}
}

func (f *fixture) call(t *testing.T, method, path string, body any) (int, []byte) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req, err := http.NewRequest(method, f.ts.URL+path, &buf)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := f.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data := new(bytes.Buffer)
	_, _ = data.ReadFrom(resp.Body)
	return resp.StatusCode, data.Bytes()
}

var codeRe = regexp.MustCompile(`\b(\d{6})\b`)

func (f *fixture) login(t *testing.T) {
	t.Helper()
	status, body := f.call(t, http.MethodPost, "/api/login", map[string]string{"email": testEmail})
	if status != http.StatusOK {
		t.Fatalf("login: %d %s", status, body)
	}
	m := codeRe.FindStringSubmatch(f.mail.LastBody)
	if m == nil {
		t.Fatalf("no hay código en el correo: %q", f.mail.LastBody)
	}
	status, body = f.call(t, http.MethodPost, "/api/login/codigo", map[string]string{"email": testEmail, "codigo": m[1]})
	if status != http.StatusOK {
		t.Fatalf("código: %d %s", status, body)
	}
}

func TestPanelRequiresSession(t *testing.T) {
	f := newFixture(t)
	paths := []string{"/api/resumen", "/api/licencias", "/api/metodos", "/api/descargas", "/api/registro", "/api/ajustes"}
	for _, p := range paths {
		status, _ := f.call(t, http.MethodGet, p, nil)
		if status != http.StatusUnauthorized {
			t.Fatalf("%s sin sesión devolvió %d", p, status)
		}
	}
	status, body := f.call(t, http.MethodGet, "/api/sesion", nil)
	if status != http.StatusOK || !bytes.Contains(body, []byte(`"autenticado":false`)) {
		t.Fatalf("sesión sin cookie: %d %s", status, body)
	}
}

func TestLoginFlow(t *testing.T) {
	f := newFixture(t)

	status, _ := f.call(t, http.MethodPost, "/api/login", map[string]string{"email": "otro@example.com"})
	if status != http.StatusBadRequest {
		t.Fatalf("otro correo devolvió %d", status)
	}

	f.login(t)
	status, body := f.call(t, http.MethodGet, "/api/sesion", nil)
	if status != http.StatusOK || !bytes.Contains(body, []byte(`"autenticado":true`)) {
		t.Fatalf("sesión: %d %s", status, body)
	}

	status, _ = f.call(t, http.MethodPost, "/api/logout", nil)
	if status != http.StatusOK {
		t.Fatalf("salir: %d", status)
	}
	status, _ = f.call(t, http.MethodGet, "/api/resumen", nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("tras salir, resumen devolvió %d", status)
	}
}

func TestCodeRejectsWrongValue(t *testing.T) {
	f := newFixture(t)
	status, _ := f.call(t, http.MethodPost, "/api/login", map[string]string{"email": testEmail})
	if status != http.StatusOK {
		t.Fatalf("login: %d", status)
	}
	status, _ = f.call(t, http.MethodPost, "/api/login/codigo", map[string]string{"email": testEmail, "codigo": "000000"})
	if status != http.StatusUnauthorized {
		t.Fatalf("código incorrecto devolvió %d", status)
	}
}

func TestCodeLocksAfterFiveAttempts(t *testing.T) {
	f := newFixture(t)
	status, _ := f.call(t, http.MethodPost, "/api/login", map[string]string{"email": testEmail})
	if status != http.StatusOK {
		t.Fatalf("login: %d", status)
	}
	m := codeRe.FindStringSubmatch(f.mail.LastBody)
	if m == nil {
		t.Fatal("sin código en el correo")
	}
	for i := 0; i < 5; i++ {
		status, _ = f.call(t, http.MethodPost, "/api/login/codigo", map[string]string{"email": testEmail, "codigo": "111111"})
		if status != http.StatusUnauthorized {
			t.Fatalf("intento %d devolvió %d", i, status)
		}
	}
	status, _ = f.call(t, http.MethodPost, "/api/login/codigo", map[string]string{"email": testEmail, "codigo": m[1]})
	if status != http.StatusUnauthorized {
		t.Fatalf("el código correcto tras 5 fallos devolvió %d", status)
	}
}

func TestRateLimit(t *testing.T) {
	f := newFixture(t)
	for i := 0; i < maxSends; i++ {
		status, _ := f.call(t, http.MethodPost, "/api/login", map[string]string{"email": testEmail})
		if status != http.StatusOK {
			t.Fatalf("envío %d devolvió %d", i, status)
		}
	}
	status, _ := f.call(t, http.MethodPost, "/api/login", map[string]string{"email": testEmail})
	if status != http.StatusTooManyRequests {
		t.Fatalf("el cuarto envío devolvió %d", status)
	}
}

func TestLicenseLifecycle(t *testing.T) {
	f := newFixture(t)
	f.login(t)

	status, body := f.call(t, http.MethodPost, "/api/licencias", map[string]string{"nombre": "Equipo de Ana", "nota": "casa"})
	if status != http.StatusCreated {
		t.Fatalf("crear: %d %s", status, body)
	}
	var created struct {
		ID    int64  `json:"id"`
		Clave string `json:"clave"`
	}
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatal(err)
	}
	if !store.ValidKey(created.Clave) {
		t.Fatalf("clave no válida: %q", created.Clave)
	}

	status, body = f.call(t, http.MethodGet, "/api/licencias", nil)
	if status != http.StatusOK {
		t.Fatalf("lista: %d", status)
	}
	if bytes.Contains(body, []byte(created.Clave)) {
		t.Fatal("la lista muestra la clave completa")
	}

	status, body = f.call(t, http.MethodGet, "/api/licencias/"+itoa(created.ID), nil)
	if status != http.StatusOK {
		t.Fatalf("detalle: %d %s", status, body)
	}

	status, body = f.call(t, http.MethodPatch, "/api/licencias/"+itoa(created.ID), map[string]string{"nombre": "Equipo de Luis"})
	if status != http.StatusOK || !bytes.Contains(body, []byte("Equipo de Luis")) {
		t.Fatalf("renombrar: %d %s", status, body)
	}

	status, body = f.call(t, http.MethodPatch, "/api/licencias/"+itoa(created.ID), map[string]string{"estado": "revocada"})
	if status != http.StatusOK || !bytes.Contains(body, []byte("revocada")) {
		t.Fatalf("revocar: %d %s", status, body)
	}
	if _, err := f.st.Authorize(created.Clave, "huella-1"); err != store.ErrRevoked {
		t.Fatalf("la licencia revocada sigue autorizando: %v", err)
	}

	status, _ = f.call(t, http.MethodPatch, "/api/licencias/"+itoa(created.ID), map[string]string{"estado": "activa"})
	if status != http.StatusOK {
		t.Fatalf("reactivar: %d", status)
	}
	if _, err := f.st.Authorize(created.Clave, "huella-1"); err != nil {
		t.Fatalf("la licencia reactivada no autoriza: %v", err)
	}
}

func TestMethodsAndSettings(t *testing.T) {
	f := newFixture(t)
	f.login(t)

	status, body := f.call(t, http.MethodGet, "/api/metodos", nil)
	if status != http.StatusOK {
		t.Fatalf("métodos: %d", status)
	}
	var methods struct {
		Metodos []struct {
			Nombre  string `json:"nombre"`
			Cuentas []struct {
				ID     int64             `json:"id"`
				Cuenta string            `json:"cuenta"`
				Estado string            `json:"estado"`
				Config map[string]string `json:"config"`
			} `json:"cuentas"`
		} `json:"metodos"`
	}
	if err := json.Unmarshal(body, &methods); err != nil {
		t.Fatal(err)
	}
	if len(methods.Metodos) == 0 || len(methods.Metodos[0].Cuentas) == 0 {
		t.Fatalf("no hay cuentas de prueba: %s", body)
	}
	id := itoa(methods.Metodos[0].Cuentas[0].ID)

	status, body = f.call(t, http.MethodGet, "/api/metodos/"+id, nil)
	if status != http.StatusOK || !bytes.Contains(body, []byte(`"uso"`)) {
		t.Fatalf("detalle de método: %d %s", status, body)
	}
	status, _ = f.call(t, http.MethodPost, "/api/metodos/"+id+"/probar", nil)
	if status != http.StatusOK {
		t.Fatalf("probar: %d", status)
	}
	status, _ = f.call(t, http.MethodPost, "/api/metodos/"+id+"/estado", map[string]bool{"habilitado": false})
	if status != http.StatusOK {
		t.Fatalf("desactivar: %d", status)
	}

	// Una cuenta real del método de referencia, probada contra su servidor.
	srvFiles := testserver.Start("ana", "clave")
	defer srvFiles.Close()
	status, body = f.call(t, http.MethodPost, "/api/metodos", map[string]any{
		"metodo": "httpfile",
		"cuenta": "local",
		"config": map[string]string{"url": srvFiles.URL(), "usuario": "ana", "clave": "clave"},
		"peso":   2,
	})
	if status != http.StatusOK {
		t.Fatalf("crear cuenta: %d %s", status, body)
	}
	if !bytes.Contains(body, []byte(`"estado":"verde"`)) {
		t.Fatalf("la cuenta no quedó en verde: %s", body)
	}
	if !bytes.Contains(body, []byte(`"••••"`)) {
		t.Fatalf("la clave no se oculta: %s", body)
	}

	// Sin la clave obligatoria, la cuenta se rechaza.
	status, _ = f.call(t, http.MethodPost, "/api/metodos", map[string]any{
		"metodo": "httpfile",
		"cuenta": "sin clave",
		"config": map[string]string{"url": srvFiles.URL(), "usuario": "ana"},
	})
	if status != http.StatusBadRequest {
		t.Fatalf("cuenta incompleta: %d", status)
	}

	status, body = f.call(t, http.MethodGet, "/api/metodos/tipos", nil)
	if status != http.StatusOK || !bytes.Contains(body, []byte(`"httpfile"`)) {
		t.Fatalf("tipos: %d %s", status, body)
	}

	status, body = f.call(t, http.MethodGet, "/api/ajustes", nil)
	if status != http.StatusOK || !bytes.Contains(body, []byte(testEmail)) {
		t.Fatalf("ajustes: %d %s", status, body)
	}
	status, body = f.call(t, http.MethodPut, "/api/ajustes", map[string]any{
		"correo_permitido": testEmail,
		"tamano_parte":     8 << 20,
		"top_metodos":      4,
		"tiempo_espera_ms": 5000,
		"version_minima":   "0.1.0",
	})
	if status != http.StatusOK || !bytes.Contains(body, []byte(`"top_metodos":"4"`)) {
		t.Fatalf("guardar ajustes: %d %s", status, body)
	}

	status, _ = f.call(t, http.MethodPut, "/api/ajustes", map[string]any{
		"correo_permitido": "mal",
		"tamano_parte":     1,
		"top_metodos":      99,
		"tiempo_espera_ms": 1,
		"version_minima":   "",
	})
	if status != http.StatusBadRequest {
		t.Fatalf("ajustes no válidos devolvieron %d", status)
	}
}

func TestResumenDownloadsEvents(t *testing.T) {
	f := newFixture(t)
	f.login(t)

	status, body := f.call(t, http.MethodGet, "/api/resumen", nil)
	if status != http.StatusOK {
		t.Fatalf("resumen: %d", status)
	}
	for _, key := range []string{"licencias_activas", "metodos_ok", "descargas_hoy", "trafico_total", "version_servidor", "version_cliente"} {
		if !bytes.Contains(body, []byte(`"`+key+`"`)) {
			t.Fatalf("falta %s en el resumen: %s", key, body)
		}
	}

	status, body = f.call(t, http.MethodGet, "/api/descargas", nil)
	if status != http.StatusOK || !bytes.Contains(body, []byte("descargas")) {
		t.Fatalf("descargas: %d", status)
	}
	status, body = f.call(t, http.MethodGet, "/api/registro", nil)
	if status != http.StatusOK || !bytes.Contains(body, []byte("eventos")) {
		t.Fatalf("registro: %d", status)
	}
}

func itoa(v int64) string {
	return jsonNumber(v)
}

func jsonNumber(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}
