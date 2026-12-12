// Package store guarda licencias, dispositivos, métodos, trabajos y partes en SQLite.
package store

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Errores del almacén.
var (
	// ErrNotFound indica que no existe el registro.
	ErrNotFound = errors.New("store: not found")
	// ErrRevoked indica una licencia revocada.
	ErrRevoked = errors.New("store: license revoked")
	// ErrDeviceInUse indica que la licencia ya está atada a otro equipo.
	ErrDeviceInUse = errors.New("store: license bound to another device")
)

// Estados de licencia.
const (
	StateActive  = "activa"
	StateRevoked = "revocada"
)

const schema = `
CREATE TABLE IF NOT EXISTS licencias (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	clave       TEXT NOT NULL UNIQUE,
	nombre      TEXT NOT NULL DEFAULT '',
	estado      TEXT NOT NULL DEFAULT 'activa',
	creada_en   TEXT NOT NULL,
	revocada_en TEXT
);

CREATE TABLE IF NOT EXISTS dispositivos (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	licencia_id INTEGER NOT NULL REFERENCES licencias(id) ON DELETE CASCADE,
	huella      TEXT NOT NULL UNIQUE,
	primera_vez TEXT NOT NULL,
	ultima_vez  TEXT NOT NULL,
	UNIQUE (licencia_id)
);

CREATE TABLE IF NOT EXISTS metodos (
	id           INTEGER PRIMARY KEY AUTOINCREMENT,
	nombre       TEXT NOT NULL UNIQUE,
	tipo         TEXT NOT NULL DEFAULT '',
	limite_parte INTEGER NOT NULL DEFAULT 0,
	habilitado   INTEGER NOT NULL DEFAULT 1,
	creado_en    TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS trabajos (
	id             INTEGER PRIMARY KEY AUTOINCREMENT,
	licencia_id    INTEGER REFERENCES licencias(id) ON DELETE SET NULL,
	enlace         TEXT NOT NULL,
	nombre_archivo TEXT NOT NULL DEFAULT '',
	tamano         INTEGER NOT NULL DEFAULT 0,
	hash           TEXT NOT NULL DEFAULT '',
	estado         TEXT NOT NULL DEFAULT 'pendiente',
	creado_en      TEXT NOT NULL,
	actualizado_en TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS partes (
	id            INTEGER PRIMARY KEY AUTOINCREMENT,
	trabajo_id    INTEGER NOT NULL REFERENCES trabajos(id) ON DELETE CASCADE,
	numero        INTEGER NOT NULL,
	tamano        INTEGER NOT NULL DEFAULT 0,
	hash          TEXT NOT NULL DEFAULT '',
	metodo_id     INTEGER REFERENCES metodos(id) ON DELETE SET NULL,
	nombre_remoto TEXT NOT NULL DEFAULT '',
	estado        TEXT NOT NULL DEFAULT 'pendiente',
	creada_en     TEXT NOT NULL,
	UNIQUE (trabajo_id, numero)
);

CREATE TABLE IF NOT EXISTS eventos (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	licencia_id INTEGER REFERENCES licencias(id) ON DELETE SET NULL,
	tipo        TEXT NOT NULL,
	detalle     TEXT NOT NULL DEFAULT '',
	creado_en   TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_eventos_creado ON eventos(creado_en);
CREATE INDEX IF NOT EXISTS idx_partes_trabajo ON partes(trabajo_id);
CREATE INDEX IF NOT EXISTS idx_trabajos_licencia ON trabajos(licencia_id);
`

// Store es el almacén SQLite.
type Store struct {
	db *sql.DB
}

// License es una licencia con su estado.
type License struct {
	ID        int64
	Key       string
	Name      string
	State     string
	CreatedAt time.Time
	RevokedAt *time.Time
	Device    string
}

// Open abre o crea la base de datos y aplica el esquema.
func Open(path string) (*Store, error) {
	if path == "" {
		path = "zdl.db"
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	stmts := []string{
		"PRAGMA journal_mode = WAL;",
		"PRAGMA busy_timeout = 5000;",
		"PRAGMA foreign_keys = ON;",
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			db.Close()
			return nil, err
		}
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	st := &Store{db: db}
	if err := st.preparePanel(); err != nil {
		db.Close()
		return nil, err
	}
	return st, nil
}

// Close cierra la base de datos.
func (s *Store) Close() error { return s.db.Close() }

// DB devuelve la conexión para pruebas y consultas simples.
func (s *Store) DB() *sql.DB { return s.db }

const keyAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// NewKey crea una clave con el formato ZDL-XXXX-XXXX-XXXX-XXXX.
func NewKey() (string, error) {
	groups := make([]string, 4)
	for g := range groups {
		var b strings.Builder
		for i := 0; i < 4; i++ {
			n, err := rand.Int(rand.Reader, big.NewInt(int64(len(keyAlphabet))))
			if err != nil {
				return "", err
			}
			b.WriteByte(keyAlphabet[n.Int64()])
		}
		groups[g] = b.String()
	}
	return "ZDL-" + strings.Join(groups, "-"), nil
}

// ValidKey comprueba el formato de una clave.
func ValidKey(key string) bool {
	key = strings.ToUpper(strings.TrimSpace(key))
	parts := strings.Split(key, "-")
	if len(parts) != 5 || parts[0] != "ZDL" {
		return false
	}
	for _, p := range parts[1:] {
		if len(p) != 4 {
			return false
		}
		for _, c := range p {
			if !strings.ContainsRune(keyAlphabet, c) {
				return false
			}
		}
	}
	return true
}

// NormalizeKey limpia y pone en mayúsculas una clave.
func NormalizeKey(key string) string {
	return strings.ToUpper(strings.TrimSpace(key))
}

// CreateLicense crea una licencia nueva y devuelve la clave.
func (s *Store) CreateLicense(name string) (License, error) {
	key, err := NewKey()
	if err != nil {
		return License{}, err
	}
	now := time.Now().UTC().Truncate(time.Second)
	res, err := s.db.Exec(
		`INSERT INTO licencias (clave, nombre, estado, creada_en) VALUES (?, ?, ?, ?)`,
		key, strings.TrimSpace(name), StateActive, now.Format(time.RFC3339),
	)
	if err != nil {
		return License{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return License{}, err
	}
	return License{ID: id, Key: key, Name: strings.TrimSpace(name), State: StateActive, CreatedAt: now}, nil
}

const licenseColumns = `l.id, l.clave, l.nombre, l.estado, l.creada_en, l.revocada_en, COALESCE(d.huella, '')`

func scanLicense(row interface{ Scan(...any) error }) (License, error) {
	var (
		lic     License
		created string
		revoked sql.NullString
	)
	if err := row.Scan(&lic.ID, &lic.Key, &lic.Name, &lic.State, &created, &revoked, &lic.Device); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return License{}, ErrNotFound
		}
		return License{}, err
	}
	if t, err := time.Parse(time.RFC3339, created); err == nil {
		lic.CreatedAt = t
	}
	if revoked.Valid {
		if t, err := time.Parse(time.RFC3339, revoked.String); err == nil {
			lic.RevokedAt = &t
		}
	}
	return lic, nil
}

// LicenseByKey busca una licencia por su clave.
func (s *Store) LicenseByKey(key string) (License, error) {
	row := s.db.QueryRow(
		`SELECT `+licenseColumns+` FROM licencias l LEFT JOIN dispositivos d ON d.licencia_id = l.id WHERE l.clave = ?`,
		NormalizeKey(key),
	)
	return scanLicense(row)
}

// ListLicenses devuelve todas las licencias.
func (s *Store) ListLicenses() ([]License, error) {
	rows, err := s.db.Query(
		`SELECT ` + licenseColumns + ` FROM licencias l LEFT JOIN dispositivos d ON d.licencia_id = l.id ORDER BY l.id DESC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []License
	for rows.Next() {
		lic, err := scanLicense(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, lic)
	}
	return out, rows.Err()
}

// RevokeLicense revoca una licencia.
func (s *Store) RevokeLicense(key string) error {
	now := time.Now().UTC().Truncate(time.Second).Format(time.RFC3339)
	res, err := s.db.Exec(
		`UPDATE licencias SET estado = ?, revocada_en = ? WHERE clave = ? AND estado <> ?`,
		StateRevoked, now, NormalizeKey(key), StateRevoked,
	)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		if _, err := s.LicenseByKey(key); err != nil {
			return err
		}
		return fmt.Errorf("store: license already revoked")
	}
	return nil
}

// Authorize comprueba la licencia y la ata al equipo la primera vez.
// Una licencia vale para un solo equipo y no caduca.
func (s *Store) Authorize(key, fingerprint string) (License, error) {
	if !ValidKey(key) {
		return License{}, ErrNotFound
	}
	lic, err := s.LicenseByKey(key)
	if err != nil {
		return License{}, err
	}
	if lic.State != StateActive {
		return License{}, ErrRevoked
	}
	now := time.Now().UTC().Truncate(time.Second).Format(time.RFC3339)

	if lic.Device == "" {
		if _, err := s.db.Exec(
			`INSERT INTO dispositivos (licencia_id, huella, primera_vez, ultima_vez) VALUES (?, ?, ?, ?)`,
			lic.ID, fingerprint, now, now,
		); err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return License{}, ErrDeviceInUse
			}
			return License{}, err
		}
		lic.Device = fingerprint
		return lic, nil
	}
	if lic.Device != fingerprint {
		return License{}, ErrDeviceInUse
	}
	if _, err := s.db.Exec(`UPDATE dispositivos SET ultima_vez = ? WHERE licencia_id = ?`, now, lic.ID); err != nil {
		return License{}, err
	}
	return lic, nil
}

// AddEvent guarda un evento del registro.
func (s *Store) AddEvent(licenseID int64, kind, detail string) error {
	now := time.Now().UTC().Truncate(time.Second).Format(time.RFC3339)
	_, err := s.db.Exec(
		`INSERT INTO eventos (licencia_id, tipo, detalle, creado_en) VALUES (?, ?, ?, ?)`,
		nullableID(licenseID), kind, detail, now,
	)
	return err
}

func nullableID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

// Event es una fila del registro.
type Event struct {
	ID        int64
	LicenseID int64
	Kind      string
	Detail    string
	CreatedAt time.Time
}

// Events devuelve los últimos eventos.
func (s *Store) Events(limit int) ([]Event, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.db.Query(
		`SELECT id, COALESCE(licencia_id, 0), tipo, detalle, creado_en FROM eventos ORDER BY id DESC LIMIT ?`, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Event
	for rows.Next() {
		var (
			e       Event
			created string
		)
		if err := rows.Scan(&e.ID, &e.LicenseID, &e.Kind, &e.Detail, &created); err != nil {
			return nil, err
		}
		if t, err := time.Parse(time.RFC3339, created); err == nil {
			e.CreatedAt = t
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// Methods devuelve los métodos guardados.
func (s *Store) Methods() ([]Method, error) {
	rows, err := s.db.Query(`SELECT id, nombre, tipo, limite_parte, habilitado FROM metodos ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Method
	for rows.Next() {
		var m Method
		if err := rows.Scan(&m.ID, &m.Name, &m.Kind, &m.PartLimit, &m.Enabled); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// Method es un método guardado en la base.
type Method struct {
	ID        int64
	Name      string
	Kind      string
	PartLimit int64
	Enabled   bool
}

// UpsertMethod guarda o actualiza un método.
func (s *Store) UpsertMethod(name, kind string, limit int64, enabled bool) error {
	now := time.Now().UTC().Truncate(time.Second).Format(time.RFC3339)
	_, err := s.db.Exec(
		`INSERT INTO metodos (nombre, tipo, limite_parte, habilitado, creado_en)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(nombre) DO UPDATE SET tipo = excluded.tipo, limite_parte = excluded.limite_parte, habilitado = excluded.habilitado`,
		name, kind, limit, boolInt(enabled), now,
	)
	return err
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
