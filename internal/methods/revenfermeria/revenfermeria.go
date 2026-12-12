// Package revenfermeria publica partes en la Revista Cubana de Enfermería.
//
// La revista usa Open Journal Systems 3.3. El método entra con una cuenta de
// autor, sube cada parte como un archivo PDF dentro de un envío abierto y
// devuelve el enlace de descarga que da la página. La descarga exige la cookie
// de la sesión, así que el método baja la parte con la misma sesión.
//
// El flujo real es:
//
//	GET  {base}/login                 -> csrfToken y cookie OJSSID
//	POST {base}/login/signIn          -> 302 a /submissions si la cuenta vale
//	GET  {base}/submissions           -> csrfToken de la sesión abierta
//	GET  {base}/api/v1/submissions    -> envíos de la cuenta
//	POST {base}/api/v1/submissions/{envio}/files  (multipart) -> id y url
//	GET  url del archivo              -> los bytes, con cookie
//	DELETE {base}/api/v1/submissions/{envio}/files/{id}?stageId=1 -> 200
//
// El límite de parte sale de una medida real contra la página: PHP corta el
// cuerpo de la petición en 20 MiB (post_max_size). Un archivo de 20 970 496
// bytes se aceptó y uno de 20 971 420 bytes ya no. Se usa 20 MiB menos 4 KiB
// para dejar sitio a las cabeceras del formulario.
package revenfermeria

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/techdev-ortiz/zdl/internal/methods"
)

// Errores del método. Todos llevan el texto en español que ve el panel.
var (
	// ErrLogin indica que la página rechazó el usuario o la clave.
	ErrLogin = errors.New("revenfermeria: no se pudo entrar; revise el usuario y la clave")
	// ErrSessionExpired indica una sesión que caducó y no se pudo renovar.
	ErrSessionExpired = errors.New("revenfermeria: la sesión caducó y no se pudo renovar")
	// ErrPageTooLarge indica que la página rechazó el archivo por tamaño.
	ErrPageTooLarge = errors.New("revenfermeria: la página rechaza el archivo por tamaño")
	// ErrUpload indica que la página no guardó la parte.
	ErrUpload = errors.New("revenfermeria: no se pudo subir la parte")
	// ErrDownload indica que la página no entregó la parte.
	ErrDownload = errors.New("revenfermeria: no se pudo bajar la parte")
	// ErrDelete indica que la página no borró la parte.
	ErrDelete = errors.New("revenfermeria: no se pudo borrar la parte")
	// ErrNoSubmission indica que la cuenta no tiene un envío abierto.
	ErrNoSubmission = errors.New("revenfermeria: la cuenta no tiene un envío abierto; cree un envío en la revista")
)

const (
	// defaultBase es la dirección de la revista.
	defaultBase = "https://revenfermeria.sld.cu/index.php/enf"
	// partLimit es 20 MiB menos 4 KiB. Deja margen para las cabeceras del
	// formulario que acompañan al archivo en cada subida.
	partLimit = 20<<20 - 4<<10
	// fileStage es SUBMISSION_FILE_SUBMISSION en OJS.
	fileStage = 2
	// stageID es WORKFLOW_STAGE_ID_SUBMISSION. OJS lo pide al borrar.
	stageID = 1
	// genreID es el género "Artículo" de la revista.
	genreID = 1
)

// Method publica partes en la Revista Cubana de Enfermería.
type Method struct {
	limit int64
	// uploadLimit permite a las pruebas enviar de más para ver el error real
	// de la página. En producción es igual que limit.
	uploadLimit int64
}

// New crea el método con su límite de parte medido.
func New() *Method { return &Method{limit: partLimit, uploadLimit: partLimit} }

// Name devuelve el nombre corto y estable.
func (m *Method) Name() string { return "revenfermeria" }

// Description explica el método en una frase.
func (m *Method) Description() string {
	return "Revista Cubana de Enfermería (OJS): sube cada parte como PDF con una cuenta de autor."
}

// Fields declara los datos de la cuenta.
func (m *Method) Fields() []methods.Field {
	return []methods.Field{
		{Key: "url", Label: "Dirección", Kind: "url", Help: "Por defecto https://revenfermeria.sld.cu/index.php/enf"},
		{Key: "usuario", Label: "Usuario", Kind: "texto", Required: true},
		{Key: "clave", Label: "Clave", Kind: "clave", Required: true, Secret: true},
		{Key: "envio", Label: "Envío (opcional)", Kind: "texto", Help: "Número de un envío abierto que guarda las partes. Si queda vacío se usa el primero abierto."},
	}
}

// PartLimit devuelve el tamaño máximo de parte, en bytes.
func (m *Method) PartLimit() int64 { return m.limit }

// MultiPart indica que sube una parte por petición.
func (m *Method) MultiPart() bool { return false }

func (m *Method) client() *http.Client {
	return &http.Client{
		Timeout: 5 * time.Minute,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// base limpia la dirección de la revista y pone la ruta de OJS si falta.
func base(account methods.Account) string {
	raw := strings.TrimRight(account.Get("url"), "/")
	if raw == "" {
		return defaultBase
	}
	if !strings.HasPrefix(raw, "http") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return defaultBase
	}
	if !strings.Contains(u.Path, "/index.php/") {
		u.Path = strings.TrimRight(u.Path, "/") + "/index.php/enf"
	}
	return strings.TrimRight(u.String(), "/")
}

// sessionData es lo que se guarda en methods.Session.Values.
type sessionData struct {
	base    string
	user    string
	pass    string
	envio   string
	cookies string
	csrf    string
}

func sessionValues(s *methods.Session) sessionData {
	if s == nil || s.Values == nil {
		return sessionData{}
	}
	return sessionData{
		base:    s.Values["url"],
		user:    s.Values["usuario"],
		pass:    s.Values["clave"],
		envio:   s.Values["envio"],
		cookies: s.Values["cookies"],
		csrf:    s.Values["csrf"],
	}
}

func (d sessionData) save(s *methods.Session) {
	if s.Values == nil {
		s.Values = map[string]string{}
	}
	s.Values["url"] = d.base
	s.Values["usuario"] = d.user
	s.Values["clave"] = d.pass
	s.Values["envio"] = d.envio
	s.Values["cookies"] = d.cookies
	s.Values["csrf"] = d.csrf
}

// cookies es un mapa nombre -> valor.
type cookies map[string]string

func (c cookies) header() string {
	parts := make([]string, 0, len(c))
	for k, v := range c {
		parts = append(parts, k+"="+v)
	}
	return strings.Join(parts, "; ")
}

func (c cookies) absorb(resp *http.Response) {
	for _, ck := range resp.Cookies() {
		if ck.Value == "" || ck.Value == "deleted" || ck.MaxAge < 0 {
			delete(c, ck.Name)
			continue
		}
		c[ck.Name] = ck.Value
	}
}

func parseCookies(raw string) cookies {
	out := cookies{}
	for _, part := range strings.Split(raw, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		if !ok || k == "" {
			continue
		}
		out[k] = v
	}
	return out
}

var csrfInput = regexp.MustCompile(`name="csrfToken"\s+value="([^"]+)"`)
var csrfJSON = regexp.MustCompile(`"csrfToken"\s*:\s*"([^"]+)"`)

func csrfFrom(body []byte) string {
	if m := csrfInput.FindSubmatch(body); len(m) == 2 {
		return string(m[1])
	}
	if m := csrfJSON.FindSubmatch(body); len(m) == 2 {
		return string(m[1])
	}
	return ""
}

// get hace una petición GET con la cookie de la sesión.
func get(ctx context.Context, c *http.Client, u string, jar cookies, csrf string) (*http.Response, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, nil, err
	}
	if h := jar.header(); h != "" {
		req.Header.Set("Cookie", h)
	}
	if csrf != "" {
		req.Header.Set("X-Csrf-Token", csrf)
	}
	req.Header.Set("Accept", "text/html,application/json")
	resp, err := c.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return resp, nil, err
	}
	return resp, body, nil
}

// login abre sesión en la revista y devuelve la sesión reutilizable.
func (m *Method) login(ctx context.Context, account methods.Account) (*methods.Session, error) {
	addr := base(account)
	user := account.Get("usuario")
	pass := account.Get("clave")
	if user == "" || pass == "" {
		return nil, fmt.Errorf("%w: faltan usuario o clave", methods.ErrBadAccount)
	}

	jar := cookies{}
	c := m.client()
	resp, body, err := get(ctx, c, addr+"/login", jar, "")
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrLogin, err)
	}
	jar.absorb(resp)
	token := csrfFrom(body)
	if resp.StatusCode != http.StatusOK || token == "" {
		return nil, fmt.Errorf("%w: la página de entrada no respondió", ErrLogin)
	}

	form := url.Values{}
	form.Set("csrfToken", token)
	form.Set("username", user)
	form.Set("password", pass)
	form.Set("source", "")
	form.Set("remember", "1")

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, addr+"/login/signIn", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Cookie", jar.header())
	resp, err = c.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrLogin, err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	jar.absorb(resp)

	if resp.StatusCode != http.StatusFound && resp.StatusCode != http.StatusSeeOther {
		return nil, ErrLogin
	}
	if loc := resp.Header.Get("Location"); strings.Contains(loc, "/login") {
		return nil, ErrLogin
	}

	// La página de envíos da el token CSRF de la sesión ya abierta.
	resp, body, err = get(ctx, c, addr+"/submissions", jar, "")
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrLogin, err)
	}
	jar.absorb(resp)
	if resp.StatusCode != http.StatusOK {
		return nil, ErrLogin
	}
	csrf := csrfFrom(body)
	if csrf == "" {
		return nil, ErrLogin
	}

	d := sessionData{base: addr, user: user, pass: pass, envio: account.Get("envio"), cookies: jar.header(), csrf: csrf}
	s := &methods.Session{ID: jar["OJSSID"], Values: map[string]string{}}
	d.save(s)

	// Si no se indicó un envío, se busca uno abierto y se recuerda.
	if d.envio == "" {
		id, err := m.findSubmission(ctx, c, d)
		if err != nil {
			return nil, err
		}
		d.envio = id
		d.save(s)
	}
	return s, nil
}

// Login abre la sesión con los datos de la cuenta.
func (m *Method) Login(ctx context.Context, account methods.Account) (*methods.Session, error) {
	return m.login(ctx, account)
}

// relogin vuelve a entrar y actualiza la misma sesión.
func (m *Method) relogin(ctx context.Context, s *methods.Session) error {
	d := sessionValues(s)
	if d.user == "" || d.pass == "" {
		return ErrSessionExpired
	}
	fresh, err := m.login(ctx, methods.Account{
		"url":     d.base,
		"usuario": d.user,
		"clave":   d.pass,
		"envio":   d.envio,
	})
	if err != nil {
		return ErrSessionExpired
	}
	s.ID = fresh.ID
	if s.Values == nil {
		s.Values = map[string]string{}
	}
	for k, v := range fresh.Values {
		s.Values[k] = v
	}
	return nil
}

type submissionItem struct {
	ID             int64   `json:"id"`
	DateSubmitted  *string `json:"dateSubmitted"`
	SubmissionProg int     `json:"submissionProgress"`
}

// findSubmission elige un envío abierto de la cuenta.
func (m *Method) findSubmission(ctx context.Context, c *http.Client, d sessionData) (string, error) {
	resp, body, err := get(ctx, c, d.base+"/api/v1/submissions", parseCookies(d.cookies), d.csrf)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrNoSubmission, err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", ErrNoSubmission
	}
	var out struct {
		Items []submissionItem `json:"items"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", ErrNoSubmission
	}
	var pick *submissionItem
	for i := range out.Items {
		it := &out.Items[i]
		if it.DateSubmitted != nil {
			continue
		}
		if pick == nil || it.ID > pick.ID {
			pick = it
		}
	}
	if pick == nil {
		return "", ErrNoSubmission
	}
	return strconv.FormatInt(pick.ID, 10), nil
}

// Check comprueba que la sesión sigue viva.
func (m *Method) Check(ctx context.Context, s *methods.Session) error {
	d := sessionValues(s)
	if d.base == "" || d.cookies == "" || d.envio == "" {
		return ErrSessionExpired
	}
	resp, _, err := get(ctx, m.client(), d.base+"/api/v1/submissions", parseCookies(d.cookies), d.csrf)
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusOK {
		return nil
	}
	if err := m.relogin(ctx, s); err != nil {
		return err
	}
	return nil
}

// apiRequest hace una petición JSON a la API de OJS.
func (m *Method) apiRequest(ctx context.Context, method, u string, d sessionData, body io.Reader, contentType string) (*http.Response, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cookie", d.cookies)
	if d.csrf != "" {
		req.Header.Set("X-Csrf-Token", d.csrf)
	}
	resp, err := m.client().Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return resp, nil, err
	}
	return resp, out, nil
}

type apiError struct {
	Error        string `json:"error"`
	ErrorMessage string `json:"errorMessage"`
}

func decodeAPIError(body []byte) apiError {
	var e apiError
	_ = json.Unmarshal(body, &e)
	return e
}

// isExpired dice si la respuesta equivale a una sesión caducada.
func isExpired(resp *http.Response, e apiError) bool {
	if resp == nil {
		return false
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return true
	}
	if e.Error == "api.403.unauthorized" {
		return true
	}
	// OJS manda al formulario de entrada cuando no hay sesión.
	if resp.StatusCode == http.StatusFound && strings.Contains(resp.Header.Get("Location"), "/login") {
		return true
	}
	return false
}

// pdfName deja un nombre corto con extensión .pdf.
func pdfName(name string) string {
	name = path.Base(strings.TrimSpace(name))
	name = strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			return r
		case r == '.', r == '-', r == '_':
			return r
		default:
			return '_'
		}
	}, name)
	name = strings.Trim(name, "._-")
	if name == "" {
		name = "parte"
	}
	if !strings.HasSuffix(strings.ToLower(name), ".pdf") {
		name += ".pdf"
	}
	return name
}

// Upload publica una parte como PDF y devuelve su referencia y su enlace.
func (m *Method) Upload(ctx context.Context, s *methods.Session, name string, size int64, data io.Reader) (methods.Upload, error) {
	if size > m.limit {
		return methods.Upload{}, methods.ErrTooLarge
	}
	return m.upload(ctx, s, name, size, data, m.uploadLimit)
}

// upload envía la parte. El límite de esta función permite a las pruebas
// llegar a la página con un archivo de más.
func (m *Method) upload(ctx context.Context, s *methods.Session, name string, size int64, data io.Reader, limit int64) (methods.Upload, error) {
	if size > limit {
		return methods.Upload{}, methods.ErrTooLarge
	}
	d := sessionValues(s)
	if d.base == "" || d.cookies == "" || d.envio == "" {
		return methods.Upload{}, ErrSessionExpired
	}

	content, err := io.ReadAll(io.LimitReader(data, size+1))
	if err != nil {
		return methods.Upload{}, fmt.Errorf("%w: %v", ErrUpload, err)
	}
	if int64(len(content)) != size {
		return methods.Upload{}, fmt.Errorf("%w: el contenido no mide lo que dice (%d de %d)", ErrUpload, len(content), size)
	}

	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	part, err := w.CreateFormFile("file", pdfName(name))
	if err != nil {
		return methods.Upload{}, err
	}
	if _, err := part.Write(content); err != nil {
		return methods.Upload{}, err
	}
	_ = w.WriteField("fileStage", strconv.Itoa(fileStage))
	_ = w.WriteField("genreId", strconv.Itoa(genreID))
	if err := w.Close(); err != nil {
		return methods.Upload{}, err
	}

	u := d.base + "/api/v1/submissions/" + url.PathEscape(d.envio) + "/files"
	resp, out, err := m.apiRequest(ctx, http.MethodPost, u, d, &body, w.FormDataContentType())
	if err != nil {
		return methods.Upload{}, fmt.Errorf("%w: %v", ErrUpload, err)
	}
	apiErr := decodeAPIError(out)
	if isExpired(resp, apiErr) {
		if err := m.relogin(ctx, s); err != nil {
			return methods.Upload{}, err
		}
		d = sessionValues(s)
		// El cuerpo se puede volver a leer: está en memoria.
		resp, out, err = m.apiRequest(ctx, http.MethodPost, u, d, bytes.NewReader(body.Bytes()), w.FormDataContentType())
		if err != nil {
			return methods.Upload{}, fmt.Errorf("%w: %v", ErrUpload, err)
		}
		apiErr = decodeAPIError(out)
	}

	if resp.StatusCode == http.StatusForbidden && strings.Contains(apiErr.Error, "noFileStageId") {
		// PHP tiró el formulario porque el cuerpo pasa de post_max_size.
		return methods.Upload{}, fmt.Errorf("%w: %d bytes", ErrPageTooLarge, size)
	}
	if isExpired(resp, apiErr) {
		return methods.Upload{}, ErrSessionExpired
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		detail := apiErr.Error
		if apiErr.ErrorMessage != "" {
			detail = apiErr.ErrorMessage
		}
		if detail == "" {
			detail = resp.Status
		}
		return methods.Upload{}, fmt.Errorf("%w: %s", ErrUpload, detail)
	}

	var file struct {
		ID  int64  `json:"id"`
		URL string `json:"url"`
	}
	if err := json.Unmarshal(out, &file); err != nil {
		return methods.Upload{}, fmt.Errorf("%w: respuesta dañada", ErrUpload)
	}
	if file.ID == 0 || file.URL == "" {
		return methods.Upload{}, fmt.Errorf("%w: la página no devolvió el enlace", ErrUpload)
	}
	file.URL = strings.ReplaceAll(file.URL, `\/`, `/`)
	return methods.Upload{Ref: strconv.FormatInt(file.ID, 10), URL: file.URL, Size: size}, nil
}

// Download baja la parte con la sesión de la cuenta. Si la cookie ya no
// vale, vuelve a entrar una vez y lo intenta otra vez.
func (m *Method) Download(ctx context.Context, s *methods.Session, up methods.Upload, out io.Writer) error {
	d := sessionValues(s)
	if d.cookies == "" {
		return ErrSessionExpired
	}

	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, up.URL, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Cookie", d.cookies)
		req.Header.Set("Accept", "application/pdf,application/octet-stream")
		resp, err := m.client().Do(req)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrDownload, err)
		}

		// Sin sesión, esta ruta responde 200 con un JSON de error.
		needsLogin := resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden
		if resp.StatusCode == http.StatusOK && strings.Contains(resp.Header.Get("Content-Type"), "json") {
			needsLogin = true
		}
		if needsLogin {
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if attempt > 0 {
				return ErrSessionExpired
			}
			if err := m.relogin(ctx, s); err != nil {
				return err
			}
			d = sessionValues(s)
			continue
		}
		if resp.StatusCode != http.StatusOK {
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			return fmt.Errorf("%w: %s", ErrDownload, resp.Status)
		}
		_, err = io.Copy(out, resp.Body)
		resp.Body.Close()
		if err != nil {
			return fmt.Errorf("%w: %v", ErrDownload, err)
		}
		return nil
	}
}

// findByRef lista los archivos del envío y dice si la referencia sigue.
func (m *Method) findByRef(ctx context.Context, d sessionData, ref string) (bool, error) {
	u := d.base + "/api/v1/submissions/" + url.PathEscape(d.envio) + "/files"
	resp, body, err := m.apiRequest(ctx, http.MethodGet, u, d, nil, "")
	if err != nil {
		return false, err
	}
	if resp.StatusCode != http.StatusOK {
		if isExpired(resp, decodeAPIError(body)) {
			return false, ErrSessionExpired
		}
		return false, fmt.Errorf("%w: %s", ErrDelete, resp.Status)
	}
	var out struct {
		Items []struct {
			ID int64 `json:"id"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return false, fmt.Errorf("%w: respuesta dañada", ErrDelete)
	}
	for _, it := range out.Items {
		if strconv.FormatInt(it.ID, 10) == ref {
			return true, nil
		}
	}
	return false, nil
}

// deleteOnce intenta borrar la parte una vez.
func (m *Method) deleteOnce(ctx context.Context, d sessionData, ref string) (*http.Response, []byte, error) {
	u := d.base + "/api/v1/submissions/" + url.PathEscape(d.envio) + "/files/" +
		url.PathEscape(ref) + "?stageId=" + strconv.Itoa(stageID)
	return m.apiRequest(ctx, http.MethodDelete, u, d, nil, "")
}

// Delete borra una parte. Repetir no da error.
func (m *Method) Delete(ctx context.Context, s *methods.Session, up methods.Upload) error {
	d := sessionValues(s)
	if d.base == "" || d.envio == "" {
		return ErrSessionExpired
	}
	if up.Ref == "" {
		return nil
	}

	resp, out, err := m.deleteOnce(ctx, d, up.Ref)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrDelete, err)
	}
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	if isExpired(resp, decodeAPIError(out)) {
		if err := m.relogin(ctx, s); err != nil {
			return err
		}
		d = sessionValues(s)
		resp, out, err = m.deleteOnce(ctx, d, up.Ref)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrDelete, err)
		}
		if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent {
			return nil
		}
	}

	// OJS responde 403 en un segundo borrado. Se mira la lista real.
	still, err := m.findByRef(ctx, d, up.Ref)
	if err != nil {
		if errors.Is(err, ErrSessionExpired) {
			if err := m.relogin(ctx, s); err != nil {
				return err
			}
			still, err = m.findByRef(ctx, sessionValues(s), up.Ref)
		}
		if err != nil {
			return err
		}
	}
	if still {
		detail := decodeAPIError(out).ErrorMessage
		if detail == "" {
			detail = resp.Status
		}
		return fmt.Errorf("%w: %s", ErrDelete, detail)
	}
	return nil
}

// ExportSession devuelve la dirección base y la cookie OJSSID para que el
// cliente baje las partes sin volver a entrar en la revista.
func (m *Method) ExportSession(s *methods.Session) (base, cookie string, ok bool) {
	d := sessionValues(s)
	if d.base == "" || d.cookies == "" {
		return "", "", false
	}
	return d.base, d.cookies, true
}

// Probe mide latencia y velocidad con la muestra común.
func (m *Method) Probe(ctx context.Context, s *methods.Session) (methods.Probe, error) {
	return methods.DefaultProbe(ctx, m, s)
}
