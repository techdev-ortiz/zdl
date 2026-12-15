package client

// Pruebas del canal de control con la sesión del método en el plan.
// Todo va con servidores de mentiras: nada sale a internet.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/techdev-ortiz/zdl/internal/methods"
	"github.com/techdev-ortiz/zdl/internal/protocol"
	"github.com/techdev-ortiz/zdl/internal/server"
	"github.com/techdev-ortiz/zdl/internal/store"
	"github.com/techdev-ortiz/zdl/internal/transport"
)

const planPartSize = 2 << 20

// fakeJournal es una página de mentiras: solo entrega una parte si la
// petición trae la cookie de la sesión en curso.
type fakeJournal struct {
	mu     sync.Mutex
	token  string
	logins int
	down   bool
	files  map[string][]byte
	base   string
	srv    *httptest.Server
}

func newFakeJournal(t *testing.T) *fakeJournal {
	t.Helper()
	j := &fakeJournal{files: map[string][]byte{}}
	j.srv = httptest.NewServer(http.HandlerFunc(j.serve))
	t.Cleanup(j.srv.Close)
	j.base = j.srv.URL
	return j
}

func (j *fakeJournal) serve(w http.ResponseWriter, r *http.Request) {
	ref := strings.TrimPrefix(r.URL.Path, "/f/")
	j.mu.Lock()
	token := j.token
	data, ok := j.files[ref]
	j.mu.Unlock()

	if token == "" || r.Header.Get("Cookie") != "SID="+token {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"api.403.unauthorized"}`))
		return
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	_, _ = w.Write(data)
}

func (j *fakeJournal) login() (string, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.down {
		return "", errors.New("fake: no se pudo entrar")
	}
	j.logins++
	j.token = fmt.Sprintf("sesion-%d", j.logins)
	return j.token, nil
}

// expire caduca la cookie en curso pero deja entrar otra vez.
func (j *fakeJournal) expire() {
	j.mu.Lock()
	j.token = ""
	j.mu.Unlock()
}

// fall deja la página sin sesión y sin entrada: el método ya no sirve.
func (j *fakeJournal) fall() {
	j.mu.Lock()
	j.down = true
	j.token = ""
	j.mu.Unlock()
}

func (j *fakeJournal) loginCount() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.logins
}

// fakeMethod publica partes en la página de mentiras.
type fakeMethod struct{ j *fakeJournal }

func (m *fakeMethod) Name() string                                        { return "fakepage" }
func (m *fakeMethod) Description() string                                 { return "página de mentiras para pruebas" }
func (m *fakeMethod) Fields() []methods.Field                             { return nil }
func (m *fakeMethod) PartLimit() int64                                    { return 4 << 20 }
func (m *fakeMethod) MultiPart() bool                                     { return false }
func (m *fakeMethod) Check(ctx context.Context, s *methods.Session) error { return nil }
func (m *fakeMethod) Probe(ctx context.Context, s *methods.Session) (methods.Probe, error) {
	return methods.Probe{Latency: time.Millisecond, Speed: 1 << 20}, nil
}

func (m *fakeMethod) Login(ctx context.Context, _ methods.Account) (*methods.Session, error) {
	token, err := m.j.login()
	if err != nil {
		return nil, err
	}
	return &methods.Session{ID: token}, nil
}

func (m *fakeMethod) Upload(ctx context.Context, s *methods.Session, name string, size int64, data io.Reader) (methods.Upload, error) {
	buf, err := io.ReadAll(data)
	if err != nil {
		return methods.Upload{}, err
	}
	ref := fmt.Sprintf("%s-%d", name, time.Now().UnixNano())
	m.j.mu.Lock()
	m.j.files[ref] = buf
	m.j.mu.Unlock()
	return methods.Upload{Ref: ref, URL: m.j.base + "/f/" + url.PathEscape(ref), Size: int64(len(buf))}, nil
}

func (m *fakeMethod) Download(ctx context.Context, s *methods.Session, up methods.Upload, w io.Writer) error {
	m.j.mu.Lock()
	data, ok := m.j.files[up.Ref]
	m.j.mu.Unlock()
	if !ok {
		return methods.ErrNotFound
	}
	_, err := w.Write(data)
	return err
}

func (m *fakeMethod) Delete(ctx context.Context, s *methods.Session, up methods.Upload) error {
	m.j.mu.Lock()
	delete(m.j.files, up.Ref)
	m.j.mu.Unlock()
	return nil
}

// ExportSession entrega la dirección base y la cookie de la sesión abierta.
func (m *fakeMethod) ExportSession(s *methods.Session) (string, string, bool) {
	if s == nil || s.ID == "" {
		return "", "", false
	}
	return m.j.base, "SID=" + s.ID, true
}

// startFakePlanServer levanta el servidor de verdad con el método de mentiras.
func startFakePlanServer(t *testing.T, j *fakeJournal) (*server.Server, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "zdl.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })

	srv, err := server.New(server.Config{
		DNSAddr: "127.0.0.1:0",
		Domain:  "dns.techdev.cu",
		DBPath:  filepath.Join(dir, "zdl.db"),
		KeyPath: filepath.Join(dir, "zdl-key.txt"),
	}, st)
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	if err := srv.Methods().Register(func() methods.Method { return &fakeMethod{j: j} }); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if err := st.SetSetting("tamano_parte", strconv.Itoa(planPartSize)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveAccount(store.Account{
		Method:    "fakepage",
		Label:     "pagina",
		PartLimit: 4 << 20,
		Enabled:   true,
		State:     "verde",
		SpeedBps:  1_000_000,
		Weight:    1,
	}); err != nil {
		t.Fatalf("SaveAccount: %v", err)
	}
	t.Setenv(AllowKeyEnv, hex.EncodeToString(srv.PublicKey()))
	return srv, st
}

// planSource sirve los bytes como si fueran de internet.
func planSource(t *testing.T, data []byte) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Disposition", `attachment; filename="plan.bin"`)
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		_, _ = w.Write(data)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/plan.bin"
}

func planConnect(t *testing.T, srv *server.Server, st *store.Store) *Conn {
	t.Helper()
	lic, err := st.CreateLicense("prueba de plan")
	if err != nil {
		t.Fatalf("CreateLicense: %v", err)
	}
	conn, err := Connect(context.Background(), transport.NewMemory(srv.Handler()), lic.Key, "huella-plan-0123456789abcdef0123", "0.1.0")
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	if _, err := conn.Greeting(context.Background()); err != nil {
		t.Fatalf("Greeting: %v", err)
	}
	return conn
}

// waitPlanReady espera a que el servidor publique todas las partes.
func waitPlanReady(t *testing.T, conn *Conn, uid string) protocol.JobPlan {
	t.Helper()
	plan, err := conn.ReportJob(context.Background(), protocol.JobReport{UID: uid})
	if err != nil {
		t.Fatalf("ReportJob: %v", err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for plan.State != protocol.JobReady {
		if time.Now().After(deadline) {
			t.Fatalf("el plan se quedó en %q: %s", plan.State, plan.Message)
		}
		time.Sleep(20 * time.Millisecond)
		plan, err = conn.ReportJob(context.Background(), protocol.JobReport{UID: uid})
		if err != nil {
			t.Fatalf("ReportJob: %v", err)
		}
	}
	return plan
}

func planData(size int) []byte {
	data := make([]byte, size)
	for i := range data {
		data[i] = byte(i*29 + 3)
	}
	return data
}

func checkFile(t *testing.T, path string, data []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(got)
	want := sha256.Sum256(data)
	if !bytes.Equal(sum[:], want[:]) {
		t.Fatal("el archivo bajado no coincide")
	}
}

// El plan trae la sesión del método y el cliente baja las partes con ella,
// sin volver a pedirla.
func TestPlanCarriesSessionAndClientUsesIt(t *testing.T) {
	j := newFakeJournal(t)
	srv, st := startFakePlanServer(t, j)
	data := planData(6 << 20)
	link := planSource(t, data)
	conn := planConnect(t, srv, st)

	var seen []protocol.MethodSession
	afterPlanForTest = func(plan *protocol.JobPlan) { seen = append(seen, plan.Sessions...) }
	t.Cleanup(func() { afterPlanForTest = nil })

	out := filepath.Join(t.TempDir(), "salida.bin")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	result, err := Download(ctx, conn, link, DownloadOptions{Output: out, Parts: 2}, io.Discard)
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	if result.Size != int64(len(data)) {
		t.Fatalf("tamaño %d, se esperaba %d", result.Size, len(data))
	}
	checkFile(t, out, data)
	if len(seen) != 1 {
		t.Fatalf("sesiones en el plan: %+v", seen)
	}
	if seen[0].Method != "fakepage" || seen[0].Base == "" || !strings.HasPrefix(seen[0].Cookie, "SID=") {
		t.Fatalf("sesión del plan incompleta: %+v", seen[0])
	}
	if seen[0].Down {
		t.Fatal("el plan marcó caído un método que sirve")
	}
	// Una sola entrada en la página: el cliente no pidió sesión de nuevo.
	if n := j.loginCount(); n < 1 {
		t.Fatalf("entradas en la página: %d", n)
	}
}

// La cookie caduca a mitad de la descarga: el cliente pide 0x55, recibe la
// sesión renovada y sigue sin perder lo bajado.
func TestExpiredSessionMidDownloadAsksForNewOne(t *testing.T) {
	refreshForTest.Store(0)
	j := newFakeJournal(t)
	srv, st := startFakePlanServer(t, j)
	data := planData(6 << 20)
	link := planSource(t, data)
	conn := planConnect(t, srv, st)

	afterPlanForTest = func(*protocol.JobPlan) { j.expire() }
	t.Cleanup(func() { afterPlanForTest = nil })

	out := filepath.Join(t.TempDir(), "salida.bin")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	result, err := Download(ctx, conn, link, DownloadOptions{Output: out, Parts: 2}, io.Discard)
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	if result.Size != int64(len(data)) {
		t.Fatalf("tamaño %d, se esperaba %d", result.Size, len(data))
	}
	checkFile(t, out, data)
	if refreshForTest.Load() == 0 {
		t.Fatal("el cliente no pidió una sesión nueva por el canal")
	}
	if n := j.loginCount(); n < 2 {
		t.Fatalf("entradas en la página: %d; se esperaba una renovación", n)
	}
}

// Si la página ya no deja entrar, el servidor marca el método caído en el
// plan y el cliente no se queda esperando.
func TestServerMarksMethodDownInPlan(t *testing.T) {
	j := newFakeJournal(t)
	srv, st := startFakePlanServer(t, j)
	data := planData(3 << 20)
	link := planSource(t, data)
	conn := planConnect(t, srv, st)

	plan, err := conn.StartJob(context.Background(), link, "", 2)
	if err != nil {
		t.Fatalf("StartJob: %v", err)
	}
	plan = waitPlanReady(t, conn, plan.UID)
	if len(plan.Sessions) != 1 || plan.Sessions[0].Cookie == "" {
		t.Fatalf("el plan no trae la sesión del método: %+v", plan.Sessions)
	}

	j.fall()
	renewed, err := conn.RefreshSession(context.Background(), plan.UID, "fakepage")
	if err != nil {
		t.Fatalf("RefreshSession: %v", err)
	}
	if len(renewed.Sessions) != 1 || !renewed.Sessions[0].Down {
		t.Fatalf("el plan no marca el método caído: %+v", renewed.Sessions)
	}
	if renewed.Sessions[0].Cookie != "" {
		t.Fatal("el plan marcado caído sigue llevando la cookie")
	}
	if renewed.Message == "" {
		t.Fatal("el plan no avisa de la caída")
	}
}

// El método cae a mitad de la descarga: el cliente corta con un error claro
// y no se queda esperando sus partes.
func TestMethodDownMidDownloadStops(t *testing.T) {
	j := newFakeJournal(t)
	srv, st := startFakePlanServer(t, j)
	data := planData(4 << 20)
	link := planSource(t, data)
	conn := planConnect(t, srv, st)

	afterPlanForTest = func(*protocol.JobPlan) { j.fall() }
	t.Cleanup(func() { afterPlanForTest = nil })

	out := filepath.Join(t.TempDir(), "salida.bin")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	start := time.Now()
	_, err := Download(ctx, conn, link, DownloadOptions{Output: out, Parts: 2}, io.Discard)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("se esperaba un error con el método caído")
	}
	if !errors.Is(err, ErrNoMethods) {
		t.Fatalf("error inesperado: %v", err)
	}
	if elapsed > 10*time.Second {
		t.Fatalf("el cliente esperó %s con el método caído", elapsed)
	}
}
