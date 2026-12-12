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

type sessionState struct {
	crypto    *crypto.Session
	license   string
	lastSeen  time.Time
	responses map[uint64]cachedReply
	order     []uint64
}

type cachedReply struct {
	kind    byte
	payload []byte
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
}

// New crea el servidor con su base de datos y su clave fija.
func New(cfg Config, st *store.Store) (*Server, error) {
	key, err := crypto.LoadOrCreateServerKey(cfg.KeyPath)
	if err != nil {
		return nil, err
	}
	registry := methods.NewRegistry()
	if cfg.Methods {
		registry.Add(methods.NewLocal(8 << 20))
	}
	s := &Server{
		cfg:      cfg,
		store:    st,
		key:      key,
		version:  version.Version,
		methods:  registry,
		sessions: make(map[string]*sessionState),
	}
	return s, nil
}

// Store devuelve el almacén.
func (s *Server) Store() *store.Store { return s.store }

// PublicKey devuelve la clave pública fija del servidor.
func (s *Server) PublicKey() []byte { return s.key.Public() }

// Methods devuelve el registro de métodos.
func (s *Server) Methods() *methods.Registry { return s.methods }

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
		crypto:    sess,
		lastSeen:  time.Now(),
		responses: make(map[uint64]cachedReply),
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

	// Reintento: el cliente repite el id de mensaje. Se responde lo mismo.
	if reply, ok := st.responses[msg.MsgID]; ok {
		return st.crypto.Seal(reply.kind, msg.MsgID, reply.payload)
	}

	kind, payload, err := s.dispatch(ctx, st, msg)
	if err != nil {
		return nil, err
	}
	if len(payload) > protocol.MaxPayload {
		return nil, protocol.ErrOversize
	}

	st.responses[msg.MsgID] = cachedReply{kind: kind, payload: payload}
	st.order = append(st.order, msg.MsgID)
	for len(st.order) > 64 {
		delete(st.responses, st.order[0])
		st.order = st.order[1:]
	}

	return st.crypto.Seal(kind, msg.MsgID, payload)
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
		_ = s.store.AddEvent(0, "acceso_rechazado", g.Fingerprint+": "+message)
		body, encErr := protocol.EncodeError(protocol.Error{Code: uint8(code), Message: message})
		if encErr != nil {
			return 0, nil, encErr
		}
		return byte(protocol.KindError), body, nil
	}

	st.license = lic.Key
	_ = s.store.AddEvent(lic.ID, "saludo", g.ClientVersion)

	count := s.methods.Len()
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
		}
	}
}

// Run abre la base, arranca el canal DNS y espera hasta que se cancele el contexto.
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
	log.Printf("zdl-server %s", srv.version)
	log.Printf("canal DNS en %s (dominio %s)", cfg.DNSAddr, cfg.Domain)
	log.Printf("clave pública del servidor: %x", srv.PublicKey())
	log.Printf("métodos configurados: %d", srv.methods.Len())

	return transport.ServeUDP(ctx, cfg.DNSAddr, cfg.Domain, srv.Handler())
}
