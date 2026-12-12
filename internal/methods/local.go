package methods

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
)

// Local es un método de prueba que guarda las partes en memoria.
// Sirve para probar el circuito sin páginas reales.
type Local struct {
	limit int64

	mu    sync.Mutex
	parts map[string][]byte
}

// NewLocal crea el método de prueba con un límite de parte.
func NewLocal(limit int64) *Local {
	if limit <= 0 {
		limit = 1 << 20
	}
	return &Local{limit: limit, parts: make(map[string][]byte)}
}

// Name devuelve "local".
func (l *Local) Name() string { return "local" }

// PartLimit devuelve el tamaño máximo de parte.
func (l *Local) PartLimit() int64 { return l.limit }

// Available devuelve siempre nil: el método de prueba está siempre listo.
func (l *Local) Available(ctx context.Context) error { return nil }

// Upload guarda una parte y comprueba su hash.
func (l *Local) Upload(ctx context.Context, job string, part Part, data []byte) (string, error) {
	if int64(len(data)) > l.limit {
		return "", ErrTooLarge
	}
	sum := sha256.Sum256(data)
	if part.SHA256 != "" && part.SHA256 != hex.EncodeToString(sum[:]) {
		return "", errors.New("methods: part hash mismatch")
	}
	ref := fmt.Sprintf("local://%s/%d", job, part.Index)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.parts[ref] = append([]byte(nil), data...)
	return ref, nil
}

// Delete borra una parte guardada.
func (l *Local) Delete(ctx context.Context, ref string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.parts[ref]; !ok {
		return ErrNotAvailable
	}
	delete(l.parts, ref)
	return nil
}

// Len devuelve cuántas partes guarda el método de prueba.
func (l *Local) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.parts)
}
