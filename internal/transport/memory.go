package transport

import (
	"context"
	"sync"
)

// Memory es un transporte en memoria para pruebas. Habla directo con un Handler,
// sin pasar por la red.
type Memory struct {
	handler Handler

	mu      sync.Mutex
	closed  bool
	queries int
}

// NewMemory crea un transporte en memoria que llama a handler.
func NewMemory(h Handler) *Memory {
	return &Memory{handler: h}
}

// Name devuelve "memory".
func (m *Memory) Name() string { return "memory" }

// Queries devuelve cuántas consultas se hicieron, útil en las pruebas.
func (m *Memory) Queries() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.queries
}

// Exchange envía la consulta al Handler.
func (m *Memory) Exchange(ctx context.Context, req []byte) ([]byte, error) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, ErrClosed
	}
	m.queries++
	m.mu.Unlock()

	if m.handler == nil {
		return nil, ErrNoResponse
	}
	resp, err := m.handler(ctx, req)
	if err != nil {
		return nil, err
	}
	if len(resp) == 0 {
		return nil, ErrNoResponse
	}
	return resp, nil
}

// Close cierra el transporte.
func (m *Memory) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	return nil
}
