# Plantilla para un método nuevo

Copia este archivo en `internal/methods/<nombre>.go`, cambia lo que está entre
`<>` y regístralo en `internal/server/server.go`. Lee antes
`docs/methods/README.md`.

```go
// Package <nombre> publica partes en <página>.
package <nombre>

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/techdev-ortiz/zdl/internal/methods"
)

// Method publica partes en <página>.
type Method struct {
	limit int64
}

// New crea el método.
func New() *Method {
	return &Method{limit: 2 << 20}
}

// Name devuelve el nombre corto y estable.
func (m *Method) Name() string { return "<nombre>" }

// Description explica el método en una frase.
func (m *Method) Description() string {
	return "<qué hace la página y para qué sirve el método>"
}

// Fields declara los datos de la cuenta.
func (m *Method) Fields() []methods.Field {
	return []methods.Field{
		{Key: "url", Label: "Dirección", Kind: "url", Help: "<ayuda>", Required: true},
		{Key: "usuario", Label: "Usuario", Kind: "texto", Required: true},
		{Key: "clave", Label: "Clave", Kind: "clave", Required: true, Secret: true},
	}
}

// PartLimit devuelve el tamaño máximo de parte.
func (m *Method) PartLimit() int64 { return m.limit }

// MultiPart indica si sube varias partes en una petición.
func (m *Method) MultiPart() bool { return false }

func client() *http.Client { return &http.Client{Timeout: 60 * time.Second} }

func base(s *methods.Session) string {
	if s == nil {
		return ""
	}
	return s.Values["url"]
}

// Login abre la sesión con los datos de la cuenta.
func (m *Method) Login(ctx context.Context, account methods.Account) (*methods.Session, error) {
	addr := strings.TrimRight(account.Get("url"), "/")
	if addr == "" || account.Get("usuario") == "" || account.Get("clave") == "" {
		return nil, methods.ErrBadAccount
	}
	// TODO: pedir el token a la página.
	token := "<token>"
	if token == "" {
		return nil, errors.New("<no se pudo entrar>")
	}
	return &methods.Session{ID: token, Values: map[string]string{"url": addr}}, nil
}

// Check comprueba que la sesión sigue viva.
func (m *Method) Check(ctx context.Context, s *methods.Session) error {
	if s == nil || s.ID == "" {
		return methods.ErrNotAvailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base(s)+"/<ruta-de-estado>", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Autorizacion", "Bearer "+s.ID)
	resp, err := client().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusOK {
		return methods.ErrNotAvailable
	}
	return nil
}

// Upload publica una parte y devuelve su referencia y su enlace.
func (m *Method) Upload(ctx context.Context, s *methods.Session, name string, size int64, data io.Reader) (methods.Upload, error) {
	if size > m.limit {
		return methods.Upload{}, methods.ErrTooLarge
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base(s)+"/<ruta-de-subida>?nombre="+name, data)
	if err != nil {
		return methods.Upload{}, err
	}
	req.ContentLength = size
	req.Header.Set("Autorizacion", "Bearer "+s.ID)
	resp, err := client().Do(req)
	if err != nil {
		return methods.Upload{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return methods.Upload{}, fmt.Errorf("<subida>: %s", resp.Status)
	}
	// TODO: leer la respuesta y sacar ref y url.
	return methods.Upload{Ref: "<ref>", URL: "<url>", Size: size}, nil
}

// Download baja una parte publicada.
func (m *Method) Download(ctx context.Context, s *methods.Session, up methods.Upload, w io.Writer) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, up.URL, nil)
	if err != nil {
		return err
	}
	resp, err := client().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return methods.ErrNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("<descarga>: %s", resp.Status)
	}
	_, err = io.Copy(w, resp.Body)
	return err
}

// Delete borra una parte publicada. Repetir no da error.
func (m *Method) Delete(ctx context.Context, s *methods.Session, up methods.Upload) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, base(s)+"/<ruta-de-borrado>/"+up.Ref, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Autorizacion", "Bearer "+s.ID)
	resp, err := client().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusOK {
		return nil
	}
	return fmt.Errorf("<borrado>: %s", resp.Status)
}

// Probe mide latencia y velocidad con una muestra real.
func (m *Method) Probe(ctx context.Context, s *methods.Session) (methods.Probe, error) {
	return methods.DefaultProbe(ctx, m, s)
}
```

## Registro

En `internal/server/server.go`, dentro de `New`:

```go
if err := registry.Register(func() methods.Method { return <nombre>.New() }); err != nil {
	return nil, err
}
```

No olvides el `import` del paquete nuevo.

## Lista de comprobación

- [ ] `go build ./...` pasa.
- [ ] `go test ./...` pasa.
- [ ] La cuenta se crea desde el panel y queda en verde.
- [ ] «Probar ahora» da latencia y velocidad.
- [ ] Una descarga real termina y borra sus partes.
- [ ] Borrar dos veces la misma parte no falla.
- [ ] `PartLimit` es el que aguanta la página de verdad.
