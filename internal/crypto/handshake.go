package crypto

import (
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/crypto/curve25519"
)

var (
	// ErrHandshake indica un intercambio de claves inválido.
	ErrHandshake = errors.New("crypto: invalid handshake")
	// ErrStatus indica que el servidor rechazó la sesión.
	ErrStatus = errors.New("crypto: handshake rejected by server")
)

// SessionKeys son las dos claves de una sesión: cliente a servidor y servidor a cliente.
type SessionKeys struct {
	C2S []byte
	S2C []byte
}

var (
	aadInit = []byte("zdl-handshake-init")
	aadAck  = []byte("zdl-handshake-ack")
)

// ClientHandshake guarda el estado entre el primer mensaje y la respuesta.
type ClientHandshake struct {
	ephPriv   []byte
	ephPub    []byte
	serverPub []byte
	key       []byte
}

// NewClientHandshake crea la mitad cliente con la clave pública fija del servidor.
func NewClientHandshake(serverStaticPub []byte) (*ClientHandshake, error) {
	if len(serverStaticPub) != KeySize {
		return nil, ErrHandshake
	}
	priv, pub, err := GenerateKeypair()
	if err != nil {
		return nil, err
	}
	shared, err := curve25519.X25519(priv, serverStaticPub)
	if err != nil {
		return nil, ErrHandshake
	}
	key, err := derive(shared, nil, "zdl-handshake-v1", KeySize)
	if err != nil {
		return nil, err
	}
	return &ClientHandshake{ephPriv: priv, ephPub: pub, serverPub: serverStaticPub, key: key}, nil
}

// Request arma el mensaje de apertura de sesión.
// Cifra la versión del cliente con una clave derivada de la clave fija del servidor.
func (h *ClientHandshake) Request(clientVersion string) ([]byte, error) {
	if len(clientVersion) > 255 {
		return nil, ErrHandshake
	}
	plain := make([]byte, 0, 2+len(clientVersion))
	plain = append(plain, protocolVersion)
	plain = append(plain, byte(len(clientVersion)))
	plain = append(plain, clientVersion...)
	box, err := sealWith(h.key, aadInit, plain)
	if err != nil {
		return nil, err
	}
	wire := make([]byte, 0, 1+KeySize+len(box))
	wire = append(wire, prefixHandshake)
	wire = append(wire, h.ephPub...)
	wire = append(wire, box...)
	return wire, nil
}

// Finish comprueba la respuesta del servidor y deriva las claves de sesión.
// Devuelve las claves, el identificador de sesión y la versión del servidor.
func (h *ClientHandshake) Finish(ack []byte) (SessionKeys, []byte, string, error) {
	var empty SessionKeys
	if len(ack) < 2 || ack[0] != prefixHandshake {
		return empty, nil, "", ErrHandshake
	}
	plain, err := openWith(h.key, aadAck, ack[1:])
	if err != nil {
		return empty, nil, "", err
	}
	// version(1) || pubServidor(32) || len(1) || versionServidor || estado(1) || sesión(8)
	if len(plain) < 1+KeySize+1+1+8 {
		return empty, nil, "", ErrHandshake
	}
	if plain[0] != protocolVersion {
		return empty, nil, "", ErrVersion
	}
	serverEph := plain[1 : 1+KeySize]
	off := 1 + KeySize
	vlen := int(plain[off])
	off++
	if len(plain) < off+vlen+1+8 {
		return empty, nil, "", ErrHandshake
	}
	serverVersion := string(plain[off : off+vlen])
	off += vlen
	status := plain[off]
	off++
	sessionID := plain[off : off+8]
	if status != 0 {
		return empty, nil, serverVersion, ErrStatus
	}

	shared, err := curve25519.X25519(h.ephPriv, serverEph)
	if err != nil {
		return empty, nil, "", ErrHandshake
	}
	staticShared, err := curve25519.X25519(h.ephPriv, h.serverPub)
	if err != nil {
		return empty, nil, "", ErrHandshake
	}
	salt := make([]byte, 0, 2*KeySize)
	salt = append(salt, h.ephPub...)
	salt = append(salt, serverEph...)
	secret := make([]byte, 0, 2*KeySize)
	secret = append(secret, shared...)
	secret = append(secret, staticShared...)

	c2s, err := derive(secret, salt, "zdl-c2s-v1", KeySize)
	if err != nil {
		return empty, nil, "", err
	}
	s2c, err := derive(secret, salt, "zdl-s2c-v1", KeySize)
	if err != nil {
		return empty, nil, "", err
	}
	return SessionKeys{C2S: c2s, S2C: s2c}, sessionID, serverVersion, nil
}

// ServerKey es la clave fija del servidor. Se carga o se crea en disco.
type ServerKey struct {
	priv []byte
	pub  []byte
}

// LoadOrCreateServerKey lee la clave fija del servidor o la crea si no existe.
func LoadOrCreateServerKey(path string) (*ServerKey, error) {
	data, err := os.ReadFile(path)
	if err == nil {
		priv, decErr := hex.DecodeString(trimSpace(string(data)))
		if decErr != nil || len(priv) != KeySize {
			return nil, errors.New("crypto: bad server key file: " + path)
		}
		return NewServerKey(priv)
	}
	if !os.IsNotExist(err) {
		return nil, err
	}

	priv, _, err := GenerateKeypair()
	if err != nil {
		return nil, err
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
	}
	if err := os.WriteFile(path, []byte(hex.EncodeToString(priv)+"\n"), 0o600); err != nil {
		return nil, err
	}
	return NewServerKey(priv)
}

// NewServerKey construye la clave del servidor desde una privada en memoria.
func NewServerKey(priv []byte) (*ServerKey, error) {
	if len(priv) != KeySize {
		return nil, ErrHandshake
	}
	pub, err := PublicFromPrivate(priv)
	if err != nil {
		return nil, err
	}
	return &ServerKey{priv: append([]byte(nil), priv...), pub: pub}, nil
}

// Public devuelve la clave pública fija del servidor.
func (k *ServerKey) Public() []byte {
	return append([]byte(nil), k.pub...)
}

// Result es el resultado de aceptar una apertura de sesión.
type Result struct {
	Keys          SessionKeys
	SessionID     []byte
	ClientVersion string
}

// Accept abre el mensaje de apertura y prepara la respuesta y las claves.
func (k *ServerKey) Accept(init []byte, serverVersion string) (*Result, []byte, error) {
	if len(init) < 1+KeySize+NonceSize+TagSize || init[0] != prefixHandshake {
		return nil, nil, ErrHandshake
	}
	clientEph := init[1 : 1+KeySize]
	box := init[1+KeySize:]

	sharedClient, err := curve25519.X25519(k.priv, clientEph)
	if err != nil {
		return nil, nil, ErrHandshake
	}
	handshakeKey, err := derive(sharedClient, nil, "zdl-handshake-v1", KeySize)
	if err != nil {
		return nil, nil, err
	}
	plain, err := openWith(handshakeKey, aadInit, box)
	if err != nil {
		return nil, nil, err
	}
	if len(plain) < 2 || plain[0] != protocolVersion {
		return nil, nil, ErrVersion
	}
	vlen := int(plain[1])
	if len(plain) < 2+vlen {
		return nil, nil, ErrHandshake
	}
	clientVersion := string(plain[2 : 2+vlen])

	ephPriv, ephPub, err := GenerateKeypair()
	if err != nil {
		return nil, nil, err
	}
	shared, err := curve25519.X25519(ephPriv, clientEph)
	if err != nil {
		return nil, nil, ErrHandshake
	}
	salt := make([]byte, 0, 2*KeySize)
	salt = append(salt, clientEph...)
	salt = append(salt, ephPub...)
	secret := make([]byte, 0, 2*KeySize)
	secret = append(secret, shared...)
	secret = append(secret, sharedClient...)

	c2s, err := derive(secret, salt, "zdl-c2s-v1", KeySize)
	if err != nil {
		return nil, nil, err
	}
	s2c, err := derive(secret, salt, "zdl-s2c-v1", KeySize)
	if err != nil {
		return nil, nil, err
	}
	sessionID := RandomBytes(8)

	if len(serverVersion) > 255 {
		return nil, nil, errors.New("crypto: server version too long")
	}
	ack := make([]byte, 0, 1+KeySize+1+len(serverVersion)+1+8)
	ack = append(ack, protocolVersion)
	ack = append(ack, ephPub...)
	ack = append(ack, byte(len(serverVersion)))
	ack = append(ack, serverVersion...)
	ack = append(ack, 0)
	ack = append(ack, sessionID...)

	sealed, err := sealWith(handshakeKey, aadAck, ack)
	if err != nil {
		return nil, nil, err
	}
	resp := make([]byte, 0, 1+len(sealed))
	resp = append(resp, prefixHandshake)
	resp = append(resp, sealed...)
	res := &Result{
		Keys:          SessionKeys{C2S: c2s, S2C: s2c},
		SessionID:     sessionID,
		ClientVersion: clientVersion,
	}
	return res, resp, nil
}

func trimSpace(s string) string {
	start, end := 0, len(s)
	for start < end && (s[start] == ' ' || s[start] == '\n' || s[start] == '\r' || s[start] == '\t') {
		start++
	}
	for end > start && (s[end-1] == ' ' || s[end-1] == '\n' || s[end-1] == '\r' || s[end-1] == '\t') {
		end--
	}
	return s[start:end]
}
