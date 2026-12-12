package server

import (
	"context"
	"encoding/hex"
	"path/filepath"
	"strings"
	"testing"

	"github.com/techdev-ortiz/zdl/internal/client"
	"github.com/techdev-ortiz/zdl/internal/protocol"
	"github.com/techdev-ortiz/zdl/internal/store"
	"github.com/techdev-ortiz/zdl/internal/transport"
)

func newTestServer(t *testing.T) (*Server, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "zdl.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })

	cfg := Config{
		DNSAddr: "127.0.0.1:0",
		Domain:  "dns.techdev.cu",
		DBPath:  filepath.Join(dir, "zdl.db"),
		KeyPath: filepath.Join(dir, "zdl-key.txt"),
		Methods: true,
	}
	srv, err := New(cfg, st)
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	t.Setenv(client.AllowKeyEnv, hex.EncodeToString(srv.PublicKey()))
	return srv, st
}

func TestGreetingAuthorized(t *testing.T) {
	srv, st := newTestServer(t)
	lic, err := NewLicense(st, "prueba")
	if err != nil {
		t.Fatalf("NewLicense: %v", err)
	}

	tr := transport.NewMemory(srv.Handler())
	conn, err := client.Connect(context.Background(), tr, lic.Key, strings.Repeat("c", 32), "0.1.0")
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	ack, err := conn.Greeting(context.Background())
	if err != nil {
		t.Fatalf("Greeting: %v", err)
	}
	if !ack.Authorized {
		t.Fatal("la licencia debería estar autorizada")
	}
	if ack.Methods != 1 {
		t.Fatalf("métodos = %d", ack.Methods)
	}
	if ack.ServerVersion == "" {
		t.Fatal("falta la versión del servidor")
	}
}

func TestGreetingUnknownLicense(t *testing.T) {
	srv, _ := newTestServer(t)
	tr := transport.NewMemory(srv.Handler())
	conn, err := client.Connect(context.Background(), tr, "ZDL-AAAA-BBBB-CCCC-DDDD", strings.Repeat("d", 32), "0.1.0")
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	_, err = conn.Greeting(context.Background())
	if err == nil {
		t.Fatal("se esperaba un rechazo")
	}
	if !client.IsUnauthorized(err) {
		t.Fatalf("se esperaba rechazo de licencia, llegó %v", err)
	}
}

func TestGreetingRevokedLicense(t *testing.T) {
	srv, st := newTestServer(t)
	lic, err := NewLicense(st, "revocada")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RevokeLicense(lic.Key); err != nil {
		t.Fatal(err)
	}
	tr := transport.NewMemory(srv.Handler())
	conn, err := client.Connect(context.Background(), tr, lic.Key, strings.Repeat("e", 32), "0.1.0")
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn.Greeting(context.Background())
	if !client.IsUnauthorized(err) {
		t.Fatalf("se esperaba rechazo de licencia, llegó %v", err)
	}
}

func TestOneLicenseOneDevice(t *testing.T) {
	srv, st := newTestServer(t)
	lic, err := NewLicense(st, "un equipo")
	if err != nil {
		t.Fatal(err)
	}
	tr := transport.NewMemory(srv.Handler())

	first, err := client.Connect(context.Background(), tr, lic.Key, strings.Repeat("1", 32), "0.1.0")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.Greeting(context.Background()); err != nil {
		t.Fatalf("primer equipo: %v", err)
	}

	second, err := client.Connect(context.Background(), tr, lic.Key, strings.Repeat("2", 32), "0.1.0")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := second.Greeting(context.Background()); !client.IsUnauthorized(err) {
		t.Fatalf("segundo equipo debería ser rechazado, llegó %v", err)
	}
}

func TestNoMethods(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "zdl.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cfg := Config{DNSAddr: "127.0.0.1:0", Domain: "dns.techdev.cu", DBPath: filepath.Join(dir, "zdl.db"), KeyPath: filepath.Join(dir, "k.txt")}
	srv, err := New(cfg, st)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(client.AllowKeyEnv, hex.EncodeToString(srv.PublicKey()))
	lic, err := NewLicense(st, "sin metodos")
	if err != nil {
		t.Fatal(err)
	}
	tr := transport.NewMemory(srv.Handler())
	conn, err := client.Connect(context.Background(), tr, lic.Key, strings.Repeat("f", 32), "0.1.0")
	if err != nil {
		t.Fatal(err)
	}
	ack, err := conn.Greeting(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if ack.Methods != 0 {
		t.Fatalf("métodos = %d", ack.Methods)
	}
}

func TestTamperedFrameRejected(t *testing.T) {
	srv, st := newTestServer(t)
	lic, err := NewLicense(st, "manipulada")
	if err != nil {
		t.Fatal(err)
	}
	tr := transport.NewMemory(srv.Handler())
	conn, err := client.Connect(context.Background(), tr, lic.Key, strings.Repeat("9", 32), "0.1.0")
	if err != nil {
		t.Fatal(err)
	}
	chunk, err := protocol.SplitMessage(protocol.KindPing, []byte{1, 2, 3})
	if err != nil {
		t.Fatal(err)
	}
	body, err := chunk[0].Encode()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := conn.SealForTest(byte(protocol.KindChunk), 99, body)
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)-1] ^= 0xff
	if _, err := srv.Handle(context.Background(), raw); err == nil {
		t.Fatal("el servidor aceptó un marco manipulado")
	}
}
