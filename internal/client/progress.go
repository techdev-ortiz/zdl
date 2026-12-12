package client

import (
	"fmt"
	"strings"
	"time"
)

// Progress son los datos de la pantalla de descarga.
type Progress struct {
	// Percent va de 0 a 100.
	Percent float64
	// AvgBps es la velocidad media en bytes por segundo.
	AvgBps float64
	// CurBps es la velocidad actual en bytes por segundo.
	CurBps float64
	// Ready es el número de partes listas.
	Ready int
	// Total es el número de partes del plan.
	Total int
	// Methods es el número de métodos activos.
	Methods int
	// ETA es el tiempo que falta.
	ETA time.Duration
}

// HumanBytes pasa bytes a un texto corto: "1.2 MB".
func HumanBytes(v float64) string {
	const unit = 1024.0
	if v < unit {
		return fmt.Sprintf("%.0f B", v)
	}
	units := []string{"KB", "MB", "GB", "TB"}
	value := v
	for _, u := range units {
		value /= unit
		if value < unit {
			return fmt.Sprintf("%.1f %s", value, u)
		}
	}
	return fmt.Sprintf("%.1f PB", value/unit)
}

// HumanDuration pasa una duración a un texto corto: "1m 20s".
func HumanDuration(d time.Duration) string {
	if d <= 0 {
		return "0s"
	}
	if d < time.Second {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	d = d.Round(time.Second)
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	s := int(d.Seconds()) % 60
	switch {
	case h > 0:
		return fmt.Sprintf("%dh %dm", h, m)
	case m > 0:
		return fmt.Sprintf("%dm %ds", m, s)
	default:
		return fmt.Sprintf("%ds", s)
	}
}

// Bar dibuja una barra de porcentaje con degradado azul.
func Bar(percent float64, width int, colored bool) string {
	if width < 1 {
		width = 1
	}
	if percent < 0 {
		percent = 0
	}
	if percent > 100 {
		percent = 100
	}
	filled := int(float64(width) * percent / 100)
	var b strings.Builder
	for i := 0; i < width; i++ {
		if i < filled {
			if colored {
				t := 0.15 + float64(i)/float64(width)*0.75
				b.WriteString(fg(gradientAt(t)))
				b.WriteString("\u2588")
				b.WriteString(ansiReset)
			} else {
				b.WriteString("\u2588")
			}
		} else {
			b.WriteString("\u2591")
		}
	}
	return b.String()
}

// Line arma la línea única de la pantalla de descarga.
// Nunca pasa de width columnas: quita datos de la derecha si no caben.
func (p Progress) Line(width int, colored bool) string {
	if width < 25 {
		width = 25
	}
	barWidth := width / 3
	if barWidth < 8 {
		barWidth = 8
	}
	if barWidth > 24 {
		barWidth = 24
	}

	line := Bar(p.Percent, barWidth, colored) + fmt.Sprintf(" %3.0f%%", p.Percent)

	parts := []string{fmt.Sprintf("%3.0f%%", p.Percent)}
	_ = parts

	extra := []string{
		HumanBytes(p.CurBps) + "/s ahora",
		HumanBytes(p.AvgBps) + "/s media",
		fmt.Sprintf("%d/%d partes", p.Ready, p.Total),
		fmt.Sprintf("%d m\u00e9todos", p.Methods),
		"faltan " + HumanDuration(p.ETA),
	}
	for _, seg := range extra {
		candidate := line + " \u00b7 " + seg
		if VisibleLen(candidate) > width {
			break
		}
		line = candidate
	}
	return clip(line, width)
}

// Summary arma el resumen de una línea al terminar.
func (p Progress) Summary(file string) string {
	if file == "" {
		file = "archivo"
	}
	return fmt.Sprintf("%s listo \u00b7 %d partes \u00b7 %s de media", file, p.Ready, HumanBytes(p.AvgBps)+"/s")
}
