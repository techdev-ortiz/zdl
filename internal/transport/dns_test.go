package transport

import (
	"bytes"
	"context"
	"net"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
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

// askUDP manda una consulta y devuelve el analizador de la respuesta.
func askUDP(addr, qname string, qtype dnsmessage.Type) (*dnsmessage.Parser, dnsmessage.Header, error) {
	name, err := dnsmessage.NewName(qname)
	if err != nil {
		return nil, dnsmessage.Header{}, err
	}
	var b dnsmessage.Builder
	b = dnsmessage.NewBuilder(nil, dnsmessage.Header{ID: 4242, RecursionDesired: true})
	b.StartQuestions()
	if err := b.Question(dnsmessage.Question{Name: name, Type: qtype, Class: dnsmessage.ClassINET}); err != nil {
		return nil, dnsmessage.Header{}, err
	}
	query, err := b.Finish()
	if err != nil {
		return nil, dnsmessage.Header{}, err
	}

	conn, err := net.Dial("udp", addr)
	if err != nil {
		return nil, dnsmessage.Header{}, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := conn.Write(query); err != nil {
		return nil, dnsmessage.Header{}, err
	}
	buf := make([]byte, readBuffer)
	n, err := conn.Read(buf)
	if err != nil {
		return nil, dnsmessage.Header{}, err
	}
	var p dnsmessage.Parser
	hdr, err := p.Start(buf[:n])
	if err != nil {
		return nil, dnsmessage.Header{}, err
	}
	return &p, hdr, nil
}

// TestDNSAnswersEveryQuery comprueba que el servidor contesta a consultas que
// no son de zdl, para que una comprobación de salud no lo marque como caído.
func TestDNSAnswersEveryQuery(t *testing.T) {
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

	cases := []struct {
		name  string
		qtype dnsmessage.Type
		rcode dnsmessage.RCode
	}{
		{"example.com.", dnsmessage.TypeA, dnsmessage.RCodeSuccess},
		{"example.com.", dnsmessage.TypeAAAA, dnsmessage.RCodeSuccess},
		{"example.com.", dnsmessage.TypeMX, dnsmessage.RCodeSuccess},
		{"otro.test.local.", dnsmessage.TypeA, dnsmessage.RCodeSuccess},
		{"otro.test.local.", dnsmessage.TypeTXT, dnsmessage.RCodeSuccess},
		// Lleva el prefijo pero la carga no es base32 válido.
		{"_zdl.0.test.local.", dnsmessage.TypeTXT, dnsmessage.RCodeNameError},
		// Lleva el prefijo pero es otro dominio.
		{"_zdl.mzxw.otro.local.", dnsmessage.TypeTXT, dnsmessage.RCodeNameError},
	}
	for _, c := range cases {
		var p *dnsmessage.Parser
		var hdr dnsmessage.Header
		for i := 0; i < 40; i++ {
			p, hdr, err = askUDP(addr, c.name, c.qtype)
			if err == nil {
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		if err != nil {
			t.Fatalf("%s tipo %s: sin respuesta: %v", c.name, c.qtype, err)
		}
		if !hdr.Response {
			t.Fatalf("%s tipo %s: no es una respuesta", c.name, c.qtype)
		}
		if hdr.ID != 4242 {
			t.Fatalf("%s tipo %s: id = %d", c.name, c.qtype, hdr.ID)
		}
		if hdr.RCode != c.rcode {
			t.Fatalf("%s tipo %s: código = %v, se esperaba %v", c.name, c.qtype, hdr.RCode, c.rcode)
		}
		if err := p.SkipAllQuestions(); err != nil {
			t.Fatalf("%s tipo %s: preguntas ilegibles: %v", c.name, c.qtype, err)
		}
		if ans, err := p.Answer(); err == nil {
			t.Fatalf("%s tipo %s: trae un registro %v y no debería", c.name, c.qtype, ans.Header.Type)
		}
	}
}

func TestDNSNoResponse(t *testing.T) {
	tr := NewDNS("test.local", "127.0.0.1:1")
	tr.timeout = 300 * time.Millisecond
	if _, err := tr.Exchange(context.Background(), []byte("hola")); err == nil {
		t.Fatal("se esperaba un error de red")
	}
}
