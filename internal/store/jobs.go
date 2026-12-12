package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ErrDuplicateMethod indica que ya hay demasiadas cuentas con ese nombre.
var ErrDuplicateMethod = errors.New("store: duplicate method account")

// Account es una cuenta configurada de un método.
type Account struct {
	ID        int64
	Method    string
	Label     string
	Config    string
	PartLimit int64
	Enabled   bool
	State     string
	LatencyMs int64
	SpeedBps  int64
	Weight    int64
	Failures  int64
	LastTest  string
}

// Job es un trabajo de descarga.
type Job struct {
	ID         int64
	UID        string
	LicenseID  int64
	Link       string
	Name       string
	Hash       string
	State      string
	Message    string
	Revision   int
	Size       int64
	PartSize   int64
	PartsTotal int
	PartsReady int
	BytesReady int64
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// JobPartRow es una parte publicada de un trabajo.
type JobPartRow struct {
	Index    int
	Size     int64
	Hash     string
	Method   string
	MethodID int64
	Ref      string
	URL      string
	State    string
	Retries  int
}

func nowText() string { return time.Now().UTC().Truncate(time.Second).Format(time.RFC3339) }

// Accounts devuelve las cuentas de métodos configuradas.
func (s *Store) Accounts() ([]Account, error) {
	rows, err := s.db.Query(
		`SELECT id, COALESCE(NULLIF(metodo, ''), nombre), COALESCE(cuenta, ''), COALESCE(config, ''), limite_parte, habilitado,
		        estado, latencia_ms, velocidad_bps, peso, fallos, ultima_prueba
		 FROM metodos ORDER BY nombre, id`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Account
	for rows.Next() {
		var a Account
		var enabled int
		if err := rows.Scan(&a.ID, &a.Method, &a.Label, &a.Config, &a.PartLimit, &enabled,
			&a.State, &a.LatencyMs, &a.SpeedBps, &a.Weight, &a.Failures, &a.LastTest); err != nil {
			return nil, err
		}
		a.Enabled = enabled == 1
		out = append(out, a)
	}
	return out, rows.Err()
}

// AccountByID devuelve una cuenta.
func (s *Store) AccountByID(id int64) (Account, error) {
	var a Account
	var enabled int
	err := s.db.QueryRow(
		`SELECT id, COALESCE(NULLIF(metodo, ''), nombre), COALESCE(cuenta, ''), COALESCE(config, ''), limite_parte, habilitado,
		        estado, latencia_ms, velocidad_bps, peso, fallos, ultima_prueba
		 FROM metodos WHERE id = ?`, id,
	).Scan(&a.ID, &a.Method, &a.Label, &a.Config, &a.PartLimit, &enabled,
		&a.State, &a.LatencyMs, &a.SpeedBps, &a.Weight, &a.Failures, &a.LastTest)
	if errors.Is(err, sql.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	a.Enabled = enabled == 1
	return a, err
}

// SaveAccount crea o actualiza una cuenta. Si ID es 0, la crea.
func (s *Store) SaveAccount(a Account) (int64, error) {
	if a.State == "" {
		a.State = "rojo"
	}
	if a.Weight <= 0 {
		a.Weight = 1
	}
	if a.ID == 0 {
		name := a.Method
		if a.Label != "" {
			name = a.Method + "/" + a.Label
		}
		// El nombre visible es único: se añade un número si ya existe.
		for attempt := 0; attempt < 50; attempt++ {
			candidate := name
			if attempt > 0 {
				candidate = fmt.Sprintf("%s-%d", name, attempt+1)
			}
			res, err := s.db.Exec(
				`INSERT INTO metodos (nombre, tipo, metodo, limite_parte, habilitado, creado_en, cuenta, config, estado, peso)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				candidate, a.Method, a.Method, a.PartLimit, boolInt(a.Enabled), nowText(), a.Label, a.Config, a.State, a.Weight,
			)
			if err == nil {
				return res.LastInsertId()
			}
			if !strings.Contains(err.Error(), "UNIQUE") {
				return 0, err
			}
		}
		return 0, ErrDuplicateMethod
	}
	_, err := s.db.Exec(
		`UPDATE metodos SET tipo = ?, metodo = ?, limite_parte = ?, habilitado = ?, cuenta = ?, config = ?, estado = ?, peso = ?
		 WHERE id = ?`,
		a.Method, a.Method, a.PartLimit, boolInt(a.Enabled), a.Label, a.Config, a.State, a.Weight, a.ID,
	)
	return a.ID, err
}

// DeleteAccount borra una cuenta.
func (s *Store) DeleteAccount(id int64) error {
	_, err := s.db.Exec(`DELETE FROM metodos WHERE id = ?`, id)
	return err
}

// SetAccountEnabled enciende o apaga una cuenta.
func (s *Store) SetAccountEnabled(id int64, enabled bool) error {
	_, err := s.db.Exec(`UPDATE metodos SET habilitado = ? WHERE id = ?`, boolInt(enabled), id)
	return err
}

// SetAccountProbe guarda el resultado de una prueba.
func (s *Store) SetAccountProbe(id int64, latencyMs, speedBps int64, state string) error {
	_, err := s.db.Exec(
		`UPDATE metodos SET latencia_ms = ?, velocidad_bps = ?, estado = ?, ultima_prueba = ? WHERE id = ?`,
		latencyMs, speedBps, state, nowText(), id,
	)
	return err
}

// AddAccountFailure suma un fallo y deja la cuenta en rojo.
func (s *Store) AddAccountFailure(id int64) error {
	_, err := s.db.Exec(`UPDATE metodos SET fallos = fallos + 1, estado = 'rojo' WHERE id = ?`, id)
	return err
}

// CreateJob guarda un trabajo nuevo y devuelve su identificador.
func (s *Store) CreateJob(j Job) (int64, error) {
	now := nowText()
	res, err := s.db.Exec(
		`INSERT INTO trabajos (licencia_id, enlace, nombre_archivo, tamano, hash, estado, creado_en, actualizado_en,
		                       uid, parte_tamano, partes_total, estado_msg)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		nullableID(j.LicenseID), j.Link, j.Name, j.Size, j.Hash, j.State, now, now,
		j.UID, j.PartSize, j.PartsTotal, j.Message,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

const jobColumns = `id, uid, COALESCE(licencia_id, 0), enlace, nombre_archivo, tamano, hash, estado,
	COALESCE(estado_msg, ''), revision, parte_tamano, partes_total, partes_listas, bytes_listos,
	creado_en, actualizado_en`

func scanJob(row interface{ Scan(...any) error }) (Job, error) {
	var j Job
	var created, updated string
	if err := row.Scan(&j.ID, &j.UID, &j.LicenseID, &j.Link, &j.Name, &j.Size, &j.Hash, &j.State,
		&j.Message, &j.Revision, &j.PartSize, &j.PartsTotal, &j.PartsReady, &j.BytesReady, &created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Job{}, ErrNotFound
		}
		return Job{}, err
	}
	j.CreatedAt = parseTime(created)
	j.UpdatedAt = parseTime(updated)
	return j, nil
}

// JobByUID busca un trabajo por su identificador público.
func (s *Store) JobByUID(uid string) (Job, error) {
	return scanJob(s.db.QueryRow(`SELECT `+jobColumns+` FROM trabajos WHERE uid = ?`, uid))
}

// JobByID busca un trabajo por su identificador interno.
func (s *Store) JobByID(id int64) (Job, error) {
	return scanJob(s.db.QueryRow(`SELECT `+jobColumns+` FROM trabajos WHERE id = ?`, id))
}

// SetJobState cambia el estado de un trabajo.
func (s *Store) SetJobState(id int64, state, message string) error {
	_, err := s.db.Exec(
		`UPDATE trabajos SET estado = ?, estado_msg = ?, actualizado_en = ? WHERE id = ?`,
		state, message, nowText(), id,
	)
	return err
}

// UpdateJobProgress guarda el avance del trabajo.
func (s *Store) UpdateJobProgress(id int64, ready int, bytesReady int64, revision int) error {
	_, err := s.db.Exec(
		`UPDATE trabajos SET partes_listas = ?, bytes_listos = ?, revision = ?, actualizado_en = ? WHERE id = ?`,
		ready, bytesReady, revision, nowText(), id,
	)
	return err
}

// UsageDay es el uso de un método en un día.
type UsageDay struct {
	Label string
	Count int64
}

// AccountUsage cuenta las partes publicadas por un método en los últimos días.
func (s *Store) AccountUsage(method string, days int) ([]UsageDay, error) {
	if days <= 0 {
		days = 7
	}
	since := time.Now().AddDate(0, 0, -(days - 1)).UTC().Truncate(24 * time.Hour)
	rows, err := s.db.Query(
		`SELECT substr(creada_en, 1, 10) AS dia, COUNT(*) FROM partes
		 WHERE metodo = ? AND creada_en >= ? GROUP BY dia ORDER BY dia`,
		method, since.Format(time.RFC3339),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	byDay := map[string]int64{}
	for rows.Next() {
		var day string
		var count int64
		if err := rows.Scan(&day, &count); err != nil {
			return nil, err
		}
		byDay[day] = count
	}
	out := make([]UsageDay, 0, days)
	for i := days - 1; i >= 0; i-- {
		day := time.Now().AddDate(0, 0, -i).UTC()
		key := day.Format("2006-01-02")
		out = append(out, UsageDay{Label: key, Count: byDay[key]})
	}
	return out, rows.Err()
}

// SetJobSource guarda el resultado de bajar el archivo de internet.
func (s *Store) SetJobSource(id int64, name string, size int64, hash string, partSize int64, total int) error {
	_, err := s.db.Exec(
		`UPDATE trabajos SET nombre_archivo = ?, tamano = ?, hash = ?, parte_tamano = ?, partes_total = ?, actualizado_en = ?
		 WHERE id = ?`,
		name, size, hash, partSize, total, nowText(), id,
	)
	return err
}

// TouchJob marca actividad para que el trabajo no caduque.
func (s *Store) TouchJob(id int64) error {
	_, err := s.db.Exec(`UPDATE trabajos SET actualizado_en = ? WHERE id = ?`, nowText(), id)
	return err
}

// JobParts devuelve las partes de un trabajo, en orden.
func (s *Store) JobParts(jobID int64) ([]JobPartRow, error) {
	rows, err := s.db.Query(
		`SELECT numero, tamano, hash, COALESCE(metodo, ''), COALESCE(metodo_id, 0),
		        COALESCE(ref, ''), COALESCE(url, ''), estado, COALESCE(intentos, 0)
		 FROM partes WHERE trabajo_id = ? ORDER BY numero`, jobID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []JobPartRow
	for rows.Next() {
		var p JobPartRow
		if err := rows.Scan(&p.Index, &p.Size, &p.Hash, &p.Method, &p.MethodID, &p.Ref, &p.URL, &p.State, &p.Retries); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SaveJobPart guarda o actualiza una parte.
func (s *Store) SaveJobPart(jobID int64, p JobPartRow) error {
	_, err := s.db.Exec(
		`INSERT INTO partes (trabajo_id, numero, tamano, hash, metodo_id, nombre_remoto, estado, creada_en, metodo, ref, url, intentos)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(trabajo_id, numero) DO UPDATE SET
		   tamano = excluded.tamano, hash = excluded.hash, metodo_id = excluded.metodo_id,
		   nombre_remoto = excluded.nombre_remoto, estado = excluded.estado,
		   metodo = excluded.metodo, ref = excluded.ref, url = excluded.url, intentos = excluded.intentos`,
		jobID, p.Index, p.Size, p.Hash, nullableID(p.MethodID), p.Ref, p.State, nowText(), p.Method, p.Ref, p.URL, p.Retries,
	)
	return err
}

// MarkJobPartsDeleted deja las partes como borradas, para el historial.
func (s *Store) MarkJobPartsDeleted(jobID int64) error {
	_, err := s.db.Exec(`UPDATE partes SET estado = 'borrada' WHERE trabajo_id = ?`, jobID)
	return err
}

// ClearJobParts borra las filas de partes de un trabajo.
func (s *Store) ClearJobParts(jobID int64) error {
	_, err := s.db.Exec(`DELETE FROM partes WHERE trabajo_id = ?`, jobID)
	return err
}

// ListJobs devuelve los últimos trabajos.
func (s *Store) ListJobs(limit int) ([]Job, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.Query(`SELECT `+jobColumns+` FROM trabajos ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Job
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// ExpiredJobs devuelve los trabajos sin actividad antes de la fecha dada.
func (s *Store) ExpiredJobs(before time.Time) ([]Job, error) {
	rows, err := s.db.Query(
		`SELECT `+jobColumns+` FROM trabajos
		 WHERE actualizado_en < ? AND estado NOT IN (?, ?, ?) ORDER BY id`,
		before.UTC().Format(time.RFC3339), "completado", "caducado", "cancelado",
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Job
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}
