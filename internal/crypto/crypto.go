// Package crypto implementa la criptografía del canal de control de zdl:
// X25519 para el intercambio de claves y XChaCha20-Poly1305 para el cifrado.
package crypto

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"

	"golang.org/x/crypto/chacha20poly1305"
	"golang.org/x/crypto/curve25519"
	"golang.org/x/crypto/hkdf"
)

const (
	// KeySize es el tamaño de una clave X25519 o de una clave de sesión.
	KeySize = 32
	// NonceSize es el tamaño del nonce de XChaCha20-Poly1305.
	NonceSize = chacha20poly1305.NonceSizeX
	// TagSize es el tamaño de la etiqueta de autenticación.
	TagSize = 16

	// MaxPayload es el tamaño máximo del contenido de un mensaje, sin cabecera.
	// Deja el marco cifrado por debajo del límite de una consulta TXT.
	MaxPayload = 96

	frameHeaderSize = 12
	clearFrameSize  = 1 + 8 + 8
	// MaxFrameSize es el tamaño máximo de un marco cifrado en el cable.
	MaxFrameSize = clearFrameSize + frameHeaderSize + MaxPayload + TagSize

	prefixHandshake byte = 0x01
	prefixFrame     byte = 0x02
	protocolVersion byte = 0x01
)

var (
	// ErrDecrypt indica un mensaje manipulado o una clave equivocada.
	ErrDecrypt = errors.New("crypto: message authentication failed")
	// ErrSequence indica un número de secuencia repetido o fuera de orden.
	ErrSequence = errors.New("crypto: replayed or out of order sequence")
	// ErrSessionID indica un identificador de sesión distinto.
	ErrSessionID = errors.New("crypto: session id mismatch")
	// ErrTooLarge indica un mensaje que no cabe en un marco.
	ErrTooLarge = errors.New("crypto: message too large")
	// ErrVersion indica una versión de protocolo no soportada.
	ErrVersion = errors.New("crypto: unsupported protocol version")
)

// GenerateKeypair crea un par de claves X25519.
func GenerateKeypair() (priv, pub []byte, err error) {
	priv = make([]byte, KeySize)
	if _, err = io.ReadFull(rand.Reader, priv); err != nil {
		return nil, nil, err
	}
	pub, err = curve25519.X25519(priv, curve25519.Basepoint)
	if err != nil {
		return nil, nil, err
	}
	return priv, pub, nil
}

// PublicFromPrivate calcula la clave pública X25519 de una privada.
func PublicFromPrivate(priv []byte) ([]byte, error) {
	return curve25519.X25519(priv, curve25519.Basepoint)
}

// RandomBytes devuelve n bytes aleatorios criptográficos.
func RandomBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		panic("crypto: no hay entropía disponible: " + err.Error())
	}
	return b
}

// RandomUint64 devuelve un identificador de mensaje aleatorio.
func RandomUint64() uint64 {
	var b [8]byte
	if _, err := io.ReadFull(rand.Reader, b[:]); err != nil {
		panic("crypto: no hay entropía disponible: " + err.Error())
	}
	return binary.BigEndian.Uint64(b[:])
}

// derive genera n bytes con HKDF-SHA256.
func derive(secret, salt []byte, info string, n int) ([]byte, error) {
	out := make([]byte, n)
	r := hkdf.New(sha256.New, secret, salt, []byte(info))
	if _, err := io.ReadFull(r, out); err != nil {
		return nil, err
	}
	return out, nil
}

// sealWith cifra con nonce aleatorio y lo antepone al texto cifrado.
func sealWith(key []byte, aad, plain []byte) ([]byte, error) {
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, err
	}
	nonce := RandomBytes(NonceSize)
	out := make([]byte, 0, NonceSize+len(plain)+TagSize)
	out = append(out, nonce...)
	return aead.Seal(out, nonce, plain, aad), nil
}

// openWith abre un sobre creado por sealWith.
func openWith(key []byte, aad, box []byte) ([]byte, error) {
	if len(box) < NonceSize+TagSize {
		return nil, ErrDecrypt
	}
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, err
	}
	plain, err := aead.Open(nil, box[:NonceSize], box[NonceSize:], aad)
	if err != nil {
		return nil, ErrDecrypt
	}
	return plain, nil
}
