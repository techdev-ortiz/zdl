//go:build windows

package client

import (
	"os"

	"golang.org/x/sys/windows"
)

// enableVirtualTerminal activa el procesamiento de terminal virtual de la
// consola de Windows. Sin él, la consola escribe los códigos ANSI tal cual
// (se ve "\x1b[32m" o un carácter raro antes del corchete).
//
// Devuelve true si la consola ya lo tenía activo o si se activó ahora.
// Devuelve false si no es una consola o si SetConsoleMode falla: en ese caso
// el cliente escribe texto sin secuencias de escape.
func enableVirtualTerminal(f *os.File) bool {
	h := windows.Handle(f.Fd())
	var mode uint32
	if err := windows.GetConsoleMode(h, &mode); err != nil {
		return false
	}
	if mode&windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING != 0 {
		return true
	}
	if err := windows.SetConsoleMode(h, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING); err != nil {
		return false
	}
	return true
}
