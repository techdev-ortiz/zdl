package server_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"path/filepath"
	"testing"
	"time"

	"github.com/techdev-ortiz/zdl/internal/client"
	"github.com/techdev-ortiz/zdl/internal/protocol"
	"github.com/techdev-ortiz/zdl/internal/server"
	"github.com/techdev-ortiz/zdl/internal/store"
	"github.com/techdev-ortiz/zdl/internal/transport"
)

// flaky envuelve un transporte y pierde algunas consultas.
type flaky struct {
	inner transport.Transport
	every int
	n     int
}

func (f *flaky) Name() string { return "flaky" }
func (f *flaky) Close() error { return f.inner.Close() }
func (f *flaky) Exchange(ctx context.Context, req []byte) ([]byte, error) {
	f.n++
	if f.every > 0 && f.n%f.every == 0 {
		return nil, transport.ErrNoResponse
	}
	return f.inner.Exchange(ctx, req)
}

// dead siempre falla: sirve para comprobar que el cliente no se queda colgado.
type dead struct{}

func (dead) Name() string   { return "dead" }
func (d dead) Close() error { return nil }
func (d dead) Exchange(ctx context.Context, req []byte) ([]byte, error) {
	return nil, transport.ErrNoResponse
}

func startServer(t *testing.T) (*server.Server, *store.Store) {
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
	t.Setenv(client.AllowKeyEnv, hex.EncodeToString(srv.PublicKey()))
	return srv, st
}

func connect(t *testing.T, srv *server.Server, st *store.Store, tr transport.Transport, name string) *client.Conn {
	t.Helper()
	lic, err := st.CreateLicense(name)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := client.Connect(context.Background(), tr, lic.Key, "huella", "0.1.0")
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	return conn
}

func TestLargeEcho4K(t *testing.T) {
	srv, st := startServer(t)
	conn := connect(t, srv, st, transport.NewMemory(srv.Handler()), "grande 4k")

	payload := make([]byte, 4<<10)
	if _, err := rand.Read(payload); err != nil {
		t.Fatal(err)
	}
	kind, out, err := conn.SendLargeForTest(context.Background(), protocol.KindEcho, payload)
	if err != nil {
		t.Fatalf("envío grande: %v", err)
	}
	if kind != protocol.KindEcho || !bytes.Equal(out, payload) {
		t.Fatalf("respuesta distinta: tipo %v, %d bytes", kind, len(out))
	}
}

func TestLargeEcho200K(t *testing.T) {
	srv, st := startServer(t)
	conn := connect(t, srv, st, transport.NewMemory(srv.Handler()), "grande 200k")

	payload := make([]byte, 200<<10)
	if _, err := rand.Read(payload); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	kind, out, err := conn.SendLargeForTest(ctx, protocol.KindEcho, payload)
	if err != nil {
		t.Fatalf("envío grande: %v", err)
	}
	if kind != protocol.KindEcho || !bytes.Equal(out, payload) {
		t.Fatalf("respuesta distinta: tipo %v, %d bytes", kind, len(out))
	}
}

func TestLargeMessageWithLostChunks(t *testing.T) {
	srv, st := startServer(t)
	base := transport.NewMemory(srv.Handler())
	tr := &flaky{inner: base, every: 7}
	conn := connect(t, srv, st, tr, "con pérdidas")

	payload := make([]byte, 8<<10)
	if _, err := rand.Read(payload); err != nil {
		t.Fatal(err)
	}
	kind, out, err := conn.SendLargeForTest(context.Background(), protocol.KindEcho, payload)
	if err != nil {
		t.Fatalf("envío con pérdidas: %v", err)
	}
	if kind != protocol.KindEcho || !bytes.Equal(out, payload) {
		t.Fatal("la respuesta con pérdidas no coincide")
	}
}

func TestClientDoesNotBlockWithoutServer(t *testing.T) {
	done := make(chan error, 1)
	start := time.Now()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, err := client.Connect(ctx, dead{}, "ZDL-AAAA-BBBB-CCCC-DDDD", "huella", "0.1.0")
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("se esperaba un error")
		}
		if !client.IsNoResponse(err) {
			t.Fatalf("se esperaba ErrNoResponse, llegó %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("el cliente se quedó colgado sin servidor")
	}
	if time.Since(start) > 4*time.Second {
		t.Fatalf("tardó demasiado: %v", time.Since(start))
	}
}
