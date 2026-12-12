package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// ServeHTTP arranca el panel en una dirección y se apaga con el contexto.
func (s *Server) ServeHTTP(ctx context.Context, addr string) error {
	srv := &http.Server{
		Addr:              addr,
		Handler:           s.HTTPHandler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		_ = srv.Shutdown(context.Background())
	}()
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

// HTTPHandler devuelve el manejador completo del panel.
func (s *Server) HTTPHandler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("POST /api/login", s.handleLogin)
	mux.HandleFunc("POST /api/login/codigo", s.handleLoginCode)
	mux.HandleFunc("GET /api/sesion", s.handleSession)
	mux.HandleFunc("POST /api/logout", s.requireSession(s.handleLogout))

	mux.HandleFunc("GET /api/resumen", s.requireSession(s.handleResumen))
	mux.HandleFunc("GET /api/licencias", s.requireSession(s.handleLicenses))
	mux.HandleFunc("POST /api/licencias", s.requireSession(s.handleLicenseCreate))
	mux.HandleFunc("GET /api/licencias/{id}", s.requireSession(s.handleLicenseDetail))
	mux.HandleFunc("PATCH /api/licencias/{id}", s.requireSession(s.handleLicenseUpdate))
	mux.HandleFunc("GET /api/metodos", s.requireSession(s.handleAccounts))
	mux.HandleFunc("POST /api/metodos", s.requireSession(s.handleAccountCreate))
	mux.HandleFunc("GET /api/metodos/tipos", s.requireSession(s.handleMethodTypes))
	mux.HandleFunc("GET /api/metodos/{id}", s.requireSession(s.handleAccountUsage))
	mux.HandleFunc("PATCH /api/metodos/{id}", s.requireSession(s.handleAccountUpdate))
	mux.HandleFunc("DELETE /api/metodos/{id}", s.requireSession(s.handleAccountDelete))
	mux.HandleFunc("POST /api/metodos/{id}/estado", s.requireSession(s.handleMethodState))
	mux.HandleFunc("POST /api/metodos/{id}/probar", s.requireSession(s.handleAccountProbe))
	mux.HandleFunc("GET /api/descargas", s.requireSession(s.handleJobs))
	mux.HandleFunc("GET /api/descargas/{id}", s.requireSession(s.handleJobDetail))
	mux.HandleFunc("POST /api/descargas/{id}/cancelar", s.requireSession(s.handleJobCancel))
	mux.HandleFunc("GET /api/registro", s.requireSession(s.handleEvents))
	mux.HandleFunc("GET /api/ajustes", s.requireSession(s.handleSettings))
	mux.HandleFunc("PUT /api/ajustes", s.requireSession(s.handleSettingsSave))

	// Instaladores: se sirven con su tipo, sin sesión y sin caché.
	mux.HandleFunc("GET /install.sh", s.handleInstaller("install.sh"))
	mux.HandleFunc("GET /install.ps1", s.handleInstaller("install.ps1"))

	mux.HandleFunc("/", s.handleStatic)

	return mux
}

func (s *Server) requireSession(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		email, ok := s.sessionEmail(r)
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "necesitas iniciar sesión"})
			return
		}
		ctx := context.WithValue(r.Context(), emailKey{}, email)
		next(w, r.WithContext(ctx))
	}
}

// handleInstaller sirve un instalador desde la carpeta del panel.
func (s *Server) handleInstaller(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		dir := s.cfg.WebDir
		if dir == "" {
			dir = "web"
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			http.Error(w, "instalador no disponible", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(data)
	}
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	dir := s.cfg.WebDir
	if dir == "" {
		dir = "web"
	}
	path := filepath.Join(dir, filepath.Clean("/"+r.URL.Path))
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		http.ServeFile(w, r, path)
		return
	}
	index := filepath.Join(dir, "index.html")
	if _, err := os.Stat(index); err != nil {
		http.Error(w, "el panel no está instalado", http.StatusNotFound)
		return
	}
	http.ServeFile(w, r, index)
}

type loginBody struct {
	Email  string `json:"email"`
	Codigo string `json:"codigo"`
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var body loginBody
	if err := readJSON(r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "petición no válida"})
		return
	}
	if err := s.requestCode(body.Email); err != nil {
		status := http.StatusBadRequest
		if err == errTooManySends {
			status = http.StatusTooManyRequests
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"estado": "código enviado"})
}

func (s *Server) handleLoginCode(w http.ResponseWriter, r *http.Request) {
	var body loginBody
	if err := readJSON(r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "petición no válida"})
		return
	}
	token, err := s.verifyCode(body.Email, body.Codigo)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
		return
	}
	setSessionCookie(w, r, token)
	writeJSON(w, http.StatusOK, map[string]string{"estado": "dentro", "email": strings.ToLower(strings.TrimSpace(body.Email))})
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	email, ok := s.sessionEmail(r)
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{"autenticado": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"autenticado": true, "email": email})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(SessionCookie); err == nil {
		_ = s.store.DeleteSession(hashToken(c.Value))
	}
	clearSessionCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]string{"estado": "fuera"})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func readJSON(r *http.Request, v any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func pathID(r *http.Request) (int64, error) {
	return strconv.ParseInt(r.PathValue("id"), 10, 64)
}
