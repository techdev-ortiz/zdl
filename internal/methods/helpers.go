package methods

import (
	"bytes"
	"io"
	"strings"
)

func trim(s string) string { return strings.TrimSpace(s) }

// bytesReader devuelve un lector sobre los bytes dados sin copiarlos.
func bytesReader(b []byte) io.Reader { return bytes.NewReader(b) }

// writerBuffer junta lo descargado en memoria.
type writerBuffer struct {
	b []byte
}

func (w *writerBuffer) Write(p []byte) (int, error) {
	w.b = append(w.b, p...)
	return len(p), nil
}
