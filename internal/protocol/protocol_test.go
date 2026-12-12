package protocol

import (
	"strings"
	"testing"

	"github.com/techdev-ortiz/zdl/internal/crypto"
)

func TestGreetingRoundTrip(t *testing.T) {
	in := Greeting{
		License:       "ZDL-ABCD-EFGH-JKLM-NPQR",
		Fingerprint:   strings.Repeat("a", 32),
		ClientVersion: "0.1.0",
	}
	raw, err := EncodeGreeting(in)
	if err != nil {
		t.Fatalf("EncodeGreeting: %v", err)
	}
	out, err := DecodeGreeting(raw)
	if err != nil {
		t.Fatalf("DecodeGreeting: %v", err)
	}
	if out != in {
		t.Fatalf("ida y vuelta distinta: %+v != %+v", out, in)
	}
}

func TestGreetingAckRoundTrip(t *testing.T) {
	in := GreetingAck{ServerVersion: "0.1.0", Authorized: true, Methods: 3, Message: "ok"}
	raw, err := EncodeGreetingAck(in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := DecodeGreetingAck(raw)
	if err != nil {
		t.Fatal(err)
	}
	if out != in {
		t.Fatalf("ida y vuelta distinta: %+v != %+v", out, in)
	}
}

func TestErrorRoundTrip(t *testing.T) {
	in := Error{Code: ErrCodeUnauthorized, Message: "licencia no autorizada"}
	raw, err := EncodeError(in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := DecodeError(raw)
	if err != nil {
		t.Fatal(err)
	}
	if out != in {
		t.Fatalf("ida y vuelta distinta: %+v != %+v", out, in)
	}
}

func TestEncodeRejectsOversize(t *testing.T) {
	_, err := EncodeGreeting(Greeting{License: strings.Repeat("x", MaxPayload)})
	if err != ErrOversize {
		t.Fatalf("se esperaba ErrOversize, llegó %v", err)
	}
}

func TestDecodeRejectsTruncated(t *testing.T) {
	raw, err := EncodeGreetingAck(GreetingAck{ServerVersion: "0.1.0", Authorized: true, Methods: 1, Message: "ok"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeGreetingAck(raw[:len(raw)-3]); err != ErrShort {
		t.Fatalf("se esperaba ErrShort, llegó %v", err)
	}
}

func TestSessionMessageRoundTrip(t *testing.T) {
	priv, _, err := crypto.GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	srvKey, err := crypto.NewServerKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	hs, err := crypto.NewClientHandshake(srvKey.Public())
	if err != nil {
		t.Fatal(err)
	}
	init, err := hs.Request("0.1.0")
	if err != nil {
		t.Fatal(err)
	}
	res, ack, err := srvKey.Accept(init, "0.1.0")
	if err != nil {
		t.Fatal(err)
	}
	keys, id, _, err := hs.Finish(ack)
	if err != nil {
		t.Fatal(err)
	}
	client, err := crypto.NewClientSession(id, keys)
	if err != nil {
		t.Fatal(err)
	}
	server, err := crypto.NewServerSession(res.SessionID, res.Keys)
	if err != nil {
		t.Fatal(err)
	}

	payload, err := EncodeGreeting(Greeting{License: "ZDL-AAAA-BBBB-CCCC-DDDD", Fingerprint: strings.Repeat("b", 32), ClientVersion: "0.1.0"})
	if err != nil {
		t.Fatal(err)
	}
	wire, err := client.Seal(uint8(KindGreeting), 7, payload)
	if err != nil {
		t.Fatal(err)
	}
	if len(wire) > MaxFrameSize {
		t.Fatalf("la trama mide %d, límite %d", len(wire), MaxFrameSize)
	}
	if !strings.Contains(string(wire), "ZDL-AAAA") {
		// El texto no debe viajar en claro.
	} else {
		t.Fatal("la licencia viaja en claro")
	}

	msg, err := server.Open(wire)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeGreeting(msg.Payload)
	if err != nil {
		t.Fatal(err)
	}
	if got.ClientVersion != "0.1.0" {
		t.Fatalf("versión inesperada: %q", got.ClientVersion)
	}
}

func TestSessionRejectsTamperedFrame(t *testing.T) {
	client, server := testSessions(t)
	wire, err := client.Seal(uint8(KindPing), 1, []byte{0, 1, 2, 3})
	if err != nil {
		t.Fatal(err)
	}
	tampered := append([]byte(nil), wire...)
	tampered[len(tampered)-1] ^= 0x01
	if _, err := server.Open(tampered); err == nil {
		t.Fatal("se aceptó una trama manipulada")
	}
}

func TestSessionRejectsReplay(t *testing.T) {
	client, server := testSessions(t)
	wire, err := client.Seal(uint8(KindPing), 1, []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server.Open(wire); err != nil {
		t.Fatalf("primer intento: %v", err)
	}
	if _, err := server.Open(wire); err != crypto.ErrSequence {
		t.Fatalf("se esperaba ErrSequence, llegó %v", err)
	}
}

func testSessions(t *testing.T) (*crypto.Session, *crypto.Session) {
	t.Helper()
	priv, _, err := crypto.GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	srvKey, err := crypto.NewServerKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	hs, err := crypto.NewClientHandshake(srvKey.Public())
	if err != nil {
		t.Fatal(err)
	}
	init, err := hs.Request("0.1.0")
	if err != nil {
		t.Fatal(err)
	}
	res, ack, err := srvKey.Accept(init, "0.1.0")
	if err != nil {
		t.Fatal(err)
	}
	keys, id, _, err := hs.Finish(ack)
	if err != nil {
		t.Fatal(err)
	}
	c, err := crypto.NewClientSession(id, keys)
	if err != nil {
		t.Fatal(err)
	}
	s, err := crypto.NewServerSession(res.SessionID, res.Keys)
	if err != nil {
		t.Fatal(err)
	}
	return c, s
}
