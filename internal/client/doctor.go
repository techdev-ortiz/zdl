package client

import (
	"context"
	"fmt"
	"time"

	"github.com/techdev-ortiz/zdl/internal/crypto"
	"github.com/techdev-ortiz/zdl/internal/protocol"
	"github.com/techdev-ortiz/zdl/internal/transport"
	"github.com/techdev-ortiz/zdl/internal/version"
)

// DoctorRow es una fila del diagnóstico de `zdl doctor`.
type DoctorRow struct {
	// Pregunta es lo que se comprueba.
	Pregunta string
	// Valor es lo que se encontró.
	Valor string
	// OK es falso cuando esa fila tiene un problema.
	OK bool
}

// DoctorReport es el resultado del diagnóstico.
type DoctorReport struct {
	Rows []DoctorRow
	// ResponseMS es lo que tardó el canal de control, en milisegundos.
	ResponseMS float64
	// ServerReached dice si el servidor DNS de control contestó.
	ServerReached bool
	// KeyMatches dice si la clave del servidor es la fija del binario.
	KeyMatches bool
	// Err explica el primer problema encontrado.
	Err error
}

// Doctor revisa el equipo y el canal de control sin abrir sesión ni gastar
// licencia. Solo pide la clave pública del servidor, que va en claro.
func Doctor(ctx context.Context, cfg *Config, tr transport.Transport, timeout time.Duration) DoctorReport {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	var rep DoctorReport
	if cfg == nil {
		cfg = DefaultConfig()
	}

	rep.Rows = append(rep.Rows, DoctorRow{Pregunta: "versión", Valor: version.Version, OK: true})

	path, err := ConfigPath()
	if err != nil {
		rep.Rows = append(rep.Rows, DoctorRow{Pregunta: "config.json", Valor: err.Error()})
	} else {
		rep.Rows = append(rep.Rows, DoctorRow{Pregunta: "config.json", Valor: path, OK: true})
	}

	licencia := protocol.Mask(cfg.License)
	rep.Rows = append(rep.Rows, DoctorRow{
		Pregunta: "licencia",
		Valor:    licencia,
		OK:       cfg.License != "",
	})

	rep.Rows = append(rep.Rows, DoctorRow{
		Pregunta: "huella del equipo",
		Valor:    orDash(cfg.Fingerprint),
		OK:       cfg.Fingerprint != "",
	})

	servidor := cfg.Server
	if servidor == "" {
		servidor = DefaultServer
	}
	if resolver := cfg.ResolverAddress(); resolver != "" {
		servidor += " (" + resolver + ")"
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	start := time.Now()
	pub, callErr := tr.Exchange(ctx, []byte(protocol.BootstrapRequest))
	rep.ResponseMS = float64(time.Since(start).Microseconds()) / 1000

	if callErr != nil || len(pub) == 0 {
		detalle := "sin respuesta"
		if callErr != nil {
			detalle = callErr.Error()
		}
		rep.Rows = append(rep.Rows, DoctorRow{
			Pregunta: "servidor DNS",
			Valor:    fmt.Sprintf("no responde (%s) · %s", servidor, detalle),
		})
		rep.Rows = append(rep.Rows, DoctorRow{
			Pregunta: "clave del servidor",
			Valor:    "no se pudo comprobar: el servidor no contestó",
		})
		rep.Err = fmt.Errorf("%w: %v", ErrNoResponse, callErr)
		return rep
	}

	rep.ServerReached = true
	rep.Rows = append(rep.Rows, DoctorRow{
		Pregunta: "servidor DNS",
		Valor:    fmt.Sprintf("responde en %.0f ms · %s", rep.ResponseMS, servidor),
		OK:       true,
	})

	expected, source, keyErr := ExpectedServerKey()
	switch {
	case keyErr != nil:
		rep.Rows = append(rep.Rows, DoctorRow{
			Pregunta: "clave del servidor",
			Valor:    "el binario no lleva clave fija (solo desarrollo)",
		})
		rep.Err = keyErr
	case len(pub) != crypto.KeySize:
		rep.Rows = append(rep.Rows, DoctorRow{
			Pregunta: "clave del servidor",
			Valor:    fmt.Sprintf("respuesta inválida: %d bytes de %d", len(pub), crypto.KeySize),
		})
		rep.Err = fmt.Errorf("%w: clave del servidor inválida", ErrDamaged)
	case VerifyServerKey(pub) == nil:
		rep.KeyMatches = true
		rep.Rows = append(rep.Rows, DoctorRow{
			Pregunta: "clave del servidor",
			Valor:    "coincide con la fija · " + crypto.KeyFingerprint(pub),
			OK:       true,
		})
	default:
		rep.Rows = append(rep.Rows, DoctorRow{
			Pregunta: "clave del servidor",
			Valor: fmt.Sprintf("no coincide: esperada %s, recibida %s · %s",
				crypto.KeyFingerprint(expected), crypto.KeyFingerprint(pub), source),
		})
		rep.Err = ErrServerKeyMismatch
	}
	return rep
}

func orDash(v string) string {
	if v == "" {
		return "(sin dato)"
	}
	return v
}
