// Package httpfile es el método de referencia de zdl.
//
// Habla con un servidor HTTP de archivos que tenga login, subida, descarga y
// borrado. Sirve para probar el recorrido completo en local y como plantilla
// para los métodos reales. No está conectado a ninguna página de internet.
//
// El protocolo del servidor de archivos es corto:
//
//	POST   {base}/sesion          {"usuario":"...","clave":"..."} -> {"token":"..."}
//	GET    {base}/sesion          cabecera Autorizacion: Bearer <token> -> 200
//	POST   {base}/archivo?nombre=N  cuerpo con la parte -> {"ref":"...","url":"..."}
//	GET    {base}/descarga/{ref}  -> bytes de la parte
//	DELETE {base}/archivo/{ref}   -> 204
package httpfile

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/techdev-ortiz/zdl/internal/methods"
)

// Errores del método.
var (
	// ErrAuth indica que el servidor rechazó las credenciales.
	ErrAuth = errors.New("httpfile: credenciales rechazadas")
	// ErrStatus indica una respuesta inesperada del servidor.
	ErrStatus = errors.New("httpfile: respuesta inesperada")
)

// Method publica partes en un servidor HTTP de archivos.
type Method struct {
	limit int64
}

// New crea el método con su límite de parte.
func New() *Method { return &Method{limit: 2 << 20} }

// Name devuelve el nombre del método.
func (m *Method) Name() string { return "httpfile" }

// Description explica el método.
func (m *Method) Description() string {
	return "Servidor HTTP de archivos con login, subida, descarga y borrado."
}

// Fields declara los datos de la cuenta.
func (m *Method) Fields() []methods.Field {
	return []methods.Field{
		{Key: "url", Label: "Dirección del servidor", Kind: "url", Help: "Por ejemplo http://127.0.0.1:9000", Required: true},
		{Key: "usuario", Label: "Usuario", Kind: "texto", Required: true},
		{Key: "clave", Label: "Clave", Kind: "clave", Required: true, Secret: true},
	}
}

// PartLimit devuelve el tamaño máximo de parte.
func (m *Method) PartLimit() int64 { return m.limit }

// MultiPart indica que sube una parte por petición.
func (m *Method) MultiPart() bool { return false }

// session guarda el token y la dirección del servidor.
type session struct {
	Base  string
	Token string
}

func open(account methods.Account) (*session, error) {
	base := strings.TrimRight(account.Get("url"), "/")
	if base == "" || !strings.HasPrefix(base, "http") {
		return nil, fmt.Errorf("%w: falta la dirección", methods.ErrBadAccount)
	}
	user := account.Get("usuario")
	pass := account.Get("clave")
	if user == "" || pass == "" {
		return nil, fmt.Errorf("%w: faltan usuario o clave", methods.ErrBadAccount)
	}
	return &session{Base: base, Token: ""}, nil
}

// Login pide el token al servidor de archivos.
func (m *Method) Login(ctx context.Context, account methods.Account) (*methods.Session, error) {
	s, err := open(account)
	if err != nil {
		return nil, err
	}
	body, _ := json.Marshal(map[string]string{"usuario": account.Get("usuario"), "clave": account.Get("clave")})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.Base+"/sesion", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := m.client().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, ErrAuth
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: %s", ErrStatus, resp.Status)
	}
	var out struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	if out.Token == "" {
		return nil, ErrAuth
	}
	return &methods.Session{ID: out.Token, Values: map[string]string{"url": s.Base}}, nil
}

func (m *Method) client() *http.Client {
	return &http.Client{Timeout: 60 * time.Second}
}

func baseOf(s *methods.Session) string {
	if s == nil {
		return ""
	}
	if v := s.Values["url"]; v != "" {
		return v
	}
	return ""
}

// Check comprueba que el token sigue valiendo.
func (m *Method) Check(ctx context.Context, s *methods.Session) error {
	if s == nil || s.ID == "" {
		return ErrAuth
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseOf(s)+"/sesion", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Autorizacion", "Bearer "+s.ID)
	resp, err := m.client().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusOK {
		return ErrAuth
	}
	return nil
}

// Upload publica una parte.
func (m *Method) Upload(ctx context.Context, s *methods.Session, name string, size int64, data io.Reader) (methods.Upload, error) {
	if size > m.limit {
		return methods.Upload{}, methods.ErrTooLarge
	}
	u := baseOf(s) + "/archivo?nombre=" + url.QueryEscape(name)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, data)
	if err != nil {
		return methods.Upload{}, err
	}
	req.ContentLength = size
	req.Header.Set("Autorizacion", "Bearer "+s.ID)
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := m.client().Do(req)
	if err != nil {
		return methods.Upload{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return methods.Upload{}, ErrAuth
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return methods.Upload{}, fmt.Errorf("%w: %s", ErrStatus, resp.Status)
	}
	var out struct {
		Ref string `json:"ref"`
		URL string `json:"url"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return methods.Upload{}, err
	}
	if out.Ref == "" {
		return methods.Upload{}, ErrStatus
	}
	if out.URL == "" {
		out.URL = baseOf(s) + "/descarga/" + url.PathEscape(out.Ref)
	}
	return methods.Upload{Ref: out.Ref, URL: out.URL, Size: size}, nil
}

// Download copia una parte publicada.
func (m *Method) Download(ctx context.Context, s *methods.Session, up methods.Upload, w io.Writer) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, up.URL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Autorizacion", "Bearer "+s.ID)
	resp, err := m.client().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return methods.ErrNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: %s", ErrStatus, resp.Status)
	}
	_, err = io.Copy(w, resp.Body)
	return err
}

// Delete borra una parte publicada. Repetir no da error.
func (m *Method) Delete(ctx context.Context, s *methods.Session, up methods.Upload) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, baseOf(s)+"/archivo/"+url.PathEscape(up.Ref), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Autorizacion", "Bearer "+s.ID)
	resp, err := m.client().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusOK {
		return nil
	}
	return fmt.Errorf("%w: %s", ErrStatus, resp.Status)
}

// Probe mide con la muestra corta común.
func (m *Method) Probe(ctx context.Context, s *methods.Session) (methods.Probe, error) {
	return methods.DefaultProbe(ctx, m, s)
}
