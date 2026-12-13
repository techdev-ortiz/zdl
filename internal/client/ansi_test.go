package client

import (
	"bytes"
	"strings"
	"testing"
)

// Salida no interactiva: nunca se escriben colores, aunque la consola se
// pudiera activar. Es el caso de una tubería o de un archivo.
func TestANSISupportedNotInteractive(t *testing.T) {
	called := false
	got := ansiSupported(false, false, func() bool {
		called = true
		return true
	})
	if got {
		t.Fatal("una salida no interactiva no debe llevar colores")
	}
	if called {
		t.Fatal("no se debe tocar la consola si la salida no es una terminal")
	}
}

func TestANSISupportedNoColor(t *testing.T) {
	got := ansiSupported(true, true, func() bool {
		t.Fatal("no se debe activar la consola con NO_COLOR")
		return true
	})
	if got {
		t.Fatal("NO_COLOR debe quitar los colores")
	}
}

// Windows: la consola acepta la activación del terminal virtual.
func TestANSISupportedWindowsVirtualTerminalActive(t *testing.T) {
	if !ansiSupported(true, false, func() bool { return true }) {
		t.Fatal("con la consola activada se deben escribir colores")
	}
}

// Windows: SetConsoleMode falla (consola vieja, salida redirigida de verdad).
// Hay que seguir escribiendo texto sin secuencias de escape.
func TestANSISupportedWindowsVirtualTerminalFails(t *testing.T) {
	if ansiSupported(true, false, func() bool { return false }) {
		t.Fatal("si la activación falla no se deben escribir colores")
	}
}

func TestANSIEnabledNonFileWriter(t *testing.T) {
	var buf bytes.Buffer
	if ANSIEnabled(&buf) {
		t.Fatal("un escritor que no es archivo no debe llevar colores")
	}
	if code := runBanner(&buf); code != "" {
		t.Fatalf("el rótulo lleva una secuencia de escape: %q", code)
	}
}

// runBanner dibuja el rótulo sin color y devuelve el primer escape que tenga.
func runBanner(w *bytes.Buffer) string {
	PlayIntro(w, 80, false, false)
	if i := strings.IndexByte(w.String(), 0x1b); i >= 0 {
		return w.String()[i:]
	}
	return ""
}
