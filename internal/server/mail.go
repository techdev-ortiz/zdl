package server

import (
	"fmt"
	"log"
	"net/smtp"
	"strings"
	"time"
)

// Mailer envía correos del panel.
type Mailer interface {
	Send(to, subject, body string) error
}

// SMTPMailer envía por SMTP con STARTTLS.
type SMTPMailer struct {
	Host string
	Port string
	User string
	Pass string
	From string
}

// Send manda un correo de texto.
func (m *SMTPMailer) Send(to, subject, body string) error {
	if m.Host == "" || m.Pass == "" {
		return fmt.Errorf("SMTP sin configurar")
	}
	addr := m.Host + ":" + m.Port
	auth := smtp.PlainAuth("", m.User, m.Pass, m.Host)
	msg := strings.Join([]string{
		"From: " + m.From,
		"To: " + to,
		"Subject: " + subject,
		"MIME-Version: 1.0",
		"Content-Type: text/plain; charset=UTF-8",
		"",
		body,
		"",
	}, "\r\n")
	return smtp.SendMail(addr, auth, m.From, []string{to}, []byte(msg))
}

// LogMailer escribe el correo en el registro. Sirve para desarrollo y pruebas.
type LogMailer struct {
	LastTo      string
	LastSubject string
	LastBody    string
	SendCount   int
}

// Send guarda el último correo y lo escribe en el registro.
func (m *LogMailer) Send(to, subject, body string) error {
	m.LastTo = to
	m.LastSubject = subject
	m.LastBody = body
	m.SendCount++
	log.Printf("correo para %s: %s", to, firstLine(body))
	return nil
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// NewMailer crea el enviador según la configuración.
func NewMailer(cfg Config) Mailer {
	if cfg.SMTPPass == "" {
		log.Printf("aviso: sin ZDL_SMTP_PASS; los códigos de acceso se escriben en el registro")
		return &LogMailer{}
	}
	return &SMTPMailer{
		Host: cfg.SMTPHost,
		Port: cfg.SMTPPort,
		User: cfg.SMTPUser,
		Pass: cfg.SMTPPass,
		From: cfg.SMTPFrom,
	}
}

// codeMail arma el correo del código de acceso.
func codeMail(code string, expires time.Time) (string, string) {
	subject := "Código de acceso al panel de zdl"
	body := fmt.Sprintf("Tu código de acceso es: %s\n\nCaduca a las %s UTC y solo sirve una vez.\n\nSi no pediste este código, ignora este mensaje.\n\nTechDev · zdl",
		code, expires.UTC().Format("15:04"))
	return subject, body
}
