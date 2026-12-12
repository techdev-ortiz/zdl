package protocol

import (
	"bytes"
	"crypto/rand"
	"testing"
)

func randomPayload(t *testing.T, size int) []byte {
	t.Helper()
	b := make([]byte, size)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSplitAndReassemble4K(t *testing.T) {
	payload := randomPayload(t, 4<<10)
	frags, err := SplitMessage(KindGreeting, payload)
	if err != nil {
		t.Fatalf("SplitMessage: %v", err)
	}
	if len(frags) < 10 {
		t.Fatalf("se esperaban muchos trozos, llegaron %d", len(frags))
	}
	for _, f := range frags {
		body, err := f.Encode()
		if err != nil {
			t.Fatalf("Encode: %v", err)
		}
		if len(body) > MaxPayload {
			t.Fatalf("el trozo mide %d, límite %d", len(body), MaxPayload)
		}
		dec, err := DecodeFragment(body)
		if err != nil {
			t.Fatalf("DecodeFragment: %v", err)
		}
		if dec.Total != f.Total || dec.Index != f.Index || dec.Kind != f.Kind || !bytes.Equal(dec.Data, f.Data) {
			t.Fatalf("el trozo no sobrevive a la ida y vuelta")
		}
	}

	asm := NewAssembler()
	for _, f := range frags {
		done, kind, out, err := asm.Add(7, f)
		if err != nil {
			t.Fatalf("Add: %v", err)
		}
		if done {
			if kind != KindGreeting {
				t.Fatalf("tipo inesperado: %v", kind)
			}
			if !bytes.Equal(out, payload) {
				t.Fatalf("el mensaje reensamblado no coincide")
			}
			return
		}
	}
	t.Fatal("el mensaje nunca se completó")
}

func TestSplitAndReassemble200K(t *testing.T) {
	payload := randomPayload(t, 200<<10)
	frags, err := SplitMessage(KindGreeting, payload)
	if err != nil {
		t.Fatalf("SplitMessage: %v", err)
	}
	if len(frags) < 2000 {
		t.Fatalf("trozos = %d", len(frags))
	}

	asm := NewAssembler()
	var out []byte
	for i := len(frags) - 1; i >= 0; i-- {
		done, _, got, err := asm.Add(9, frags[i])
		if err != nil {
			t.Fatalf("Add: %v", err)
		}
		if done {
			out = got
		}
	}
	if !bytes.Equal(out, payload) {
		t.Fatalf("el mensaje reensamblado no coincide (%d != %d bytes)", len(out), len(payload))
	}
}

func TestOutOfOrderAndDuplicates(t *testing.T) {
	payload := randomPayload(t, 300)
	frags, err := SplitMessage(KindPing, payload)
	if err != nil {
		t.Fatal(err)
	}
	asm := NewAssembler()

	// Orden desordenado y algún trozo repetido.
	order := []int{}
	for i := len(frags) - 1; i >= 0; i-- {
		order = append(order, i)
		if i%2 == 0 {
			order = append(order, i)
		}
	}
	var out []byte
	for _, idx := range order {
		done, _, got, err := asm.Add(1, frags[idx])
		if err != nil {
			t.Fatalf("Add(%d): %v", idx, err)
		}
		if done {
			out = got
			break
		}
	}
	if !bytes.Equal(out, payload) {
		t.Fatal("el mensaje no se reensambló con trozos desordenados y repetidos")
	}
	if asm.Size() != 0 {
		t.Fatalf("quedaron mensajes a medias: %d", asm.Size())
	}
}

func TestDigestMismatch(t *testing.T) {
	payload := []byte("contenido original")
	frags, err := SplitMessage(KindPing, payload)
	if err != nil {
		t.Fatal(err)
	}
	// Se cambia un byte de un trozo sin cambiar el resumen.
	frags[0].Data = append([]byte(nil), frags[0].Data...)
	if len(frags[0].Data) > 0 {
		frags[0].Data[0] ^= 0xff
	}
	asm := NewAssembler()
	var lastErr error
	for _, f := range frags {
		_, _, _, err := asm.Add(2, f)
		if err != nil {
			lastErr = err
			break
		}
	}
	if lastErr != ErrDigest {
		t.Fatalf("se esperaba ErrDigest, llegó %v", lastErr)
	}
}

func TestOversizeRefused(t *testing.T) {
	if _, err := SplitMessage(KindPing, make([]byte, MaxMessageSize+1)); err != ErrTooMany {
		t.Fatalf("se esperaba ErrTooMany, llegó %v", err)
	}
}
