// Package protocol define los mensajes del canal de control de zdl.
// Cada mensaje viaja en una sola trama cifrada.
package protocol

import (
	"errors"
	"fmt"

	"github.com/techdev-ortiz/zdl/internal/crypto"
)

const (
	// Version es la versión del protocolo.
	Version = 1
	// MaxPayload es el tamaño máximo del contenido de un mensaje.
	MaxPayload = crypto.MaxPayload
	// MaxFrameSize es el tamaño máximo de una trama en el cable.
	MaxFrameSize = crypto.MaxFrameSize
	// BootstrapRequest pide la clave pública fija del servidor.
	BootstrapRequest = "ZDL-PUBKEY-REQ"
	// BootstrapReplySize es el tamaño de la respuesta a BootstrapRequest.
	BootstrapReplySize = crypto.KeySize
)

// Kind identifica el tipo de mensaje.
type Kind uint8

const (
	// KindGreeting abre el trabajo: licencia, huella y versión del cliente.
	KindGreeting Kind = 0x10
	// KindGreetingAck responde con la versión del servidor, el estado y los métodos.
	KindGreetingAck Kind = 0x11
	// KindEcho devuelve el contenido tal cual. Sirve para pruebas.
	KindEcho Kind = 0x20
	// KindPing se usa para probar el canal.
	KindPing Kind = 0x30
	// KindPong responde a KindPing.
	KindPong Kind = 0x31
	// KindError comunica un rechazo.
	KindError Kind = 0x7f
)

// Códigos de error del servidor.
const (
	// ErrCodeUnauthorized: la licencia no está autorizada para este equipo.
	ErrCodeUnauthorized = 2
	// ErrCodeNoMethods: el servidor no tiene métodos configurados.
	ErrCodeNoMethods = 4
	// ErrCodeBadRequest: mensaje inválido.
	ErrCodeBadRequest = 1
)

// Greeting es el primer mensaje de un trabajo.
type Greeting struct {
	License       string
	Fingerprint   string
	ClientVersion string
}

// GreetingAck es la respuesta del servidor al saludo.
type GreetingAck struct {
	ServerVersion string
	Authorized    bool
	Methods       int
	Message       string
}

// Error es un rechazo del servidor.
type Error struct {
	Code    uint8
	Message string
}

var (
	// ErrShort indica un mensaje truncado.
	ErrShort = errors.New("protocol: message truncated")
	// ErrOversize indica un mensaje que no cabe en una trama.
	ErrOversize = errors.New("protocol: message too large")
	// ErrUnknownKind indica un tipo de mensaje no soportado.
	ErrUnknownKind = errors.New("protocol: unknown message kind")
)

// EncodeGreeting serializa un saludo.
func EncodeGreeting(g Greeting) ([]byte, error) {
	w := newWriter()
	w.str16(g.License)
	w.str16(g.Fingerprint)
	w.str16(g.ClientVersion)
	return w.bytes()
}

// DecodeGreeting lee un saludo.
func DecodeGreeting(b []byte) (Greeting, error) {
	var g Greeting
	r := newReader(b)
	g.License = r.str16()
	g.Fingerprint = r.str16()
	g.ClientVersion = r.str16()
	return g, r.err
}

// EncodeGreetingAck serializa la respuesta al saludo.
func EncodeGreetingAck(a GreetingAck) ([]byte, error) {
	w := newWriter()
	w.str16(a.ServerVersion)
	w.boolean(a.Authorized)
	w.u16(uint16(a.Methods))
	w.str16(a.Message)
	return w.bytes()
}

// DecodeGreetingAck lee la respuesta al saludo.
func DecodeGreetingAck(b []byte) (GreetingAck, error) {
	var a GreetingAck
	r := newReader(b)
	a.ServerVersion = r.str16()
	a.Authorized = r.boolean()
	a.Methods = int(r.u16())
	a.Message = r.str16()
	return a, r.err
}

// EncodeError serializa un error.
func EncodeError(e Error) ([]byte, error) {
	w := newWriter()
	w.u8(e.Code)
	w.str16(e.Message)
	return w.bytes()
}

// DecodeError lee un error.
func DecodeError(b []byte) (Error, error) {
	var e Error
	r := newReader(b)
	e.Code = r.u8()
	e.Message = r.str16()
	return e, r.err
}

// EncodePing serializa un latido con la marca de tiempo en milisegundos.
func EncodePing(stamp uint64) ([]byte, error) {
	w := newWriter()
	w.u64(stamp)
	return w.bytes()
}

// DecodePing lee un latido.
func DecodePing(b []byte) (uint64, error) {
	r := newReader(b)
	v := r.u64()
	return v, r.err
}

// Mask oculta el centro de una licencia para mostrarla sin exponerla.
func Mask(key string) string {
	if len(key) < 8 {
		if key == "" {
			return "(sin licencia)"
		}
		return "••••"
	}
	return key[:4] + "••••" + key[len(key)-4:]
}

// Errorf crea un error de protocolo con contexto.
func Errorf(format string, args ...any) error {
	return fmt.Errorf("protocol: "+format, args...)
}
