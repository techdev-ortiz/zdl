package client

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/techdev-ortiz/zdl/internal/crypto"
	"github.com/techdev-ortiz/zdl/internal/protocol"
	"github.com/techdev-ortiz/zdl/internal/transport"
)

// Errores del cliente.
var (
	// ErrNoResponse indica que el servidor no respondió por DNS.
	ErrNoResponse = errors.New("sin respuesta del servidor DNS")
	// ErrDamaged indica un mensaje dañado o manipulado.
	ErrDamaged = errors.New("respuesta dañada o manipulada")
)

// LicenseError es el rechazo de una licencia por el servidor.
type LicenseError struct {
	Message string
}

// Error devuelve el mensaje del rechazo.
func (e *LicenseError) Error() string {
	if e.Message == "" {
		return "licencia no autorizada"
	}
	return "licencia no autorizada: " + e.Message
}

// IsUnauthorized indica si el error es un rechazo de licencia.
func IsUnauthorized(err error) bool {
	var le *LicenseError
	return errors.As(err, &le)
}

// IsNoResponse indica si el error es falta de respuesta.
func IsNoResponse(err error) bool { return errors.Is(err, ErrNoResponse) }

// IsDamaged indica si el error es una respuesta dañada.
func IsDamaged(err error) bool { return errors.Is(err, ErrDamaged) }

// ExitCode traduce un error al código de salida del cliente.
func ExitCode(err error) int {
	switch {
	case err == nil:
		return 0
	case IsUnauthorized(err):
		return 2
	case IsNoResponse(err):
		return 3
	case IsDamaged(err):
		return 5
	default:
		return 1
	}
}

// Conn es una sesión de control abierta.
type Conn struct {
	tr            transport.Transport
	sess          *crypto.Session
	License       string
	Fingerprint   string
	ClientVersion string
	ServerVersion string
}

// Connect abre una sesión: pide la clave pública, hace el intercambio X25519
// y deja el canal cifrado listo.
func Connect(ctx context.Context, tr transport.Transport, license, fingerprint, clientVersion string) (*Conn, error) {
	pub, err := tr.Exchange(ctx, []byte(protocol.BootstrapRequest))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNoResponse, err)
	}
	if len(pub) != protocol.BootstrapReplySize {
		return nil, fmt.Errorf("%w: clave del servidor inválida", ErrDamaged)
	}

	hs, err := crypto.NewClientHandshake(pub)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrDamaged, err)
	}
	req, err := hs.Request(clientVersion)
	if err != nil {
		return nil, err
	}

	var ack []byte
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		ack, lastErr = tr.Exchange(ctx, req)
		if lastErr == nil && len(ack) > 0 {
			break
		}
		if ctx.Err() != nil {
			return nil, fmt.Errorf("%w: %v", ErrNoResponse, ctx.Err())
		}
	}
	if lastErr != nil || len(ack) == 0 {
		return nil, fmt.Errorf("%w: %v", ErrNoResponse, lastErr)
	}

	keys, sessionID, serverVersion, err := hs.Finish(ack)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrDamaged, err)
	}
	sess, err := crypto.NewClientSession(sessionID, keys)
	if err != nil {
		return nil, err
	}
	return &Conn{
		tr:            tr,
		sess:          sess,
		License:       license,
		Fingerprint:   fingerprint,
		ClientVersion: clientVersion,
		ServerVersion: serverVersion,
	}, nil
}

// Greeting envía el saludo y devuelve el estado del servidor.
func (c *Conn) Greeting(ctx context.Context) (protocol.GreetingAck, error) {
	var ack protocol.GreetingAck
	payload, err := protocol.EncodeGreeting(protocol.Greeting{
		License:       c.License,
		Fingerprint:   c.Fingerprint,
		ClientVersion: c.ClientVersion,
	})
	if err != nil {
		return ack, err
	}

	kind, body, err := c.roundTrip(ctx, protocol.KindGreeting, payload)
	if err != nil {
		return ack, err
	}
	if kind == protocol.KindError {
		e, decErr := protocol.DecodeError(body)
		if decErr != nil {
			return ack, fmt.Errorf("%w: %v", ErrDamaged, decErr)
		}
		if e.Code == protocol.ErrCodeUnauthorized {
			return ack, &LicenseError{Message: e.Message}
		}
		return ack, fmt.Errorf("servidor: %s", e.Message)
	}

	ack, err = protocol.DecodeGreetingAck(body)
	if err != nil {
		return ack, fmt.Errorf("%w: %v", ErrDamaged, err)
	}
	if ack.ServerVersion != "" {
		c.ServerVersion = ack.ServerVersion
	}
	return ack, nil
}

// Ping mide el tiempo de ida y vuelta del canal.
func (c *Conn) Ping(ctx context.Context) (time.Duration, error) {
	start := time.Now()
	payload, err := protocol.EncodePing(uint64(start.UnixMilli()))
	if err != nil {
		return 0, err
	}
	kind, _, err := c.roundTrip(ctx, protocol.KindPing, payload)
	if err != nil {
		return 0, err
	}
	if kind != protocol.KindPong {
		return 0, fmt.Errorf("%w: respuesta de latido inesperada", ErrDamaged)
	}
	return time.Since(start), nil
}

// roundTrip envía un mensaje y espera su respuesta. Reintenta con el mismo
// identificador de mensaje si se pierde la respuesta.
func (c *Conn) roundTrip(ctx context.Context, kind protocol.Kind, payload []byte) (protocol.Kind, []byte, error) {
	msgID := crypto.RandomUint64()
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		wire, err := c.sess.Seal(uint8(kind), msgID, payload)
		if err != nil {
			return 0, nil, err
		}
		resp, err := c.tr.Exchange(ctx, wire)
		if err != nil || len(resp) == 0 {
			lastErr = err
			if ctx.Err() != nil {
				break
			}
			continue
		}
		msg, err := c.sess.Open(resp)
		if err != nil {
			lastErr = err
			continue
		}
		return protocol.Kind(msg.Kind), msg.Payload, nil
	}
	if lastErr == nil {
		lastErr = transport.ErrNoResponse
	}
	return 0, nil, fmt.Errorf("%w: %v", ErrNoResponse, lastErr)
}

// Close cierra el transporte.
func (c *Conn) Close() error {
	if c.tr == nil {
		return nil
	}
	return c.tr.Close()
}

// SealForTest cifra un mensaje con la sesión abierta. Solo para pruebas.
func (c *Conn) SealForTest(kind byte, msgID uint64, payload []byte) ([]byte, error) {
	return c.sess.Seal(kind, msgID, payload)
}
