package crypto

import (
	"bytes"
	"testing"
)

func TestClientServerHandshake(t *testing.T) {
	priv, pub, err := GenerateKeypair()
	if err != nil {
		t.Fatalf("GenerateKeypair: %v", err)
	}
	key, err := NewServerKey(priv)
	if err != nil {
		t.Fatalf("NewServerKey: %v", err)
	}
	if !bytes.Equal(key.Public(), pub) {
		t.Fatal("la clave pública no coincide con la privada")
	}

	hs, err := NewClientHandshake(key.Public())
	if err != nil {
		t.Fatalf("NewClientHandshake: %v", err)
	}
	init, err := hs.Request("0.1.0")
	if err != nil {
		t.Fatalf("Request: %v", err)
	}

	res, ack, err := key.Accept(init, "0.1.0")
	if err != nil {
		t.Fatalf("Accept: %v", err)
	}
	if res.ClientVersion != "0.1.0" {
		t.Fatalf("versión del cliente = %q", res.ClientVersion)
	}

	keys, sessionID, serverVersion, err := hs.Finish(ack)
	if err != nil {
		t.Fatalf("Finish: %v", err)
	}
	if serverVersion != "0.1.0" {
		t.Fatalf("versión del servidor = %q", serverVersion)
	}
	if !bytes.Equal(sessionID, res.SessionID) {
		t.Fatal("el identificador de sesión no coincide")
	}

	client, err := NewClientSession(sessionID, keys)
	if err != nil {
		t.Fatalf("NewClientSession: %v", err)
	}
	server, err := NewServerSession(res.SessionID, res.Keys)
	if err != nil {
		t.Fatalf("NewServerSession: %v", err)
	}

	wire, err := client.Seal(0x10, 42, []byte("hola"))
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	msg, err := server.Open(wire)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if string(msg.Payload) != "hola" || msg.MsgID != 42 || msg.Kind != 0x10 {
		t.Fatalf("mensaje inesperado: %+v", msg)
	}
}

func TestHandshakeRejectsTamperedAck(t *testing.T) {
	priv, _, err := GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	key, err := NewServerKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	hs, err := NewClientHandshake(key.Public())
	if err != nil {
		t.Fatal(err)
	}
	init, err := hs.Request("0.1.0")
	if err != nil {
		t.Fatal(err)
	}
	_, ack, err := key.Accept(init, "0.1.0")
	if err != nil {
		t.Fatal(err)
	}
	ack[len(ack)-1] ^= 0xff
	if _, _, _, err := hs.Finish(ack); err == nil {
		t.Fatal("se aceptó una respuesta manipulada")
	}
}

func TestHandshakeRejectsWrongServerKey(t *testing.T) {
	priv, _, err := GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	key, err := NewServerKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	otherPriv, _, err := GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	otherKey, err := NewServerKey(otherPriv)
	if err != nil {
		t.Fatal(err)
	}
	hs2, err := NewClientHandshake(key.Public())
	if err != nil {
		t.Fatal(err)
	}
	init, err := hs2.Request("0.1.0")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := otherKey.Accept(init, "0.1.0"); err == nil {
		t.Fatal("otra clave del servidor aceptó el mensaje")
	}
}
