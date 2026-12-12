// Package server implementa el servidor de control de zdl.
// Recibe consultas DNS cifradas, comprueba la licencia y responde el estado.
package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/techdev-ortiz/zdl/internal/crypto"
	"github.com/techdev-ortiz/zdl/internal/methods"
	"github.com/techdev-ortiz/zdl/internal/methods/httpfile"
	"github.com/techdev-ortiz/zdl/internal/methods/revenfermeria"
	"github.com/techdev-ortiz/zdl/internal/protocol"
	"github.com/techdev-ortiz/zdl/internal/store"
	"github.com/techdev-ortiz/zdl/internal/transport"
	"github.com/techdev-ortiz/zdl/internal/version"
)

// Errores del servidor.
var (
	// ErrNoSession indica un marco de una sesión desconocida.
	ErrNoSession = errors.New("server: unknown session")
	// ErrBadMessage indica un mensaje inválido.
	ErrBadMessage = errors.New("server: bad message")
)

// sessionTTL es el tiempo que se guarda una sesión sin usarla.
const sessionTTL = 30 * time.Minute

// maxResults es el número de respuestas completas que se guardan por sesión.
const maxResults = 16

type storedResult struct {
	kind  protocol.Kind
	frags []protocol.Fragment
}

type sessionState struct {
	crypto   *crypto.Session
	license  string
	jobUID   string
	lastSeen time.Time
	asm      *protocol.Assembler

	mu      sync.Mutex
	results map[uint64]*storedResult
	order   []uint64
}

func (st *sessionState) storeResult(msgID uint64, kind protocol.Kind, frags []protocol.Fragment) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.results[msgID] = &storedResult{kind: kind, frags: frags}
	st.order = append(st.order, msgID)
	for len(st.order) > maxResults {
		delete(st.results, st.order[0])
		st.order = st.order[1:]
	}
}

func (st *sessionState) result(msgID uint64) *storedResult {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.results[msgID]
}

// Server es el servidor de control.
type Server struct {
	cfg     Config
	store   *store.Store
	key     *crypto.ServerKey
	version string
	methods *methods.Registry

	mu       sync.Mutex
	sessions map[string]*sessionState

	runMu sync.Mutex
	runs  map[string]*jobRun

	// sesiones de métodos para que el cliente baje las partes directo
	sessMu    sync.Mutex
	sessCache map[int64]methodSession

	// panel
	mailer Mailer
	now    func() time.Time
}

// New crea el servidor con su base de datos y su clave fija.
func New(cfg Config, st *store.Store) (*Server, error) {
	key, err := crypto.LoadOrCreateServerKey(cfg.KeyPath)
	if err != nil {
		return nil, err
	}
	registry := methods.NewRegistry()
	if err := registry.Register(func() methods.Method { return httpfile.New() }); err != nil {
		return nil, err
	}
	if err := registry.Register(func() methods.Method { return revenfermeria.New() }); err != nil {
		return nil, err
	}
	if cfg.Methods {
		if err := registry.Register(func() methods.Method { return methods.NewLocal(8 << 20) }); err != nil {
			return nil, err
		}
	}
	s := &Server{
		cfg:       cfg,
		store:     st,
		key:       key,
		version:   version.Version,
		methods:   registry,
		sessions:  make(map[string]*sessionState),
		runs:      make(map[string]*jobRun),
		sessCache: make(map[int64]methodSession),
		mailer:    NewMailer(cfg),
		now:       time.Now,
	}
	if cfg.Methods {
		s.ensureLocalAccount()
	}
	return s, nil
}

// Store devuelve el almacén.
func (s *Server) Store() *store.Store { return s.store }

// ensureLocalAccount deja el método local listo para desarrollo y pruebas.
func (s *Server) ensureLocalAccount() {
	accounts, err := s.store.Accounts()
	if err == nil {
		for _, a := range accounts {
			if a.Method == "local" {
				return
			}
		}
	}
	_, _ = s.store.SaveAccount(store.Account{
		Method:    "local",
		Label:     "prueba",
		PartLimit: 8 << 20,
		Enabled:   true,
		State:     "verde",
		Weight:    1,
	})
}

// PublicKey devuelve la clave pública fija del servidor.
func (s *Server) PublicKey() []byte { return s.key.Public() }

// Methods devuelve el registro de métodos.
func (s *Server) Methods() *methods.Registry { return s.methods }

// SetMailer cambia el enviador de correo. Sirve para las pruebas.
func (s *Server) SetMailer(m Mailer) { s.mailer = m }

// Handler devuelve el manejador de consultas del canal de control.
func (s *Server) Handler() transport.Handler {
	return s.Handle
}

// Handle procesa una consulta cruda del transporte.
func (s *Server) Handle(ctx context.Context, req []byte) ([]byte, error) {
	if len(req) == 0 {
		return nil, ErrBadMessage
	}
	s.cleanup()

	switch req[0] {
	case 0x01: // apertura de sesión
		return s.handleHandshake(req)
	case 0x02: // marco de sesión
		return s.handleFrame(ctx, req)
	}
	if string(req) == protocol.BootstrapRequest {
		return s.key.Public(), nil
	}
	return nil, ErrBadMessage
}

func (s *Server) handleHandshake(req []byte) ([]byte, error) {
	res, ack, err := s.key.Accept(req, s.version)
	if err != nil {
		return nil, err
	}
	sess, err := crypto.NewServerSession(res.SessionID, res.Keys)
	if err != nil {
		return nil, err
	}
	st := &sessionState{
		crypto:   sess,
		lastSeen: time.Now(),
		asm:      protocol.NewAssembler(),
		results:  make(map[uint64]*storedResult),
	}
	s.mu.Lock()
	s.sessions[string(res.SessionID)] = st
	s.mu.Unlock()
	return ack, nil
}

func (s *Server) handleFrame(ctx context.Context, req []byte) ([]byte, error) {
	if len(req) < 9 {
		return nil, ErrBadMessage
	}
	id := string(req[1:9])

	s.mu.Lock()
	st, ok := s.sessions[id]
	s.mu.Unlock()
	if !ok {
		return nil, ErrNoSession
	}

	msg, err := st.crypto.Open(req)
	if err != nil {
		return nil, err
	}

	st.lastSeen = time.Now()

	switch protocol.Kind(msg.Kind) {
	case protocol.KindChunk:
		return s.handleChunk(ctx, st, msg)
	case protocol.KindResultReq:
		return s.handleResultReq(st, msg)
	case protocol.KindGreeting, protocol.KindPing:
		// Compatibilidad: mensajes pequeños sin trocear.
		return s.replyDirect(ctx, st, msg)
	}
	return s.errorReply(st, msg.MsgID, protocol.ErrCodeBadRequest, "mensaje no soportado")
}

func (s *Server) handleChunk(ctx context.Context, st *sessionState, msg crypto.Message) ([]byte, error) {
	f, err := protocol.DecodeFragment(msg.Payload)
	if err != nil {
		return s.errorReply(st, msg.MsgID, protocol.ErrCodeBadRequest, "trozo inválido")
	}

	// Mensaje ya procesado: se devuelve otra vez el primer trozo del resultado.
	if res := st.result(msg.MsgID); res != nil {
		return s.resultFragment(st, msg.MsgID, res, 0)
	}

	done, kind, payload, err := st.asm.Add(msg.MsgID, f)
	if err != nil {
		return s.errorReply(st, msg.MsgID, protocol.ErrCodeBadRequest, "error al juntar los trozos")
	}
	if !done {
		ack, err := st.crypto.Seal(uint8(protocol.KindChunkAck), msg.MsgID, protocol.EncodeAck(f.Index, false))
		if err != nil {
			return nil, err
		}
		return ack, nil
	}

	respKind, respPayload, err := s.dispatch(ctx, st, crypto.Message{
		Kind:    byte(kind),
		MsgID:   msg.MsgID,
		Payload: payload,
	})
	if err != nil {
		return nil, err
	}

	frags, err := protocol.SplitMessage(protocol.Kind(respKind), respPayload)
	if err != nil {
		return s.errorReply(st, msg.MsgID, protocol.ErrCodeBadRequest, "respuesta demasiado grande")
	}
	st.storeResult(msg.MsgID, protocol.Kind(respKind), frags)
	return s.resultFragment(st, msg.MsgID, &storedResult{kind: protocol.Kind(respKind), frags: frags}, 0)
}

func (s *Server) handleResultReq(st *sessionState, msg crypto.Message) ([]byte, error) {
	res := st.result(msg.MsgID)
	if res == nil {
		return s.errorReply(st, msg.MsgID, protocol.ErrCodeBadRequest, "respuesta no disponible")
	}
	index, err := protocol.DecodeResultReq(msg.Payload)
	if err != nil || int(index) >= len(res.frags) {
		return s.errorReply(st, msg.MsgID, protocol.ErrCodeBadRequest, "trozo de respuesta inválido")
	}
	return s.resultFragment(st, msg.MsgID, res, int(index))
}

func (s *Server) resultFragment(st *sessionState, msgID uint64, res *storedResult, index int) ([]byte, error) {
	body, err := res.frags[index].Encode()
	if err != nil {
		return nil, err
	}
	return st.crypto.Seal(uint8(protocol.KindResultChunk), msgID, body)
}

func (s *Server) replyDirect(ctx context.Context, st *sessionState, msg crypto.Message) ([]byte, error) {
	kind, payload, err := s.dispatch(ctx, st, msg)
	if err != nil {
		return nil, err
	}
	return st.crypto.Seal(kind, msg.MsgID, payload)
}

func (s *Server) errorReply(st *sessionState, msgID uint64, code uint8, message string) ([]byte, error) {
	body, err := protocol.EncodeError(protocol.Error{Code: code, Message: message})
	if err != nil {
		return nil, err
	}
	return st.crypto.Seal(uint8(protocol.KindError), msgID, body)
}

func (s *Server) dispatch(ctx context.Context, st *sessionState, msg crypto.Message) (byte, []byte, error) {
	switch protocol.Kind(msg.Kind) {
	case protocol.KindGreeting:
		return s.handleGreeting(ctx, st, msg.Payload)
	case protocol.KindPing:
		pong, err := protocol.EncodePing(uint64(time.Now().UnixMilli()))
		if err != nil {
			return 0, nil, err
		}
		return byte(protocol.KindPong), pong, nil
	case protocol.KindEcho:
		// Mensaje de prueba para medidas: devuelve el contenido tal cual.
		return byte(protocol.KindEcho), msg.Payload, nil
	case protocol.KindJobStart:
		return s.handleJobStart(ctx, st, msg.Payload)
	case protocol.KindJobReport, protocol.KindJobDone:
		return s.handleJobReport(ctx, msg.Payload)
	case protocol.KindJobCancel:
		return s.handleJobCancelMsg(ctx, msg.Payload)
	case protocol.KindJobSession:
		return s.handleJobSession(ctx, st, msg.Payload)
	default:
		body, err := protocol.EncodeError(protocol.Error{Code: protocol.ErrCodeBadRequest, Message: "mensaje no soportado"})
		if err != nil {
			return 0, nil, err
		}
		return byte(protocol.KindError), body, nil
	}
}

func (s *Server) handleGreeting(ctx context.Context, st *sessionState, payload []byte) (byte, []byte, error) {
	g, err := protocol.DecodeGreeting(payload)
	if err != nil {
		return 0, nil, err
	}
	ip := transport.PeerFromContext(ctx)
	lic, err := s.store.Authorize(g.License, g.Fingerprint)
	if err != nil {
		code := protocol.ErrCodeUnauthorized
		message := "licencia no autorizada"
		switch {
		case errors.Is(err, store.ErrRevoked):
			message = "licencia revocada"
		case errors.Is(err, store.ErrDeviceInUse):
			message = "licencia atada a otro equipo"
		case errors.Is(err, store.ErrNotFound):
			message = "licencia desconocida"
		}
		_ = s.store.AddEventIP(0, "acceso_rechazado", message, "licencia "+g.License, ip)
		body, encErr := protocol.EncodeError(protocol.Error{Code: uint8(code), Message: message})
		if encErr != nil {
			return 0, nil, encErr
		}
		return byte(protocol.KindError), body, nil
	}

	st.license = lic.Key
	_ = s.store.AddEventIP(lic.ID, "saludo", "cliente "+g.ClientVersion, g.Fingerprint, ip)

	count := s.enabledAccounts()
	message := "sesión abierta"
	if count == 0 {
		message = "sin métodos configurados"
	}
	body, err := protocol.EncodeGreetingAck(protocol.GreetingAck{
		ServerVersion: s.version,
		Authorized:    true,
		Methods:       count,
		Message:       message,
	})
	if err != nil {
		return 0, nil, err
	}
	return byte(protocol.KindGreetingAck), body, nil
}

func (s *Server) cleanup() {
	cut := time.Now().Add(-sessionTTL)
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, st := range s.sessions {
		if st.lastSeen.Before(cut) {
			delete(s.sessions, id)
			continue
		}
		st.asm.Cleanup()
	}
}

// Run abre la base, arranca el panel HTTP y el canal DNS.
func Run(ctx context.Context, cfg Config) error {
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		return fmt.Errorf("abrir base: %w", err)
	}
	defer st.Close()

	srv, err := New(cfg, st)
	if err != nil {
		return err
	}
	if err := srv.PreparePanel(); err != nil {
		return err
	}

	log.Printf("zdl-server %s", srv.version)
	log.Printf("canal DNS en %s (dominio %s)", cfg.DNSAddr, cfg.Domain)
	log.Printf("clave pública del servidor: %x", srv.PublicKey())
	log.Printf("huella de la clave: %s", crypto.KeyFingerprint(srv.PublicKey()))
	log.Printf("métodos configurados: %d", srv.methods.Len())

	if cfg.HTTPAddr != "" {
		go func() {
			log.Printf("panel HTTP en %s", cfg.HTTPAddr)
			if err := srv.ServeHTTP(ctx, cfg.HTTPAddr); err != nil && ctx.Err() == nil {
				log.Printf("panel HTTP detenido: %v", err)
			}
		}()
	}

	go srv.runJanitor(ctx)
	return transport.ServeUDP(ctx, cfg.DNSAddr, cfg.Domain, srv.Handler())
}
