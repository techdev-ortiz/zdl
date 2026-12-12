package store

import (
	"path/filepath"
	"testing"
)

func openTest(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "zdl.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestCreateAndAuthorize(t *testing.T) {
	st := openTest(t)
	lic, err := st.CreateLicense("equipo de prueba")
	if err != nil {
		t.Fatalf("CreateLicense: %v", err)
	}
	if !ValidKey(lic.Key) {
		t.Fatalf("clave con formato inválido: %q", lic.Key)
	}

	got, err := st.Authorize(lic.Key, "huella-1")
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}
	if got.Device != "huella-1" {
		t.Fatalf("huella atada = %q", got.Device)
	}

	if _, err := st.Authorize(lic.Key, "huella-2"); err != ErrDeviceInUse {
		t.Fatalf("se esperaba ErrDeviceInUse, llegó %v", err)
	}
	if _, err := st.Authorize(lic.Key, "huella-1"); err != nil {
		t.Fatalf("segundo uso del mismo equipo: %v", err)
	}
}

func TestRevoke(t *testing.T) {
	st := openTest(t)
	lic, err := st.CreateLicense("revocable")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RevokeLicense(lic.Key); err != nil {
		t.Fatalf("RevokeLicense: %v", err)
	}
	if _, err := st.Authorize(lic.Key, "huella"); err != ErrRevoked {
		t.Fatalf("se esperaba ErrRevoked, llegó %v", err)
	}
	if err := st.RevokeLicense("ZDL-0000-0000-0000-0000"); err != ErrNotFound {
		t.Fatalf("se esperaba ErrNotFound, llegó %v", err)
	}
}

func TestUnknownLicense(t *testing.T) {
	st := openTest(t)
	if _, err := st.Authorize("ZDL-AAAA-BBBB-CCCC-DDDD", "h"); err != ErrNotFound {
		t.Fatalf("se esperaba ErrNotFound, llegó %v", err)
	}
	if _, err := st.Authorize("no-es-una-clave", "h"); err != ErrNotFound {
		t.Fatalf("se esperaba ErrNotFound, llegó %v", err)
	}
}

func TestTablesExist(t *testing.T) {
	st := openTest(t)
	for _, name := range []string{"licencias", "dispositivos", "metodos", "trabajos", "partes", "eventos"} {
		var n int
		if err := st.DB().QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&n); err != nil {
			t.Fatalf("consulta de tablas: %v", err)
		}
		if n != 1 {
			t.Fatalf("falta la tabla %s", name)
		}
	}
}

func TestEventsAndMethods(t *testing.T) {
	st := openTest(t)
	lic, err := st.CreateLicense("eventos")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddEvent(lic.ID, "licencia", "creada"); err != nil {
		t.Fatalf("AddEvent: %v", err)
	}
	events, err := st.Events(10)
	if err != nil {
		t.Fatalf("Events: %v", err)
	}
	if len(events) != 1 || events[0].Kind != "licencia" {
		t.Fatalf("eventos inesperados: %+v", events)
	}

	if err := st.UpsertMethod("local", "local", 1024, true); err != nil {
		t.Fatalf("UpsertMethod: %v", err)
	}
	methods, err := st.Methods()
	if err != nil {
		t.Fatalf("Methods: %v", err)
	}
	if len(methods) != 1 || methods[0].Name != "local" || methods[0].PartLimit != 1024 {
		t.Fatalf("métodos inesperados: %+v", methods)
	}
}
