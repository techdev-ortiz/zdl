package client

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/techdev-ortiz/zdl/internal/crypto"
	"github.com/techdev-ortiz/zdl/internal/transport"
)

// fakeChannel es un canal DNS de mentiras para el diagnóstico.
type fakeChannel struct {
	resp  []byte
	err   error
	delay time.Duration
}

func (f fakeChannel) Exchange(ctx context.Context, req []byte) ([]byte, error) {
	if f.delay > 0 {
		select {
		case <-time.After(f.delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if f.err != nil {
		return nil, f.err
	}
	return f.resp, nil
}

func (f fakeChannel) Name() string { return "mentira" }
func (f fakeChannel) Close() error { return nil }

func doctorConfig(t *testing.T) *Config {
	t.Helper()
	t.Setenv("ZDL_CONFIG_FILE", t.TempDir()+"/config.json")
	return &Config{
		License:     "ZDL-AAAA-BBBB-CCCC-DDDD",
		Server:      "dns.techdev.cu",
		Fingerprint: strings.Repeat("a", 32),
	}
}

func rowValue(rep DoctorReport, pregunta string) string {
	for _, r := range rep.Rows {
		if r.Pregunta == pregunta {
			return r.Valor
		}
	}
	return ""
}

func rowOK(rep DoctorReport, pregunta string) bool {
	for _, r := range rep.Rows {
		if r.Pregunta == pregunta {
			return r.OK
		}
	}
	return false
}

// El canal responde y la clave es la fija: todo en verde.
func TestDoctorChannelAnswersWithPinnedKey(t *testing.T) {
	_, pub, err := crypto.GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(AllowKeyEnv, hex.EncodeToString(pub))
	cfg := doctorConfig(t)

	rep := Doctor(context.Background(), cfg, fakeChannel{resp: pub}, 2*time.Second)
	if !rep.ServerReached {
		t.Fatalf("el servidor debería responder: %v", rep.Err)
	}
	if !rep.KeyMatches {
		t.Fatalf("la clave debería coincidir: %v", rep.Err)
	}
	if rep.Err != nil {
		t.Fatalf("error inesperado: %v", rep.Err)
	}
	if len(rep.Rows) != 6 {
		t.Fatalf("filas: %d", len(rep.Rows))
	}
	for _, r := range rep.Rows {
		if !r.OK {
			t.Fatalf("la fila %q debería estar bien: %s", r.Pregunta, r.Valor)
		}
	}
	if !strings.Contains(rowValue(rep, "servidor DNS"), "responde en") {
		t.Fatalf("fila del servidor: %q", rowValue(rep, "servidor DNS"))
	}
	if !strings.Contains(rowValue(rep, "clave del servidor"), "coincide con la fija") {
		t.Fatalf("fila de la clave: %q", rowValue(rep, "clave del servidor"))
	}
	if !strings.Contains(rowValue(rep, "config.json"), "config.json") {
		t.Fatalf("fila del config: %q", rowValue(rep, "config.json"))
	}
	if !strings.Contains(rowValue(rep, "licencia"), "••••") {
		t.Fatalf("la licencia debería ir oculta: %q", rowValue(rep, "licencia"))
	}
	if rowValue(rep, "huella del equipo") != cfg.Fingerprint {
		t.Fatalf("fila de la huella: %q", rowValue(rep, "huella del equipo"))
	}
}

// Sin respuesta del canal, el diagnóstico lo dice y no se queda colgado.
func TestDoctorChannelDoesNotAnswer(t *testing.T) {
	_, pub, err := crypto.GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(AllowKeyEnv, hex.EncodeToString(pub))
	cfg := doctorConfig(t)

	rep := Doctor(context.Background(), cfg, fakeChannel{err: transport.ErrNoResponse}, 2*time.Second)
	if rep.ServerReached {
		t.Fatal("no debería dar el servidor por bueno")
	}
	if rep.KeyMatches {
		t.Fatal("no se puede comparar la clave sin respuesta")
	}
	if !IsNoResponse(rep.Err) {
		t.Fatalf("error inesperado: %v", rep.Err)
	}
	if rowOK(rep, "servidor DNS") {
		t.Fatal("la fila del servidor debería marcar problema")
	}
	if !strings.Contains(rowValue(rep, "servidor DNS"), "no responde") {
		t.Fatalf("fila del servidor: %q", rowValue(rep, "servidor DNS"))
	}
	if !strings.Contains(rowValue(rep, "clave del servidor"), "no se pudo comprobar") {
		t.Fatalf("fila de la clave: %q", rowValue(rep, "clave del servidor"))
	}
}

// El servidor contesta, pero con otra clave: el diagnóstico lo señala.
func TestDoctorChannelAnswersWithOtherKey(t *testing.T) {
	_, esperada, err := crypto.GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	_, otra, err := crypto.GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(AllowKeyEnv, hex.EncodeToString(esperada))
	cfg := doctorConfig(t)

	rep := Doctor(context.Background(), cfg, fakeChannel{resp: otra}, 2*time.Second)
	if !rep.ServerReached {
		t.Fatalf("el servidor debería responder: %v", rep.Err)
	}
	if rep.KeyMatches {
		t.Fatal("no debería aceptar otra clave")
	}
	if !IsKeyMismatch(rep.Err) {
		t.Fatalf("error inesperado: %v", rep.Err)
	}
	if rowOK(rep, "clave del servidor") {
		t.Fatal("la fila de la clave debería marcar problema")
	}
	valor := rowValue(rep, "clave del servidor")
	if !strings.Contains(valor, "no coincide") || !strings.Contains(valor, "esperada") {
		t.Fatalf("fila de la clave: %q", valor)
	}
}

// Una respuesta de tamaño raro no se da por buena.
func TestDoctorChannelAnswersWithShortKey(t *testing.T) {
	_, pub, err := crypto.GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(AllowKeyEnv, hex.EncodeToString(pub))
	cfg := doctorConfig(t)

	rep := Doctor(context.Background(), cfg, fakeChannel{resp: pub[:8]}, 2*time.Second)
	if rep.KeyMatches {
		t.Fatal("no debería aceptar una clave corta")
	}
	if !IsDamaged(rep.Err) {
		t.Fatalf("error inesperado: %v", rep.Err)
	}
	if !strings.Contains(rowValue(rep, "clave del servidor"), "respuesta inválida") {
		t.Fatalf("fila de la clave: %q", rowValue(rep, "clave del servidor"))
	}
}

// Sin clave fija en el binario, el diagnóstico lo avisa.
func TestDoctorWithoutPinnedKey(t *testing.T) {
	_, pub, err := crypto.GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	anterior := PinnedServerKeyHex
	PinnedServerKeyHex = ""
	t.Cleanup(func() { PinnedServerKeyHex = anterior })
	t.Setenv(AllowKeyEnv, "")
	cfg := doctorConfig(t)

	rep := Doctor(context.Background(), cfg, fakeChannel{resp: pub}, 2*time.Second)
	if rep.KeyMatches {
		t.Fatal("sin clave fija no se puede comparar")
	}
	if !errors.Is(rep.Err, ErrServerKeyMissing) {
		t.Fatalf("error inesperado: %v", rep.Err)
	}
	if !strings.Contains(rowValue(rep, "clave del servidor"), "no lleva clave fija") {
		t.Fatalf("fila de la clave: %q", rowValue(rep, "clave del servidor"))
	}
}

// Un canal lento gasta el tiempo de espera y se informa, sin bloquearse.
func TestDoctorStopsAtTimeout(t *testing.T) {
	_, pub, err := crypto.GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(AllowKeyEnv, hex.EncodeToString(pub))
	cfg := doctorConfig(t)

	start := time.Now()
	rep := Doctor(context.Background(), cfg, fakeChannel{resp: pub, delay: 2 * time.Second}, 50*time.Millisecond)
	if time.Since(start) > time.Second {
		t.Fatalf("el diagnóstico esperó %s", time.Since(start))
	}
	if rep.ServerReached {
		t.Fatal("un canal lento no cuenta como respuesta")
	}
	if !IsNoResponse(rep.Err) {
		t.Fatalf("error inesperado: %v", rep.Err)
	}
}
