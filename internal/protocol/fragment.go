package protocol

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"sync"
	"time"
)

// Fragmentación de mensajes grandes.
//
// Un mensaje del protocolo se parte en trozos. Cada trozo viaja en una consulta
// y lleva: tipo del mensaje, número de trozo, total de trozos y el resumen
// SHA-256 del mensaje completo (16 bytes). El receptor junta los trozos por el
// identificador de mensaje de la trama y comprueba el resumen al terminar.
const (
	// KindChunk lleva un trozo de un mensaje.
	KindChunk Kind = 0x40
	// KindChunkAck confirma un trozo recibido.
	KindChunkAck Kind = 0x41
	// KindResultReq pide un trozo de la respuesta.
	KindResultReq Kind = 0x42
	// KindResultChunk lleva un trozo de la respuesta.
	KindResultChunk Kind = 0x43
)

const (
	// DigestSize es el tamaño del resumen del mensaje completo.
	DigestSize = 16
	// chunkHeaderSize es la cabecera de un trozo.
	chunkHeaderSize = 1 + 2 + 2 + DigestSize
	// MaxChunkData es el máximo de datos por trozo.
	MaxChunkData = MaxPayload - chunkHeaderSize
	// MaxMessageSize es el máximo de un mensaje completo.
	MaxMessageSize = 8 << 20
	// MaxChunks es el máximo de trozos de un mensaje.
	MaxChunks = 65535
	// assemblyTTL es el tiempo que se guarda un mensaje a medias.
	assemblyTTL = 5 * time.Minute
)

// Errores de la fragmentación.
var (
	// ErrFragment indica un trozo inválido.
	ErrFragment = errors.New("protocol: bad fragment")
	// ErrDigest indica que el mensaje completo no coincide con su resumen.
	ErrDigest = errors.New("protocol: message digest mismatch")
	// ErrTooMany indica un mensaje demasiado grande para partirlo.
	ErrTooMany = errors.New("protocol: message too large to split")
)

// Fragment es un trozo de un mensaje.
type Fragment struct {
	// Kind es el tipo del mensaje completo.
	Kind Kind
	// Total es el número de trozos del mensaje.
	Total uint16
	// Index es el número de este trozo, desde 0.
	Index uint16
	// Digest es el resumen del mensaje completo.
	Digest [DigestSize]byte
	// Data son los bytes de este trozo.
	Data []byte
}

// MessageDigest devuelve los primeros 16 bytes del SHA-256 del mensaje.
func MessageDigest(b []byte) [DigestSize]byte {
	sum := sha256.Sum256(b)
	var out [DigestSize]byte
	copy(out[:], sum[:DigestSize])
	return out
}

// SplitMessage parte un mensaje en trozos.
func SplitMessage(kind Kind, payload []byte) ([]Fragment, error) {
	if len(payload) > MaxMessageSize {
		return nil, ErrTooMany
	}
	total := 0
	if len(payload) == 0 {
		total = 1
	} else {
		total = (len(payload) + MaxChunkData - 1) / MaxChunkData
	}
	if total > MaxChunks {
		return nil, ErrTooMany
	}
	digest := MessageDigest(payload)
	frags := make([]Fragment, 0, total)
	for i := 0; i < total; i++ {
		start := i * MaxChunkData
		end := start + MaxChunkData
		if start > len(payload) {
			start = len(payload)
		}
		if end > len(payload) {
			end = len(payload)
		}
		frags = append(frags, Fragment{
			Kind:   kind,
			Total:  uint16(total),
			Index:  uint16(i),
			Digest: digest,
			Data:   payload[start:end],
		})
	}
	return frags, nil
}

// Encode serializa un trozo.
func (f Fragment) Encode() ([]byte, error) {
	if len(f.Data) > MaxChunkData {
		return nil, ErrOversize
	}
	out := make([]byte, chunkHeaderSize+len(f.Data))
	out[0] = byte(f.Kind)
	binary.BigEndian.PutUint16(out[1:3], f.Total)
	binary.BigEndian.PutUint16(out[3:5], f.Index)
	copy(out[5:5+DigestSize], f.Digest[:])
	copy(out[chunkHeaderSize:], f.Data)
	return out, nil
}

// DecodeFragment lee un trozo.
func DecodeFragment(b []byte) (Fragment, error) {
	var f Fragment
	if len(b) < chunkHeaderSize || len(b) > MaxPayload {
		return f, ErrFragment
	}
	f.Kind = Kind(b[0])
	f.Total = binary.BigEndian.Uint16(b[1:3])
	f.Index = binary.BigEndian.Uint16(b[3:5])
	if f.Total == 0 || f.Index >= f.Total {
		return f, ErrFragment
	}
	copy(f.Digest[:], b[5:5+DigestSize])
	f.Data = b[chunkHeaderSize:]
	return f, nil
}

// EncodeAck arma la confirmación de un trozo.
func EncodeAck(index uint16, complete bool) []byte {
	out := make([]byte, 3)
	binary.BigEndian.PutUint16(out[:2], index)
	if complete {
		out[2] = 1
	}
	return out
}

// DecodeAck lee la confirmación de un trozo.
func DecodeAck(b []byte) (uint16, bool, error) {
	if len(b) < 2 {
		return 0, false, ErrShort
	}
	complete := len(b) > 2 && b[2] == 1
	return binary.BigEndian.Uint16(b[:2]), complete, nil
}

// EncodeResultReq arma la petición de un trozo de respuesta.
func EncodeResultReq(index uint16) []byte {
	out := make([]byte, 2)
	binary.BigEndian.PutUint16(out, index)
	return out
}

// DecodeResultReq lee la petición de un trozo de respuesta.
func DecodeResultReq(b []byte) (uint16, error) {
	if len(b) < 2 {
		return 0, ErrShort
	}
	return binary.BigEndian.Uint16(b[:2]), nil
}

// Assembler junta los trozos de un mensaje por su identificador.
// Aguanta trozos fuera de orden, repetidos y mensajes a medias sin usar.
type Assembler struct {
	mu    sync.Mutex
	items map[uint64]*assembly
	ttl   time.Duration
}

type assembly struct {
	kind    Kind
	total   uint16
	digest  [DigestSize]byte
	data    [][]byte
	got     int
	updated time.Time
}

// NewAssembler crea un ensamblador vacío.
func NewAssembler() *Assembler {
	return &Assembler{items: make(map[uint64]*assembly), ttl: assemblyTTL}
}

// Add guarda un trozo. Devuelve el mensaje completo cuando ya están todos.
func (a *Assembler) Add(msgID uint64, f Fragment) (bool, Kind, []byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cleanupLocked(time.Now())

	item, ok := a.items[msgID]
	if !ok || item.total != f.Total || item.kind != f.Kind || item.digest != f.Digest {
		item = &assembly{
			kind:    f.Kind,
			total:   f.Total,
			digest:  f.Digest,
			data:    make([][]byte, f.Total),
			updated: time.Now(),
		}
		a.items[msgID] = item
	}
	if f.Index >= item.total {
		return false, 0, nil, ErrFragment
	}
	if item.data[f.Index] == nil {
		item.data[f.Index] = append([]byte(nil), f.Data...)
		item.got++
	}
	item.updated = time.Now()

	if item.got < int(item.total) {
		return false, item.kind, nil, nil
	}

	size := 0
	for _, part := range item.data {
		size += len(part)
	}
	out := make([]byte, 0, size)
	for _, part := range item.data {
		out = append(out, part...)
	}
	delete(a.items, msgID)

	if MessageDigest(out) != item.digest {
		return false, 0, nil, ErrDigest
	}
	return true, item.kind, out, nil
}

// Cleanup borra los mensajes a medias que ya caducaron.
func (a *Assembler) Cleanup() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cleanupLocked(time.Now())
}

func (a *Assembler) cleanupLocked(now time.Time) {
	for id, item := range a.items {
		if now.Sub(item.updated) > a.ttl {
			delete(a.items, id)
		}
	}
}

// Size devuelve cuántos mensajes a medias guarda.
func (a *Assembler) Size() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.items)
}
