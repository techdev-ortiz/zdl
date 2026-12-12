// Package testserver levanta un servidor HTTP de archivos de prueba, con
// login, subida, descarga y borrado. Sirve para las pruebas del recorrido
// completo y para probar el método de referencia sin internet.
package testserver

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
)

// Server es un servidor de archivos en memoria.
type Server struct {
	srv  *httptest.Server
	user string
	pass string

	mu      sync.Mutex
	token   string
	files   map[string][]byte
	uploads int
	failAt  int
	deletes int
}

// New crea el servidor sin escucharlo todavía.
func New(user, pass string) *Server {
	s := &Server{user: user, pass: pass, files: make(map[string][]byte)}
	s.token = randomToken()
	return s
}

// Start levanta el servidor con ese usuario y esa clave.
func Start(user, pass string) *Server {
	s := New(user, pass)
	s.srv = httptest.NewServer(s.Handler())
	return s
}

// Handler devuelve el manejador HTTP del servidor de archivos.
func (s *Server) Handler() http.Handler { return s.handler() }

// URL devuelve la dirección base del servidor.
func (s *Server) URL() string { return s.srv.URL }

// Close apaga el servidor.
func (s *Server) Close() { s.srv.Close() }

// FailAfter hace que el servidor rechace las subidas a partir de la número n.
// Sirve para simular un método que cae a mitad de un trabajo.
func (s *Server) FailAfter(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failAt = n
}

// Uploads devuelve cuántas subidas buenas recibió.
func (s *Server) Uploads() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.uploads
}

// Files devuelve cuántos archivos guarda ahora.
func (s *Server) Files() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.files)
}

// DropFiles borra algunos archivos para simular partes perdidas.
func (s *Server) DropFiles(n int) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	dropped := 0
	for ref := range s.files {
		if dropped >= n {
			break
		}
		delete(s.files, ref)
		dropped++
	}
	return dropped
}

// Deletes devuelve cuántos borrados recibió.
func (s *Server) Deletes() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deletes
}

func randomToken() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Server) auth(r *http.Request) bool {
	h := r.Header.Get("Autorizacion")
	return strings.TrimSpace(strings.TrimPrefix(h, "Bearer ")) == s.token && s.token != ""
}

func (s *Server) handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("POST /sesion", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Usuario string `json:"usuario"`
			Clave   string `json:"clave"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, "json", http.StatusBadRequest)
			return
		}
		if in.Usuario != s.user || in.Clave != s.pass {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		writeJSON(w, map[string]string{"token": s.token})
	})

	mux.HandleFunc("GET /sesion", func(w http.ResponseWriter, r *http.Request) {
		if !s.auth(r) {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		writeJSON(w, map[string]string{"estado": "ok"})
	})

	mux.HandleFunc("POST /archivo", func(w http.ResponseWriter, r *http.Request) {
		if !s.auth(r) {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		s.mu.Lock()
		limit := s.failAt
		s.mu.Unlock()
		if limit > 0 && s.Uploads() >= limit {
			http.Error(w, "caído", http.StatusInternalServerError)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "lectura", http.StatusBadRequest)
			return
		}
		ref := randomToken()
		s.mu.Lock()
		s.files[ref] = body
		s.uploads++
		s.mu.Unlock()

		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		if forwarded := r.Header.Get("X-Forwarded-Proto"); forwarded != "" {
			scheme = forwarded
		}
		writeJSON(w, map[string]string{
			"ref": ref,
			"url": scheme + "://" + r.Host + "/descarga/" + ref,
		})
	})

	mux.HandleFunc("GET /descarga/{ref}", func(w http.ResponseWriter, r *http.Request) {
		ref := r.PathValue("ref")
		s.mu.Lock()
		body, ok := s.files[ref]
		s.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(body)
	})

	mux.HandleFunc("DELETE /archivo/{ref}", func(w http.ResponseWriter, r *http.Request) {
		if !s.auth(r) {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		ref := r.PathValue("ref")
		s.mu.Lock()
		delete(s.files, ref)
		s.deletes++
		s.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})

	return mux
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
