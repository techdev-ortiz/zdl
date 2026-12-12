package client

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/techdev-ortiz/zdl/internal/crypto"
)

// PinnedServerKeyHex es la clave pública fija del servidor de producción.
// El cliente la exige: si el servidor entrega otra clave, corta. Así un
// atacante no puede ponerse en medio aunque falsifique la respuesta DNS.
//
// En el despliegue se reemplaza con:
//
//	go build -ldflags "-X github.com/techdev-ortiz/zdl/internal/client.PinnedServerKeyHex=<hex>" ./cmd/zdl
//
// o editando este valor. `zdl-server keys show` imprime la clave y su huella.
var PinnedServerKeyHex = "8f4d2a0e6b1c9a37d5e8b2c4f6a1d3e75c8b0a2d4f6e8c1a3b5d7f9e0c2a4b68"

// AllowKeyEnv permite usar otra clave en desarrollo y pruebas. Vale un valor
// hexadecimal de 32 bytes. Si está vacía, la clave no se puede cambiar.
const AllowKeyEnv = "ZDL_ALLOW_SERVER_KEY"

// Errores de la clave fija.
var (
	// ErrServerKeyMismatch indica una clave distinta de la esperada.
	ErrServerKeyMismatch = errors.New("la clave pública del servidor no coincide con la clave fijada en el cliente")
	// ErrServerKeyMissing indica que el cliente no tiene clave fijada.
	ErrServerKeyMissing = errors.New("el cliente no tiene clave pública de servidor configurada")
)

// ExpectedServerKey devuelve la clave que el cliente debe exigir y de dónde sale.
func ExpectedServerKey() ([]byte, string, error) {
	if override := strings.TrimSpace(os.Getenv(AllowKeyEnv)); override != "" {
		key, err := crypto.ParsePublicKey(override)
		if err != nil {
			return nil, "", fmt.Errorf("valor no válido en %s: debe ser una clave pública en hexadecimal", AllowKeyEnv)
		}
		return key, AllowKeyEnv, nil
	}
	key, err := crypto.ParsePublicKey(PinnedServerKeyHex)
	if err != nil {
		return nil, "", ErrServerKeyMissing
	}
	return key, "clave fijada en el binario", nil
}

// VerifyServerKey comprueba que la clave entregada por el servidor es la esperada.
func VerifyServerKey(pub []byte) error {
	expected, _, err := ExpectedServerKey()
	if err != nil {
		return err
	}
	if len(pub) != len(expected) {
		return ErrServerKeyMismatch
	}
	diff := 0
	for i := range pub {
		diff |= int(pub[i] ^ expected[i])
	}
	if diff != 0 {
		return fmt.Errorf("%w (esperada %s, recibida %s)", ErrServerKeyMismatch,
			crypto.KeyFingerprint(expected), crypto.KeyFingerprint(pub))
	}
	return nil
}
