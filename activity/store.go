// Package activity is the airband activity log: one row per transmission
// (start, duration, channel, dongle, level, SNR, recording file) in SQLite
// (modernc.org/sqlite, pure Go), queried paged/sorted/filtered by the API
// (GET activity). The Logger turns engine events and recorder
// notifications into rows.
package activity

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite" // pure-Go SQLite driver ("sqlite")
)

// Entry is one logged transmission.
type Entry struct {
	ID         int64     `json:"id"`
	Start      time.Time `json:"start"`
	DurationMs int64     `json:"duration_ms"`
	Channel    string    `json:"channel"`
	Device     string    `json:"device,omitempty"`
	LevelDB    float64   `json:"level_db"`
	SNRDB      float64   `json:"snr_db"`
	Cut        bool      `json:"cut,omitempty"` // closed because the scan moved away
	// Side is who spoke, by the signal: "ground" (a fixed station), "aircraft" or "uncertain"; empty before the mark
	// existed. An indication, never a claim.
	Side string `json:"side,omitempty"`
	// RepeatOf is the row of the first transmission this one repeats (an automatic bulletin heard again): its recording
	// was not kept. 0 = not a repeat.
	RepeatOf int64  `json:"repeat_of,omitempty"`
	File     string `json:"file,omitempty"`
	// Aircraft were near the channel's area when the transmission opened, lowest first, then nearest: an
	// indication of who may have spoken, never a claim. Empty without an aircraft source.
	Aircraft []Aircraft `json:"aircraft,omitempty"`
	// Transcript is the text of the recording (speech-to-text), absent until one is made.
	Transcript *Transcript `json:"transcript,omitempty"`
}

// Transcript is the speech-to-text result of a transmission's recording.
type Transcript struct {
	Text       string    `json:"text"`
	Confidence float64   `json:"confidence"`         // 0..1
	Language   string    `json:"language,omitempty"` // detected or configured
	ProcMs     int64     `json:"proc_ms"`            // processing time
	Engine     string    `json:"engine,omitempty"`   // "local" or "remote"
	Model      string    `json:"model,omitempty"`
	At         time.Time `json:"at"`
}

// Aircraft is one aircraft stored with a transmission.
type Aircraft struct {
	Hex      string  `json:"hex"`
	Callsign string  `json:"callsign,omitempty"`
	AltFt    *int    `json:"alt_ft,omitempty"`
	DistKm   float64 `json:"dist_km"`
}

// MaxAircraft bounds the aircraft stored per transmission.
const MaxAircraft = 10

// Sort keys accepted by Query.Sort.
const (
	SortStart    = "start"
	SortDuration = "duration"
	SortChannel  = "channel"
	SortLevel    = "level"
	SortSNR      = "snr"
)

var sortColumn = map[string]string{
	"": "start_ms", SortStart: "start_ms", SortDuration: "duration_ms", SortChannel: "channel",
	SortLevel: "level_db", SortSNR: "snr_db",
}

// Page limits.
const (
	DefaultLimit = 50
	MaxLimit     = 500
)

// Query filters, sorts and pages List. The zero value is the newest
// DefaultLimit rows.
type Query struct {
	Channels    []string  // empty = all
	From, To    time.Time // start in [From, To); zero = open
	MinDuration time.Duration
	WithFile    bool   // only rows that still have a recording
	Sort        string // SortStart (default), SortDuration, …
	Asc         bool   // default newest/largest first
	Limit       int    // default DefaultLimit, at most MaxLimit
	Offset      int
	// Aircraft keeps the transmissions with this aircraft nearby: an ICAO address (hex) or the start of a
	// callsign, any case.
	Aircraft string
	// Text keeps the transmissions whose transcript contains this text (case-insensitive for ASCII letters).
	Text string
	// HasText keeps only the transmissions that have a transcript with some text.
	HasText bool
	// Side keeps the transmissions marked "ground", "aircraft" or "uncertain" (empty = all).
	Side string
}

// Page is one page of List and the total matching rows.
type Page struct {
	Total int     `json:"total"`
	Items []Entry `json:"items"`
}

// Store is the activity database. Safe for concurrent use.
type Store struct{ db *sql.DB }

// Open opens (creating if needed) the database at path.
//
// The DSN carries the project's standard `_journal=WAL&_busy_timeout=5000`,
// but modernc.org/sqlite ignores those two keys (they are mattn/go-sqlite3
// syntax): the settings only take effect through `_pragma=`, which is added
// too.
func Open(path string) (*Store, error) {
	dsn := "file:" + path + "?_journal=WAL&_busy_timeout=5000" +
		"&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// One writer at a time is SQLite's model; a small pool still lets the API
	// read while the logger writes (WAL).
	db.SetMaxOpenConns(4)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("activity schema: %w", err)
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("activity schema: %w", err)
	}
	return &Store{db: db}, nil
}

// migrate adds the columns that came after version 4 (ALTER TABLE is not idempotent: look first).
func migrate(db *sql.DB) error {
	have := map[string]bool{}
	rows, err := db.Query(`SELECT name FROM pragma_table_info('activity')`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return err
		}
		have[n] = true
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if !have["repeat_of"] {
		if _, err := db.Exec(`ALTER TABLE activity ADD COLUMN repeat_of INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	if !have["side"] {
		if _, err := db.Exec(`ALTER TABLE activity ADD COLUMN side TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	return nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// Insert adds e (with its aircraft, at most MaxAircraft) and sets e.ID.
func (s *Store) Insert(ctx context.Context, e *Entry) error {
	if len(e.Aircraft) == 0 {
		res, err := s.db.ExecContext(ctx, insertActivity, e.Start.UnixMilli(), e.DurationMs, e.Channel, e.Device,
			e.LevelDB, e.SNRDB, boolInt(e.Cut), e.File, e.Side)
		if err != nil {
			return err
		}
		e.ID, err = res.LastInsertId()
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	res, err := tx.ExecContext(ctx, insertActivity, e.Start.UnixMilli(), e.DurationMs, e.Channel, e.Device,
		e.LevelDB, e.SNRDB, boolInt(e.Cut), e.File, e.Side)
	if err != nil {
		return err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}
	for i, a := range e.Aircraft[:min(len(e.Aircraft), MaxAircraft)] {
		if _, err := tx.ExecContext(ctx, `INSERT INTO activity_aircraft (activity_id, rank, hex, callsign, alt_ft, dist_km)
			VALUES (?,?,?,?,?,?)`, id, i, a.Hex, a.Callsign, a.AltFt, a.DistKm); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	e.ID = id
	return nil
}

const insertActivity = `INSERT INTO activity
	(start_ms, duration_ms, channel, device, level_db, snr_db, cut, file, side) VALUES (?,?,?,?,?,?,?,?,?)`

// SetRepeat marks row id as a repeat of the transmission of channel that started at origStartMs (a no-op when that row is unknown).
func (s *Store) SetRepeat(ctx context.Context, id int64, channel string, origStartMs int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE activity SET repeat_of = COALESCE((SELECT id FROM activity WHERE channel = ? AND start_ms = ? AND id <> ?), 0) WHERE id = ?`,
		channel, origStartMs, id, id)
	return err
}

// SetFile links a recording to row id.
func (s *Store) SetFile(ctx context.Context, id int64, file string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE activity SET file = ? WHERE id = ?`, file, id)
	return err
}

// ClearFile unlinks a recording that no longer exists (retention, delete)
// and returns how many rows referenced it.
func (s *Store) ClearFile(ctx context.Context, file string) (int64, error) {
	if file == "" {
		return 0, nil
	}
	res, err := s.db.ExecContext(ctx, `UPDATE activity SET file = '' WHERE file = ?`, file)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ErrNotFound means no row has that id.
var ErrNotFound = errors.New("activity: not found")

// Get returns row id.
func (s *Store) Get(ctx context.Context, id int64) (Entry, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+columns+` FROM activity WHERE id = ?`, id)
	e, err := scan(row)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return e, err
	}
	items := []Entry{e}
	if err = s.attachAircraft(ctx, items); err == nil {
		err = s.attachTranscripts(ctx, items)
	}
	return items[0], err
}

// SetTranscript stores (or replaces) the transcript of row id.
func (s *Store) SetTranscript(ctx context.Context, id int64, t Transcript) error {
	res, err := s.db.ExecContext(ctx, `INSERT INTO activity_text (activity_id, text, confidence, language, proc_ms, engine, model, at_ms)
		SELECT id, ?, ?, ?, ?, ?, ?, ? FROM activity WHERE id = ?
		ON CONFLICT(activity_id) DO UPDATE SET text = excluded.text, confidence = excluded.confidence,
			language = excluded.language, proc_ms = excluded.proc_ms, engine = excluded.engine, model = excluded.model,
			at_ms = excluded.at_ms`, t.Text, t.Confidence, t.Language, t.ProcMs, t.Engine, t.Model, t.At.UnixMilli(), id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrNotFound
	}
	return nil
}

// attachTranscripts fills the Transcript of items with one query.
func (s *Store) attachTranscripts(ctx context.Context, items []Entry) error {
	if len(items) == 0 {
		return nil
	}
	idx := make(map[int64]int, len(items))
	args := make([]any, len(items))
	for i, e := range items {
		idx[e.ID] = i
		args[i] = e.ID
	}
	rows, err := s.db.QueryContext(ctx, `SELECT activity_id, text, confidence, language, proc_ms, engine, model, at_ms
		FROM activity_text WHERE activity_id IN (?`+strings.Repeat(",?", len(items)-1)+`)`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, at int64
		var t Transcript
		if err := rows.Scan(&id, &t.Text, &t.Confidence, &t.Language, &t.ProcMs, &t.Engine, &t.Model, &at); err != nil {
			return err
		}
		t.At = time.UnixMilli(at).UTC()
		if i, ok := idx[id]; ok {
			items[i].Transcript = &t
		}
	}
	return rows.Err()
}

// attachAircraft fills the Aircraft of items with one query.
func (s *Store) attachAircraft(ctx context.Context, items []Entry) error {
	if len(items) == 0 {
		return nil
	}
	idx := make(map[int64]int, len(items))
	args := make([]any, len(items))
	for i, e := range items {
		idx[e.ID] = i
		args[i] = e.ID
	}
	rows, err := s.db.QueryContext(ctx, `SELECT activity_id, hex, callsign, alt_ft, dist_km FROM activity_aircraft
		WHERE activity_id IN (?`+strings.Repeat(",?", len(items)-1)+`) ORDER BY activity_id, rank`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var a Aircraft
		var alt sql.NullInt64
		if err := rows.Scan(&id, &a.Hex, &a.Callsign, &alt, &a.DistKm); err != nil {
			return err
		}
		if alt.Valid {
			v := int(alt.Int64)
			a.AltFt = &v
		}
		if i, ok := idx[id]; ok {
			items[i].Aircraft = append(items[i].Aircraft, a)
		}
	}
	return rows.Err()
}

// Prune deletes rows that started before t (and their aircraft) and returns how many.
func (s *Store) Prune(ctx context.Context, before time.Time) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	for _, t := range []string{"activity_aircraft", "activity_text"} {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+t+` WHERE activity_id IN
			(SELECT id FROM activity WHERE start_ms < ?)`, before.UnixMilli()); err != nil {
			return 0, err
		}
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM activity WHERE start_ms < ?`, before.UnixMilli())
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	return n, tx.Commit()
}

const columns = `id, start_ms, duration_ms, channel, device, level_db, snr_db, cut, file, side, repeat_of`

// List returns one page of q and the total rows matching its filters.
func (s *Store) List(ctx context.Context, q Query) (Page, error) {
	col, ok := sortColumn[q.Sort]
	if !ok {
		return Page{}, fmt.Errorf("activity: unknown sort %q", q.Sort)
	}
	limit := q.Limit
	if limit <= 0 {
		limit = DefaultLimit
	}
	limit = min(limit, MaxLimit)
	var where []string
	var args []any
	if len(q.Channels) > 0 {
		where = append(where, "channel IN (?"+strings.Repeat(",?", len(q.Channels)-1)+")")
		for _, c := range q.Channels {
			args = append(args, c)
		}
	}
	if !q.From.IsZero() {
		where = append(where, "start_ms >= ?")
		args = append(args, q.From.UnixMilli())
	}
	if !q.To.IsZero() {
		where = append(where, "start_ms < ?")
		args = append(args, q.To.UnixMilli())
	}
	if q.MinDuration > 0 {
		where = append(where, "duration_ms >= ?")
		args = append(args, q.MinDuration.Milliseconds())
	}
	if q.WithFile {
		where = append(where, "file <> ''")
	}
	if a := strings.ToUpper(strings.TrimSpace(q.Aircraft)); a != "" {
		where = append(where, `id IN (SELECT activity_id FROM activity_aircraft WHERE hex = ? OR callsign LIKE ? ESCAPE '\')`)
		args = append(args, a, likePrefix(a))
	}
	if q.Side != "" {
		where = append(where, "side = ?")
		args = append(args, q.Side)
	}
	if q.HasText {
		where = append(where, `id IN (SELECT activity_id FROM activity_text WHERE text <> '')`)
	}
	if t := strings.TrimSpace(q.Text); t != "" {
		where = append(where, `id IN (SELECT activity_id FROM activity_text WHERE text LIKE ? ESCAPE '\')`)
		args = append(args, "%"+likePrefix(t))
	}
	cond := ""
	if len(where) > 0 {
		cond = " WHERE " + strings.Join(where, " AND ")
	}
	var p Page
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM activity`+cond, args...).Scan(&p.Total); err != nil {
		return Page{}, err
	}
	dir := " DESC"
	if q.Asc {
		dir = " ASC"
	}
	// id breaks ties so pages never overlap or skip rows.
	rows, err := s.db.QueryContext(ctx, `SELECT `+columns+` FROM activity`+cond+
		` ORDER BY `+col+dir+`, id`+dir+` LIMIT ? OFFSET ?`, append(args, limit, max(q.Offset, 0))...)
	if err != nil {
		return Page{}, err
	}
	defer rows.Close()
	p.Items = []Entry{}
	for rows.Next() {
		e, err := scan(rows)
		if err != nil {
			return Page{}, err
		}
		p.Items = append(p.Items, e)
	}
	if err := rows.Err(); err != nil {
		return Page{}, err
	}
	rows.Close()
	if err := s.attachAircraft(ctx, p.Items); err != nil {
		return Page{}, err
	}
	return p, s.attachTranscripts(ctx, p.Items)
}

// likePrefix is a LIKE pattern (escape character '\') matching the strings that start with s.
func likePrefix(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s) + "%"
}

type scanner interface{ Scan(dst ...any) error }

func scan(r scanner) (Entry, error) {
	var e Entry
	var startMs int64
	var cut int
	if err := r.Scan(&e.ID, &startMs, &e.DurationMs, &e.Channel, &e.Device, &e.LevelDB, &e.SNRDB, &cut, &e.File, &e.Side, &e.RepeatOf); err != nil {
		return Entry{}, err
	}
	e.Start = time.UnixMilli(startMs).UTC()
	e.Cut = cut != 0
	return e, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Summary is the totals of a time range and, per channel, the transmissions per hour of the day (the
// Activity screen's counters and busy-hours map).
type Summary struct {
	Total      int              `json:"total"`
	DurationMs int64            `json:"duration_ms"`
	Hours      map[string][]int `json:"hours"` // channel -> 24 counts, hour 0..23 of the local day
}

// Summarize counts the transmissions of channels (empty = all) starting in [from, to) (zero = open), overall and
// by channel and hour of the day. offsetMin shifts UTC to the viewer's local time (minutes east of UTC), so the
// hours are the operator's, not the server's.
func (s *Store) Summarize(ctx context.Context, channels []string, from, to time.Time, offsetMin int) (Summary, error) {
	var where []string
	var args []any
	if len(channels) > 0 {
		where = append(where, "channel IN (?"+strings.Repeat(",?", len(channels)-1)+")")
		for _, c := range channels {
			args = append(args, c)
		}
	}
	if !from.IsZero() {
		where = append(where, "start_ms >= ?")
		args = append(args, from.UnixMilli())
	}
	if !to.IsZero() {
		where = append(where, "start_ms < ?")
		args = append(args, to.UnixMilli())
	}
	cond := ""
	if len(where) > 0 {
		cond = " WHERE " + strings.Join(where, " AND ")
	}
	off := int64(offsetMin) * 60_000
	rows, err := s.db.QueryContext(ctx, `SELECT channel, ((start_ms + ?) / 3600000) % 24, COUNT(*), SUM(duration_ms)
		FROM activity`+cond+` GROUP BY channel, 2`, append([]any{off}, args...)...)
	if err != nil {
		return Summary{}, err
	}
	defer rows.Close()
	out := Summary{Hours: map[string][]int{}}
	for rows.Next() {
		var ch string
		var h, n int
		var ms int64
		if err := rows.Scan(&ch, &h, &n, &ms); err != nil {
			return Summary{}, err
		}
		if h < 0 || h > 23 { // a start before 1970 plus a large offset: never stored by this program
			continue
		}
		if out.Hours[ch] == nil {
			out.Hours[ch] = make([]int, 24)
		}
		out.Hours[ch][h] += n
		out.Total += n
		out.DurationMs += ms
	}
	return out, rows.Err()
}
