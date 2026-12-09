package activity

import (
	"context"
	"testing"
	"time"
)

func sumOf(t *testing.T, s *Store, res int, fam, key string) (n, mx int64) {
	t.Helper()
	rows, err := s.CountSums(context.Background(), res, 0, 1<<40)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Family == fam && r.Key == key {
			return r.N, r.Max
		}
	}
	return 0, 0
}

func TestCounts_AddSumsAndKeepsTheLargest(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	h := int64(1796824800)
	if err := s.AddCounts(ctx, []CountRow{{Bucket: h, Family: "totals", Key: "transmissions", N: 3}, {Bucket: h, Family: "noise", Key: "rise", Max: 64}}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddCounts(ctx, []CountRow{{Bucket: h, Family: "totals", Key: "transmissions", N: 2}, {Bucket: h, Family: "noise", Key: "rise", Max: 51},
		{Bucket: h + 3600, Family: "totals", Key: "transmissions", N: 1}}); err != nil {
		t.Fatal(err)
	}
	if n, _ := sumOf(t, s, ResHour, "totals", "transmissions"); n != 6 {
		t.Errorf("transmissions %d", n)
	}
	if _, mx := sumOf(t, s, ResHour, "noise", "rise"); mx != 64 {
		t.Errorf("largest rise %d", mx)
	}
	rows, err := s.CountSeries(ctx, ResHour, "totals", "transmissions", h, h+7200)
	if err != nil || len(rows) != 2 || rows[0].N != 5 || rows[1].N != 1 {
		t.Fatalf("series %+v %v", rows, err)
	}
	if o, err := s.OldestCountHour(ctx); err != nil || o != h {
		t.Errorf("oldest %d %v", o, err)
	}
}

// The retention of the transmission log never touches the counters: they are kept forever.
func TestCounts_RetentionDoesNotTouchTheCounters(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	old := time.Now().AddDate(-1, 0, 0)
	if err := s.Insert(ctx, &Entry{Start: old, DurationMs: 1000, Channel: "twr"}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddCounts(ctx, []CountRow{{Bucket: old.Unix() - old.Unix()%3600, Family: "totals", Key: "transmissions", N: 1},
		{Res: ResDay, Bucket: old.Unix() - 86400, Family: "channels", Key: "tx/twr", N: 9}}); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Prune(ctx, time.Now()); err != nil || n != 1 {
		t.Fatalf("prune %d %v", n, err)
	}
	if _, err := s.ClearFile(ctx, "x.wav"); err != nil {
		t.Fatal(err)
	}
	if n, _ := sumOf(t, s, ResHour, "totals", "transmissions"); n != 1 {
		t.Errorf("hourly counter after the retention: %d", n)
	}
	if n, _ := sumOf(t, s, ResDay, "channels", "tx/twr"); n != 9 {
		t.Errorf("daily counter after the retention: %d", n)
	}
}

func TestCounts_ResetOneFamilyAndMarks(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	if err := s.AddCounts(ctx, []CountRow{{Bucket: 3600, Family: "totals", Key: "clips", N: 4}, {Bucket: 3600, Family: "channels", Key: "tx/twr", N: 2}}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetCounterMark(ctx, "start", 100); err != nil {
		t.Fatal(err)
	}
	if err := s.ResetCounts(ctx, "channels", 200); err != nil {
		t.Fatal(err)
	}
	if err := s.ResetCounts(ctx, "channels", 300); err != nil { // a second reset moves the mark
		t.Fatal(err)
	}
	if n, _ := sumOf(t, s, ResHour, "channels", "tx/twr"); n != 0 {
		t.Errorf("channels after reset: %d", n)
	}
	if n, _ := sumOf(t, s, ResHour, "totals", "clips"); n != 4 {
		t.Errorf("totals touched: %d", n)
	}
	m, err := s.CounterMarks(ctx)
	if err != nil || m["start"] != 100 || m["reset.channels"] != 300 || len(m) != 2 {
		t.Fatalf("marks %v %v", m, err)
	}
}

func TestCounts_RollupMovesAWeekAtATime(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	var rows []CountRow
	base := int64(20000 * 86400)
	for h := int64(0); h < 10*24; h++ { // ten days of hours
		rows = append(rows, CountRow{Bucket: base + h*3600, Family: "totals", Key: "transmissions", N: 1}, CountRow{Bucket: base + h*3600, Family: "noise", Key: "rise", Max: h})
	}
	if err := s.AddCounts(ctx, rows); err != nil {
		t.Fatal(err)
	}
	dayOf := func(b int64) int64 { return b - b%86400 }
	n, err := s.RollupCounts(ctx, base+9*86400, dayOf)
	if err != nil || n != 2*7*24 {
		t.Fatalf("first call moved %d %v", n, err)
	}
	if n, err = s.RollupCounts(ctx, base+9*86400, dayOf); err != nil || n != 2*2*24 {
		t.Fatalf("second call moved %d %v", n, err)
	}
	if n, _ := sumOf(t, s, ResDay, "totals", "transmissions"); n != 9*24 {
		t.Errorf("days hold %d", n)
	}
	if _, mx := sumOf(t, s, ResDay, "noise", "rise"); mx != 9*24-1 {
		t.Errorf("largest rise in the days %d", mx)
	}
	if n, _ := sumOf(t, s, ResHour, "totals", "transmissions"); n != 24 {
		t.Errorf("hours left %d", n)
	}
}
