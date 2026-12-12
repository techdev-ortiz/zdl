package revenfermeria

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/techdev-ortiz/zdl/internal/methods"
)

func TestPartLimitIsSafe(t *testing.T) {
	m := New()
	if m.PartLimit() <= 0 {
		t.Fatal("límite vacío")
	}
	if m.PartLimit() >= 20<<20 {
		t.Fatalf("el límite %d no deja margen para las cabeceras", m.PartLimit())
	}
	// Medido en la página: 20 970 496 bytes pasan y 20 971 420 no.
	if m.PartLimit() > 20970496 {
		t.Fatalf("el límite %d pasa de lo medido", m.PartLimit())
	}
	if m.PartLimit() < 19<<20 {
		t.Fatalf("el límite %d desaprovecha la página", m.PartLimit())
	}
	if m.MultiPart() {
		t.Fatal("el método sube una parte por petición")
	}
	fields := map[string]methods.Field{}
	for _, f := range m.Fields() {
		fields[f.Key] = f
	}
	if !fields["usuario"].Required || !fields["clave"].Required || !fields["clave"].Secret {
		t.Fatal("faltan los datos de la cuenta")
	}
}

func TestRejectsPartOverLimit(t *testing.T) {
	m := New()
	big := make([]byte, m.PartLimit()+1)
	_, err := m.Upload(context.Background(), &methods.Session{Values: map[string]string{}}, "grande", int64(len(big)), bytes.NewReader(big))
	if !errors.Is(err, methods.ErrTooLarge) {
		t.Fatalf("se esperaba ErrTooLarge, hay %v", err)
	}
}

func TestBadAccount(t *testing.T) {
	m := New()
	if _, err := m.Login(context.Background(), methods.Account{"url": defaultBase}); !errors.Is(err, methods.ErrBadAccount) {
		t.Fatalf("se esperaba ErrBadAccount, hay %v", err)
	}
}

func TestBaseDefaults(t *testing.T) {
	if got := base(methods.Account{}); got != defaultBase {
		t.Fatalf("dirección por defecto: %s", got)
	}
	got := base(methods.Account{"url": "https://revenfermeria.sld.cu/"})
	if got != "https://revenfermeria.sld.cu/index.php/enf" {
		t.Fatalf("dirección sin ruta: %s", got)
	}
	if got := base(methods.Account{"url": "revenfermeria.sld.cu/index.php/enf/"}); got != defaultBase {
		t.Fatalf("dirección con ruta: %s", got)
	}
}

// e2eAccount devuelve la cuenta de pruebas desde el entorno. Sin datos, la
// prueba se salta: la clave de desarrollo no vive en el repositorio.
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
	if resp, err := c.Get(defaultBase + "/login"); err != nil {
		t.Skipf("sin internet: %v", err)
	} else {
		resp.Body.Close()
	}
	return methods.Account{
		"url":     defaultBase,
		"usuario": user,
		"clave":   pass,
		"envio":   os.Getenv("ZDL_REVENFERMERIA_ENVIO"),
	}
}

// TestE2ERoundTrip sube 100 KB como PDF, los baja, compara el SHA-256 y borra.
func TestE2ERoundTrip(t *testing.T) {
	account := e2eAccount(t)
	m := New()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	session, err := m.Login(ctx, account)
	if err != nil {
		t.Fatalf("entrar: %v", err)
	}
	if err := m.Check(ctx, session); err != nil {
		t.Fatalf("check: %v", err)
	}

	data := make([]byte, 100<<10)
	if _, err := rand.Read(data); err != nil {
		t.Fatal(err)
	}
	want := sha256.Sum256(data)

	up, err := m.Upload(ctx, session, "zdl-e2e.part0", int64(len(data)), bytes.NewReader(data))
	if err != nil {
		t.Fatalf("subir: %v", err)
	}
	if up.Ref == "" || up.URL == "" {
		t.Fatalf("subida sin referencia o enlace: %+v", up)
	}
	t.Cleanup(func() {
		_ = m.Delete(context.Background(), session, up)
	})

	// Con la cookie caducada, la bajada tiene que volver a entrar sola.
	session.Values["cookies"] = "OJSSID=vencido"
	var got bytes.Buffer
	if err := m.Download(ctx, session, up, &got); err != nil {
		t.Fatalf("bajar: %v", err)
	}
	if sum := sha256.Sum256(got.Bytes()); sum != want {
		t.Fatalf("el SHA-256 no coincide: %x != %x", sum, want)
	}

	if err := m.Delete(ctx, session, up); err != nil {
		t.Fatalf("borrar: %v", err)
	}
	if err := m.Delete(ctx, session, up); err != nil {
		t.Fatalf("borrar dos veces no debe fallar: %v", err)
	}
}

// TestE2EMaxSize sube una parte del tamaño máximo del método.
func TestE2EMaxSize(t *testing.T) {
	account := e2eAccount(t)
	m := New()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()

	session, err := m.Login(ctx, account)
	if err != nil {
		t.Fatalf("entrar: %v", err)
	}
	data := make([]byte, m.PartLimit())
	for i := range data {
		data[i] = byte(i * 11)
	}
	up, err := m.Upload(ctx, session, "zdl-e2e-max.part0", int64(len(data)), bytes.NewReader(data))
	if err != nil {
		t.Fatalf("subir el máximo: %v", err)
	}
	if up.Size != int64(len(data)) {
		t.Fatalf("tamaño publicado %d", up.Size)
	}
	if err := m.Delete(ctx, session, up); err != nil {
		t.Fatalf("borrar: %v", err)
	}
}

// TestE2ETooLarge muestra el error real de la página al pasarse del límite.
func TestE2ETooLarge(t *testing.T) {
	account := e2eAccount(t)
	m := New()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	session, err := m.Login(ctx, account)
	if err != nil {
		t.Fatalf("entrar: %v", err)
	}
	size := int64(20 << 20) // el cuerpo con cabeceras pasa de post_max_size
	data := make([]byte, size)
	_, err = m.upload(ctx, session, "zdl-e2e-big.part0", size, bytes.NewReader(data), size)
	if !errors.Is(err, ErrPageTooLarge) {
		t.Fatalf("se esperaba ErrPageTooLarge, hay %v", err)
	}
}
