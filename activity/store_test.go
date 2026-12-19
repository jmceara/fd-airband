package activity

import (
	"context"
	"github.com/jmceara/fd-airband/internal/testtmp"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jmceara/fd-airband/engine"
)

var base = time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)

func openStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(testtmp.Dir(t), "activity.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func seed(t *testing.T, s *Store) {
	t.Helper()
	chans := []string{"twr", "app", "gnd"}
	for i := range 30 {
		e := Entry{Start: base.Add(time.Duration(i) * time.Minute), DurationMs: int64(1000 + 100*(i%7)),
			Channel: chans[i%3], Device: "d0", LevelDB: -60 + float64(i%5), SNRDB: 10 + float64(i%4)}
		if i%2 == 0 {
			e.File = filepath.Join("rec", e.Channel, time.Duration(i).String()+".wav")
		}
		if err := s.Insert(context.Background(), &e); err != nil {
			t.Fatal(err)
		}
		if e.ID != int64(i+1) {
			t.Fatalf("id %d", e.ID)
		}
	}
}

func TestStore_WALAndSchema(t *testing.T) {
	s := openStore(t)
	var mode string
	var version, busy int
	if err := s.db.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
		t.Errorf("journal_mode %q (%v), want wal", mode, err)
	}
	if err := s.db.QueryRow("PRAGMA busy_timeout").Scan(&busy); err != nil || busy != 5000 {
		t.Errorf("busy_timeout %d (%v), want 5000", busy, err)
	}
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != SchemaVersion {
		t.Errorf("user_version %d (%v)", version, err)
	}
}

// Paging walks every row exactly once, in order, with a correct total.
func TestStore_ListPagedSortedFiltered(t *testing.T) {
	s := openStore(t)
	seed(t, s)
	ctx := context.Background()
	seen := map[int64]bool{}
	var prev time.Time
	for off := 0; ; off += 7 {
		p, err := s.List(ctx, Query{Limit: 7, Offset: off})
		if err != nil {
			t.Fatal(err)
		}
		if p.Total != 30 {
			t.Fatalf("total %d", p.Total)
		}
		if len(p.Items) == 0 {
			break
		}
		for _, e := range p.Items {
			if seen[e.ID] {
				t.Fatalf("row %d on two pages", e.ID)
			}
			seen[e.ID] = true
			if !prev.IsZero() && e.Start.After(prev) {
				t.Fatalf("not newest first: %v after %v", e.Start, prev)
			}
			prev = e.Start
		}
	}
	if len(seen) != 30 {
		t.Fatalf("paged %d rows", len(seen))
	}

	p, err := s.List(ctx, Query{Channels: []string{"twr", "gnd"}, From: base.Add(5 * time.Minute),
		To: base.Add(20 * time.Minute), WithFile: true, Sort: SortDuration, Asc: true})
	if err != nil {
		t.Fatal(err)
	}
	// minutes 5..19, channel twr (i%3==0) or gnd (i%3==2), even i: 6, 8, 12, 14, 18.
	if p.Total != 5 || len(p.Items) != 5 {
		t.Fatalf("filtered total %d items %d", p.Total, len(p.Items))
	}
	for i, e := range p.Items {
		if e.File == "" || e.Channel == "app" || (i > 0 && e.DurationMs < p.Items[i-1].DurationMs) {
			t.Fatalf("row %+v breaks the filter/sort", e)
		}
	}
	if p, _ := s.List(ctx, Query{MinDuration: 1600 * time.Millisecond}); p.Total != 4 {
		t.Errorf("min duration total %d, want 4", p.Total) // i%7==6: 6, 13, 20, 27
	}
	if _, err := s.List(ctx, Query{Sort: "id; DROP TABLE activity"}); err == nil {
		t.Error("unknown sort accepted")
	}
	if p, _ := s.List(ctx, Query{Limit: 10_000}); len(p.Items) != 30 {
		t.Errorf("limit clamp: %d", len(p.Items))
	}
	if p, _ := s.List(ctx, Query{Channels: []string{"none"}}); p.Total != 0 || p.Items == nil {
		t.Errorf("empty page %+v (items must be [] not null)", p)
	}
}

func TestStore_FileLinkAndPrune(t *testing.T) {
	s := openStore(t)
	seed(t, s)
	ctx := context.Background()
	e, err := s.Get(ctx, 2)
	if err != nil || e.File != "" || e.Channel != "app" || !e.Start.Equal(base.Add(time.Minute)) {
		t.Fatalf("get 2: %+v %v", e, err)
	}
	if err := s.SetFile(ctx, 2, "x.wav"); err != nil {
		t.Fatal(err)
	}
	if e, _ := s.Get(ctx, 2); e.File != "x.wav" {
		t.Fatalf("file %q", e.File)
	}
	if n, err := s.ClearFile(ctx, "x.wav"); err != nil || n != 1 {
		t.Fatalf("clear %d %v", n, err)
	}
	if _, err := s.Get(ctx, 999); err != ErrNotFound {
		t.Fatalf("missing row: %v", err)
	}
	if n, err := s.Prune(ctx, base.Add(10*time.Minute)); err != nil || n != 10 {
		t.Fatalf("prune %d %v", n, err)
	}
	if p, _ := s.List(ctx, Query{}); p.Total != 20 {
		t.Fatalf("after prune %d", p.Total)
	}
}

// --- Logger ---

func runLogger(t *testing.T, s *Store) (*Logger, chan engine.Event, func()) {
	t.Helper()
	l := NewLogger(s, LoggerOptions{MaxAge: -1})
	ev := make(chan engine.Event, 64)
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); l.Run(ctx, ev) }()
	stop := func() { cancel(); wg.Wait() }
	t.Cleanup(stop)
	return l, ev, stop
}

func sq(ch string, at time.Time, open bool, dur time.Duration) engine.Event {
	return engine.Event{Kind: engine.EventSquelch, Channel: ch, Device: "d0", Time: at, Open: open, Duration: dur,
		LevelDB: -50, SNRDB: 20}
}

func waitRows(t *testing.T, s *Store, n int) []Entry {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		p, err := s.List(context.Background(), Query{Asc: true})
		if err != nil {
			t.Fatal(err)
		}
		if p.Total >= n {
			return p.Items
		}
		if time.Now().After(deadline) {
			t.Fatalf("rows %d, want %d", p.Total, n)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// A recording links to its transmission whichever arrives first (the two
// queues are read by one select, so any interleaving happens); short
// transmissions leave no row; a lost open is rebuilt from the duration.
func TestLogger_RowsAndFileLinks(t *testing.T) {
	s := openStore(t)
	l, ev, stop := runLogger(t, s)
	a := base
	// 1) file while the transmission is still open.
	ev <- sq("twr", a, true, 0)
	l.FileWritten("twr", a, "a.wav")
	ev <- sq("twr", a.Add(2*time.Second), false, 2*time.Second)
	// 2) file after the row was written.
	b := base.Add(time.Minute)
	ev <- sq("app", b, true, 0)
	ev <- sq("app", b.Add(3*time.Second), false, 3*time.Second)
	waitRows(t, s, 2)
	l.FileWritten("app", b, "b.wav")
	// 3) file before the transmission is known at all (orphan).
	c := base.Add(2 * time.Minute)
	l.FileWritten("gnd", c, "c.wav")
	ev <- sq("gnd", c, true, 0)
	ev <- sq("gnd", c.Add(time.Second), false, time.Second)
	// 4) short: no row.
	short := sq("twr", base.Add(3*time.Minute).Add(200*time.Millisecond), false, 200*time.Millisecond)
	short.Short = true
	ev <- sq("twr", base.Add(3*time.Minute), true, 0)
	ev <- short
	// 5) lost open.
	ev <- sq("emg", base.Add(4*time.Minute+1500*time.Millisecond), false, 1500*time.Millisecond)
	// 6) a cut transmission still open at shutdown.
	ev <- sq("twr", base.Add(5*time.Minute), true, 0)
	stop() // drains what is queued, then writes the open one as cut
	rows := waitRows(t, s, 5)
	if len(rows) != 5 {
		t.Fatalf("rows %+v", rows)
	}
	want := []struct {
		ch, file string
		durMs    int64
		cut      bool
	}{{"twr", "a.wav", 2000, false}, {"app", "b.wav", 3000, false}, {"gnd", "c.wav", 1000, false},
		{"emg", "", 1500, false}, {"twr", "", -1, true}}
	for i, w := range want {
		r := rows[i]
		if r.Channel != w.ch || r.File != w.file || r.Cut != w.cut || (w.durMs >= 0 && r.DurationMs != w.durMs) {
			t.Errorf("row %d = %+v, want %+v", i, r, w)
		}
	}
	if !rows[3].Start.Equal(base.Add(4 * time.Minute)) {
		t.Errorf("lost-open start %v", rows[3].Start)
	}
	l.FileRemoved("a.wav") // after stop: only queued, never blocks
	if w, _, f := l.Stats(); w != 5 || f != 0 {
		t.Errorf("stats written %d failed %d", w, f)
	}
}

func TestLogger_FileRemovedUnlinks(t *testing.T) {
	s := openStore(t)
	l, ev, _ := runLogger(t, s)
	ev <- sq("twr", base, true, 0)
	l.FileWritten("twr", base, "a.wav")
	ev <- sq("twr", base.Add(time.Second), false, time.Second)
	waitRows(t, s, 1)
	// The logger reads squelch events and file notes from two channels, so the
	// row can be inserted before the note links it (it is linked right after):
	// wait for the link instead of asserting the first row (flaked on Windows).
	deadline := time.Now().Add(5 * time.Second)
	for {
		if e, _ := s.Get(context.Background(), 1); e.File == "a.wav" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("file never linked")
		}
		time.Sleep(2 * time.Millisecond)
	}
	l.FileRemoved("a.wav")
	deadline = time.Now().Add(5 * time.Second)
	for {
		if e, _ := s.Get(context.Background(), 1); e.File == "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("file link not cleared")
		}
		time.Sleep(2 * time.Millisecond)
	}
}
