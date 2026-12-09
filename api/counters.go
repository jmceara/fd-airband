package api

import (
	"errors"
	"math"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/jmceara/fd-airband/counters"
)

// The Activity counters (package counters): what was counted in a period, and the reset of one family. Not polled:
// the Activity screen asks on entry and on an operator action; the answers are cached for 30 s anyway.
//
//	GET  counters?from=&to=[&series=hour|day|month]   from and to in RFC 3339
//	POST counters/reset {"family":"totals|channels|noise|all","confirm":"RESET"}

const (
	countersTTL     = 30 * time.Second
	countersEntries = 16
	maxCountPeriod  = 20 * 366 * 24 * time.Hour
)

type countersCache struct {
	mu      sync.Mutex
	entries map[string]countersEntry
}

type countersEntry struct {
	at   time.Time
	data countersJSON
}

type countersJSON struct {
	From        time.Time             `json:"from"`
	To          time.Time             `json:"to"`
	Start       *time.Time            `json:"start"`
	Since       map[string]*time.Time `json:"since"`
	HourlySince *time.Time            `json:"hourly_since"`
	Totals      map[string]int64      `json:"totals"`
	Channels    []channelCount        `json:"channels"`
	Noise       noiseCount            `json:"noise"`
	Series      []countPoint          `json:"series,omitempty"`
}

type channelCount struct {
	ID            string `json:"id"`
	Transmissions int64  `json:"transmissions"`
	Clips         int64  `json:"clips"`
	AudioMs       int64  `json:"audio_ms"`
}

type noiseCount struct {
	Warnings  int64        `json:"warnings"`
	MaxRiseDB float64      `json:"max_rise_db"`
	AboveMs   int64        `json:"above_ms"`
	Floors    []floorCount `json:"floors"`
}

type floorCount struct {
	Device  string  `json:"device"`
	AvgDB   float64 `json:"avg_db"`
	Samples int64   `json:"samples"`
}

type countPoint struct {
	Time          time.Time `json:"time"`
	Transmissions int64     `json:"transmissions"`
}

func (h *Handler) needCounters(w http.ResponseWriter) bool {
	if h.o.Counters == nil {
		writeError(w, http.StatusServiceUnavailable, "no_counters", "this instance keeps no counters")
		return false
	}
	return true
}

func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	u := t.UTC()
	return &u
}

func (h *Handler) getCounters(w http.ResponseWriter, r *http.Request) {
	if !h.needCounters(w) {
		return
	}
	q := r.URL.Query()
	from, err1 := time.Parse(time.RFC3339, q.Get("from"))
	to, err2 := time.Parse(time.RFC3339, q.Get("to"))
	if err1 != nil || err2 != nil || !to.After(from) || to.Sub(from) > maxCountPeriod {
		writeError(w, http.StatusBadRequest, "bad_period", "from and to must be RFC 3339 times, from before to, at most 20 years apart")
		return
	}
	step := q.Get("series")
	if step != "" && step != "hour" && step != "day" && step != "month" {
		writeError(w, http.StatusBadRequest, "bad_series", "series must be hour, day or month")
		return
	}
	key := from.UTC().Format(time.RFC3339) + "|" + to.UTC().Format(time.RFC3339) + "|" + step
	c := &h.cntC
	c.mu.Lock()
	defer c.mu.Unlock()
	now := h.o.Now()
	if e, ok := c.entries[key]; ok && now.Sub(e.at) < countersTTL && !now.Before(e.at) {
		writeJSON(w, http.StatusOK, e.data)
		return
	}
	res, err := h.o.Counters.Query(from, to, step)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "query_failed", err.Error())
		return
	}
	d := countersBody(from, to, res)
	if c.entries == nil || len(c.entries) >= countersEntries {
		c.entries = map[string]countersEntry{}
	}
	c.entries[key] = countersEntry{now, d}
	writeJSON(w, http.StatusOK, d)
}

// countersBody shapes a counters.Result: every total present (zero included), the channels by transmissions and the
// average floor of each dongle.
func countersBody(from, to time.Time, res counters.Result) countersJSON {
	d := countersJSON{From: from.UTC(), To: to.UTC(), Start: timePtr(res.Start), HourlySince: timePtr(res.HourlySince),
		Since: map[string]*time.Time{}, Totals: map[string]int64{}, Channels: []channelCount{}, Noise: noiseCount{Floors: []floorCount{}}}
	for f, t := range res.Since {
		d.Since[f] = timePtr(t)
	}
	for _, k := range []string{"transmissions", "clips", "audio_ms", "emergency", "transcribed", "keyword_hits"} {
		d.Totals[k] = res.Counts[counters.Totals][k]
	}
	byID := map[string]*channelCount{}
	for k, n := range res.Counts[counters.Channels] {
		kind, id, ok := counters.Split(k)
		if !ok {
			continue
		}
		c := byID[id]
		if c == nil {
			c = &channelCount{ID: id}
			byID[id] = c
		}
		switch kind {
		case "tx":
			c.Transmissions += n
		case "clips":
			c.Clips += n
		case "ms":
			c.AudioMs += n
		}
	}
	for _, c := range byID {
		d.Channels = append(d.Channels, *c)
		if c.Transmissions > 0 {
			d.Totals["channels_heard"]++
		}
	}
	d.Totals["channels_heard"] += 0
	sort.Slice(d.Channels, func(i, j int) bool {
		if d.Channels[i].Transmissions != d.Channels[j].Transmissions {
			return d.Channels[i].Transmissions > d.Channels[j].Transmissions
		}
		return d.Channels[i].ID < d.Channels[j].ID
	})
	nm := res.Counts[counters.Noise]
	d.Noise.Warnings, d.Noise.AboveMs = nm["warnings"], nm["above_ms"]
	d.Noise.MaxRiseDB = float64(res.Max[counters.Noise]["rise"]) / 10
	for k, n := range nm {
		kind, dev, ok := counters.Split(k)
		if !ok || kind != "samples" || n <= 0 {
			continue
		}
		avg := float64(nm["floor/"+dev]) / 10 / float64(n)
		d.Noise.Floors = append(d.Noise.Floors, floorCount{Device: dev, AvgDB: math.Round(avg*10) / 10, Samples: n})
	}
	sort.Slice(d.Noise.Floors, func(i, j int) bool { return d.Noise.Floors[i].Device < d.Noise.Floors[j].Device })
	if res.Series != nil {
		d.Series = make([]countPoint, 0, len(res.Series))
		for _, p := range res.Series {
			d.Series = append(d.Series, countPoint{p.Time, p.N})
		}
	}
	return d
}

// resetConfirm is the word the operator types; the page sends it, so a request made by mistake resets nothing.
const resetConfirm = "RESET"

func (h *Handler) postCountersReset(w http.ResponseWriter, r *http.Request) {
	if !h.needCounters(w) {
		return
	}
	var in struct {
		Family  string `json:"family"`
		Confirm string `json:"confirm"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.Confirm != resetConfirm {
		writeError(w, http.StatusBadRequest, "confirm", "type RESET to confirm")
		return
	}
	at, err := h.o.Counters.Reset(in.Family)
	if errors.Is(err, counters.ErrFamily) {
		writeError(w, http.StatusBadRequest, "bad_family", "family must be totals, channels, noise or all")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "reset_failed", err.Error())
		return
	}
	h.cntC.mu.Lock()
	h.cntC.entries = nil // the cached answers counted what is gone
	h.cntC.mu.Unlock()
	h.o.Logf("airband counters: %s reset", in.Family)
	writeJSON(w, http.StatusOK, map[string]any{"family": in.Family, "since": at.UTC()})
}
