package activity

import (
	"context"
	"fmt"
)

// The Activity counters live in tables of their own, beside the transmission log: they never follow its retention
// (Prune) nor the deletion of a recording, and only a reset of one family (or of all) empties them. A row is one
// counter of one family in one bucket: an hour (UTC) or, once the hours are rolled up, a local day. n is added, mx
// keeps the largest value seen (the largest noise-floor rise). No transcript, aircraft or file name is stored: keys
// are counter names, channel ids and dongle ids.

// Counter resolutions.
const (
	ResHour = 0
	ResDay  = 1
)

// CountRow is one counter cell.
type CountRow struct {
	Res    int
	Bucket int64 // Unix seconds of the start of the hour (UTC) or of the local day
	Family string
	Key    string
	N      int64
	Max    int64
}

// AddCounts adds the rows to the stored cells (n added, mx the larger) in one transaction.
func (s *Store) AddCounts(ctx context.Context, rows []CountRow) error {
	if len(rows) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	for _, r := range rows {
		if _, err := tx.ExecContext(ctx, addCount, r.Res, r.Bucket, r.Family, r.Key, r.N, r.Max); err != nil {
			return err
		}
	}
	return tx.Commit()
}

const addCount = `INSERT INTO counters (res, bucket, family, ckey, n, mx) VALUES (?,?,?,?,?,?)
	ON CONFLICT(res, bucket, family, ckey) DO UPDATE SET n = n + excluded.n, mx = MAX(mx, excluded.mx)`

// CountSums returns, for the buckets of one resolution in [from, to), the total (n) and the largest value (mx) of
// every counter by family and key (Res and Bucket of the answer are zero).
func (s *Store) CountSums(ctx context.Context, res int, from, to int64) ([]CountRow, error) {
	return s.countRows(ctx, `SELECT 0, 0, family, ckey, SUM(n), MAX(mx) FROM counters WHERE res = ? AND bucket >= ? AND bucket < ?
		GROUP BY family, ckey`, res, from, to)
}

// CountSeries returns the cells of one counter of one resolution in [from, to), by bucket.
func (s *Store) CountSeries(ctx context.Context, res int, family, key string, from, to int64) ([]CountRow, error) {
	return s.countRows(ctx, `SELECT res, bucket, family, ckey, n, mx FROM counters WHERE res = ? AND family = ? AND ckey = ?
		AND bucket >= ? AND bucket < ? ORDER BY bucket`, res, family, key, from, to)
}

func (s *Store) countRows(ctx context.Context, q string, args ...any) ([]CountRow, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CountRow
	for rows.Next() {
		var r CountRow
		if err := rows.Scan(&r.Res, &r.Bucket, &r.Family, &r.Key, &r.N, &r.Max); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// OldestCountHour is the start of the oldest hourly counter bucket kept (0 when there is none).
func (s *Store) OldestCountHour(ctx context.Context) (int64, error) {
	var v *int64
	if err := s.db.QueryRowContext(ctx, `SELECT MIN(bucket) FROM counters WHERE res = ?`, ResHour).Scan(&v); err != nil || v == nil {
		return 0, err
	}
	return *v, nil
}

// ResetCounts deletes every cell of a family and records when, as the mark "reset.<family>", in one transaction.
func (s *Store) ResetCounts(ctx context.Context, family string, at int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	if _, err := tx.ExecContext(ctx, `DELETE FROM counters WHERE family = ?`, family); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, setMark, "reset."+family, at); err != nil {
		return err
	}
	return tx.Commit()
}

const setMark = `INSERT INTO counter_marks (name, ts) VALUES (?,?) ON CONFLICT(name) DO UPDATE SET ts = excluded.ts`

// CounterMarks returns the marks (when counting started, when each family was reset) in Unix seconds.
func (s *Store) CounterMarks(ctx context.Context) (map[string]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT name, ts FROM counter_marks`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var k string
		var v int64
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

// SetCounterMark writes one mark.
func (s *Store) SetCounterMark(ctx context.Context, name string, ts int64) error {
	_, err := s.db.ExecContext(ctx, setMark, name, ts)
	return err
}

// rollupSpan is the most hours one RollupCounts call moves (a week).
const rollupSpan = 7 * 24 * 3600

// RollupCounts moves hourly cells older than before into the local days dayOf gives (n added, mx the larger) and
// deletes them, at most a week of hours per call, in one transaction. It returns how many cells it moved.
func (s *Store) RollupCounts(ctx context.Context, before int64, dayOf func(int64) int64) (int, error) {
	oldest, err := s.OldestCountHour(ctx)
	if err != nil || oldest == 0 || oldest >= before {
		return 0, err
	}
	end := min(before, oldest+rollupSpan)
	rows, err := s.countRows(ctx, `SELECT res, bucket, family, ckey, n, mx FROM counters WHERE res = ? AND bucket >= ? AND bucket < ?`,
		ResHour, oldest, end)
	if err != nil {
		return 0, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	for _, r := range rows {
		if _, err := tx.ExecContext(ctx, addCount, ResDay, dayOf(r.Bucket), r.Family, r.Key, r.N, r.Max); err != nil {
			return 0, fmt.Errorf("activity: rolling up counters: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM counters WHERE res = ? AND bucket >= ? AND bucket < ?`, ResHour, oldest, end); err != nil {
		return 0, err
	}
	return len(rows), tx.Commit()
}
