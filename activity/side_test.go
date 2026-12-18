package activity

import (
	"context"
	"database/sql"
	"github.com/jmceara/fd-airband/engine"
	"path/filepath"
	"testing"
	"time"
)

func TestSide_StoredFilteredAndListed(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Millisecond)
	for i, side := range []string{"ground", "aircraft", "aircraft", ""} {
		e := Entry{Start: now.Add(time.Duration(i) * time.Second), DurationMs: 1000, Channel: "twr", Side: side}
		if err := s.Insert(ctx, &e); err != nil {
			t.Fatal(err)
		}
	}
	p, err := s.List(ctx, Query{Side: "aircraft"})
	if err != nil || p.Total != 2 {
		t.Fatalf("aircraft rows: %+v %v", p, err)
	}
	for _, e := range p.Items {
		if e.Side != "aircraft" {
			t.Errorf("row %+v", e)
		}
	}
	if p, _ = s.List(ctx, Query{}); p.Total != 4 {
		t.Errorf("all rows: %d", p.Total)
	}
}

// A database written before the side column existed is upgraded in place and keeps its rows.
func TestSide_OldDatabaseIsMigrated_Regression2026(t *testing.T) {
	path := filepath.Join(t.TempDir(), "activity.db")
	old, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`CREATE TABLE activity (id INTEGER PRIMARY KEY AUTOINCREMENT, start_ms INTEGER NOT NULL,
		duration_ms INTEGER NOT NULL, channel TEXT NOT NULL, device TEXT NOT NULL DEFAULT '', level_db REAL NOT NULL DEFAULT 0,
		snr_db REAL NOT NULL DEFAULT 0, cut INTEGER NOT NULL DEFAULT 0, file TEXT NOT NULL DEFAULT '');
		INSERT INTO activity (start_ms, duration_ms, channel) VALUES (1000, 500, 'twr')`); err != nil {
		t.Fatal(err)
	}
	old.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatalf("open an old database: %v", err)
	}
	defer s.Close()
	p, err := s.List(context.Background(), Query{})
	if err != nil || p.Total != 1 || p.Items[0].Side != "" {
		t.Fatalf("old row: %+v %v", p, err)
	}
	s.Close()
	if s2, err := Open(path); err != nil { // a second open must not fail on the existing column
		t.Fatalf("reopen: %v", err)
	} else {
		s2.Close()
	}
}

// The logger hands the signal of a finished transmission to Side and stores the mark.
func TestLogger_MarksTheSideFromTheSignal(t *testing.T) {
	s := openStore(t)
	var gotLevel, gotStd, gotNear float64
	l := NewLogger(s, LoggerOptions{Now: func() time.Time { return base },
		Aircraft: func(string, time.Time) []Aircraft {
			return []Aircraft{{Hex: "E48ABC", AltFt: alt(0), DistKm: 1}, {Hex: "E48ABD", AltFt: alt(2000), DistKm: 4}}
		},
		Side: func(ch string, level, std, near float64) string {
			gotLevel, gotStd, gotNear = level, std, near
			return "ground"
		}})
	ev := make(chan engine.Event, 4)
	ev <- engine.Event{Kind: engine.EventSquelch, Channel: "twr", Open: true, Time: base, LevelDB: -31}
	ev <- engine.Event{Kind: engine.EventSquelch, Channel: "twr", Time: base.Add(2 * time.Second), Duration: 2 * time.Second,
		LevelDB: -29, LevelStdDB: 0.7}
	close(ev)
	l.Run(context.Background(), ev)
	if gotLevel != -29 || gotStd != 0.7 || gotNear != 4 { // the airborne one counts; the one on the ground does not
		t.Errorf("Side got level %v std %v near %v", gotLevel, gotStd, gotNear)
	}
	if p, _ := s.List(context.Background(), Query{Side: "ground"}); p.Total != 1 {
		t.Errorf("rows marked ground: %d", p.Total)
	}
}
