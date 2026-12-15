// Package installer prueba los instaladores publicados en web/.
package installer

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// binarios son los nombres que publica `make dist`.
var binarios = []string{
	"zdl-linux-amd64",
	"zdl-linux-arm64",
	"zdl-linux-armv7",
	"zdl-windows-amd64.exe",
	"zdl-termux-arm64",
}

// fakeBinary es un zdl de mentiras que contesta a --version.
const fakeBinary = "#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then\n\techo \"zdl 0.2.3 · servidor 0000000000000000\"\n\texit 0\nfi\necho zdl\n"

func hashOf(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// servir arma un sitio con los binarios y el archivo de sumas indicado.
func servir(t *testing.T, sums string, perFile bool) (*httptest.Server, string) {
	t.Helper()
	dir := t.TempDir()
	for _, name := range binarios {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(fakeBinary), 0o755); err != nil {
			t.Fatal(err)
		}
		if perFile {
			sum, err := hashOf(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path+".sha256", []byte(sum+"  "+name+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "VERSION"), []byte("0.2.3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if sums != "" {
		if err := os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte(sums), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ts := httptest.NewServer(http.FileServer(http.Dir(dir)))
	t.Cleanup(ts.Close)
	return ts, dir
}

// sumasBuenas arma el SHA256SUMS con los hashes de verdad.
func sumasBuenas(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	for _, name := range binarios {
		sum, err := hashOf(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		b.WriteString(sum + "  " + name + "\n")
	}
	return b.String()
}

// binarioDelEquipo dice qué nombre elegirá install.sh en este equipo.
func binarioDelEquipo() string {
	switch runtime.GOARCH {
	case "arm64":
		return "zdl-linux-arm64"
	case "arm":
		return "zdl-linux-armv7"
	default:
		return "zdl-linux-amd64"
	}
}

// instalar corre install.sh con el sitio de mentiras.
func instalar(t *testing.T, baseURL, destino string) (string, error) {
	t.Helper()
	cmd := exec.Command("sh", "../../web/install.sh")
	cmd.Env = append(os.Environ(),
		"ZDL_BASE_URL="+baseURL,
		"ZDL_INSTALL_DIR="+destino,
		"PREFIX=",
		"ZDL_RESOLVER=",
	)
	salida, err := cmd.CombinedOutput()
	return string(salida), err
}

func exigirHerramientas(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("install.sh es para Linux y Termux")
	}
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sin sh")
	}
	if _, err := exec.LookPath("curl"); err != nil {
		if _, err := exec.LookPath("wget"); err != nil {
			t.Skip("sin curl ni wget")
		}
	}
	if _, err := exec.LookPath("sha256sum"); err != nil {
		if _, err := exec.LookPath("shasum"); err != nil {
			t.Skip("sin sha256sum ni shasum")
		}
	}
}

// Con el SHA-256 bueno, instala y deja el binario en su sitio.
func TestInstallShWithGoodSHA(t *testing.T) {
	exigirHerramientas(t)
	// El sitio se arma primero para poder calcular sus sumas.
	sitio, dir := servir(t, "", false)
	sumas := sumasBuenas(t, dir)
	if err := os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte(sumas), 0o644); err != nil {
		t.Fatal(err)
	}
	ts := sitio
	destino := t.TempDir()

	salida, err := instalar(t, ts.URL, destino)
	if err != nil {
		t.Fatalf("install.sh falló: %v\n%s", err, salida)
	}
	if !strings.Contains(salida, "SHA-256 correcto") {
		t.Fatalf("no comprobó el SHA-256:\n%s", salida)
	}
	if !strings.Contains(salida, "versión publicada: 0.2.3") {
		t.Fatalf("no mostró la versión publicada:\n%s", salida)
	}
	if !strings.Contains(salida, "instalado: zdl 0.2.3") {
		t.Fatalf("no instaló zdl:\n%s", salida)
	}
	instalado := filepath.Join(destino, "zdl")
	info, err := os.Stat(instalado)
	if err != nil {
		t.Fatalf("no quedó el binario: %v", err)
	}
	if info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("el binario no es ejecutable: %v", info.Mode())
	}
	if got := filepath.Base(instalado); got != "zdl" {
		t.Fatalf("nombre instalado: %q", got)
	}
}

// Con el SHA-256 malo no instala nada.
func TestInstallShWithBadSHA(t *testing.T) {
	exigirHerramientas(t)
	var b strings.Builder
	for _, name := range binarios {
		b.WriteString(strings.Repeat("0", 64) + "  " + name + "\n")
	}
	ts, _ := servir(t, b.String(), false)
	destino := t.TempDir()

	salida, err := instalar(t, ts.URL, destino)
	if err == nil {
		t.Fatalf("install.sh aceptó un SHA-256 malo:\n%s", salida)
	}
	if !strings.Contains(salida, "no coincide") {
		t.Fatalf("no avisó del SHA-256:\n%s", salida)
	}
	if _, err := os.Stat(filepath.Join(destino, "zdl")); !os.IsNotExist(err) {
		t.Fatal("instaló el binario con el SHA-256 malo")
	}
}

// Sin SHA256SUMS, usa el archivo .sha256 de cada binario.
func TestInstallShUsesPerFileSHA(t *testing.T) {
	exigirHerramientas(t)
	ts, _ := servir(t, "", true)
	destino := t.TempDir()

	salida, err := instalar(t, ts.URL, destino)
	if err != nil {
		t.Fatalf("install.sh falló: %v\n%s", err, salida)
	}
	if _, err := os.Stat(filepath.Join(destino, "zdl")); err != nil {
		t.Fatalf("no instaló con el .sha256: %v\n%s", err, salida)
	}
	if nombre := binarioDelEquipo(); !strings.Contains(salida, nombre) {
		t.Fatalf("no eligió %s:\n%s", nombre, salida)
	}
}

// Sin suma publicada, no instala nada.
func TestInstallShWithoutSHA(t *testing.T) {
	exigirHerramientas(t)
	ts, _ := servir(t, "", false)
	destino := t.TempDir()

	salida, err := instalar(t, ts.URL, destino)
	if err == nil {
		t.Fatalf("install.sh instaló sin SHA-256:\n%s", salida)
	}
	if !strings.Contains(salida, "no hay SHA-256 publicado") {
		t.Fatalf("no avisó de la suma:\n%s", salida)
	}
	if _, err := os.Stat(filepath.Join(destino, "zdl")); !os.IsNotExist(err) {
		t.Fatal("instaló el binario sin comprobar la suma")
	}
}

// El instalador de Windows comprueba la suma y no pide administrador.
func TestInstallPS1ChecksSHAAndNeedsNoAdmin(t *testing.T) {
	data, err := os.ReadFile("../../web/install.ps1")
	if err != nil {
		t.Fatal(err)
	}
	texto := string(data)
	for _, quiero := range []string{
		"Get-FileHash",
		"SHA256SUMS",
		"No se instala nada",
		"$env:LOCALAPPDATA",
		"[Environment]::SetEnvironmentVariable(\"Path\", $nuevo, \"User\")",
	} {
		if !strings.Contains(texto, quiero) {
			t.Fatalf("install.ps1 no trae %q", quiero)
		}
	}
	if strings.Contains(texto, "RunAs") || strings.Contains(texto, "Start-Process -Verb") {
		t.Fatal("install.ps1 no debe pedir administrador")
	}
}
