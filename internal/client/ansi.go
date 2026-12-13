package client

import (
	"io"
	"os"
)

// ansiSupported decide si se pueden escribir secuencias ANSI en la salida.
// recibe los datos ya resueltos para que la prueba no necesite una terminal.
// enableVT activa el procesamiento de terminal virtual y dice si quedó activo.
func ansiSupported(isTTY, noColor bool, enableVT func() bool) bool {
	if noColor || !isTTY {
		return false
	}
	return enableVT()
}

// ANSIEnabled indica si la salida admite colores y secuencias de escape.
//
// En Windows activa antes el procesamiento de terminal virtual de la consola
// (SetConsoleMode con ENABLE_VIRTUAL_TERMINAL_PROCESSING). Si la salida no es
// una consola real, o la activación falla, devuelve false y el cliente escribe
// texto sin códigos de escape.
func ANSIEnabled(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	return ansiSupported(IsTerminal(f), os.Getenv("NO_COLOR") != "", func() bool {
		return enableVirtualTerminal(f)
	})
}
