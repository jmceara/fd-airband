package api

import (
	"github.com/jmceara/fd-airband/internal/testtmp"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmceara/fd-airband/activity"
	"github.com/jmceara/fd-airband/counters"
	"github.com/jmceara/fd-airband/engine"
)

func counterRig(t *testing.T) (*rig, *counters.Counter, time.Time) {
	t.Helper()
	st, err := activity.Open(filepath.Join(testtmp.Dir(t), "counters.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	now := time.Now().UTC().Truncate(time.Second)
	c, err := counters.New(counters.Options{Store: st, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	return newRig(t, rigOpts{initial: baseConfig(), counters: c}), c, now
}

func period(now time.Time) string {
	return "counters?from=" + now.Add(-time.Hour).Format(time.RFC3339) + "&to=" + now.Add(time.Hour).Format(time.RFC3339)
}

type countersBodyT struct {
	Start    *time.Time            `json:"start"`
	Since    map[string]*time.Time `json:"since"`
	Totals   map[string]int64      `json:"totals"`
	Channels []channelCount        `json:"channels"`
	Noise    noiseCount            `json:"noise"`
	Series   []countPoint          `json:"series"`
}

func TestHTTP_CountersOfAPeriod(t *testing.T) {
	r, c, now := counterRig(t)
	c.Event(engine.Event{Kind: engine.EventSquelch, Channel: "twr", Duration: 4 * time.Second})
	c.Event(engine.Event{Kind: engine.EventSquelch, Channel: "twr", Duration: 2 * time.Second})
	c.Event(engine.Event{Kind: engine.EventSquelch, Channel: "app", Duration: 3 * time.Second})
	c.Event(engine.Event{Kind: engine.EventRFHealth, Device: "rtl0", State: "rise", ValueDB: 6.6})
	c.Clip("twr")
	if err := c.Flush(func() []counters.Floor { return []counters.Floor{{Device: "rtl0", DB: -96.4}} }); err != nil {
		t.Fatal(err)
	}
	got := r.expect("GET", period(now)+"&series=hour", nil, http.StatusOK)
	if got.ct != "application/json; charset=utf-8" {
		t.Errorf("content-type %q", got.ct)
	}
	var b countersBodyT
	got.json(t, &b)
	if b.Totals["transmissions"] != 3 || b.Totals["audio_ms"] != 9000 || b.Totals["clips"] != 1 || b.Totals["channels_heard"] != 2 {
		t.Errorf("totals %v", b.Totals)
	}
	for _, k := range []string{"emergency", "transcribed", "keyword_hits"} {
		if v, ok := b.Totals[k]; !ok || v != 0 {
			t.Errorf("total %s missing or not zero: %v", k, b.Totals)
		}
	}
	if len(b.Channels) != 2 || b.Channels[0] != (channelCount{ID: "twr", Transmissions: 2, Clips: 1, AudioMs: 6000}) || b.Channels[1].ID != "app" {
		t.Errorf("channels %+v", b.Channels)
	}
	if b.Noise.Warnings != 1 || b.Noise.MaxRiseDB != 6.6 || len(b.Noise.Floors) != 1 || b.Noise.Floors[0].AvgDB != -96.4 {
		t.Errorf("noise %+v", b.Noise)
	}
	if len(b.Series) != 1 || b.Series[0].Transmissions != 3 {
		t.Errorf("series %+v", b.Series)
	}
	if b.Start == nil || b.Since["totals"] == nil {
		t.Errorf("start %v since %v", b.Start, b.Since)
	}
	for _, q := range []string{"counters", "counters?from=yesterday&to=today", "counters?from=" + now.Format(time.RFC3339) + "&to=" + now.Add(-time.Hour).Format(time.RFC3339),
		period(now) + "&series=week"} {
		r.expect("GET", q, nil, http.StatusBadRequest)
	}
}

func TestHTTP_CountersResetNeedsTheTypedWord(t *testing.T) {
	r, c, now := counterRig(t)
	c.Event(engine.Event{Kind: engine.EventSquelch, Channel: "twr", Duration: time.Second})
	tx := func() (int64, int) { // straight from the counter: the HTTP answers are cached
		res, err := c.Query(now.Add(-time.Hour), now.Add(time.Hour), "")
		if err != nil {
			t.Fatal(err)
		}
		return res.Counts[counters.Totals]["transmissions"], len(res.Counts[counters.Channels])
	}
	r.expect("GET", period(now), nil, http.StatusOK) // fills the cache the reset must drop
	if n, ch := tx(); n != 1 || ch != 2 {
		t.Fatalf("before %d %d", n, ch)
	}
	for _, body := range []any{map[string]string{"family": "channels"}, map[string]string{"family": "channels", "confirm": "reset"}} {
		r.expect("POST", "counters/reset", body, http.StatusBadRequest)
	}
	r.expect("POST", "counters/reset", map[string]string{"family": "labels", "confirm": "RESET"}, http.StatusBadRequest)
	if n, ch := tx(); n != 1 || ch != 2 {
		t.Fatalf("a refused reset changed the counters: %d %d", n, ch)
	}
	var out struct {
		Family string    `json:"family"`
		Since  time.Time `json:"since"`
	}
	r.expect("POST", "counters/reset", map[string]string{"family": "channels", "confirm": "RESET"}, http.StatusOK).json(t, &out)
	if out.Family != "channels" || !out.Since.Equal(now) {
		t.Fatalf("reset answer %+v", out)
	}
	var b countersBodyT
	r.expect("GET", period(now), nil, http.StatusOK).json(t, &b) // the cache was dropped by the reset
	if b.Totals["transmissions"] != 1 || len(b.Channels) != 0 || b.Since["channels"] == nil || !b.Since["channels"].Equal(now) {
		t.Fatalf("after the reset of the channels %+v", b)
	}
}

func TestHTTP_CountersWithoutACounter(t *testing.T) {
	r := newRig(t, rigOpts{initial: baseConfig()})
	now := time.Now()
	r.expect("GET", period(now), nil, http.StatusServiceUnavailable)
	r.expect("POST", "counters/reset", map[string]string{"family": "all", "confirm": "RESET"}, http.StatusServiceUnavailable)
}
