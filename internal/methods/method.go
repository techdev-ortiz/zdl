// Package methods define la interfaz de un método de partes.
//
// Un método es un módulo que sabe publicar un archivo en una página y
// devolverlo. El servidor baja el archivo de internet, lo parte y pide a los
// métodos que guarden cada parte. El cliente baja cada parte directamente de
// la página, así que el método solo tiene que dar un enlace público.
//
// Para añadir un método nuevo: escribe un paquete que cumpla Method, regístralo
// con Register y crea la cuenta desde el panel. El cliente no cambia y el
// servidor no necesita código nuevo.
package methods

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"sort"
	"sync"
	"time"
)

// Errores de la interfaz.
var (
	// ErrNotAvailable indica un método que no puede usarse ahora.
	ErrNotAvailable = errors.New("methods: not available")
	// ErrTooLarge indica una parte mayor que el límite del método.
	ErrTooLarge = errors.New("methods: part larger than the method limit")
	// ErrBadAccount indica que faltan datos de la cuenta.
	ErrBadAccount = errors.New("methods: incomplete account")
	// ErrNotFound indica que el archivo remoto ya no existe.
	ErrNotFound = errors.New("methods: remote file not found")
)

// Field describe un dato de la cuenta. El panel pinta el formulario solo.
type Field struct {
	// Key es el nombre del dato, el que recibe la cuenta.
	Key string
	// Label es el texto que ve la persona.
	Label string
	// Kind es "texto", "clave" o "url". Cambia el teclado y el tipo de campo.
	Kind string
	// Help es una ayuda corta debajo del campo.
	Help string
	// Required indica que el dato es obligatorio.
	Required bool
	// Secret indica que el valor no se muestra en el panel.
	Secret bool
}

// Account son los datos de una cuenta, ya leídos del formulario.
type Account map[string]string

// Get devuelve un dato de la cuenta, sin espacios alrededor.
func (a Account) Get(key string) string {
	return trim(a[key])
}

// Session es el estado reutilizable de una cuenta ya abierta.
// ID guarda lo que use el método (una cookie, un token, un nombre de usuario).
// Values guarda datos internos que el método quiera recordar.
type Session struct {
	ID     string
	Values map[string]string
}

// Upload es una parte publicada en una página.
type Upload struct {
	// Ref es el identificador remoto, el que hace falta para borrar.
	Ref string
	// URL es el enlace de descarga directa para el cliente.
	URL string
	// Size es el tamaño publicado, en bytes.
	Size int64
}

// Probe es el resultado de una prueba corta real del método.
type Probe struct {
	// Latency es el tiempo de una operación pequeña.
	Latency time.Duration
	// Speed es la velocidad medida en bytes por segundo.
	Speed int64
	// Bytes es el tamaño de la muestra usada.
	Bytes int64
}

// SessionExporter lo implementa un método cuyas descargas necesitan la sesión
// de la página. Devuelve la dirección base y la cabecera Cookie que el cliente
// usa para bajar cada parte. La sesión viaja cifrada dentro del plan.
type SessionExporter interface {
	// ExportSession devuelve lo necesario para bajar sin volver a entrar.
	ExportSession(s *Session) (base, cookie string, ok bool)
}

// Method es lo que cumple todo método de partes.
type Method interface {
	// Name devuelve el nombre corto y estable del método.
	Name() string
	// Description explica para qué sirve el método, en una frase.
	Description() string
	// Fields declara los datos de la cuenta.
	Fields() []Field
	// PartLimit devuelve el tamaño máximo de parte recomendado, en bytes.
	PartLimit() int64
	// MultiPart indica si acepta varias partes en una misma subida.
	MultiPart() bool
	// Login abre la sesión con las credenciales guardadas.
	Login(ctx context.Context, account Account) (*Session, error)
	// Check comprueba que la sesión sigue viva.
	Check(ctx context.Context, session *Session) error
	// Upload publica una parte y devuelve su enlace de descarga.
	Upload(ctx context.Context, session *Session, name string, size int64, data io.Reader) (Upload, error)
	// Download baja una parte publicada.
	Download(ctx context.Context, session *Session, up Upload, w io.Writer) error
	// Delete borra una parte publicada. Debe poder llamarse dos veces.
	Delete(ctx context.Context, session *Session, up Upload) error
	// Probe mide latencia y velocidad con una prueba corta real.
	Probe(ctx context.Context, session *Session) (Probe, error)
}

// Factory crea una instancia vacía del método.
type Factory func() Method

// Descriptor es lo que el panel necesita saber de un método para pintarlo.
type Descriptor struct {
	Name        string
	Description string
	Fields      []Field
	PartLimit   int64
	MultiPart   bool
}

// Registry guarda los métodos conocidos por el servidor.
type Registry struct {
	mu        sync.RWMutex
	order     []string
	factories map[string]Factory
}

// NewRegistry crea un registro vacío.
func NewRegistry() *Registry {
	return &Registry{factories: make(map[string]Factory)}
}

// Register añade un método al registro.
func (r *Registry) Register(f Factory) error {
	if f == nil {
		return errors.New("methods: nil factory")
	}
	name := f().Name()
	if name == "" {
		return errors.New("methods: empty method name")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.factories[name]; ok {
		return fmt.Errorf("methods: method %q already registered", name)
	}
	r.factories[name] = f
	r.order = append(r.order, name)
	sort.Strings(r.order)
	return nil
}

// New crea una instancia del método con ese nombre.
func (r *Registry) New(name string) (Method, bool) {
	r.mu.RLock()
	f, ok := r.factories[name]
	r.mu.RUnlock()
	if !ok {
		return nil, false
	}
	return f(), true
}

// Names devuelve los nombres registrados, en orden.
func (r *Registry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, len(r.order))
	copy(out, r.order)
	return out
}

// Descriptors devuelve la descripción de todos los métodos registrados.
func (r *Registry) Descriptors() []Descriptor {
	r.mu.RLock()
	names := make([]string, len(r.order))
	copy(names, r.order)
	r.mu.RUnlock()

	out := make([]Descriptor, 0, len(names))
	for _, n := range names {
		m, ok := r.New(n)
		if !ok {
			continue
		}
		out = append(out, Descriptor{
			Name:        m.Name(),
			Description: m.Description(),
			Fields:      m.Fields(),
			PartLimit:   m.PartLimit(),
			MultiPart:   m.MultiPart(),
		})
	}
	return out
}

// Len devuelve cuántos métodos hay registrados.
func (r *Registry) Len() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.factories)
}

// Has indica si el método está registrado.
func (r *Registry) Has(name string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.factories[name]
	return ok
}

// ProbeSize es el tamaño de la muestra de una prueba de velocidad.
const ProbeSize = 256 << 10

// DefaultProbe mide latencia y velocidad subiendo una muestra, bajándola y
// borrándola. Un método nuevo puede usarlo tal cual desde su Probe.
func DefaultProbe(ctx context.Context, m Method, session *Session) (Probe, error) {
	data := make([]byte, ProbeSize)
	for i := range data {
		data[i] = byte(i * 7)
	}
	sum := sha256.Sum256(data)

	start := time.Now()
	up, err := m.Upload(ctx, session, "zdl-prueba.bin", int64(len(data)), bytesReader(data))
	if err != nil {
		return Probe{}, err
	}
	latency := time.Since(start)

	var buf writerBuffer
	if err := m.Download(ctx, session, up, &buf); err != nil {
		_ = m.Delete(ctx, session, up)
		return Probe{}, err
	}
	elapsed := time.Since(start)
	got := sha256.Sum256(buf.b)
	_ = m.Delete(ctx, session, up)

	if hex.EncodeToString(got[:]) != hex.EncodeToString(sum[:]) {
		return Probe{}, errors.New("methods: probe data mismatch")
	}
	if elapsed <= 0 {
		elapsed = time.Millisecond
	}
	speed := int64(float64(len(data)*2) / elapsed.Seconds())
	return Probe{Latency: latency, Speed: speed, Bytes: int64(len(data))}, nil
}
