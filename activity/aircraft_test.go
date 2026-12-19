package activity

import (
	"context"
	"database/sql"
	"github.com/jmceara/fd-airband/internal/testtmp"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmceara/fd-airband/engine"
)

func alt(v int) *int { return &v }

// A transmission keeps the aircraft that were near (in order), the list and
// Get return them, the filter finds rows by ICAO address or callsign prefix,
// and pruning removes them with their row.
func TestStore_AircraftStoredFilteredAndPruned(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	near := []Aircraft{{Hex: "E48ABC", Callsign: "GLO1234", AltFt: alt(1200), DistKm: 4.2},
		{Hex: "E49001", Callsign: "TAM3301", AltFt: alt(5000), DistKm: 12}, {Hex: "E40000", DistKm: 30}}
	old := Entry{Start: base, DurationMs: 1500, Channel: "twr", Aircraft: near}
	if err := s.Insert(ctx, &old); err != nil {
		t.Fatal(err)
	}
	other := Entry{Start: base.Add(time.Hour), DurationMs: 900, Channel: "twr", Aircraft: near[1:2]}
	if err := s.Insert(ctx, &other); err != nil {
		t.Fatal(err)
	}
	none := Entry{Start: base.Add(2 * time.Hour), DurationMs: 900, Channel: "app"}
	if err := s.Insert(ctx, &none); err != nil {
		t.Fatal(err)
	}

	got, err := s.Get(ctx, old.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Aircraft) != 3 || got.Aircraft[0].Callsign != "GLO1234" || *got.Aircraft[0].AltFt != 1200 ||
		got.Aircraft[2].AltFt != nil || got.Aircraft[2].Hex != "E40000" {
		t.Fatalf("aircraft of the row: %+v", got.Aircraft)
	}

	for _, c := range []struct {
		q    string
		want []int64
	}{
		{"glo", []int64{old.ID}},
		{"TAM3301", []int64{other.ID, old.ID}},
		{"e40000", []int64{old.ID}},
		{"E4", nil}, // a hex address matches whole, a callsign by its start
		{"%", nil},  // LIKE wildcards are literal
	} {
		p, err := s.List(ctx, Query{Aircraft: c.q})
		if err != nil {
			t.Fatal(err)
		}
		var ids []int64
		for _, e := range p.Items {
			ids = append(ids, e.ID)
		}
		if p.Total != len(c.want) || len(ids) != len(c.want) {
			t.Errorf("filter %q: total %d ids %v, want %v", c.q, p.Total, ids, c.want)
			continue
		}
		for i := range ids {
			if ids[i] != c.want[i] {
				t.Errorf("filter %q: ids %v, want %v", c.q, ids, c.want)
			}
		}
	}
	p, err := s.List(ctx, Query{})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Items) != 3 || p.Items[0].Aircraft != nil || len(p.Items[1].Aircraft) != 1 || len(p.Items[2].Aircraft) != 3 {
		t.Fatalf("list without filter: %+v", p.Items)
	}

	if n, err := s.Prune(ctx, base.Add(30*time.Minute)); err != nil || n != 1 {
		t.Fatalf("prune: %d %v", n, err)
	}
	var left int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM activity_aircraft`).Scan(&left); err != nil || left != 1 {
		t.Fatalf("aircraft rows left after prune: %d (%v), want 1", left, err)
	}
}

// At most MaxAircraft are kept per transmission.
func TestStore_AircraftBounded(t *testing.T) {
	s := openStore(t)
	var many []Aircraft
	for i := range MaxAircraft + 5 {
		many = append(many, Aircraft{Hex: string(rune('A' + i)), DistKm: float64(i)})
	}
	e := Entry{Start: base, Channel: "twr", Aircraft: many}
	if err := s.Insert(context.Background(), &e); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(context.Background(), e.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Aircraft) != MaxAircraft {
		t.Fatalf("%d aircraft kept, want %d", len(got.Aircraft), MaxAircraft)
	}
}

// A version 1 database (no aircraft table) is upgraded in place on open.
func TestStore_UpgradesVersion1(t *testing.T) {
	path := filepath.Join(testtmp.Dir(t), "activity.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE activity (id INTEGER PRIMARY KEY AUTOINCREMENT, start_ms INTEGER NOT NULL,
		duration_ms INTEGER NOT NULL, channel TEXT NOT NULL, device TEXT NOT NULL DEFAULT '', level_db REAL NOT NULL DEFAULT 0,
		snr_db REAL NOT NULL DEFAULT 0, cut INTEGER NOT NULL DEFAULT 0, file TEXT NOT NULL DEFAULT '');
		INSERT INTO activity (start_ms, duration_ms, channel) VALUES (1, 1000, 'twr'); PRAGMA user_version = 1;`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var v int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&v); err != nil || v != SchemaVersion {
		t.Fatalf("user_version %d (%v)", v, err)
	}
	p, err := s.List(context.Background(), Query{Aircraft: "X"})
	if err != nil || p.Total != 0 {
		t.Fatalf("filter on the upgraded database: %+v %v", p, err)
	}
}

// The logger asks for the aircraft when the transmission opens, at the open
// event's capture time, and stores them with the row.
func TestLogger_StoresTheAircraftOfTheOpening(t *testing.T) {
	s := openStore(t)
	var asked []time.Time
	l := NewLogger(s, LoggerOptions{Now: func() time.Time { return base }, Aircraft: func(ch string, at time.Time) []Aircraft {
		asked = append(asked, at)
		if ch != "twr" {
			return nil
		}
		return []Aircraft{{Hex: "E48ABC", Callsign: "GLO1234", AltFt: alt(1500), DistKm: 3}}
	}})
	ev := make(chan engine.Event, 4)
	ev <- engine.Event{Kind: engine.EventSquelch, Channel: "twr", Open: true, Time: base}
	ev <- engine.Event{Kind: engine.EventSquelch, Channel: "twr", Time: base.Add(2 * time.Second), Duration: 2 * time.Second}
	close(ev)
	l.Run(context.Background(), ev)
	if len(asked) != 1 || !asked[0].Equal(base) {
		t.Fatalf("asked %v, want once at the opening", asked)
	}
	p, err := s.List(context.Background(), Query{})
	if err != nil || len(p.Items) != 1 {
		t.Fatalf("%+v %v", p, err)
	}
	if a := p.Items[0].Aircraft; len(a) != 1 || a[0].Callsign != "GLO1234" {
		t.Fatalf("aircraft %+v", a)
	}
}
