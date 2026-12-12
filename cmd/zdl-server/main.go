// Comando zdl-server: servidor de control y administración de licencias.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/techdev-ortiz/zdl/internal/server"
	"github.com/techdev-ortiz/zdl/internal/store"
	"github.com/techdev-ortiz/zdl/internal/version"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		return serve()
	}
	switch args[0] {
	case "serve", "start":
		return serve()
	case "license", "licencia":
		return licenseCmd(args[1:])
	case "keys", "claves":
		return keysCmd(args[1:])
	case "version", "--version", "-V":
		fmt.Printf("zdl-server %s\n", version.Version)
		return 0
	case "help", "--help", "-h":
		usage(os.Stdout)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "comando desconocido: %s\n", args[0])
		usage(os.Stderr)
		return 1
	}
}

func usage(w *os.File) {
	fmt.Fprint(w, `zdl-server — servidor de control de zdl

Uso:
  zdl-server                       arranca el servidor
  zdl-server license new --name "..."   crea una licencia e imprime la clave
  zdl-server license list          lista las licencias
  zdl-server license revoke <clave>     revoca una licencia
  zdl-server keys generate         crea el par de claves fijo e imprime la clave pública
  zdl-server keys show             imprime la clave pública y su huella
  zdl-server version               muestra la versión

Variables de entorno (o archivo .env):
  ZDL_DNS_ADDR    dirección del canal DNS (por defecto 127.0.0.1:5353)
  ZDL_DOMAIN      dominio del canal (por defecto dns.techdev.cu)
  ZDL_DB_PATH     ruta de la base SQLite (por defecto zdl.db)
  ZDL_KEY_PATH    ruta de la clave fija del servidor (por defecto zdl-key.txt)
  ZDL_HTTP_ADDR   dirección del panel (por defecto 127.0.0.1:8080)
  ZDL_PANEL_EMAIL correo que puede entrar al panel
  ZDL_SMTP_HOST   servidor de correo saliente
  ZDL_SMTP_PORT   puerto del correo saliente
  ZDL_SMTP_USER   usuario del correo saliente
  ZDL_SMTP_PASS   clave del correo saliente (secreto)
  ZDL_SMTP_FROM   remitente del correo saliente
  ZDL_ENABLE_LOCAL_METHOD  1 activa el método de prueba local
`)
}

func serve() int {
	cfg, err := server.LoadConfig()
	if err != nil {
		fmt.Fprintln(os.Stderr, "error: "+err.Error())
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := server.Run(ctx, cfg); err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintln(os.Stderr, "error: "+err.Error())
		return 1
	}
	return 0
}

func licenseCmd(args []string) int {
	cfg, err := server.LoadConfig()
	if err != nil {
		fmt.Fprintln(os.Stderr, "error: "+err.Error())
		return 1
	}
	if len(args) == 0 {
		usage(os.Stderr)
		return 1
	}

	st, err := store.Open(cfg.DBPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error: "+err.Error())
		return 1
	}
	defer st.Close()

	switch args[0] {
	case "new", "crear":
		name := ""
		for i := 1; i < len(args); i++ {
			switch args[i] {
			case "--name", "-n":
				if i+1 >= len(args) {
					fmt.Fprintln(os.Stderr, "error: falta el nombre")
					return 1
				}
				i++
				name = args[i]
			default:
				name = args[i]
			}
		}
		lic, err := server.NewLicense(st, name)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error: "+err.Error())
			return 1
		}
		fmt.Println(lic.Key)
		fmt.Fprintf(os.Stderr, "licencia creada para %q\n", name)
		return 0

	case "list", "ls":
		lics, err := st.ListLicenses()
		if err != nil {
			fmt.Fprintln(os.Stderr, "error: "+err.Error())
			return 1
		}
		if err := server.PrintLicenses(os.Stdout, lics); err != nil {
			fmt.Fprintln(os.Stderr, "error: "+err.Error())
			return 1
		}
		return 0

	case "revoke", "revocar":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "error: falta la clave")
			return 1
		}
		key := store.NormalizeKey(args[1])
		if err := st.RevokeLicense(key); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				fmt.Fprintln(os.Stderr, "error: no existe esa licencia")
				return 1
			}
			fmt.Fprintln(os.Stderr, "error: "+err.Error())
			return 1
		}
		lic, _ := st.LicenseByKey(key)
		_ = st.AddEvent(lic.ID, "licencia_revocada", key)
		fmt.Println("licencia revocada: " + key)
		return 0

	default:
		usage(os.Stderr)
		return 1
	}
}
