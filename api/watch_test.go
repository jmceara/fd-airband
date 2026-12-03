package api

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/config"
	"git.jonis.com.br/jmaurin/fd-airband/engine"
)

func TestEventToFrame_Emergency(t *testing.T) {
	at := time.UnixMilli(1_764_000_000_000)
	f, ok := eventToFrame(engine.Event{Kind: engine.EventEmergency, Channel: "emg", Device: "d0", Open: true, Time: at,
		FreqHz: 121_500_000, LevelDB: -41.26, SNRDB: 18.04})
	if !ok || f.T != "emg" || f.Ch != "emg" || f.Freq != 121_500_000 || f.Open == nil || !*f.Open || *f.Lvl != -41.3 ||
		f.TS != at.UnixMilli() {
		t.Fatalf("open frame %+v", f)
	}
	f, ok = eventToFrame(engine.Event{Kind: engine.EventEmergency, Channel: "emg", Time: at, FreqHz: 121_500_000,
		Duration: 2500 * time.Millisecond})
	if !ok || f.T != "emg" || *f.Open || *f.DurMs != 2500 {
		t.Fatalf("close frame %+v", f)
	}
}

// Channels say which ones are emergency watch channels; status reports the
// watches; the aircraft filter is bounded; without a snippet capturer the
// snippet routes answer 503.
func TestWatchRoutes(t *testing.T) {
	c := config.Default()
	c.Channels = []config.Channel{testChannel("emg", 121_500_000), testChannel("twr", 118_100_000)}
	r := newRig(t, rigOpts{initial: c})

	var ch struct {
		Items []struct {
			ID        string `json:"id"`
			Emergency bool   `json:"emergency"`
		} `json:"items"`
	}
	r.expect(http.MethodGet, "channels", nil, http.StatusOK).json(t, &ch)
	// GET channels is ordered by frequency: 118.100 (twr) before 121.500 (emg)
	if len(ch.Items) != 2 || ch.Items[0].ID != "twr" || ch.Items[0].Emergency || !ch.Items[1].Emergency {
		t.Fatalf("channels %+v", ch.Items)
	}
	var st struct {
		Watch struct {
			Emergency      bool      `json:"emergency"`
			Aircraft       bool      `json:"aircraft"`
			AircraftSource bool      `json:"aircraft_source"`
			RadiusKm       float64   `json:"radius_km"`
			IQ             *struct{} `json:"iq_snippets"`
		} `json:"watch"`
	}
	r.expect(http.MethodGet, "status", nil, http.StatusOK).json(t, &st)
	if !st.Watch.Emergency || st.Watch.Aircraft || st.Watch.AircraftSource || st.Watch.RadiusKm != config.DefaultRadiusKm || st.Watch.IQ != nil {
		t.Fatalf("status watch %+v", st.Watch)
	}

	off := false
	r.expect(http.MethodGet, "config", nil, http.StatusOK)
	cur := r.cfg.Current()
	cur.Watch.Emergency = &off
	r.expect(http.MethodPut, "config", cur, http.StatusOK)
	ch.Items = nil // "emergency" is omitted when false
	r.expect(http.MethodGet, "channels", nil, http.StatusOK).json(t, &ch)
	if ch.Items[0].Emergency {
		t.Fatal("watch off: no channel is an emergency channel")
	}
	cur.Watch.RadiusKm = 900
	if got := r.do(http.MethodPut, "config", cur); got.code != http.StatusUnprocessableEntity || !strings.Contains(string(got.body), "watch.radius_km") {
		t.Fatalf("radius 900: %d %s", got.code, got.body)
	}

	r.expect(http.MethodGet, "activity?aircraft=GLO", nil, http.StatusOK)
	r.expect(http.MethodGet, "activity?aircraft="+strings.Repeat("A", 17), nil, http.StatusBadRequest)
	r.expect(http.MethodGet, "iq-snippets", nil, http.StatusServiceUnavailable)
	r.expect(http.MethodGet, "iq-snippets/file?path=x.cs16", nil, http.StatusServiceUnavailable)
}
