// Comando zdl: cliente del descargador zero-rated.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/techdev-ortiz/zdl/internal/client"
	"github.com/techdev-ortiz/zdl/internal/protocol"
	"github.com/techdev-ortiz/zdl/internal/store"
	"github.com/techdev-ortiz/zdl/internal/transport"
	"github.com/techdev-ortiz/zdl/internal/version"
)

// Códigos de salida del cliente.
const (
	codeOK           = 0
	codeError        = 1
	codeUnauthorized = 2
	codeNoDNS        = 3
	codeNoMethods    = 4
	codeDamaged      = 5
)

type options struct {
	Output  string
	Resume  bool
	Parts   int
	Silence bool
	Verbose bool
	Test    bool
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, out, errw io.Writer) int {
	opts, positional, wantHelp, wantVersion, err := parseArgs(args)
	if err != nil {
		fmt.Fprintln(errw, "error: "+err.Error())
		fmt.Fprintln(errw, "usa `zdl --help` para ver los comandos.")
		return codeError
	}
	if wantVersion {
		fmt.Fprintf(out, "zdl %s · servidor %s\n", version.Version, client.PinnedKeyLabel())
		return codeOK
	}
	if wantHelp || len(positional) == 0 {
		printHelp(out)
		return codeOK
	}

	cfg, err := client.Load()
	if err != nil {
		fmt.Fprintln(errw, "error: "+err.Error())
		return codeError
	}
	if !client.HasPinnedKey() {
		fmt.Fprintln(errw, "aviso: este binario no lleva la clave fija del servidor.")
		fmt.Fprintln(errw, "Solo sirve para desarrollo. Compila con: make build ZDL_SERVER_PUBKEY=<hex>")
	}

	width := client.TerminalWidth(out)
	// ANSIEnabled activa el terminal virtual en Windows y devuelve false si
	// la salida no es una consola o si la activación falla.
	ansi := client.ANSIEnabled(out)
	colored := ansi

	switch positional[0] {
	case "key":
		return cmdKey(cfg, positional[1:], out, errw)
	case "server":
		return cmdServer(cfg, positional[1:], out, errw)
	case "test":
		if !opts.Silence {
			client.PlayIntro(out, width, colored, ansi)
		}
		return cmdTest(cfg, opts, out, errw)
	case "doctor":
		return cmdDoctor(cfg, out, errw)
	case "update":
		if !opts.Silence {
			client.PlayIntro(out, width, colored, ansi)
		}
		fmt.Fprintln(out, "zdl ya está en la versión "+version.Version+".")
		fmt.Fprintln(out, "La actualización automática llega en una tarea posterior.")
		return codeOK
	case "help":
		printHelp(out)
		return codeOK
	}

	link := positional[0]
	if !strings.HasPrefix(link, "http://") && !strings.HasPrefix(link, "https://") {
		fmt.Fprintf(errw, "error: enlace no válido: %s\n", link)
		return codeError
	}
	return cmdDownload(cfg, opts, link, width, colored, out, errw)
}

func cmdKey(cfg *client.Config, rest []string, out, errw io.Writer) int {
	if len(rest) == 0 {
		if cfg.License == "" {
			fmt.Fprintln(out, "Licencia: (sin licencia)")
			fmt.Fprintln(out, "Guarda una con: zdl key ZDL-XXXX-XXXX-XXXX-XXXX")
			return codeOK
		}
		fmt.Fprintln(out, "Licencia: "+protocol.Mask(cfg.License))
		return codeOK
	}
	key := store.NormalizeKey(rest[0])
	if !store.ValidKey(key) {
		fmt.Fprintln(errw, "error: la clave no tiene el formato ZDL-XXXX-XXXX-XXXX-XXXX")
		return codeError
	}
	cfg.License = key
	if err := cfg.Save(); err != nil {
		fmt.Fprintln(errw, "error: "+err.Error())
		return codeError
	}
	fmt.Fprintln(out, "Licencia guardada: "+protocol.Mask(key))
	return codeOK
}

func cmdServer(cfg *client.Config, rest []string, out, errw io.Writer) int {
	if len(rest) == 0 {
		fmt.Fprintln(out, "Servidor: "+cfg.Server)
		return codeOK
	}
	domain := strings.TrimSpace(rest[0])
	domain = strings.TrimSuffix(domain, ".")
	if domain == "" || strings.ContainsAny(domain, " /\\") || !strings.Contains(domain, ".") {
		fmt.Fprintln(errw, "error: dominio no válido")
		return codeError
	}
	cfg.Server = domain
	if err := cfg.Save(); err != nil {
		fmt.Fprintln(errw, "error: "+err.Error())
		return codeError
	}
	fmt.Fprintln(out, "Servidor guardado: "+domain)
	return codeOK
}

func cmdTest(cfg *client.Config, opts options, out, errw io.Writer) int {
	conn, code := openConn(cfg, out, errw)
	if conn == nil {
		return code
	}
	defer conn.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	ack, err := conn.Greeting(ctx)
	if err != nil {
		return reportError(err, out, errw)
	}

	rtt, pingErr := conn.Ping(ctx)

	fmt.Fprintln(out, "")
	fmt.Fprintln(out, "Servidor:            "+cfg.Server)
	fmt.Fprintln(out, "Huella del servidor: "+conn.ServerKeyFingerprint)
	fmt.Fprintln(out, "Clave del servidor:  la clave fijada en el cliente coincide")
	fmt.Fprintln(out, "Versión del servidor: "+ack.ServerVersion)
	fmt.Fprintln(out, "Licencia:            "+protocol.Mask(cfg.License))
	estado := "autorizada"
	if !ack.Authorized {
		estado = "no autorizada"
	}
	fmt.Fprintln(out, "Estado:              "+estado)
	fmt.Fprintf(out, "Métodos configurados: %d\n", ack.Methods)
	if pingErr == nil {
		fmt.Fprintf(out, "Latido:              %.0f ms\n", float64(rtt.Microseconds())/1000)
	}
	fmt.Fprintln(out, "Canal:               cifrado (X25519 + XChaCha20-Poly1305)")
	if ack.Methods == 0 {
		fmt.Fprintln(out, "")
		fmt.Fprintln(out, "No hay métodos configurados en el servidor.")
		fmt.Fprintln(out, "El canal y la licencia funcionan; la descarga real llega en la siguiente tarea.")
	}
	return codeOK
}

// cmdDoctor muestra en una tabla el estado del equipo y del canal de control.
// No abre sesión: solo pide la clave pública del servidor.
func cmdDoctor(cfg *client.Config, out, errw io.Writer) int {
	tr := transport.NewDNS(cfg.Server, cfg.ResolverAddress())
	defer tr.Close()

	report := client.Doctor(context.Background(), cfg, tr, 5*time.Second)

	fmt.Fprintf(out, "Diagnóstico de zdl %s\n\n", version.Version)
	ancho := 0
	for _, row := range report.Rows {
		if len(row.Pregunta) > ancho {
			ancho = len(row.Pregunta)
		}
	}
	for _, row := range report.Rows {
		estado := "ok"
		if !row.OK {
			estado = "revisar"
		}
		fmt.Fprintf(out, "  %-*s  %-7s  %s\n", ancho, row.Pregunta, estado, row.Valor)
	}
	fmt.Fprintln(out, "")

	switch {
	case report.Err == nil:
		fmt.Fprintln(out, "Todo bien: el canal responde y la clave es la del servidor.")
		return codeOK
	case client.IsNoResponse(report.Err):
		fmt.Fprintln(errw, "Sin respuesta del servidor DNS de control.")
		fmt.Fprintln(errw, "Comprueba la conexión, el dominio con `zdl server` y la variable ZDL_RESOLVER.")
		fmt.Fprintln(errw, report.Err.Error())
		return codeNoDNS
	case client.IsKeyMismatch(report.Err):
		fmt.Fprintln(errw, "La clave del servidor no es la fija del binario.")
		fmt.Fprintln(errw, "O el servidor es otro, o el binario se compiló con otra clave. No sigas: puede ser un ataque de intermediario.")
		fmt.Fprintln(errw, report.Err.Error())
		return codeError
	default:
		fmt.Fprintln(errw, report.Err.Error())
		return codeError
	}
}

func cmdDownload(cfg *client.Config, opts options, link string, width int, colored bool, out, errw io.Writer) int {
	if cfg.License == "" {
		fmt.Fprintln(errw, "error: no hay licencia guardada.")
		fmt.Fprintln(errw, "Guarda una con: zdl key ZDL-XXXX-XXXX-XXXX-XXXX")
		return codeUnauthorized
	}
	if !opts.Silence {
		client.PlayIntro(out, width, colored, client.ANSIEnabled(out))
	}

	conn, code := openConn(cfg, out, errw)
	if conn == nil {
		return code
	}
	defer conn.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	ack, err := conn.Greeting(ctx)
	if err != nil {
		return reportError(err, out, errw)
	}
	if ack.Methods == 0 {
		fmt.Fprintln(errw, "Ningún método responde: el servidor no tiene páginas configuradas.")
		return codeNoMethods
	}

	result, err := client.Download(ctx, conn, link, client.DownloadOptions{
		Output:  opts.Output,
		Parts:   opts.Parts,
		Resume:  opts.Resume,
		Verbose: opts.Verbose && !opts.Silence,
	}, out)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			fmt.Fprintln(errw, "Descarga interrumpida. Sigue con `zdl -c "+link+"`.")
			return codeError
		}
		return reportError(err, out, errw)
	}
	if !opts.Silence {
		fmt.Fprintf(out, "%s listo · %s · %s · %s/s de media\n",
			result.Path,
			client.HumanBytes(float64(result.Size)),
			client.HumanDuration(result.Elapsed),
			client.HumanBytes(result.AvgBps),
		)
	}
	return codeOK
}

func openConn(cfg *client.Config, out, errw io.Writer) (*client.Conn, int) {
	tr := transport.NewDNS(cfg.Server, cfg.ResolverAddress())
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	conn, err := client.Connect(ctx, tr, cfg.License, cfg.Fingerprint, version.Version)
	if err != nil {
		return nil, reportError(err, out, errw)
	}
	return conn, codeOK
}

func reportError(err error, out, errw io.Writer) int {
	switch {
	case client.IsKeyMismatch(err):
		fmt.Fprintln(errw, "La clave pública del servidor no es la esperada.")
		fmt.Fprintln(errw, "Puede ser un ataque de intermediario o un servidor distinto.")
		fmt.Fprintln(errw, err.Error())
		return codeError
	case client.IsUnauthorized(err):
		fmt.Fprintln(errw, "Licencia no autorizada.")
		fmt.Fprintln(errw, err.Error())
		return codeUnauthorized
	case client.IsNoResponse(err):
		fmt.Fprintln(errw, "Sin respuesta del servidor DNS.")
		fmt.Fprintln(errw, "Comprueba tu conexión o el dominio configurado con `zdl server`.")
		return codeNoDNS
	case client.IsDamaged(err):
		fmt.Fprintln(errw, "Archivo dañado o respuesta manipulada.")
		fmt.Fprintln(errw, err.Error())
		return codeDamaged
	case errors.Is(err, client.ErrNoMethods):
		fmt.Fprintln(errw, "Ningún método responde ahora mismo.")
		fmt.Fprintln(errw, "Los métodos del servidor están caídos. Prueba más tarde.")
		return codeNoMethods
	case errors.Is(err, client.ErrJobFailed):
		fmt.Fprintln(errw, "El servidor no pudo preparar la descarga.")
		fmt.Fprintln(errw, err.Error())
		return codeError
	case errors.Is(err, context.DeadlineExceeded):
		fmt.Fprintln(errw, "Sin respuesta del servidor DNS.")
		return codeNoDNS
	default:
		fmt.Fprintln(errw, "error: "+err.Error())
		return client.ExitCode(err)
	}
}

func parseArgs(args []string) (options, []string, bool, bool, error) {
	var (
		opts    = options{Parts: 5}
		pos     []string
		help    bool
		version bool
	)
	i := 0
	for i < len(args) {
		arg := args[i]
		switch {
		case arg == "--help" || arg == "-h" || arg == "help":
			help = true
		case arg == "--version" || arg == "-V" || arg == "version":
			version = true
		case arg == "-o" || arg == "--output":
			if i+1 >= len(args) {
				return opts, nil, false, false, errors.New("falta el valor de " + arg)
			}
			i++
			opts.Output = args[i]
		case strings.HasPrefix(arg, "--output="):
			opts.Output = strings.TrimPrefix(arg, "--output=")
		case arg == "-c" || arg == "--continue":
			opts.Resume = true
		case arg == "-p" || arg == "--parts":
			if i+1 >= len(args) {
				return opts, nil, false, false, errors.New("falta el valor de " + arg)
			}
			i++
			n, err := parsePositive(args[i])
			if err != nil {
				return opts, nil, false, false, errors.New("número de partes no válido")
			}
			opts.Parts = n
		case strings.HasPrefix(arg, "--parts="):
			n, err := parsePositive(strings.TrimPrefix(arg, "--parts="))
			if err != nil {
				return opts, nil, false, false, errors.New("número de partes no válido")
			}
			opts.Parts = n
		case arg == "-q" || arg == "--silence":
			opts.Silence = true
		case arg == "-v" || arg == "--verbose":
			opts.Verbose = true
		case arg == "--test":
			opts.Test = true
		case strings.HasPrefix(arg, "-"):
			return opts, nil, false, false, errors.New("opción desconocida: " + arg)
		default:
			pos = append(pos, arg)
		}
		i++
	}
	return opts, pos, help, version, nil
}

func parsePositive(s string) (int, error) {
	n := 0
	if s == "" {
		return 0, errors.New("vacío")
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, errors.New("no es un número")
		}
		n = n*10 + int(c-'0')
	}
	if n < 1 || n > 64 {
		return 0, errors.New("fuera de rango")
	}
	return n, nil
}

func printHelp(w io.Writer) {
	fmt.Fprintf(w, `zdl %s — descargador zero-rated

Uso:
  zdl <enlace> [opciones]       descarga un archivo
  zdl key <clave>               guarda la licencia
  zdl key                       muestra la licencia guardada
  zdl server <dominio>          cambia el servidor
  zdl server                    muestra el servidor
  zdl test                      prueba la conexión con el servidor
  zdl doctor                    diagnóstico: versión, configuración y canal
  zdl update                    busca una versión nueva
  zdl --version                 muestra la versión
  zdl --help                    muestra esta ayuda

Opciones de descarga:
  -o, --output <archivo>        nombre del archivo de salida
  -c, --continue                continúa una descarga empezada
  -p, --parts <n>               número de partes en paralelo (1 a 64)
  -q, --silence                 sin animación ni barra
  -v, --verbose                 detalle por parte y método

Códigos de salida:
  0 bien            1 error general     2 licencia no autorizada
  3 sin respuesta DNS    4 ningún método responde    5 archivo dañado

Configuración: ~/.config/zdl/config.json (Linux y Termux),
%%APPDATA%%\zdl\config.json (Windows), permiso 600.
`, version.Version)
}
