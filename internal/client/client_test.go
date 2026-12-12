package client

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv("ZDL_CONFIG_FILE", path)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Server != DefaultServer {
		t.Fatalf("servidor por defecto = %q", cfg.Server)
	}
	if len(cfg.Fingerprint) != 32 {
		t.Fatalf("huella con %d caracteres", len(cfg.Fingerprint))
	}

	cfg.License = "ZDL-AAAA-BBBB-CCCC-DDDD"
	if err := cfg.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}
	again, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if again.License != cfg.License || again.Fingerprint != cfg.Fingerprint {
		t.Fatalf("configuración distinta: %+v != %+v", again, cfg)
	}

	info, err := statMode(path)
	if err != nil {
		t.Fatal(err)
	}
	if info != 0o600 {
		t.Fatalf("permiso del archivo = %o", info)
	}
}

func TestFingerprintStable(t *testing.T) {
	a, err := Fingerprint()
	if err != nil {
		t.Fatal(err)
	}
	b, err := Fingerprint()
	if err != nil {
		t.Fatal(err)
	}
	if a != b {
		t.Fatalf("la huella cambia: %q != %q", a, b)
	}
	if len(a) != 32 {
		t.Fatalf("huella con %d caracteres", len(a))
	}
	if FingerprintFromParts("a", "b") == FingerprintFromParts("a", "c") {
		t.Fatal("huellas iguales con datos distintos")
	}
}

func TestBannerFitsEveryWidth(t *testing.T) {
	for width := 25; width <= 64; width++ {
		for _, colored := range []bool{false, true} {
			lines := RenderBanner(width, colored, 0.2)
			if len(lines) < 2 {
				t.Fatalf("ancho %d: faltan líneas", width)
			}
			for _, line := range lines {
				if got := VisibleLen(line); got > width {
					t.Fatalf("ancho %d: la línea mide %d: %q", width, got, line)
				}
			}
			if VisibleLen(lines[0]) == 0 {
				t.Fatalf("ancho %d: la primera línea está vacía", width)
			}
		}
	}
}

func TestProgressLineFits(t *testing.T) {
	p := Progress{Percent: 42, AvgBps: 1200000, CurBps: 3400000, Ready: 3, Total: 5, Methods: 2, ETA: 80_000_000_000}
	for width := 25; width <= 64; width++ {
		line := p.Line(width, true)
		if got := VisibleLen(line); got > width {
			t.Fatalf("ancho %d: la línea mide %d", width, got)
		}
		if !strings.Contains(line, "%") {
			t.Fatalf("ancho %d: falta el porcentaje en %q", width, line)
		}
	}
}

func TestHumanBytes(t *testing.T) {
	cases := map[float64]string{
		512:                "512 B",
		1024:               "1.0 KB",
		1536:               "1.5 KB",
		1024 * 1024 * 2.5:  "2.5 MB",
		1024 * 1024 * 1024: "1.0 GB",
	}
	for in, want := range cases {
		if got := HumanBytes(in); got != want {
			t.Fatalf("HumanBytes(%v) = %q, se esperaba %q", in, got, want)
		}
	}
}

func TestHumanDuration(t *testing.T) {
	cases := map[int]string{0: "0s", 30: "30s", 90: "1m 30s", 3600: "1h 0m"}
	for secs, want := range cases {
		got := HumanDuration(timeDuration(secs))
		if got != want {
			t.Fatalf("HumanDuration(%ds) = %q, se esperaba %q", secs, got, want)
		}
	}
}
