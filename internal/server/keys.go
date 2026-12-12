package server

import (
	"encoding/hex"
	"fmt"
	"io"

	"github.com/techdev-ortiz/zdl/internal/crypto"
)

// GenerateKeys crea un par de claves fijo y lo guarda en disco.
func GenerateKeys(path string, w io.Writer) error {
	key, err := crypto.LoadOrCreateServerKey(path)
	if err != nil {
		return err
	}
	return PrintKeys(key, w)
}

// LoadKeys lee el par de claves fijo del servidor.
func LoadKeys(path string) (*crypto.ServerKey, error) {
	return crypto.LoadOrCreateServerKey(path)
}

// PrintKeys escribe la clave pública y su huella.
func PrintKeys(key *crypto.ServerKey, w io.Writer) error {
	pub := key.Public()
	if _, err := fmt.Fprintf(w, "clave pública: %s\n", hex.EncodeToString(pub)); err != nil {
		return err
	}
	_, err := fmt.Fprintf(w, "huella:        %s\n", crypto.KeyFingerprint(pub))
	return err
}
