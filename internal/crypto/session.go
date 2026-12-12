package crypto

import (
	"crypto/cipher"
	"encoding/binary"
	"errors"
	"sync"

	"golang.org/x/crypto/chacha20poly1305"
)

// Message es un mensaje ya descifrado.
type Message struct {
	Version byte
	Kind    byte
	MsgID   uint64
	Seq     uint64
	Payload []byte
}

// Session es un canal cifrado y autenticado entre cliente y servidor.
// Cada dirección tiene su propia clave, así el mismo contador no se repite.
type Session struct {
	id   [8]byte
	send cipher.AEAD
	recv cipher.AEAD

	mu      sync.Mutex
	sendSeq uint64
	recvSeq uint64
}

// NewClientSession crea la mitad cliente de una sesión.
func NewClientSession(id []byte, keys SessionKeys) (*Session, error) {
	return newSession(id, keys.C2S, keys.S2C)
}

// NewServerSession crea la mitad servidor de una sesión.
func NewServerSession(id []byte, keys SessionKeys) (*Session, error) {
	return newSession(id, keys.S2C, keys.C2S)
}

func newSession(id, sendKey, recvKey []byte) (*Session, error) {
	if len(id) != 8 {
		return nil, errors.New("crypto: session id must be 8 bytes")
	}
	send, err := chacha20poly1305.NewX(sendKey)
	if err != nil {
		return nil, err
	}
	recv, err := chacha20poly1305.NewX(recvKey)
	if err != nil {
		return nil, err
	}
	s := &Session{send: send, recv: recv}
	copy(s.id[:], id)
	return s, nil
}

// ID devuelve el identificador de la sesión.
func (s *Session) ID() []byte {
	id := s.id
	return id[:]
}

// Seal cifra un mensaje y devuelve el marco listo para el cable.
func (s *Session) Seal(kind byte, msgID uint64, payload []byte) ([]byte, error) {
	if len(payload) > MaxPayload {
		return nil, ErrTooLarge
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	s.sendSeq++
	seq := s.sendSeq

	plain := make([]byte, frameHeaderSize+len(payload))
	plain[0] = protocolVersion
	plain[1] = kind
	binary.BigEndian.PutUint64(plain[2:10], msgID)
	binary.BigEndian.PutUint16(plain[10:12], uint16(len(payload)))
	copy(plain[frameHeaderSize:], payload)

	wire := make([]byte, 1+8+8, clearFrameSize+len(plain)+TagSize)
	wire[0] = prefixFrame
	copy(wire[1:9], s.id[:])
	binary.BigEndian.PutUint64(wire[9:17], seq)

	ct := s.send.Seal(wire, s.nonce(seq), plain, wire[:clearFrameSize])
	return ct, nil
}

// Open descifra y comprueba un marco recibido.
func (s *Session) Open(wire []byte) (Message, error) {
	var msg Message
	if len(wire) < clearFrameSize+frameHeaderSize+TagSize {
		return msg, ErrDecrypt
	}
	if wire[0] != prefixFrame {
		return msg, ErrDecrypt
	}
	var id [8]byte
	copy(id[:], wire[1:9])
	if id != s.id {
		return msg, ErrSessionID
	}
	seq := binary.BigEndian.Uint64(wire[9:17])

	s.mu.Lock()
	defer s.mu.Unlock()
	if seq <= s.recvSeq {
		return msg, ErrSequence
	}
	plain, err := s.recv.Open(nil, s.nonce(seq), wire[clearFrameSize:], wire[:clearFrameSize])
	if err != nil {
		return msg, ErrDecrypt
	}
	if len(plain) < frameHeaderSize {
		return msg, ErrDecrypt
	}
	if plain[0] != protocolVersion {
		return msg, ErrVersion
	}
	plen := int(binary.BigEndian.Uint16(plain[10:12]))
	if len(plain) != frameHeaderSize+plen {
		return msg, ErrDecrypt
	}
	s.recvSeq = seq

	msg.Version = plain[0]
	msg.Kind = plain[1]
	msg.MsgID = binary.BigEndian.Uint64(plain[2:10])
	msg.Seq = seq
	msg.Payload = plain[frameHeaderSize:]
	return msg, nil
}

// nonce arma el nonce de 24 bytes: 16 ceros y el contador de secuencia.
func (s *Session) nonce(seq uint64) []byte {
	nonce := make([]byte, NonceSize)
	binary.BigEndian.PutUint64(nonce[NonceSize-8:], seq)
	return nonce
}
