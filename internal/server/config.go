package server

import (
	"bufio"
	"errors"
	"os"
	"strings"
)

// Config es la configuración del servidor, leída de variables de entorno.
type Config struct {
	// DNSAddr es la dirección donde escucha el canal de control.
	DNSAddr string
	// Domain es el dominio del canal de control.
	Domain string
	// DBPath es la ruta de la base SQLite.
	DBPath string
	// KeyPath es la ruta del archivo con la clave fija del servidor.
	KeyPath string
	// WebDir es la carpeta del panel.
	WebDir string
	// HTTPAddr es la dirección del panel. Vacía lo apaga.
	HTTPAddr string
	// PanelEmail es el correo que puede entrar al panel.
	PanelEmail string
	// Datos del correo saliente.
	SMTPHost string
	SMTPPort string
	SMTPUser string
	SMTPPass string
	SMTPFrom string
	// Methods activa el método de prueba local.
	Methods bool
}

// DefaultConfig devuelve la configuración por defecto.
func DefaultConfig() Config {
	return Config{
		DNSAddr:    "127.0.0.1:5353",
		Domain:     "dns.techdev.cu",
		DBPath:     "zdl.db",
		KeyPath:    "zdl-key.txt",
		WebDir:     "web",
		HTTPAddr:   "127.0.0.1:8080",
		PanelEmail: "alejandro.techdev@proton.me",
		SMTPHost:   "live.smtp.mailtrap.io",
		SMTPPort:   "587",
		SMTPUser:   "api",
		SMTPFrom:   "control@techdev.cu",
		Methods:    false,
	}
}

// LoadConfig lee .env (si existe) y las variables de entorno.
func LoadConfig() (Config, error) {
	if err := loadDotEnv(".env"); err != nil {
		return Config{}, err
	}
	cfg := DefaultConfig()
	if v := os.Getenv("ZDL_DNS_ADDR"); v != "" {
		cfg.DNSAddr = v
	}
	if v := os.Getenv("ZDL_DOMAIN"); v != "" {
		cfg.Domain = strings.TrimSpace(v)
	}
	if v := os.Getenv("ZDL_DB_PATH"); v != "" {
		cfg.DBPath = v
	}
	if v := os.Getenv("ZDL_KEY_PATH"); v != "" {
		cfg.KeyPath = v
	}
	if v := os.Getenv("ZDL_WEB_DIR"); v != "" {
		cfg.WebDir = v
	}
	if v := os.Getenv("ZDL_HTTP_ADDR"); v != "" {
		cfg.HTTPAddr = strings.TrimSpace(v)
	}
	if v := os.Getenv("ZDL_PANEL_EMAIL"); v != "" {
		cfg.PanelEmail = strings.ToLower(strings.TrimSpace(v))
	}
	if v := os.Getenv("ZDL_SMTP_HOST"); v != "" {
		cfg.SMTPHost = strings.TrimSpace(v)
	}
	if v := os.Getenv("ZDL_SMTP_PORT"); v != "" {
		cfg.SMTPPort = strings.TrimSpace(v)
	}
	if v := os.Getenv("ZDL_SMTP_USER"); v != "" {
		cfg.SMTPUser = v
	}
	if v := os.Getenv("ZDL_SMTP_PASS"); v != "" {
		cfg.SMTPPass = v
	}
	if v := os.Getenv("ZDL_SMTP_FROM"); v != "" {
		cfg.SMTPFrom = strings.TrimSpace(v)
	}
	if v := os.Getenv("ZDL_ENABLE_LOCAL_METHOD"); v == "1" || strings.EqualFold(v, "true") {
		cfg.Methods = true
	}
	if cfg.Domain == "" {
		return Config{}, errors.New("server: ZDL_DOMAIN is empty")
	}
	return cfg, nil
}

// loadDotEnv carga un archivo .env sencillo sin sobrescribir lo ya definido.
func loadDotEnv(path string) error {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.Trim(strings.TrimSpace(value), `"'`)
		if key == "" {
			continue
		}
		if _, exists := os.LookupEnv(key); exists {
			continue
		}
		if err := os.Setenv(key, value); err != nil {
			return err
		}
	}
	return sc.Err()
}
