// Package version tiene la versión del programa compartida por cliente y servidor.
package version

// Version es la versión actual de zdl. Es la única fuente de la versión.
// Se puede cambiar al compilar, para no tocarla a mano:
//
//	go build -ldflags "-X github.com/techdev-ortiz/zdl/internal/version.Version=v0.2.0" ./cmd/zdl
//
// El Makefile la toma de la etiqueta de git y el flujo de publicación también.
var Version = "0.1.0"
