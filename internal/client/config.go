// Package client reúne la lógica del cliente zdl: configuración, huella,
// interfaz de terminal y canal de control.
package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// DefaultServer es el dominio del canal de control por defecto.
const DefaultServer = "dns.techdev.cu"

// Config es la configuración del cliente en disco.
type Config struct {
	// License es la clave de licencia.
	License string `json:"licencia"`
	// Server es el dominio del canal de control.
	Server string `json:"servidor"`
	// Fingerprint es la huella del equipo.
	Fingerprint string `json:"huella"`
	// Resolver es la dirección DNS opcional, útil en pruebas locales.
	Resolver string `json:"resolver,omitempty"`
}

// DefaultConfig devuelve una configuración vacía con los valores por defecto.
func DefaultConfig() *Config {
	return &Config{Server: DefaultServer}
}

// ConfigPath devuelve la ruta del archivo de configuración.
// Linux y Termux: ~/.config/zdl/config.json. Windows: %APPDATA%\zdl\config.json.
func ConfigPath() (string, error) {
	if p := strings.TrimSpace(os.Getenv("ZDL_CONFIG_FILE")); p != "" {
		return p, nil
	}
	dir, err := configDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

func configDir() (string, error) {
	if runtime.GOOS == "windows" {
		if appData := os.Getenv("APPDATA"); appData != "" {
			return filepath.Join(appData, "zdl"), nil
		}
	}
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "zdl"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "zdl"), nil
}

// Load lee la configuración. Si no existe, la crea con la huella del equipo.
func Load() (*Config, error) {
	path, err := ConfigPath()
	if err != nil {
		return nil, err
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		cfg := DefaultConfig()
		fp, fpErr := Fingerprint()
		if fpErr != nil {
			return nil, fpErr
		}
		cfg.Fingerprint = fp
		if saveErr := cfg.Save(); saveErr != nil {
			return nil, saveErr
		}
		return cfg, nil
	}

	cfg := DefaultConfig()
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("configuración dañada en %s: %w", path, err)
	}
	if cfg.Server == "" {
		cfg.Server = DefaultServer
	}
	changed := false
	if cfg.Fingerprint == "" {
		fp, fpErr := Fingerprint()
		if fpErr != nil {
			return nil, fpErr
		}
		cfg.Fingerprint = fp
		changed = true
	}
	if changed {
		if err := cfg.Save(); err != nil {
			return nil, err
		}
	}
	// El archivo debe ser solo del dueño.
	_ = os.Chmod(path, 0o600)
	return cfg, nil
}

// Save escribe la configuración con permiso 600.
func (c *Config) Save() error {
	path, err := ConfigPath()
	if err != nil {
		return err
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

// Resolver devuelve la dirección DNS a usar. ZDL_RESOLVER gana a la configuración.
func (c *Config) ResolverAddress() string {
	if v := strings.TrimSpace(os.Getenv("ZDL_RESOLVER")); v != "" {
		return v
	}
	return strings.TrimSpace(c.Resolver)
}
