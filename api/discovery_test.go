package api

import (
	"net/http"
	"testing"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/config"
	"git.jonis.com.br/jmaurin/fd-airband/engine"
)

// GET discovery answers from memory with the switches in force; a dismissal needs a frequency in Hz that was heard.
// GET status reports the switches of discovery, voice-activity detection and RF health.
func TestDiscoveryRoutesAndStatus(t *testing.T) {
	c := config.Default()
	c.Watch.DiscoveryMinHits = 5
	c.Watch.VAD = true
	off := false
	c.Watch.RFHealth = &off
	c.Watch.RFHealthRiseDB = 9
	r := newRig(t, rigOpts{initial: c})
	var d struct {
		On      bool  `json:"on"`
		MinHits int   `json:"min_hits"`
		Items   []any `json:"items"`
		Heard   []any `json:"heard"`
	}
	r.expect(http.MethodGet, "discovery?all=1", nil, http.StatusOK).json(t, &d)
	if !d.On || d.MinHits != 5 || d.Items == nil || len(d.Items) != 0 {
		t.Fatalf("discovery %+v", d)
	}
	r.expect(http.MethodDelete, "discovery/abc", nil, http.StatusBadRequest)
	r.expect(http.MethodDelete, "discovery/118875000", nil, http.StatusNotFound)

	var st struct {
		Watch struct {
			Discovery   bool    `json:"discovery"`
			VAD         bool    `json:"vad"`
			RFHealth    bool    `json:"rf_health"`
			RiseDB      float64 `json:"rf_health_rise_db"`
			RiseMinutes int     `json:"rf_health_minutes"`
		} `json:"watch"`
	}
	r.expect(http.MethodGet, "status", nil, http.StatusOK).json(t, &st)
	if w := st.Watch; !w.Discovery || !w.VAD || w.RFHealth || w.RiseDB != 9 || w.RiseMinutes != 10 {
		t.Fatalf("status watch %+v", w)
	}
	// the switches validate their ranges
	bad := config.Default()
	bad.Watch.RFHealthRiseDB = 50
	r.expect(http.MethodPut, "config", bad, http.StatusUnprocessableEntity)
}

// RF-health events become "rf" frames; a close without a voice says so.
func TestEventToFrame_RFHealthAndNoVoice(t *testing.T) {
	at := time.UnixMilli(1_764_000_000_000)
	f, ok := eventToFrame(engine.Event{Kind: engine.EventRFHealth, Device: "rtl0", Time: at, State: "rise", ValueDB: 8.14,
		LevelDB: -61.96})
	if !ok || f.T != "rf" || f.Dev != "rtl0" || f.Ch != nil || f.State != "rise" || *f.DB != 8.1 || *f.Lvl != -62 {
		t.Fatalf("device frame %+v", f)
	}
	f, _ = eventToFrame(engine.Event{Kind: engine.EventRFHealth, Device: "rtl0", Channel: "twr", Time: at, State: "ok"})
	if f.Ch != "twr" || f.State != "ok" {
		t.Fatalf("channel frame %+v", f)
	}
	f, _ = eventToFrame(engine.Event{Kind: engine.EventSquelch, Channel: "twr", Time: at, Duration: time.Second, Short: true,
		NoVoice: true})
	if !f.Short || !f.NoVoice {
		t.Fatalf("close frame %+v", f)
	}
}
