package client

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"runtime"
	"strings"
)

// Fingerprint calcula la huella del equipo con datos estables y sin permisos
// de administrador. El resultado son 32 caracteres hexadecimales.
func Fingerprint() (string, error) {
	parts := []string{runtime.GOOS, runtime.GOARCH}

	for _, path := range []string{"/etc/machine-id", "/var/lib/dbus/machine-id"} {
		if data, err := os.ReadFile(path); err == nil {
			if id := strings.TrimSpace(string(data)); id != "" {
				parts = append(parts, id)
				break
			}
		}
	}
	if id, err := platformMachineID(); err == nil && id != "" {
		parts = append(parts, id)
	}
	if host, err := os.Hostname(); err == nil && host != "" {
		parts = append(parts, strings.ToLower(host))
	}

	sum := sha256.Sum256([]byte(strings.Join(parts, "|")))
	return hex.EncodeToString(sum[:16]), nil
}

// FingerprintFromParts arma una huella a partir de datos ya leídos.
// Sirve para las pruebas y para plataformas sin identificador propio.
func FingerprintFromParts(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "|")))
	return hex.EncodeToString(sum[:16])
}
