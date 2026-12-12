// Package methods define la interfaz de un método de partes.
// Cada método es un módulo que se añade en el servidor sin tocar el cliente.
package methods

import (
	"context"
	"errors"
	"sync"
)

// Errors de la interfaz.
var (
	// ErrNotAvailable indica un método que no puede usarse ahora.
	ErrNotAvailable = errors.New("methods: not available")
	// ErrTooLarge indica una parte mayor que el límite del método.
	ErrTooLarge = errors.New("methods: part larger than the method limit")
)

// Part es una parte publicada en una página.
type Part struct {
	Index  int
	Size   int64
	SHA256 string
	Ref    string
}

// Method es un método de publicación de partes. Cumplirá la interfaz
// cualquier página zero-rated que se añada después.
type Method interface {
	// Name devuelve el nombre corto del método.
	Name() string
	// PartLimit devuelve el tamaño máximo de parte, en bytes.
	PartLimit() int64
	// Available comprueba que el método puede usarse ahora.
	Available(ctx context.Context) error
	// Upload publica una parte y devuelve su referencia.
	Upload(ctx context.Context, job string, part Part, data []byte) (string, error)
	// Delete borra una parte publicada.
	Delete(ctx context.Context, ref string) error
}

// Registry guarda los métodos configurados en el servidor.
type Registry struct {
	mu      sync.RWMutex
	methods []Method
}

// NewRegistry crea un registro vacío.
func NewRegistry() *Registry { return &Registry{} }

// Add añade un método al registro.
func (r *Registry) Add(m Method) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.methods = append(r.methods, m)
}

// All devuelve todos los métodos configurados.
func (r *Registry) All() []Method {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Method, len(r.methods))
	copy(out, r.methods)
	return out
}

// Len devuelve cuántos métodos hay configurados.
func (r *Registry) Len() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.methods)
}

// Enabled devuelve los métodos disponibles ahora.
func (r *Registry) Enabled(ctx context.Context) []Method {
	var out []Method
	for _, m := range r.All() {
		if err := m.Available(ctx); err == nil {
			out = append(out, m)
		}
	}
	return out
}
