package methods

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
)

// Local es un método de prueba que guarda las partes en memoria.
// Sirve para probar el circuito sin páginas reales y como ejemplo mínimo.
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

// Description explica el método.
func (l *Local) Description() string {
	return "Método de prueba: guarda las partes en memoria del servidor."
}

// Fields devuelve una cuenta vacía: el método local no pide datos.
func (l *Local) Fields() []Field { return nil }

// PartLimit devuelve el tamaño máximo de parte.
func (l *Local) PartLimit() int64 { return l.limit }

// MultiPart indica que acepta varias partes en una subida (aquí siempre una).
func (l *Local) MultiPart() bool { return false }

// Login devuelve una sesión vacía.
func (l *Local) Login(ctx context.Context, account Account) (*Session, error) {
	return &Session{ID: "local"}, nil
}

// Check devuelve siempre nil: el método de prueba está siempre listo.
func (l *Local) Check(ctx context.Context, session *Session) error { return nil }

// Upload guarda una parte.
func (l *Local) Upload(ctx context.Context, session *Session, name string, size int64, data io.Reader) (Upload, error) {
	if size > l.limit {
		return Upload{}, ErrTooLarge
	}
	body, err := io.ReadAll(io.LimitReader(data, l.limit+1))
	if err != nil {
		return Upload{}, err
	}
	if int64(len(body)) > l.limit {
		return Upload{}, ErrTooLarge
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	ref := fmt.Sprintf("local-%d", len(l.parts)+1)
	l.parts[ref] = body
	return Upload{Ref: ref, URL: ref, Size: int64(len(body))}, nil
}

// Download escribe una parte guardada.
func (l *Local) Download(ctx context.Context, session *Session, up Upload, w io.Writer) error {
	l.mu.Lock()
	body, ok := l.parts[up.Ref]
	l.mu.Unlock()
	if !ok {
		return ErrNotFound
	}
	_, err := w.Write(body)
	return err
}

// Delete borra una parte guardada.
func (l *Local) Delete(ctx context.Context, session *Session, up Upload) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.parts[up.Ref]; !ok {
		return nil
	}
	delete(l.parts, up.Ref)
	return nil
}

// Probe mide con la muestra corta común.
func (l *Local) Probe(ctx context.Context, session *Session) (Probe, error) {
	return DefaultProbe(ctx, l, session)
}

// Len devuelve cuántas partes guarda el método de prueba.
func (l *Local) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.parts)
}

// Get devuelve una parte guardada. Solo pruebas.
func (l *Local) Get(ref string) ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	body, ok := l.parts[ref]
	if !ok {
		return nil, errors.New("methods: ref no encontrada")
	}
	return append([]byte(nil), body...), nil
}

// Count devuelve cuántas partes hay con ese prefijo. Solo pruebas.
func (l *Local) Count(prefix string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for ref := range l.parts {
		if len(prefix) == 0 {
			n++
			continue
		}
		if len(ref) >= len(prefix) && ref[:len(prefix)] == prefix {
			n++
		}
	}
	return n
}
