//go:build !windows

package client

import "os"

// enableVirtualTerminal no hace falta en Linux, Termux ni macOS: la terminal
// ya entiende las secuencias ANSI. Se llega aquí solo si la salida es una
// terminal real, así que no hay nada que activar.
func enableVirtualTerminal(f *os.File) bool {
	return true
}
