package store

import (
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// preparePanel crea las tablas y columnas del panel.
func (s *Store) preparePanel() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS sesiones (
			id          INTEGER PRIMARY KEY AUTOINCREMENT,
			token_hash  TEXT NOT NULL UNIQUE,
			email       TEXT NOT NULL,
			creada_en   TEXT NOT NULL,
			ultimo_uso  TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS codigos_acceso (
			id          INTEGER PRIMARY KEY AUTOINCREMENT,
			email       TEXT NOT NULL,
			codigo_hash TEXT NOT NULL,
			creado_en   TEXT NOT NULL,
			expira_en   TEXT NOT NULL,
			intentos    INTEGER NOT NULL DEFAULT 0,
			usado       INTEGER NOT NULL DEFAULT 0
		);`,
		`CREATE TABLE IF NOT EXISTS ajustes (
			clave TEXT PRIMARY KEY,
			valor TEXT NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_codigos_email ON codigos_acceso(email, creado_en);`,
		`CREATE INDEX IF NOT EXISTS idx_eventos_licencia ON eventos(licencia_id);`,
	}
	for _, q := range stmts {
		if _, err := s.db.Exec(q); err != nil {
			return err
		}
	}

	columns := []struct{ table, column, decl string }{
		{"licencias", "nota", "TEXT NOT NULL DEFAULT ''"},
		{"eventos", "ip", "TEXT NOT NULL DEFAULT ''"},
		{"eventos", "sujeto", "TEXT NOT NULL DEFAULT ''"},
		{"metodos", "estado", "TEXT NOT NULL DEFAULT 'rojo'"},
		{"metodos", "latencia_ms", "INTEGER NOT NULL DEFAULT 0"},
		{"metodos", "velocidad_bps", "INTEGER NOT NULL DEFAULT 0"},
		{"metodos", "peso", "INTEGER NOT NULL DEFAULT 0"},
		{"metodos", "cuentas", "INTEGER NOT NULL DEFAULT 0"},
		{"metodos", "fallos", "INTEGER NOT NULL DEFAULT 0"},
		{"metodos", "ultima_prueba", "TEXT NOT NULL DEFAULT ''"},
		{"metodos", "demo", "INTEGER NOT NULL DEFAULT 0"},
		{"metodos", "cuenta", "TEXT NOT NULL DEFAULT ''"},
		{"metodos", "metodo", "TEXT NOT NULL DEFAULT ''"},
		{"metodos", "config", "TEXT NOT NULL DEFAULT ''"},
		{"trabajos", "uid", "TEXT NOT NULL DEFAULT ''"},
		{"trabajos", "parte_tamano", "INTEGER NOT NULL DEFAULT 0"},
		{"trabajos", "partes_total", "INTEGER NOT NULL DEFAULT 0"},
		{"trabajos", "partes_listas", "INTEGER NOT NULL DEFAULT 0"},
		{"trabajos", "bytes_listos", "INTEGER NOT NULL DEFAULT 0"},
		{"trabajos", "revision", "INTEGER NOT NULL DEFAULT 0"},
		{"trabajos", "estado_msg", "TEXT NOT NULL DEFAULT ''"},
		{"partes", "metodo", "TEXT NOT NULL DEFAULT ''"},
		{"partes", "ref", "TEXT NOT NULL DEFAULT ''"},
		{"partes", "url", "TEXT NOT NULL DEFAULT ''"},
		{"partes", "intentos", "INTEGER NOT NULL DEFAULT 0"},
	}
	for _, c := range columns {
		if err := s.ensureColumn(c.table, c.column, c.decl); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ensureColumn(table, column, decl string) error {
	rows, err := s.db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			cid     int
			name    string
			ctype   string
			notnull int
			dflt    sql.NullString
			pk      int
		)
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return err
		}
		if strings.EqualFold(name, column) {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = s.db.Exec(fmt.Sprintf(`ALTER TABLE %s ADD COLUMN %s %s`, table, column, decl))
	return err
}

// LicenseRow es una licencia con sus datos de uso.
type LicenseRow struct {
	ID        int64
	Key       string
	Name      string
	Note      string
	State     string
	Device    string
	CreatedAt time.Time
	LastUse   *time.Time
	Downloads int64
}

// MethodRow es un método con sus medidas.
type MethodRow struct {
	ID        int64
	Name      string
	Kind      string
	PartLimit int64
	Enabled   bool
	State     string
	LatencyMs int64
	SpeedBps  int64
	Weight    int64
	Accounts  int64
	Failures  int64
	LastTest  string
	Demo      bool
}

// JobRow es una descarga.
type JobRow struct {
	ID          int64
	LicenseID   int64
	LicenseName string
	Link        string
	FileName    string
	Size        int64
	State       string
	CreatedAt   time.Time
}

// EventRow es una fila del registro.
type EventRow struct {
	ID        int64
	LicenseID int64
	Kind      string
	Detail    string
	Subject   string
	IP        string
	CreatedAt time.Time
}

// CountRow cuenta por clave.
type CountRow struct {
	Label string
	Count int64
}

// Code es un código de acceso.
type Code struct {
	ID        int64
	Email     string
	Hash      string
	CreatedAt time.Time
	ExpiresAt time.Time
	Attempts  int
	Used      bool
}

func parseTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

// AddEventIP guarda un evento con dirección y sujeto.
func (s *Store) AddEventIP(licenseID int64, kind, detail, subject, ip string) error {
	now := time.Now().UTC().Truncate(time.Second).Format(time.RFC3339)
	_, err := s.db.Exec(
		`INSERT INTO eventos (licencia_id, tipo, detalle, sujeto, ip, creado_en) VALUES (?, ?, ?, ?, ?, ?)`,
		nullableID(licenseID), kind, detail, subject, ip, now,
	)
	return err
}

// CreateLicenseNote crea una licencia con nota.
func (s *Store) CreateLicenseNote(name, note string) (License, error) {
	lic, err := s.CreateLicense(name)
	if err != nil {
		return License{}, err
	}
	if _, err := s.db.Exec(`UPDATE licencias SET nota = ? WHERE id = ?`, strings.TrimSpace(note), lic.ID); err != nil {
		return License{}, err
	}
	return lic, nil
}

// PanelLicenses devuelve las licencias con equipo, último uso y descargas.
func (s *Store) PanelLicenses() ([]LicenseRow, error) {
	rows, err := s.db.Query(`
		SELECT l.id, l.clave, l.nombre, COALESCE(l.nota, ''), l.estado,
		       COALESCE(d.huella, ''), l.creada_en, COALESCE(d.ultima_vez, ''),
		       (SELECT COUNT(*) FROM trabajos t WHERE t.licencia_id = l.id)
		FROM licencias l
		LEFT JOIN dispositivos d ON d.licencia_id = l.id
		ORDER BY l.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []LicenseRow
	for rows.Next() {
		var (
			row     LicenseRow
			created string
			lastUse string
		)
		if err := rows.Scan(&row.ID, &row.Key, &row.Name, &row.Note, &row.State, &row.Device, &created, &lastUse, &row.Downloads); err != nil {
			return nil, err
		}
		row.CreatedAt = parseTime(created)
		if lastUse != "" {
			t := parseTime(lastUse)
			row.LastUse = &t
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// LicenseRowByID devuelve una licencia.
func (s *Store) LicenseRowByID(id int64) (LicenseRow, error) {
	rows, err := s.PanelLicenses()
	if err != nil {
		return LicenseRow{}, err
	}
	for _, row := range rows {
		if row.ID == id {
			return row, nil
		}
	}
	return LicenseRow{}, ErrNotFound
}

// UpdateLicense cambia nombre, nota o estado.
func (s *Store) UpdateLicense(id int64, name, note, state *string) error {
	sets := []string{}
	args := []any{}
	if name != nil {
		sets = append(sets, "nombre = ?")
		args = append(args, strings.TrimSpace(*name))
	}
	if note != nil {
		sets = append(sets, "nota = ?")
		args = append(args, strings.TrimSpace(*note))
	}
	if state != nil {
		sets = append(sets, "estado = ?")
		args = append(args, *state)
		if *state == StateRevoked {
			sets = append(sets, "revocada_en = ?")
			args = append(args, time.Now().UTC().Truncate(time.Second).Format(time.RFC3339))
		}
		if *state == StateActive {
			sets = append(sets, "revocada_en = NULL")
		}
	}
	if len(sets) == 0 {
		return nil
	}
	args = append(args, id)
	res, err := s.db.Exec(`UPDATE licencias SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// LicenseHistory devuelve los eventos de una licencia.
func (s *Store) LicenseHistory(id int64, limit int) ([]EventRow, error) {
	return s.events(`WHERE licencia_id = ?`, limit, id)
}

// LicenseMethods devuelve los métodos usados por una licencia.
func (s *Store) LicenseMethods(id int64) ([]CountRow, error) {
	rows, err := s.db.Query(`
		SELECT m.nombre, COUNT(p.id)
		FROM partes p
		JOIN metodos m ON m.id = p.metodo_id
		JOIN trabajos t ON t.id = p.trabajo_id
		WHERE t.licencia_id = ?
		GROUP BY m.nombre
		ORDER BY COUNT(p.id) DESC`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CountRow
	for rows.Next() {
		var c CountRow
		if err := rows.Scan(&c.Label, &c.Count); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// LicenseIPs devuelve las direcciones vistas de una licencia.
func (s *Store) LicenseIPs(id int64, limit int) ([]string, error) {
	rows, err := s.db.Query(
		`SELECT DISTINCT ip FROM eventos WHERE licencia_id = ? AND ip <> '' ORDER BY id DESC LIMIT ?`, id, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var ip string
		if err := rows.Scan(&ip); err != nil {
			return nil, err
		}
		out = append(out, ip)
	}
	return out, rows.Err()
}

// LicenseDownloads devuelve las descargas de una licencia.
func (s *Store) LicenseDownloads(id int64, limit int) ([]JobRow, error) {
	return s.jobs(`WHERE t.licencia_id = ?`, limit, id)
}

func (s *Store) jobs(where string, limit int, args ...any) ([]JobRow, error) {
	q := `
		SELECT t.id, COALESCE(t.licencia_id, 0), COALESCE(l.nombre, ''), t.enlace,
		       t.nombre_archivo, t.tamano, t.estado, t.creado_en
		FROM trabajos t
		LEFT JOIN licencias l ON l.id = t.licencia_id
		` + where + ` ORDER BY t.id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []JobRow
	for rows.Next() {
		var (
			j       JobRow
			created string
		)
		if err := rows.Scan(&j.ID, &j.LicenseID, &j.LicenseName, &j.Link, &j.FileName, &j.Size, &j.State, &created); err != nil {
			return nil, err
		}
		j.CreatedAt = parseTime(created)
		out = append(out, j)
	}
	return out, rows.Err()
}

// PanelJobs devuelve las últimas descargas.
func (s *Store) PanelJobs(limit int) ([]JobRow, error) {
	return s.jobs("", limit)
}

func (s *Store) events(where string, limit int, args ...any) ([]EventRow, error) {
	q := `
		SELECT e.id, COALESCE(e.licencia_id, 0), e.tipo, e.detalle,
		       COALESCE(e.sujeto, ''), COALESCE(e.ip, ''), e.creado_en
		FROM eventos e ` + where + ` ORDER BY e.id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EventRow
	for rows.Next() {
		var (
			e       EventRow
			created string
		)
		if err := rows.Scan(&e.ID, &e.LicenseID, &e.Kind, &e.Detail, &e.Subject, &e.IP, &created); err != nil {
			return nil, err
		}
		e.CreatedAt = parseTime(created)
		out = append(out, e)
	}
	return out, rows.Err()
}

// PanelEvents devuelve los últimos eventos.
func (s *Store) PanelEvents(limit int) ([]EventRow, error) {
	return s.events("", limit)
}

// PanelMethods devuelve los métodos del panel.
func (s *Store) PanelMethods() ([]MethodRow, error) {
	rows, err := s.db.Query(`
		SELECT id, nombre, tipo, limite_parte, habilitado, COALESCE(estado, 'rojo'),
		       COALESCE(latencia_ms, 0), COALESCE(velocidad_bps, 0), COALESCE(peso, 0),
		       COALESCE(cuentas, 0), COALESCE(fallos, 0), COALESCE(ultima_prueba, ''),
		       COALESCE(demo, 0)
		FROM metodos ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MethodRow
	for rows.Next() {
		var m MethodRow
		if err := rows.Scan(&m.ID, &m.Name, &m.Kind, &m.PartLimit, &m.Enabled, &m.State,
			&m.LatencyMs, &m.SpeedBps, &m.Weight, &m.Accounts, &m.Failures, &m.LastTest, &m.Demo); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// MethodRowByID devuelve un método.
func (s *Store) MethodRowByID(id int64) (MethodRow, error) {
	list, err := s.PanelMethods()
	if err != nil {
		return MethodRow{}, err
	}
	for _, m := range list {
		if m.ID == id {
			return m, nil
		}
	}
	return MethodRow{}, ErrNotFound
}

// SetMethodEnabled activa o desactiva un método.
func (s *Store) SetMethodEnabled(id int64, enabled bool) error {
	res, err := s.db.Exec(`UPDATE metodos SET habilitado = ? WHERE id = ?`, boolInt(enabled), id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetMethodTest guarda el resultado de una prueba.
func (s *Store) SetMethodTest(id int64, latencyMs, speedBps int64, ok bool) error {
	state := "rojo"
	if ok {
		state = "verde"
	}
	now := time.Now().UTC().Truncate(time.Second).Format(time.RFC3339)
	var res sql.Result
	var err error
	if ok {
		res, err = s.db.Exec(
			`UPDATE metodos SET estado = ?, latencia_ms = ?, velocidad_bps = ?, ultima_prueba = ? WHERE id = ?`,
			state, latencyMs, speedBps, now, id)
	} else {
		res, err = s.db.Exec(
			`UPDATE metodos SET estado = ?, fallos = fallos + 1, ultima_prueba = ? WHERE id = ?`,
			state, now, id)
	}
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// MethodUsage devuelve el uso por día de un método.
func (s *Store) MethodUsage(id int64) ([]CountRow, error) {
	m, err := s.MethodRowByID(id)
	if err != nil {
		return nil, err
	}
	yesterday := time.Now().UTC().AddDate(0, 0, -6).Truncate(24 * time.Hour)
	rows, err := s.db.Query(`
		SELECT substr(creado_en, 1, 10), COUNT(*)
		FROM eventos
		WHERE tipo = 'metodo_uso' AND detalle = ? AND creado_en >= ?
		GROUP BY substr(creado_en, 1, 10)
		ORDER BY 1`, m.Name, yesterday.Format(time.RFC3339))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := map[string]int64{}
	for rows.Next() {
		var (
			day string
			n   int64
		)
		if err := rows.Scan(&day, &n); err != nil {
			return nil, err
		}
		counts[day] = n
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []CountRow
	for i := 0; i < 7; i++ {
		day := time.Now().UTC().AddDate(0, 0, -6+i).Format("2006-01-02")
		out = append(out, CountRow{Label: day, Count: counts[day]})
	}
	return out, nil
}

// PanelCounts devuelve las cifras del resumen.
func (s *Store) PanelCounts() (licActive, licTotal, mOK, mBad int, err error) {
	if err = s.db.QueryRow(`SELECT COUNT(*) FROM licencias WHERE estado = 'activa'`).Scan(&licActive); err != nil {
		return
	}
	if err = s.db.QueryRow(`SELECT COUNT(*) FROM licencias`).Scan(&licTotal); err != nil {
		return
	}
	if err = s.db.QueryRow(`SELECT COUNT(*) FROM metodos WHERE estado = 'verde'`).Scan(&mOK); err != nil {
		return
	}
	if err = s.db.QueryRow(`SELECT COUNT(*) FROM metodos WHERE estado <> 'verde'`).Scan(&mBad); err != nil {
		return
	}
	return
}

// TodayStats devuelve las descargas y los bytes de hoy.
func (s *Store) TodayStats() (count int64, bytes int64, err error) {
	start := time.Now().UTC().Truncate(24 * time.Hour).Format(time.RFC3339)
	err = s.db.QueryRow(
		`SELECT COUNT(*), COALESCE(SUM(tamano), 0) FROM trabajos WHERE creado_en >= ?`, start,
	).Scan(&count, &bytes)
	return
}

// TotalBytes devuelve el tráfico total.
func (s *Store) TotalBytes() (int64, error) {
	var total int64
	err := s.db.QueryRow(`SELECT COALESCE(SUM(tamano), 0) FROM trabajos`).Scan(&total)
	return total, err
}

// ClientVersions devuelve las versiones de cliente más usadas.
func (s *Store) ClientVersions(limit int) ([]CountRow, error) {
	rows, err := s.db.Query(`
		SELECT detalle, COUNT(*) AS n FROM eventos
		WHERE tipo = 'saludo' AND detalle LIKE 'cliente %'
		GROUP BY detalle ORDER BY n DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CountRow
	for rows.Next() {
		var c CountRow
		if err := rows.Scan(&c.Label, &c.Count); err != nil {
			return nil, err
		}
		out = append(out, CountRow{Label: strings.TrimPrefix(c.Label, "cliente "), Count: c.Count})
	}
	return out, rows.Err()
}

// Settings devuelve los ajustes guardados.
func (s *Store) Settings() (map[string]string, error) {
	rows, err := s.db.Query(`SELECT clave, valor FROM ajustes`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

// SetSetting guarda un ajuste.
func (s *Store) SetSetting(key, value string) error {
	_, err := s.db.Exec(
		`INSERT INTO ajustes (clave, valor) VALUES (?, ?)
		 ON CONFLICT(clave) DO UPDATE SET valor = excluded.valor`, key, value)
	return err
}

// CreateCode guarda un código de acceso.
func (s *Store) CreateCode(email, hash string, ttl time.Duration) error {
	now := time.Now().UTC().Truncate(time.Second)
	_, err := s.db.Exec(
		`INSERT INTO codigos_acceso (email, codigo_hash, creado_en, expira_en) VALUES (?, ?, ?, ?)`,
		strings.ToLower(email), hash,
		now.Format(time.RFC3339), now.Add(ttl).Format(time.RFC3339))
	return err
}

// CodesSince cuenta los códigos pedidos desde un momento.
func (s *Store) CodesSince(email string, since time.Time) (int, error) {
	var n int
	err := s.db.QueryRow(
		`SELECT COUNT(*) FROM codigos_acceso WHERE email = ? AND creado_en >= ?`,
		strings.ToLower(email), since.UTC().Format(time.RFC3339)).Scan(&n)
	return n, err
}

// LatestCode devuelve el último código pedido para un correo.
func (s *Store) LatestCode(email string) (Code, error) {
	var (
		c       Code
		created string
		expires string
		used    int
	)
	err := s.db.QueryRow(
		`SELECT id, email, codigo_hash, creado_en, expira_en, intentos, usado
		 FROM codigos_acceso WHERE email = ? ORDER BY id DESC LIMIT 1`,
		strings.ToLower(email),
	).Scan(&c.ID, &c.Email, &c.Hash, &created, &expires, &c.Attempts, &used)
	if err == sql.ErrNoRows {
		return Code{}, ErrNotFound
	}
	if err != nil {
		return Code{}, err
	}
	c.CreatedAt = parseTime(created)
	c.ExpiresAt = parseTime(expires)
	c.Used = used == 1
	return c, nil
}

// IncCodeAttempts suma un intento fallido.
func (s *Store) IncCodeAttempts(id int64) error {
	_, err := s.db.Exec(`UPDATE codigos_acceso SET intentos = intentos + 1 WHERE id = ?`, id)
	return err
}

// UseCode marca un código como usado.
func (s *Store) UseCode(id int64) error {
	_, err := s.db.Exec(`UPDATE codigos_acceso SET usado = 1 WHERE id = ?`, id)
	return err
}

// CreateSession guarda una sesión del panel.
func (s *Store) CreateSession(hash, email string) error {
	now := time.Now().UTC().Truncate(time.Second).Format(time.RFC3339)
	_, err := s.db.Exec(
		`INSERT INTO sesiones (token_hash, email, creada_en, ultimo_uso) VALUES (?, ?, ?, ?)`,
		hash, strings.ToLower(email), now, now)
	return err
}

// SessionEmail devuelve el correo de una sesión válida.
func (s *Store) SessionEmail(hash string) (string, bool, error) {
	var email string
	err := s.db.QueryRow(`SELECT email FROM sesiones WHERE token_hash = ?`, hash).Scan(&email)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return email, true, nil
}

// TouchSession actualiza el último uso.
func (s *Store) TouchSession(hash string) error {
	_, err := s.db.Exec(`UPDATE sesiones SET ultimo_uso = ? WHERE token_hash = ?`,
		time.Now().UTC().Truncate(time.Second).Format(time.RFC3339), hash)
	return err
}

// DeleteSession borra una sesión.
func (s *Store) DeleteSession(hash string) error {
	_, err := s.db.Exec(`DELETE FROM sesiones WHERE token_hash = ?`, hash)
	return err
}

// SeedDemo carga datos de prueba de métodos y descargas si la tabla está vacía.
func (s *Store) SeedDemo() error {
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM metodos`).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	methods := []struct {
		name    string
		limit   int64
		latency int64
		speed   int64
		weight  int64
		cuentas int64
		state   string
		fallos  int64
	}{
		{"terabox-demo", 4 << 20, 210, 9_400_000, 5, 3, "verde", 2},
		{"gofile-demo", 2 << 20, 340, 6_100_000, 3, 2, "verde", 5},
		{"pixeldrain-demo", 8 << 20, 720, 3_200_000, 2, 1, "rojo", 12},
	}
	now := time.Now().UTC().Truncate(time.Second).Format(time.RFC3339)
	for _, m := range methods {
		if _, err := s.db.Exec(
			`INSERT INTO metodos (nombre, tipo, limite_parte, habilitado, estado, latencia_ms, velocidad_bps, peso, cuentas, fallos, ultima_prueba, demo, creado_en)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?)`,
			m.name, "demo", m.limit, 1, m.state, m.latency, m.speed, m.weight, m.cuentas, m.fallos, now, now,
		); err != nil {
			return err
		}
	}
	// Uso de ejemplo de los últimos siete días.
	for i := 0; i < 7; i++ {
		day := time.Now().UTC().AddDate(0, 0, -6+i).Truncate(24 * time.Hour)
		for _, m := range methods {
			uses := 2 + (i*3+int(m.weight))%9
			for u := 0; u < uses; u++ {
				at := day.Add(time.Duration(9+u) * time.Hour).Format(time.RFC3339)
				if _, err := s.db.Exec(
					`INSERT INTO eventos (tipo, detalle, creado_en) VALUES ('metodo_uso', ?, ?)`,
					m.name, at,
				); err != nil {
					return err
				}
			}
		}
	}
	// Descargas de ejemplo.
	jobs := []struct {
		link  string
		name  string
		size  int64
		state string
	}{
		{"https://ejemplo.cu/pelicula.mkv", "pelicula.mkv", 1_200_000_000, "completada"},
		{"https://ejemplo.cu/musica.zip", "musica.zip", 240_000_000, "completada"},
		{"https://ejemplo.cu/juego.apk", "juego.apk", 88_000_000, "en curso"},
		{"https://ejemplo.cu/libro.pdf", "libro.pdf", 12_000_000, "fallida"},
	}
	for i, j := range jobs {
		at := time.Now().UTC().Add(-time.Duration(i) * 3 * time.Hour).Format(time.RFC3339)
		if _, err := s.db.Exec(
			`INSERT INTO trabajos (enlace, nombre_archivo, tamano, estado, creado_en, actualizado_en)
			 VALUES (?, ?, ?, ?, ?, ?)`,
			j.link, j.name, j.size, j.state, at, at,
		); err != nil {
			return err
		}
		_ = s.AddEventIP(0, "descarga", j.name, j.state, "")
	}
	return nil
}
