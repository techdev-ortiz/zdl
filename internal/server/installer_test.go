package server

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/techdev-ortiz/zdl/internal/store"
)

// TestInstallersServed comprueba que el panel sirve los dos instaladores
// como texto, sin sesión y con el contenido esperado.
func TestInstallersServed(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "zdl.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	cfg := Config{
		DBPath:  filepath.Join(dir, "zdl.db"),
		KeyPath: filepath.Join(dir, "key.txt"),
		WebDir:  "../../web",
	}
	srv, err := New(cfg, st)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ts := httptest.NewServer(srv.HTTPHandler())
	defer ts.Close()

	casos := []struct {
		ruta   string
		inicio string
	}{
		{"/install.sh", "#!/bin/sh"},
		{"/install.ps1", "# Instalador de zdl"},
	}
	for _, c := range casos {
		resp, err := http.Get(ts.URL + c.ruta)
		if err != nil {
			t.Fatalf("%s: %v", c.ruta, err)
		}
		cuerpo := new(bytes.Buffer)
		_, _ = cuerpo.ReadFrom(resp.Body)
		resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s devolvió %d", c.ruta, resp.StatusCode)
		}
		if tipo := resp.Header.Get("Content-Type"); !strings.HasPrefix(tipo, "text/plain") {
			t.Fatalf("%s con tipo %q", c.ruta, tipo)
		}
		if !strings.HasPrefix(cuerpo.String(), c.inicio) {
			t.Fatalf("%s no empieza por %q", c.ruta, c.inicio)
		}
		texto := cuerpo.String()
		for _, prohibido := range []string{"ZDL_SMTP_PASS=", "password="} {
			if strings.Contains(texto, prohibido) {
				t.Fatalf("%s lleva un secreto: %q", c.ruta, prohibido)
			}
		}
	}
}
