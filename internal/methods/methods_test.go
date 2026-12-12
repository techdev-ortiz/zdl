package methods_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/techdev-ortiz/zdl/internal/methods"
	"github.com/techdev-ortiz/zdl/internal/methods/httpfile"
	"github.com/techdev-ortiz/zdl/internal/methods/httpfile/testserver"
)

func TestLocalRoundTrip(t *testing.T) {
	m := methods.NewLocal(1024)
	ctx := context.Background()

	session, err := m.Login(ctx, methods.Account{})
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if err := m.Check(ctx, session); err != nil {
		t.Fatalf("check: %v", err)
	}

	data := []byte("parte de prueba")
	up, err := m.Upload(ctx, session, "p1", int64(len(data)), bytes.NewReader(data))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	if up.URL == "" {
		t.Fatal("el método no devolvió enlace")
	}

	var out bytes.Buffer
	if err := m.Download(ctx, session, up, &out); err != nil {
		t.Fatalf("download: %v", err)
	}
	if !bytes.Equal(out.Bytes(), data) {
		t.Fatalf("descarga distinta: %q", out.Bytes())
	}

	if err := m.Delete(ctx, session, up); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if m.Len() != 0 {
		t.Fatalf("quedan partes: %d", m.Len())
	}
	if err := m.Delete(ctx, session, up); err != nil {
		t.Fatalf("borrar dos veces no debe fallar: %v", err)
	}
}

func TestLocalRejectsBigPart(t *testing.T) {
	m := methods.NewLocal(16)
	session, _ := m.Login(context.Background(), methods.Account{})
	_, err := m.Upload(context.Background(), session, "grande", 64, bytes.NewReader(make([]byte, 64)))
	if err != methods.ErrTooLarge {
		t.Fatalf("se esperaba ErrTooLarge, hay %v", err)
	}
}

func TestHttpFileRoundTrip(t *testing.T) {
	srv := testserver.Start("ana", "secreto")
	defer srv.Close()

	m := httpfile.New()
	ctx := context.Background()
	account := methods.Account{"url": srv.URL(), "usuario": "ana", "clave": "secreto"}

	session, err := m.Login(ctx, account)
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if err := m.Check(ctx, session); err != nil {
		t.Fatalf("check: %v", err)
	}

	data := []byte("contenido de una parte")
	up, err := m.Upload(ctx, session, "archivo.part1", int64(len(data)), bytes.NewReader(data))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	var out bytes.Buffer
	if err := m.Download(ctx, session, up, &out); err != nil {
		t.Fatalf("download: %v", err)
	}
	if !bytes.Equal(out.Bytes(), data) {
		t.Fatal("la descarga no coincide")
	}
	if srv.Files() != 1 {
		t.Fatalf("el servidor guarda %d archivos", srv.Files())
	}
	if err := m.Delete(ctx, session, up); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if srv.Files() != 0 {
		t.Fatalf("quedan %d archivos", srv.Files())
	}

	probe, err := m.Probe(ctx, session)
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	if probe.Speed <= 0 || probe.Latency <= 0 {
		t.Fatalf("medida vacía: %+v", probe)
	}
	if srv.Files() != 0 {
		t.Fatal("la prueba dejó archivos en la página")
	}
}

func TestHttpFileRejectsBadCredentials(t *testing.T) {
	srv := testserver.Start("ana", "secreto")
	defer srv.Close()

	m := httpfile.New()
	_, err := m.Login(context.Background(), methods.Account{"url": srv.URL(), "usuario": "ana", "clave": "otra"})
	if err == nil {
		t.Fatal("se esperaba un rechazo")
	}
}

func TestHttpFileIncompleteAccount(t *testing.T) {
	m := httpfile.New()
	_, err := m.Login(context.Background(), methods.Account{"url": "http://127.0.0.1:1"})
	if err == nil {
		t.Fatal("se esperaba un error de cuenta")
	}
}

func TestHttpFilePartLimit(t *testing.T) {
	srv := testserver.Start("ana", "secreto")
	defer srv.Close()

	m := httpfile.New()
	session, err := m.Login(context.Background(), methods.Account{"url": srv.URL(), "usuario": "ana", "clave": "secreto"})
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	big := make([]byte, m.PartLimit()+1)
	if _, err := m.Upload(context.Background(), session, "grande", int64(len(big)), bytes.NewReader(big)); err != methods.ErrTooLarge {
		t.Fatalf("se esperaba ErrTooLarge, hay %v", err)
	}
}

func TestHttpFileFailsWhenServerDown(t *testing.T) {
	srv := testserver.Start("ana", "secreto")
	m := httpfile.New()
	session, err := m.Login(context.Background(), methods.Account{"url": srv.URL(), "usuario": "ana", "clave": "secreto"})
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	srv.Close()
	if _, err := m.Upload(context.Background(), session, "x", 3, bytes.NewReader([]byte("abc"))); err == nil {
		t.Fatal("se esperaba un error con el servidor apagado")
	}
}

func TestRegistryAndDescriptor(t *testing.T) {
	reg := methods.NewRegistry()
	if err := reg.Register(func() methods.Method { return httpfile.New() }); err != nil {
		t.Fatalf("registro: %v", err)
	}
	if err := reg.Register(func() methods.Method { return httpfile.New() }); err == nil {
		t.Fatal("no debe admitir dos métodos con el mismo nombre")
	}
	if !reg.Has("httpfile") || reg.Len() != 1 {
		t.Fatalf("registro inesperado: %v", reg.Names())
	}
	desc := reg.Descriptors()
	if len(desc) != 1 || desc[0].Name != "httpfile" {
		t.Fatalf("descriptor inesperado: %+v", desc)
	}
	keys := map[string]bool{}
	for _, f := range desc[0].Fields {
		keys[f.Key] = true
	}
	for _, want := range []string{"url", "usuario", "clave"} {
		if !keys[want] {
			t.Fatalf("falta el campo %q", want)
		}
	}
	if _, ok := reg.New("no-existe"); ok {
		t.Fatal("no debe crear un método desconocido")
	}
}

func TestProbeChecksThatDataComesBack(t *testing.T) {
	m := methods.NewLocal(1 << 20)
	session, _ := m.Login(context.Background(), methods.Account{})
	probe, err := m.Probe(context.Background(), session)
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	if probe.Bytes != methods.ProbeSize {
		t.Fatalf("muestra de %d bytes", probe.Bytes)
	}
	if m.Len() != 0 {
		t.Fatal("la prueba dejó partes")
	}
	_ = sha256.Sum256
	_ = hex.EncodeToString
}
