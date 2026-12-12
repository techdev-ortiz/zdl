package main

import (
	"fmt"
	"os"

	"github.com/techdev-ortiz/zdl/internal/server"
)

// keysCmd gestiona el par de claves fijo del servidor.
func keysCmd(args []string) int {
	cfg, err := server.LoadConfig()
	if err != nil {
		fmt.Fprintln(os.Stderr, "error: "+err.Error())
		return 1
	}
	path := cfg.KeyPath
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "uso: zdl-server keys generate | show")
		return 1
	}

	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--out", "--key", "-o":
			if i+1 < len(args) {
				i++
				path = args[i]
			}
		}
	}

	switch args[0] {
	case "generate", "generar":
		if _, err := os.Stat(path); err == nil {
			fmt.Fprintf(os.Stderr, "ya existe una clave en %s; no se sobrescribe\n", path)
			return 1
		}
		if err := server.GenerateKeys(path, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "error: "+err.Error())
			return 1
		}
		fmt.Fprintf(os.Stderr, "clave guardada en %s (permiso 600)\n", path)
		fmt.Fprintln(os.Stderr, "guarda la clave pública en el secreto ZDL_SERVER_PUBKEY del repositorio")
		return 0
	case "show", "mostrar":
		key, err := server.ShowKeys(path)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error: "+err.Error())
			return 1
		}
		if err := server.PrintKeys(key, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "error: "+err.Error())
			return 1
		}
		return 0
	default:
		fmt.Fprintln(os.Stderr, "uso: zdl-server keys generate | show")
		return 1
	}
}
