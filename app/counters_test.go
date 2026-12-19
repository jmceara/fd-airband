package app

import (
	"context"
	"github.com/jmceara/fd-airband/internal/testtmp"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmceara/fd-airband/activity"
	"github.com/jmceara/fd-airband/counters"
	"github.com/jmceara/fd-airband/engine"
	"github.com/jmceara/fd-sdr/device"
)

// The receiver serves the Activity counters and writes what is still in memory when it closes.
func TestReceiver_CountersServedAndWrittenOnClose(t *testing.T) {
	dir := testtmp.Dir(t)
	r, err := New(Options{ConfigPath: filepath.Join(dir, "airband.json"), Opener: noDevice, Sources: []device.Source{}})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	q := "/api/v1/airband/counters?from=" + now.Add(-time.Hour).Format(time.RFC3339) + "&to=" + now.Add(time.Hour).Format(time.RFC3339)
	if w := get(t, r.Handler(), q); w.Code != http.StatusOK {
		t.Fatalf("GET counters: %d %s", w.Code, w.Body)
	}
	r.cnt.Event(engine.Event{Kind: engine.EventSquelch, Channel: "twr", Duration: 2 * time.Second})
	r.cnt.Clip("twr")
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	st, err := activity.Open(filepath.Join(dir, "activity.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rows, err := st.CountSums(context.Background(), activity.ResHour, 0, now.Unix()+7200)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, x := range rows {
		got[x.Family+"."+x.Key] = x.N
	}
	if got[counters.Totals+".transmissions"] != 1 || got[counters.Totals+".clips"] != 1 || got[counters.Channels+".ms/twr"] != 2000 {
		t.Fatalf("stored on close: %v", got)
	}
}
