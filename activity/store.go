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
	File       string    `json:"file,omitempty"`
}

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
	return &Store{db: db}, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// Insert adds e and sets e.ID.
func (s *Store) Insert(ctx context.Context, e *Entry) error {
	res, err := s.db.ExecContext(ctx, `INSERT INTO activity
		(start_ms, duration_ms, channel, device, level_db, snr_db, cut, file) VALUES (?,?,?,?,?,?,?,?)`,
		e.Start.UnixMilli(), e.DurationMs, e.Channel, e.Device, e.LevelDB, e.SNRDB, boolInt(e.Cut), e.File)
	if err != nil {
		return err
	}
	e.ID, err = res.LastInsertId()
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
	return e, err
}

// Prune deletes rows that started before t and returns how many.
func (s *Store) Prune(ctx context.Context, before time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM activity WHERE start_ms < ?`, before.UnixMilli())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

const columns = `id, start_ms, duration_ms, channel, device, level_db, snr_db, cut, file`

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
	return p, rows.Err()
}

type scanner interface{ Scan(dst ...any) error }

func scan(r scanner) (Entry, error) {
	var e Entry
	var startMs int64
	var cut int
	if err := r.Scan(&e.ID, &startMs, &e.DurationMs, &e.Channel, &e.Device, &e.LevelDB, &e.SNRDB, &cut, &e.File); err != nil {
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
