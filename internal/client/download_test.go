package client

import (
	"net/http"
	"testing"
)

func makeResponse(contentType string) *http.Response {
	return &http.Response{Header: http.Header{"Content-Type": []string{contentType}}}
}

// La página del método entrega el archivo como text/plain. Si el tamaño
// coincide, la parte es buena y no es una página de error.
func TestLooksLikeErrorPagePlainTextWithMatchingSize(t *testing.T) {
	body := []byte("esto es el archivo, no una página")
	if looksLikeErrorPage(makeResponse("text/plain; charset=utf-8"), body, int64(len(body))) {
		t.Fatal("una parte text/plain del tamaño esperado no es una página de error")
	}
}

func TestLooksLikeErrorPageRejectsErrorContentTypes(t *testing.T) {
	body := []byte("corto")
	for _, ct := range []string{"application/json", "text/html; charset=utf-8", "application/xml"} {
		if !looksLikeErrorPage(makeResponse(ct), body, 100) {
			t.Fatalf("con tamaño distinto, %q debe tratarse como página de error", ct)
		}
	}
}

// Si el tamaño no cuadra, se mira el cuerpo: un aviso JSON o un HTML.
func TestLooksLikeErrorPageChecksBodyWhenSizeDiffers(t *testing.T) {
	if !looksLikeErrorPage(makeResponse("application/octet-stream"), []byte(`  {"error":"sesión"}`), 100) {
		t.Fatal("un cuerpo JSON con tamaño distinto es una página de error")
	}
	if looksLikeErrorPage(makeResponse("application/octet-stream"), []byte("datos"), 100) {
		t.Fatal("un cuerpo normal con tamaño distinto es solo una parte corta")
	}
}
