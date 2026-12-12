package transport

import (
	"bytes"
	"context"
	"net"
	"testing"
	"time"
)

func TestEncodeDecodeName(t *testing.T) {
	payload := []byte("mensaje de prueba para el canal DNS")
	name, err := EncodeName("dns.techdev.cu", payload)
	if err != nil {
		t.Fatalf("EncodeName: %v", err)
	}
	if len(name) > 253 {
		t.Fatalf("el nombre mide %d", len(name))
	}
	got, err := DecodeName("dns.techdev.cu", name)
	if err != nil {
		t.Fatalf("DecodeName: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("ida y vuelta distinta: %q != %q", got, payload)
	}
}

func TestEncodeNameRejectsOversize(t *testing.T) {
	if _, err := EncodeName("dns.techdev.cu", bytes.Repeat([]byte("x"), 300)); err == nil {
		t.Fatal("se aceptó una carga que no cabe en un nombre DNS")
	}
}

func TestMemoryTransport(t *testing.T) {
	tr := NewMemory(func(ctx context.Context, req []byte) ([]byte, error) {
		return append([]byte("eco:"), req...), nil
	})
	defer tr.Close()
	resp, err := tr.Exchange(context.Background(), []byte("hola"))
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	if string(resp) != "eco:hola" {
		t.Fatalf("respuesta = %q", resp)
	}
	if tr.Name() != "memory" {
		t.Fatalf("nombre = %q", tr.Name())
	}
}

func TestDNSExchangeOverUDP(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	handler := func(ctx context.Context, req []byte) ([]byte, error) {
		return append([]byte("eco:"), req...), nil
	}

	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("ListenPacket: %v", err)
	}
	addr := pc.LocalAddr().String()
	pc.Close()

	go func() { _ = ServeUDP(ctx, addr, "test.local", handler) }()

	tr := NewDNS("test.local", addr)
	defer tr.Close()

	var resp []byte
	for i := 0; i < 40; i++ {
		resp, err = tr.Exchange(ctx, []byte("hola"))
		if err == nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("Exchange por UDP: %v", err)
	}
	if string(resp) != "eco:hola" {
		t.Fatalf("respuesta = %q", resp)
	}
}

func TestDNSNoResponse(t *testing.T) {
	tr := NewDNS("test.local", "127.0.0.1:1")
	tr.timeout = 300 * time.Millisecond
	if _, err := tr.Exchange(context.Background(), []byte("hola")); err == nil {
		t.Fatal("se esperaba un error de red")
	}
}
