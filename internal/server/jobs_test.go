package server_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/techdev-ortiz/zdl/internal/client"
	"github.com/techdev-ortiz/zdl/internal/methods/httpfile/testserver"
	"github.com/techdev-ortiz/zdl/internal/protocol"
	"github.com/techdev-ortiz/zdl/internal/server"
	"github.com/techdev-ortiz/zdl/internal/store"
	"github.com/techdev-ortiz/zdl/internal/transport"
)

// sourceServe levanta un servidor de internet de prueba con un archivo grande.
func sourceServe(t *testing.T, data []byte, name string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
		w.Header().Set("Content-Length", fmt.Sprint(len(data)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/" + name
}

// addAccount guarda una cuenta de método con una velocidad medida.
func addAccount(t *testing.T, st *store.Store, url, user, pass string, speed int64, limit int64, label string) int64 {
	t.Helper()
	cfg, err := json.Marshal(map[string]string{"url": url, "usuario": user, "clave": pass})
	if err != nil {
		t.Fatal(err)
	}
	id, err := st.SaveAccount(store.Account{
		Method:    "httpfile",
		Label:     label,
		Config:    string(cfg),
		PartLimit: limit,
		Enabled:   true,
		State:     "verde",
		SpeedBps:  speed,
		LatencyMs: 20,
		Weight:    1,
	})
	if err != nil {
		t.Fatalf("SaveAccount: %v", err)
	}
	return id
}

// fakeDownload baja un archivo con el plan del servidor.
func fakeDownload(t *testing.T, conn *client.Conn, link, dir string, resume bool) (client.DownloadResult, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	return client.Download(ctx, conn, link, client.DownloadOptions{
		Output: filepath.Join(dir, "salida.bin"),
		Parts:  3,
		Resume: resume,
	}, io.Discard)
}

func fileHash(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func waitJobState(t *testing.T, st *store.Store, uid, state string) store.Job {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		job, err := st.JobByUID(uid)
		if err == nil && job.State == state {
			return job
		}
		time.Sleep(20 * time.Millisecond)
	}
	job, _ := st.JobByUID(uid)
	t.Fatalf("el trabajo no llegó a %q (está en %q: %s)", state, job.State, job.Message)
	return store.Job{}
}

// lastJob devuelve el último trabajo creado.
func lastJob(t *testing.T, st *store.Store) store.Job {
	t.Helper()
	jobs, err := st.ListJobs(1)
	if err != nil || len(jobs) == 0 {
		t.Fatalf("sin trabajos: %v", err)
	}
	return jobs[0]
}

func TestFullDownloadTwentyMB(t *testing.T) {
	srv, st := startServer(t)
	a := testserver.Start("ana", "clave-a")
	b := testserver.Start("beto", "clave-b")
	defer a.Close()
	defer b.Close()

	addAccount(t, st, a.URL(), "ana", "clave-a", 2_000_000, 4<<20, "cuenta-a")
	addAccount(t, st, b.URL(), "beto", "clave-b", 1_000_000, 3<<20, "cuenta-b")

	data := make([]byte, 20<<20)
	for i := range data {
		data[i] = byte(i*31 + 7)
	}
	link := sourceServe(t, data, "pelicula.bin")

	conn := connect(t, srv, st, transport.NewMemory(srv.Handler()), "equipo 20 MB")
	defer conn.Close()
	if _, err := conn.Greeting(context.Background()); err != nil {
		t.Fatalf("greeting: %v", err)
	}

	dir := t.TempDir()
	result, err := fakeDownload(t, conn, link, dir, false)
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	if result.Size != int64(len(data)) {
		t.Fatalf("tamaño %d, se esperaba %d", result.Size, len(data))
	}
	if got := fileHash(t, result.Path); got != sha256Hex(data) {
		t.Fatalf("el archivo no coincide: %s", got)
	}
	job := waitJobState(t, st, lastJob(t, st).UID, protocol.JobDone)
	if job.PartsTotal < 5 {
		t.Fatalf("el archivo se partió en %d partes", job.PartsTotal)
	}
	if a.Files() != 0 || b.Files() != 0 {
		t.Fatalf("quedan partes en las páginas: %d y %d", a.Files(), b.Files())
	}
	if a.Uploads() < 2 || b.Uploads() < 2 {
		t.Fatalf("no se repartió entre los dos métodos: %d y %d", a.Uploads(), b.Uploads())
	}
}

func TestMethodFallsMidJob(t *testing.T) {
	srv, st := startServer(t)
	a := testserver.Start("ana", "clave-a")
	b := testserver.Start("beto", "clave-b")
	defer a.Close()
	defer b.Close()

	addAccount(t, st, a.URL(), "ana", "clave-a", 5_000_000, 4<<20, "cuenta-a")
	addAccount(t, st, b.URL(), "beto", "clave-b", 4_000_000, 4<<20, "cuenta-b")
	a.FailAfter(1) // el método A cae tras la primera parte

	data := make([]byte, 8<<20)
	for i := range data {
		data[i] = byte(i)
	}
	link := sourceServe(t, data, "video.bin")

	conn := connect(t, srv, st, transport.NewMemory(srv.Handler()), "equipo caída")
	defer conn.Close()
	if _, err := conn.Greeting(context.Background()); err != nil {
		t.Fatalf("greeting: %v", err)
	}

	dir := t.TempDir()
	result, err := fakeDownload(t, conn, link, dir, false)
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	if got := fileHash(t, result.Path); got != sha256Hex(data) {
		t.Fatal("el archivo no coincide tras la caída de un método")
	}
	crashed, err := st.AccountByID(1)
	if err != nil {
		t.Fatal(err)
	}
	if crashed.Failures == 0 && crashed.State != "rojo" {
		t.Fatal("no se anotó el fallo del método")
	}
	job := waitJobState(t, st, lastJob(t, st).UID, protocol.JobDone)
	if job.PartsReady != job.PartsTotal {
		t.Fatalf("partes listas %d de %d", job.PartsReady, job.PartsTotal)
	}
}

func TestLostAndDuplicateParts(t *testing.T) {
	srv, st := startServer(t)
	a := testserver.Start("ana", "clave-a")
	defer a.Close()
	addAccount(t, st, a.URL(), "ana", "clave-a", 3_000_000, 2<<20, "cuenta-a")

	data := make([]byte, 6<<20)
	for i := range data {
		data[i] = byte(i * 3)
	}
	link := sourceServe(t, data, "paquete.bin")

	conn := connect(t, srv, st, transport.NewMemory(srv.Handler()), "equipo pérdidas")
	defer conn.Close()
	if _, err := conn.Greeting(context.Background()); err != nil {
		t.Fatalf("greeting: %v", err)
	}

	// Se prepara el trabajo y se pierden dos partes en la página.
	plan, err := conn.StartJob(context.Background(), link, "", 2)
	if err != nil {
		t.Fatalf("StartJob: %v", err)
	}
	waitJobState(t, st, plan.UID, protocol.JobReady)
	if dropped := a.DropFiles(2); dropped != 2 {
		t.Fatalf("se perdieron %d archivos", dropped)
	}

	// El mismo aviso dos veces no debe romper el plan.
	for i := 0; i < 2; i++ {
		if _, err := conn.ReportJob(context.Background(), protocol.JobReport{UID: plan.UID, Failed: []int{0, 1}}); err != nil {
			t.Fatalf("ReportJob %d: %v", i, err)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	result, err := client.Download(ctx, conn, link, client.DownloadOptions{
		Output: filepath.Join(t.TempDir(), "paquete.bin"),
		Parts:  2,
		Resume: true,
	}, io.Discard)
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	if got := fileHash(t, result.Path); got != sha256Hex(data) {
		t.Fatal("el archivo no coincide tras perder partes")
	}
}

func TestResumeAfterCut(t *testing.T) {
	srv, st := startServer(t)
	a := testserver.Start("ana", "clave-a")
	defer a.Close()
	addAccount(t, st, a.URL(), "ana", "clave-a", 3_000_000, 2<<20, "cuenta-a")

	data := make([]byte, 10<<20)
	for i := range data {
		data[i] = byte(i * 11)
	}
	link := sourceServe(t, data, "serie.bin")

	conn := connect(t, srv, st, transport.NewMemory(srv.Handler()), "equipo corte")
	defer conn.Close()
	if _, err := conn.Greeting(context.Background()); err != nil {
		t.Fatalf("greeting: %v", err)
	}

	dir := t.TempDir()
	out := filepath.Join(dir, "serie.bin")

	// Primera vuelta: se corta enseguida.
	shortCtx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	_, err := client.Download(shortCtx, conn, link, client.DownloadOptions{Output: out, Parts: 2}, io.Discard)
	cancel()
	if err == nil {
		t.Skip("la descarga terminó antes del corte; prueba no aplicable")
	}

	// Segunda vuelta: se retoma el mismo trabajo.
	ctx, cancel2 := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel2()
	result, err := client.Download(ctx, conn, link, client.DownloadOptions{Output: out, Parts: 3, Resume: true}, io.Discard)
	if err != nil {
		t.Fatalf("Download con -c: %v", err)
	}
	if got := fileHash(t, result.Path); got != sha256Hex(data) {
		t.Fatal("el archivo retomado no coincide")
	}
	if _, err := os.Stat(out + ".zdl"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("el archivo de continuación no se borró")
	}
	job := waitJobState(t, st, lastJob(t, st).UID, protocol.JobDone)
	if job.Revision < 1 {
		t.Fatalf("revisión inesperada: %d", job.Revision)
	}
}

func TestBrokenFullHash(t *testing.T) {
	srv, st := startServer(t)
	a := testserver.Start("ana", "clave-a")
	defer a.Close()
	addAccount(t, st, a.URL(), "ana", "clave-a", 3_000_000, 2<<20, "cuenta-a")

	data := []byte(strings.Repeat("zdl", 400_000))
	link := sourceServe(t, data, "roto.bin")

	conn := connect(t, srv, st, transport.NewMemory(srv.Handler()), "equipo roto")
	defer conn.Close()
	if _, err := conn.Greeting(context.Background()); err != nil {
		t.Fatalf("greeting: %v", err)
	}

	plan, err := conn.StartJob(context.Background(), link, "", 2)
	if err != nil {
		t.Fatalf("StartJob: %v", err)
	}
	waitJobState(t, st, plan.UID, protocol.JobReady)

	// Se estropea el hash guardado en el servidor: el cliente debe notarlo.
	if _, err := st.DB().Exec(`UPDATE trabajos SET hash = ? WHERE uid = ?`, strings.Repeat("0", 64), plan.UID); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	out := filepath.Join(dir, "salida.bin")
	state, _ := json.Marshal(map[string]any{"trabajo": plan.UID, "partes": []int{}})
	if err := os.WriteFile(out+".zdl", state, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = client.Download(context.Background(), conn, link, client.DownloadOptions{
		Output: out,
		Parts:  2,
		Resume: true,
	}, io.Discard)
	if err == nil {
		t.Fatal("se esperaba un error de archivo dañado")
	}
	if !client.IsDamaged(err) {
		t.Fatalf("error inesperado: %v", err)
	}
	if _, statErr := os.Stat(out); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatal("el archivo dañado no se borró")
	}
}

func TestExpiredJobDeletesParts(t *testing.T) {
	srv, st := startServer(t)
	a := testserver.Start("ana", "clave-a")
	defer a.Close()
	addAccount(t, st, a.URL(), "ana", "clave-a", 3_000_000, 2<<20, "cuenta-a")

	data := make([]byte, 3<<20)
	link := sourceServe(t, data, "viejo.bin")

	conn := connect(t, srv, st, transport.NewMemory(srv.Handler()), "equipo caducado")
	defer conn.Close()
	if _, err := conn.Greeting(context.Background()); err != nil {
		t.Fatalf("greeting: %v", err)
	}
	plan, err := conn.StartJob(context.Background(), link, "", 2)
	if err != nil {
		t.Fatalf("StartJob: %v", err)
	}
	job := waitJobState(t, st, plan.UID, protocol.JobReady)
	if a.Files() == 0 {
		t.Fatal("no se publicaron partes")
	}

	// Se envejece el trabajo y se pasa el limpiador.
	old := time.Now().Add(-48 * time.Hour).UTC().Format(time.RFC3339)
	if _, err := st.DB().Exec(`UPDATE trabajos SET actualizado_en = ? WHERE id = ?`, old, job.ID); err != nil {
		t.Fatal(err)
	}
	if n := srv.ExpireJobs(context.Background(), time.Now()); n != 1 {
		t.Fatalf("caducaron %d trabajos", n)
	}
	if a.Files() != 0 {
		t.Fatalf("quedan %d partes en la página", a.Files())
	}
	if got := waitJobState(t, st, plan.UID, protocol.JobExpired); got.Message == "" {
		t.Fatal("el trabajo caducado no tiene mensaje")
	}
}

func TestNoMethodsAnswered(t *testing.T) {
	srv, st := startServer(t)
	conn := connect(t, srv, st, transport.NewMemory(srv.Handler()), "equipo sin métodos")
	defer conn.Close()
	if _, err := conn.Greeting(context.Background()); err != nil {
		t.Fatalf("greeting: %v", err)
	}
	_, err := conn.StartJob(context.Background(), "http://127.0.0.1:1/x.bin", "", 2)
	if !errors.Is(err, client.ErrNoMethods) {
		t.Fatalf("error inesperado: %v", err)
	}
}

func TestJobCancelDeletesParts(t *testing.T) {
	srv, st := startServer(t)
	a := testserver.Start("ana", "clave-a")
	defer a.Close()
	addAccount(t, st, a.URL(), "ana", "clave-a", 3_000_000, 2<<20, "cuenta-a")

	data := make([]byte, 4<<20)
	link := sourceServe(t, data, "cancelar.bin")

	conn := connect(t, srv, st, transport.NewMemory(srv.Handler()), "equipo cancelar")
	defer conn.Close()
	if _, err := conn.Greeting(context.Background()); err != nil {
		t.Fatalf("greeting: %v", err)
	}
	plan, err := conn.StartJob(context.Background(), link, "", 2)
	if err != nil {
		t.Fatalf("StartJob: %v", err)
	}
	waitJobState(t, st, plan.UID, protocol.JobReady)

	if err := srv.CancelJob(context.Background(), plan.UID); err != nil {
		t.Fatalf("CancelJob: %v", err)
	}
	if a.Files() != 0 {
		t.Fatalf("quedan %d partes", a.Files())
	}
	waitJobState(t, st, plan.UID, protocol.JobCancelled)
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

var _ = server.ErrNoMethods
