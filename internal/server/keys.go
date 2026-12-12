package server

import (
	"encoding/hex"
	"fmt"
	"io"
	"os"

	"github.com/techdev-ortiz/zdl/internal/crypto"
)

// GenerateKeys crea un par de claves fijo y lo guarda en disco.
// No pisa uno que ya exista.
func GenerateKeys(path string, w io.Writer) error {
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("ya existe una clave en %s; no se sobrescribe", path)
	}
	key, err := crypto.LoadOrCreateServerKey(path)
	if err != nil {
		return err
	}
	return PrintKeys(key, w)
}

// LoadKeys lee el par de claves fijo del servidor. Si no existe, lo crea.
func LoadKeys(path string) (*crypto.ServerKey, error) {
	return crypto.LoadOrCreateServerKey(path)
}

// ShowKeys lee el par de claves y falla si todavía no existe.
func ShowKeys(path string) (*crypto.ServerKey, error) {
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("no hay clave en %s: créala con `zdl-server keys generate`", path)
		}
		return nil, err
	}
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
