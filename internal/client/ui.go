package client

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/term"
)

const ansiReset = "\x1b[0m"

type rgb struct{ r, g, b uint8 }

var gradientStops = []rgb{
	{8, 28, 88},
	{21, 101, 216},
	{46, 162, 255},
	{150, 226, 255},
}

func gradientAt(t float64) rgb {
	t = t - float64(int(t))
	if t < 0 {
		t += 1
	}
	segments := len(gradientStops) - 1
	pos := t * float64(segments)
	i := int(pos)
	if i >= segments {
		i = segments - 1
	}
	frac := pos - float64(i)
	a := gradientStops[i]
	b := gradientStops[i+1]
	return rgb{
		r: uint8(float64(a.r) + (float64(b.r)-float64(a.r))*frac),
		g: uint8(float64(a.g) + (float64(b.g)-float64(a.g))*frac),
		b: uint8(float64(a.b) + (float64(b.b)-float64(a.b))*frac),
	}
}

func fg(c rgb) string {
	return fmt.Sprintf("\x1b[38;2;%d;%d;%dm", c.r, c.g, c.b)
}

// VisibleLen cuenta los caracteres visibles de una cadena, sin códigos ANSI.
func VisibleLen(s string) int {
	n := 0
	for i := 0; i < len(s); {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && !(s[j] >= '@' && s[j] <= '~') {
				j++
			}
			i = j + 1
			continue
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
		n++
	}
	return n
}

// clip recorta una cadena a un ancho visible, sin romper códigos ANSI.
func clip(s string, width int) string {
	if width <= 0 {
		return ""
	}
	var b strings.Builder
	visible := 0
	for i := 0; i < len(s); {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && !(s[j] >= '@' && s[j] <= '~') {
				j++
			}
			b.WriteString(s[i : j+1])
			i = j + 1
			continue
		}
		if visible >= width {
			break
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		b.WriteString(s[i : i+size])
		visible++
		i += size
	}
	if visible >= width {
		b.WriteString(ansiReset)
	}
	return b.String()
}

// padCenter centra un texto visible dentro de un ancho.
func padCenter(s string, width int) string {
	l := VisibleLen(s)
	if l >= width {
		return clip(s, width)
	}
	left := (width - l) / 2
	right := width - l - left
	return strings.Repeat(" ", left) + s + strings.Repeat(" ", right)
}

var glyphs = map[rune][5]string{
	'T': {"#####", "..#..", "..#..", "..#..", "..#.."},
	'E': {"#####", "#....", "####.", "#....", "#####"},
	'C': {".####", "#....", "#....", "#....", ".####"},
	'H': {"#...#", "#...#", "#####", "#...#", "#...#"},
	'D': {"####.", "#...#", "#...#", "#...#", "####."},
	'V': {"#...#", "#...#", "#...#", ".#.#.", "..#.."},
}

const blockWordWidth = 41

func blockWord(word string) []string {
	rows := make([]string, 5)
	for r := 0; r < 5; r++ {
		var b strings.Builder
		for i, ch := range word {
			if i > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(glyphs[ch][r])
		}
		rows[r] = b.String()
	}
	return rows
}

// RenderBanner dibuja el rótulo TechDev con gradiente azul.
// Cada línea mide como máximo width columnas, desde 25 hasta 64.
func RenderBanner(width int, colored bool, phase float64) []string {
	if width < 25 {
		width = 25
	}
	var lines []string

	if width >= blockWordWidth+2 {
		for r, row := range blockWord("TECHDEV") {
			var b strings.Builder
			for i := 0; i < len(row); i++ {
				if row[i] != '#' {
					b.WriteByte(' ')
					continue
				}
				if colored {
					t := 0.15 + float64(i)/float64(blockWordWidth)*0.6 + float64(r)*0.06 + phase
					b.WriteString(fg(gradientAt(t)))
					b.WriteString("\u2588")
					b.WriteString(ansiReset)
				} else {
					b.WriteString("\u2588")
				}
			}
			lines = append(lines, padCenter(b.String(), width))
		}
	} else {
		var b strings.Builder
		word := "TechDev"
		for i, ch := range word {
			if colored {
				t := 0.1 + float64(i)/float64(len(word))*0.75 + phase
				b.WriteString(fg(gradientAt(t)))
				b.WriteString("\x1b[1m")
				b.WriteRune(ch)
				b.WriteString(ansiReset)
			} else {
				b.WriteRune(ch)
			}
		}
		lines = append(lines, padCenter(b.String(), width))
	}

	subtitle := "zdl \u00b7 descargador zero-rated"
	if VisibleLen(subtitle) > width {
		subtitle = "zdl \u00b7 sin datos de m\u00e1s"
	}
	lines = append(lines, padCenter(clip(subtitle, width), width))
	return lines
}

// TerminalWidth devuelve el ancho de la terminal, o 80 si no se puede saber.
func TerminalWidth(w io.Writer) int {
	if f, ok := w.(*os.File); ok {
		if width, _, err := term.GetSize(int(f.Fd())); err == nil && width > 0 {
			return width
		}
	}
	return 80
}

// IsTerminal indica si la salida es una terminal interactiva.
func IsTerminal(w io.Writer) bool {
	if f, ok := w.(*os.File); ok {
		return term.IsTerminal(int(f.Fd()))
	}
	return false
}

// PlayIntro muestra la animación del rótulo. Si animate es falso, la dibuja una vez.
func PlayIntro(w io.Writer, width int, colored, animate bool) {
	lines := RenderBanner(width, colored, 0)
	if !animate {
		for _, l := range lines {
			fmt.Fprintln(w, l)
		}
		return
	}
	frames := 7
	for i := 0; i < frames; i++ {
		lines = RenderBanner(width, colored, float64(i)/float64(frames))
		if i > 0 {
			fmt.Fprintf(w, "\x1b[%dA", len(lines))
		}
		for _, l := range lines {
			fmt.Fprint(w, l+"\x1b[K\n")
		}
		time.Sleep(45 * time.Millisecond)
	}
}
