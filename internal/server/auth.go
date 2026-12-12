package server

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Parámetros del acceso al panel.
const (
	// SessionCookie es el nombre de la cookie de sesión.
	SessionCookie = "zdl_sesion"
	// codeTTL es lo que dura un código de acceso.
	codeTTL = 10 * time.Minute
	// maxAttempts es el número de intentos por código.
	maxAttempts = 5
	// sendWindow y maxSends limitan los envíos por minuto.
	sendWindow = time.Minute
	maxSends   = 3
	// sessionAge es lo que dura la cookie. La sesión no expira sola.
	sessionAge = 365 * 24 * time.Hour
)

// Errores del acceso.
var (
	errEmailNotAllowed = errors.New("ese correo no puede entrar al panel")
	errTooManySends    = errors.New("demasiados envíos; espera un minuto")
	errBadCode         = errors.New("código no válido o caducado")
	errLockedCode      = errors.New("código bloqueado por demasiados intentos")
)

type emailKey struct{}

func emailFrom(ctx interface{ Value(any) any }) string {
	if v, ok := ctx.Value(emailKey{}).(string); ok {
		return v
	}
	return ""
}

func hashToken(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func randomHex(n int) string {
	b := make([]byte, n/2)
	if _, err := rand.Read(b); err != nil {
		panic("server: no hay entropía")
	}
	return hex.EncodeToString(b)
}

func randomCode() string {
	b := make([]byte, 3)
	if _, err := rand.Read(b); err != nil {
		panic("server: no hay entropía")
	}
	n := int(b[0])<<16 | int(b[1])<<8 | int(b[2])
	return fmt.Sprintf("%06d", n%1000000)
}

// allowedEmail devuelve el correo que puede entrar.
func (s *Server) allowedEmail() string {
	settings, err := s.store.Settings()
	if err == nil {
		if v := strings.TrimSpace(settings["correo_permitido"]); v != "" {
			return strings.ToLower(v)
		}
	}
	return strings.ToLower(strings.TrimSpace(s.cfg.PanelEmail))
}

// requestCode crea un código y lo manda al correo permitido.
func (s *Server) requestCode(email string) error {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" || email != s.allowedEmail() {
		return errEmailNotAllowed
	}
	n, err := s.store.CodesSince(email, time.Now().Add(-sendWindow))
	if err != nil {
		return err
	}
	if n >= maxSends {
		return errTooManySends
	}
	code := randomCode()
	if err := s.store.CreateCode(email, hashToken(code), codeTTL); err != nil {
		return err
	}
	subject, body := codeMail(code, time.Now().Add(codeTTL))
	if err := s.mailer.Send(email, subject, body); err != nil {
		return fmt.Errorf("no se pudo mandar el correo: %w", err)
	}
	_ = s.store.AddEventIP(0, "acceso_codigo", "código enviado", email, "")
	return nil
}

// verifyCode comprueba el código y abre una sesión.
func (s *Server) verifyCode(email, code string) (string, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" || email != s.allowedEmail() {
		return "", errEmailNotAllowed
	}
	c, err := s.store.LatestCode(email)
	if err != nil {
		return "", errBadCode
	}
	if c.Used || time.Now().After(c.ExpiresAt) {
		return "", errBadCode
	}
	if c.Attempts >= maxAttempts {
		return "", errLockedCode
	}
	if subtle.ConstantTimeCompare([]byte(hashToken(strings.TrimSpace(code))), []byte(c.Hash)) != 1 {
		_ = s.store.IncCodeAttempts(c.ID)
		_ = s.store.AddEventIP(0, "acceso_rechazado", "código incorrecto", email, "")
		return "", errBadCode
	}
	if err := s.store.UseCode(c.ID); err != nil {
		return "", err
	}
	token := randomHex(64)
	if err := s.store.CreateSession(hashToken(token), email); err != nil {
		return "", err
	}
	_ = s.store.AddEventIP(0, "acceso", "sesión abierta", email, "")
	return token, nil
}

// setSessionCookie guarda la cookie de sesión.
func setSessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	secure := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookie,
		Value:    token,
		Path:     "/",
		MaxAge:   int(sessionAge / time.Second),
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// clearSessionCookie borra la cookie de sesión.
func clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	secure := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// sessionEmail lee la sesión de la petición.
func (s *Server) sessionEmail(r *http.Request) (string, bool) {
	c, err := r.Cookie(SessionCookie)
	if err != nil || c.Value == "" {
		return "", false
	}
	hash := hashToken(c.Value)
	email, ok, err := s.store.SessionEmail(hash)
	if err != nil || !ok {
		return "", false
	}
	_ = s.store.TouchSession(hash)
	return email, true
}
