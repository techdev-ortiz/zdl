package protocol

import "encoding/binary"

// writer arma mensajes binarios compactos.
type writer struct {
	b   []byte
	err error
}

func newWriter() *writer { return &writer{} }

func (w *writer) u8(v uint8) { w.b = append(w.b, v) }

func (w *writer) u16(v uint16) {
	var tmp [2]byte
	binary.BigEndian.PutUint16(tmp[:], v)
	w.b = append(w.b, tmp[:]...)
}

func (w *writer) u64(v uint64) {
	var tmp [8]byte
	binary.BigEndian.PutUint64(tmp[:], v)
	w.b = append(w.b, tmp[:]...)
}

func (w *writer) boolean(v bool) {
	if v {
		w.u8(1)
		return
	}
	w.u8(0)
}

func (w *writer) str16(s string) {
	if len(s) > 0xffff {
		w.err = ErrOversize
		return
	}
	w.u16(uint16(len(s)))
	w.b = append(w.b, s...)
}

func (w *writer) bytes() ([]byte, error) {
	if w.err != nil {
		return nil, w.err
	}
	if len(w.b) > MaxPayload {
		return nil, ErrOversize
	}
	return w.b, nil
}

// message cierra un mensaje grande, que luego se parte en trozos.
func (w *writer) message() ([]byte, error) {
	if w.err != nil {
		return nil, w.err
	}
	if len(w.b) > MaxMessageSize {
		return nil, ErrTooMany
	}
	return w.b, nil
}

// reader lee los mensajes creados por writer.
type reader struct {
	b   []byte
	i   int
	err error
}

func newReader(b []byte) *reader { return &reader{b: b} }

func (r *reader) need(n int) bool {
	if r.err != nil {
		return false
	}
	if r.i+n > len(r.b) {
		r.err = ErrShort
		return false
	}
	return true
}

func (r *reader) u8() uint8 {
	if !r.need(1) {
		return 0
	}
	v := r.b[r.i]
	r.i++
	return v
}

func (r *reader) u16() uint16 {
	if !r.need(2) {
		return 0
	}
	v := binary.BigEndian.Uint16(r.b[r.i : r.i+2])
	r.i += 2
	return v
}

func (r *reader) u64() uint64 {
	if !r.need(8) {
		return 0
	}
	v := binary.BigEndian.Uint64(r.b[r.i : r.i+8])
	r.i += 8
	return v
}

func (r *reader) boolean() bool { return r.u8() == 1 }

func (r *reader) str16() string {
	n := int(r.u16())
	if !r.need(n) {
		return ""
	}
	s := string(r.b[r.i : r.i+n])
	r.i += n
	return s
}
