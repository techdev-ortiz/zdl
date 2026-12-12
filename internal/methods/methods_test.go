package methods

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

func TestLocalMethodRoundTrip(t *testing.T) {
	m := NewLocal(1024)
	data := []byte("parte de prueba")
	sum := sha256.Sum256(data)

	ref, err := m.Upload(context.Background(), "job1", Part{Index: 0, Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:])}, data)
	if err != nil {
		t.Fatalf("Upload: %v", err)
	}
	if m.Len() != 1 {
		t.Fatalf("partes guardadas = %d", m.Len())
	}
	if err := m.Delete(context.Background(), ref); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if m.Len() != 0 {
		t.Fatalf("quedaron partes sin borrar: %d", m.Len())
	}
}

func TestLocalMethodRejectsBigPart(t *testing.T) {
	m := NewLocal(4)
	if _, err := m.Upload(context.Background(), "job", Part{Index: 0}, []byte("demasiado")); err != ErrTooLarge {
		t.Fatalf("se esperaba ErrTooLarge, llegó %v", err)
	}
}

func TestRegistry(t *testing.T) {
	r := NewRegistry()
	if r.Len() != 0 {
		t.Fatalf("registro nuevo con %d métodos", r.Len())
	}
	r.Add(NewLocal(100))
	r.Add(NewLocal(200))
	if r.Len() != 2 {
		t.Fatalf("métodos = %d", r.Len())
	}
	if got := len(r.Enabled(context.Background())); got != 2 {
		t.Fatalf("métodos disponibles = %d", got)
	}
	if r.All()[0].PartLimit() != 100 {
		t.Fatalf("límite inesperado: %d", r.All()[0].PartLimit())
	}
}
