package client

import (
	"encoding/hex"
	"testing"

	"github.com/techdev-ortiz/zdl/internal/crypto"
)

func TestPinnedKeyAcceptsSameKey(t *testing.T) {
	_, pub, err := crypto.GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(AllowKeyEnv, hex.EncodeToString(pub))
	if err := VerifyServerKey(pub); err != nil {
		t.Fatalf("no se aceptó la clave indicada: %v", err)
	}
}

func TestPinnedKeyRejectsOther(t *testing.T) {
	_, pub, err := crypto.GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	_, other, err := crypto.GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(AllowKeyEnv, hex.EncodeToString(pub))
	if err := VerifyServerKey(other); err == nil {
		t.Fatal("se aceptó otra clave")
	}
}

func TestPinnedKeyFromBinary(t *testing.T) {
	// Se imita lo que graba el compilador con -ldflags.
	_, pub, err := crypto.GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	anterior := PinnedServerKeyHex
	PinnedServerKeyHex = hex.EncodeToString(pub)
	t.Cleanup(func() { PinnedServerKeyHex = anterior })

	key, source, err := ExpectedServerKey()
	if err != nil {
		t.Fatalf("ExpectedServerKey: %v", err)
	}
	if len(key) != crypto.KeySize {
		t.Fatalf("clave de %d bytes", len(key))
	}
	if source == "" {
		t.Fatal("falta el origen de la clave")
	}
	if crypto.KeyFingerprint(key) == "" {
		t.Fatal("falta la huella")
	}
}

func TestPinnedKeyBadOverride(t *testing.T) {
	t.Setenv(AllowKeyEnv, "no-es-hexadecimal")
	if _, _, err := ExpectedServerKey(); err == nil {
		t.Fatal("se aceptó un valor no válido")
	}
}
