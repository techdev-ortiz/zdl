// Package transport separa el envío de mensajes de la lógica del protocolo.
// Un Transport entrega una consulta y devuelve una respuesta, sin saber qué lleva dentro.
package transport

import (
	"context"
	"errors"
)

// Errores comunes de transporte.
var (
	// ErrNoResponse indica que no llegó ninguna respuesta.
	ErrNoResponse = errors.New("transport: no response")
	// ErrClosed indica un transporte cerrado.
	ErrClosed = errors.New("transport: closed")
	// ErrTooLarge indica que la consulta no cabe en el canal.
	ErrTooLarge = errors.New("transport: query too large for channel")
)

// Handler procesa una consulta y devuelve una respuesta. Puede devolver
// una respuesta vacía para indicar que no hay nada que enviar.
type Handler func(ctx context.Context, req []byte) ([]byte, error)

// Transport es un canal de consulta y respuesta.
type Transport interface {
	// Exchange envía una consulta y espera la respuesta.
	Exchange(ctx context.Context, req []byte) ([]byte, error)
	// Name devuelve el nombre del transporte, por ejemplo "dns".
	Name() string
	// Close libera los recursos.
	Close() error
}
