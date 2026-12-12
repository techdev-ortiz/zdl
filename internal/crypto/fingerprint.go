package crypto

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// KeyFingerprint devuelve una huella corta y legible de una clave pública.
// Son los primeros 8 bytes del SHA-256, en hexadecimal y en cuatro grupos.
func KeyFingerprint(pub []byte) string {
	sum := sha256.Sum256(pub)
	h := strings.ToUpper(hex.EncodeToString(sum[:8]))
	return h[0:4] + "-" + h[4:8] + "-" + h[8:12] + "-" + h[12:16]
}

// ParsePublicKey lee una clave pública en hexadecimal.
func ParsePublicKey(hexKey string) ([]byte, error) {
	clean := strings.NewReplacer("-", "", ":", "", " ", "").Replace(strings.TrimSpace(hexKey))
	key, err := hex.DecodeString(strings.ToLower(clean))
	if err != nil || len(key) != KeySize {
		return nil, ErrHandshake
	}
	return key, nil
}
