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

// IsKeyMismatch indica que el servidor presentó otra clave pública.
func IsKeyMismatch(err error) bool {
	return errors.Is(err, ErrServerKeyMismatch) || errors.Is(err, ErrServerKeyMissing)
}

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
	case errors.Is(err, ErrNoMethods):
		return 4
	default:
		return 1
	}
}

// Conn es una sesión de control abierta.
type Conn struct {
	tr   transport.Transport
	sess *crypto.Session

	License              string
	Fingerprint          string
	ClientVersion        string
	ServerVersion        string
	ServerKey            []byte
	ServerKeyFingerprint string
}

// Connect abre una sesión: pide la clave pública, la compara con la clave
// fijada en el cliente, hace el intercambio X25519 y deja el canal cifrado.
func Connect(ctx context.Context, tr transport.Transport, license, fingerprint, clientVersion string) (*Conn, error) {
	pub, err := tr.Exchange(ctx, []byte(protocol.BootstrapRequest))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNoResponse, err)
	}
	if len(pub) != protocol.BootstrapReplySize {
		return nil, fmt.Errorf("%w: clave del servidor inválida", ErrDamaged)
	}
	if err := VerifyServerKey(pub); err != nil {
		return nil, err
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
		tr:                   tr,
		sess:                 sess,
		License:              license,
		Fingerprint:          fingerprint,
		ClientVersion:        clientVersion,
		ServerVersion:        serverVersion,
		ServerKey:            append([]byte(nil), pub...),
		ServerKeyFingerprint: crypto.KeyFingerprint(pub),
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

	kind, body, err := c.request(ctx, protocol.KindGreeting, payload)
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
	kind, _, err := c.request(ctx, protocol.KindPing, payload)
	if err != nil {
		return 0, err
	}
	if kind != protocol.KindPong {
		return 0, fmt.Errorf("%w: respuesta de latido inesperada", ErrDamaged)
	}
	return time.Since(start), nil
}

// request envía un mensaje, lo parte si hace falta y junta la respuesta.
func (c *Conn) request(ctx context.Context, kind protocol.Kind, payload []byte) (protocol.Kind, []byte, error) {
	msgID := crypto.RandomUint64()
	frags, err := protocol.SplitMessage(kind, payload)
	if err != nil {
		return 0, nil, err
	}
	asm := protocol.NewAssembler()

	for _, f := range frags {
		body, err := f.Encode()
		if err != nil {
			return 0, nil, err
		}
		rk, rp, err := c.send(ctx, msgID, protocol.KindChunk, body)
		if err != nil {
			return 0, nil, err
		}
		switch rk {
		case protocol.KindChunkAck:
			idx, _, derr := protocol.DecodeAck(rp)
			if derr != nil {
				return 0, nil, fmt.Errorf("%w: %v", ErrDamaged, derr)
			}
			if idx != f.Index {
				return 0, nil, fmt.Errorf("%w: acuse de trozo inesperado", ErrDamaged)
			}
		case protocol.KindResultChunk:
			done, outKind, out, err := c.collectResult(ctx, msgID, asm, rp)
			if err != nil {
				return 0, nil, err
			}
			if done {
				return outKind, out, nil
			}
		case protocol.KindError:
			return protocol.KindError, rp, nil
		default:
			return 0, nil, fmt.Errorf("%w: respuesta inesperada", ErrDamaged)
		}
	}

	// Todos los trozos quedaron confirmados: se pide el resultado.
	return c.fetchResult(ctx, msgID, asm)
}

func (c *Conn) fetchResult(ctx context.Context, msgID uint64, asm *protocol.Assembler) (protocol.Kind, []byte, error) {
	rk, rp, err := c.send(ctx, msgID, protocol.KindResultReq, protocol.EncodeResultReq(0))
	if err != nil {
		return 0, nil, err
	}
	if rk == protocol.KindError {
		return protocol.KindError, rp, nil
	}
	if rk != protocol.KindResultChunk {
		return 0, nil, fmt.Errorf("%w: respuesta inesperada", ErrDamaged)
	}
	done, kind, out, err := c.collectResult(ctx, msgID, asm, rp)
	if err != nil {
		return 0, nil, err
	}
	if !done {
		return 0, nil, fmt.Errorf("%w: respuesta incompleta", ErrDamaged)
	}
	return kind, out, nil
}

// collectResult guarda un trozo de respuesta y pide los que falten.
func (c *Conn) collectResult(ctx context.Context, msgID uint64, asm *protocol.Assembler, body []byte) (bool, protocol.Kind, []byte, error) {
	f, err := protocol.DecodeFragment(body)
	if err != nil {
		return false, 0, nil, fmt.Errorf("%w: %v", ErrDamaged, err)
	}
	done, kind, out, err := asm.Add(msgID, f)
	if err != nil {
		return false, 0, nil, fmt.Errorf("%w: %v", ErrDamaged, err)
	}
	if done {
		return true, kind, out, nil
	}

	total := int(f.Total)
	for i := 0; i < total; i++ {
		rk, rp, err := c.send(ctx, msgID, protocol.KindResultReq, protocol.EncodeResultReq(uint16(i)))
		if err != nil {
			return false, 0, nil, err
		}
		if rk == protocol.KindError {
			return false, 0, nil, fmt.Errorf("servidor: respuesta no disponible")
		}
		if rk != protocol.KindResultChunk {
			return false, 0, nil, fmt.Errorf("%w: respuesta inesperada", ErrDamaged)
		}
		f2, err := protocol.DecodeFragment(rp)
		if err != nil {
			return false, 0, nil, fmt.Errorf("%w: %v", ErrDamaged, err)
		}
		done, kind, out, err = asm.Add(msgID, f2)
		if err != nil {
			return false, 0, nil, fmt.Errorf("%w: %v", ErrDamaged, err)
		}
		if done {
			return true, kind, out, nil
		}
	}
	return false, 0, nil, fmt.Errorf("%w: respuesta incompleta", ErrDamaged)
}

// send cifra un mensaje y espera su respuesta. Reintenta con el mismo
// identificador de mensaje si se pierde la respuesta.
func (c *Conn) send(ctx context.Context, msgID uint64, kind protocol.Kind, payload []byte) (protocol.Kind, []byte, error) {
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

// SendLargeForTest envía un mensaje grande y devuelve la respuesta. Solo pruebas.
func (c *Conn) SendLargeForTest(ctx context.Context, kind protocol.Kind, payload []byte) (protocol.Kind, []byte, error) {
	return c.request(ctx, kind, payload)
}

// SealForTest cifra un mensaje con la sesión abierta. Solo pruebas.
func (c *Conn) SealForTest(kind byte, msgID uint64, payload []byte) ([]byte, error) {
	return c.sess.Seal(kind, msgID, payload)
}
