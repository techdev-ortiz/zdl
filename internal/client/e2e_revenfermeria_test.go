package client

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/techdev-ortiz/zdl/internal/methods"
	"github.com/techdev-ortiz/zdl/internal/methods/revenfermeria"
	"github.com/techdev-ortiz/zdl/internal/protocol"
	"github.com/techdev-ortiz/zdl/internal/server"
	"github.com/techdev-ortiz/zdl/internal/store"
	"github.com/techdev-ortiz/zdl/internal/transport"
)

const e2ePartSize = 2 << 20

// e2eAccount lee la cuenta real del entorno. Sin datos, la prueba se salta.
func e2eAccount(t *testing.T) methods.Account {
	t.Helper()
	if os.Getenv("ZDL_REVENFERMERIA_E2E") != "1" {
		t.Skip("prueba de red saltada: define ZDL_REVENFERMERIA_E2E=1")
	}
	user := os.Getenv("ZDL_REVENFERMERIA_USER")
	pass := os.Getenv("ZDL_REVENFERMERIA_PASS")
	if user == "" || pass == "" {
		t.Skip("prueba de red saltada: faltan ZDL_REVENFERMERIA_USER y ZDL_REVENFERMERIA_PASS")
	}
	c := &http.Client{Timeout: 20 * time.Second}
	if resp, err := c.Get("https://revenfermeria.sld.cu/index.php/enf/login"); err != nil {
		t.Skipf("sin internet: %v", err)
	} else {
		resp.Body.Close()
	}
	return methods.Account{
		"url":     "https://revenfermeria.sld.cu/index.php/enf",
		"usuario": user,
		"clave":   pass,
		"envio":   os.Getenv("ZDL_REVENFERMERIA_ENVIO"),
	}
}

// startRealServer levanta el servidor de verdad con la cuenta de la página.
func startRealServer(t *testing.T, account methods.Account) (*server.Server, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "zdl.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	cfg := server.Config{
		DNSAddr: "127.0.0.1:0",
		Domain:  "dns.techdev.cu",
		DBPath:  filepath.Join(dir, "zdl.db"),
		KeyPath: filepath.Join(dir, "key.txt"),
	}
	srv, err := server.New(cfg, st)
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	if err := st.SetSetting("tamano_parte", strconv.Itoa(e2ePartSize)); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(map[string]string{
		"url": account.Get("url"), "usuario": account.Get("usuario"),
		"clave": account.Get("clave"), "envio": account.Get("envio"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveAccount(store.Account{
		Method:    revenfermeria.New().Name(),
		Label:     "pagina",
		Config:    string(data),
		PartLimit: revenfermeria.New().PartLimit(),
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

// sourceOf serve cinco megas de prueba como si fueran de internet.
func sourceOf(t *testing.T, data []byte) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Disposition", `attachment; filename="e2e.bin"`)
		w.Header().Set("Content-Length", fmt.Sprint(len(data)))
		_, _ = w.Write(data)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/e2e.bin"
}

// remoteFiles cuenta los archivos que quedan en el envío de la cuenta.
func remoteFiles(t *testing.T, account methods.Account) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	m := revenfermeria.New()
	ses, err := m.Login(ctx, account)
	if err != nil {
		t.Fatalf("login de comprobación: %v", err)
	}
	base := ses.Values["url"]
	envio := ses.Values["envio"]
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		base+"/api/v1/submissions/"+envio+"/files", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Cookie", ses.Values["cookies"])
	req.Header.Set("X-Csrf-Token", ses.Values["csrf"])
	req.Header.Set("Accept", "application/json")
	resp, err := (&http.Client{Timeout: time.Minute}).Do(req)
	if err != nil {
		t.Fatalf("listar archivos: %v", err)
	}
	defer resp.Body.Close()
	var out struct {
		ItemsMax int `json:"itemsMax"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("leer lista: %v", err)
	}
	return out.ItemsMax
}

// runE2E baja cinco megas en partes de dos megas con el servidor y el cliente
// de verdad. beforeParts puede invalidar la sesión del plan.
func runE2E(t *testing.T, beforeParts func(*protocol.JobPlan)) (DownloadResult, string) {
	t.Helper()
	account := e2eAccount(t)
	srv, st := startRealServer(t, account)

	before := remoteFiles(t, account)
	if before != 0 {
		t.Fatalf("el envío ya tenía %d archivos; se esperaba vacío", before)
	}

	data := make([]byte, 5<<20)
	for i := range data {
		data[i] = byte(i*37 + 11)
	}
	sum := sha256.Sum256(data)
	want := hex.EncodeToString(sum[:])
	link := sourceOf(t, data)

	lic, err := st.CreateLicense("e2e revenfermeria")
	if err != nil {
		t.Fatal(err)
	}
	conn, err := Connect(context.Background(), transport.NewMemory(srv.Handler()), lic.Key, "huella-e2e", "0.1.0")
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer conn.Close()
	if _, err := conn.Greeting(context.Background()); err != nil {
		t.Fatalf("greeting: %v", err)
	}

	afterPlanForTest = beforeParts
	t.Cleanup(func() { afterPlanForTest = nil })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	out := filepath.Join(t.TempDir(), "e2e.bin")
	result, err := Download(ctx, conn, link, DownloadOptions{Output: out, Parts: 3, Verbose: true}, io.Discard)
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	if result.Size != int64(len(data)) {
		t.Fatalf("tamaño %d, se esperaba %d", result.Size, len(data))
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if s := sha256.Sum256(got); hex.EncodeToString(s[:]) != want {
		t.Fatalf("el SHA-256 final no coincide: %x", s)
	}
	if result.Parts != 3 {
		t.Fatalf("el archivo se partió en %d partes", result.Parts)
	}
	if left := remoteFiles(t, account); left != 0 {
		t.Fatalf("quedan %d archivos en la página", left)
	}
	return result, want
}

func TestE2EFiveMBWithSession(t *testing.T) {
	var sawSession bool
	result, _ := runE2E(t, func(plan *protocol.JobPlan) {
		if len(plan.Sessions) == 0 {
			return
		}
		s := plan.Sessions[0]
		if s.Method != "revenfermeria" || s.Base == "" || !strings.Contains(s.Cookie, "OJSSID=") {
			t.Fatalf("sesión del plan incompleta: %+v", s)
		}
		sawSession = true
	})
	if !sawSession {
		t.Fatal("el plan no trajo la sesión del método")
	}
	t.Logf("5 MB en 3 partes: %s, %.1f KB/s", result.Elapsed.Round(time.Millisecond), result.AvgBps/1024)
}

func TestE2EExpiredCookieAsksForNewSession(t *testing.T) {
	refreshForTest.Store(0)
	_, _ = runE2E(t, func(plan *protocol.JobPlan) {
		if len(plan.Sessions) == 0 {
			t.Fatal("el plan no trae sesión para invalidar")
		}
		for i := range plan.Sessions {
			plan.Sessions[i].Cookie = "OJSSID=caducada"
		}
	})
	if n := refreshForTest.Load(); n == 0 {
		t.Fatal("el cliente no pidió una sesión nueva")
	}
}
