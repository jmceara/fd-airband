package discover

import (
	"slices"
	"sync"
	"time"
)

// Book defaults.
const (
	// DefaultMinHits is how many times a day a frequency must be heard to be suggested.
	DefaultMinHits = 3
	// ExcludeHz: a frequency this close to a configured channel is never suggested (its own carrier, or the
	// splatter of a strong transmission next door).
	ExcludeHz = 10_000
	// MaxEntries bounds the frequencies remembered; the one heard longest ago goes first.
	MaxEntries = 512
	// mergeGap: a carrier that starts again this soon after it ended (on any dongle) is the same transmission —
	// a keyed relay's gap, or a second dongle seeing it a moment later.
	mergeGap = time.Second
	// continuousRun: a carrier whose runs last this long on average is a continuous signal (a birdie, an ATIS),
	// not traffic, and is not suggested.
	continuousRun = 2 * time.Minute
	// Aeronautical VHF band and channel grid (ICAO Annex 10 Vol. V): channels are 118.000 to 136.975 MHz in
	// 25 kHz steps. The FFT bin that heard a carrier never lands on a channel, so Report snaps it.
	BandLowHz   = 118_000_000
	BandHighHz  = 136_975_000
	ChannelStep = 25_000
)

// Snap returns the 25 kHz aeronautical channel nearest to hz, and false when that channel is outside the
// 118.000-136.975 MHz band (a neighbouring bin of a strong carrier below the band, a broadcast, a birdie).
func Snap(hz int64) (int64, bool) {
	ch := (hz + ChannelStep/2) / ChannelStep * ChannelStep
	return ch, ch >= BandLowHz && ch <= BandHighHz
}

// Entry is what the Book knows of one frequency.
type Entry struct {
	FreqHz    int64     `json:"freq_hz"`
	HitsToday int       `json:"hits_today"` // transmissions heard since local midnight
	Hits      int       `json:"hits"`       // since the receiver started
	First     time.Time `json:"first"`
	Last      time.Time `json:"last"`
	PeakSNRDB float64   `json:"peak_snr_db"`
	Devices   []string  `json:"devices"` // dongles that heard it
	OnNow     bool      `json:"on_now"`
	Dismissed bool      `json:"dismissed,omitempty"`
	onTotal   time.Duration
	runs      int
}

type entry struct {
	Entry
	day     int // yyyymmdd of HitsToday (local time)
	on      map[string]time.Time
	lastOff time.Time
}

// Book counts, per frequency, the transmissions every Tracker reports. Safe
// for concurrent use.
type Book struct {
	mu   sync.Mutex
	ents map[int64]*entry
	loc  *time.Location
}

// NewBook returns an empty book; days are counted in loc (nil = time.Local).
func NewBook(loc *time.Location) *Book {
	if loc == nil {
		loc = time.Local
	}
	return &Book{ents: map[int64]*entry{}, loc: loc}
}

func (b *Book) dayOf(t time.Time) int {
	y, m, d := t.In(b.loc).Date()
	return y*10000 + int(m)*100 + d
}

// Report records a change seen by dev. A start counts as a transmission when
// no dongle has the frequency on and it did not end within the last second.
func (b *Book) Report(dev string, c Change) {
	hz, ok := Snap(c.FreqHz)
	if !ok {
		return
	}
	c.FreqHz = hz
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.ents[c.FreqHz]
	if e == nil {
		if !c.On {
			return
		}
		if len(b.ents) >= MaxEntries {
			b.evictLocked()
		}
		e = &entry{Entry: Entry{FreqHz: c.FreqHz, First: c.At}, on: map[string]time.Time{}}
		b.ents[c.FreqHz] = e
	}
	if !slices.Contains(e.Devices, dev) {
		e.Devices = append(e.Devices, dev)
		slices.Sort(e.Devices)
	}
	if c.On {
		if len(e.on) == 0 && (e.lastOff.IsZero() || c.At.Sub(e.lastOff) > mergeGap) {
			if d := b.dayOf(c.At); d != e.day {
				e.day, e.HitsToday = d, 0
			}
			e.HitsToday++
			e.Hits++
		}
		e.on[dev] = c.At
		e.Last = c.At
		e.PeakSNRDB = max(e.PeakSNRDB, c.SNRDB)
		return
	}
	if _, ok := e.on[dev]; !ok {
		return
	}
	delete(e.on, dev)
	e.PeakSNRDB = max(e.PeakSNRDB, c.SNRDB)
	e.Last = c.At
	if len(e.on) == 0 {
		e.lastOff = c.At
		e.onTotal += c.Dur
		e.runs++
	}
}

// Leave forgets dev's carriers in progress (it retuned or stopped): they end
// now for the count, without a duration.
func (b *Book) Leave(dev string, at time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, e := range b.ents {
		if _, ok := e.on[dev]; ok {
			delete(e.on, dev)
			if len(e.on) == 0 {
				e.lastOff = at
			}
		}
	}
}

// Dismiss hides hz from the suggestions until the receiver restarts (it is
// still counted). False when the book does not know it.
func (b *Book) Dismiss(hz int64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.ents[hz]
	if e == nil {
		return false
	}
	e.Dismissed = true
	return true
}

func (b *Book) evictLocked() {
	var old *entry
	for _, e := range b.ents {
		if len(e.on) == 0 && (old == nil || e.Last.Before(old.Last)) {
			old = e
		}
	}
	if old != nil {
		delete(b.ents, old.FreqHz)
	}
}

// Entries returns every frequency the book knows, the most heard today first.
func (b *Book) Entries(now time.Time) []Entry {
	b.mu.Lock()
	defer b.mu.Unlock()
	today := b.dayOf(now)
	out := make([]Entry, 0, len(b.ents))
	for _, e := range b.ents {
		x := e.Entry
		x.Devices = slices.Clone(e.Devices)
		if e.day != today {
			x.HitsToday = 0
		}
		x.OnNow = len(e.on) > 0
		x.onTotal, x.runs = e.onTotal, e.runs
		for _, since := range e.on { // a run still going counts with its length so far
			x.onTotal += now.Sub(since)
			x.runs++
			break
		}
		out = append(out, x)
	}
	slices.SortFunc(out, func(a, b Entry) int {
		if a.HitsToday != b.HitsToday {
			return b.HitsToday - a.HitsToday
		}
		switch {
		case a.FreqHz < b.FreqHz:
			return -1
		case a.FreqHz > b.FreqHz:
			return 1
		}
		return 0
	})
	return out
}

// Continuous reports whether the frequency carries a continuous signal (runs
// of continuousRun or more on average): a birdie or a broadcast, not traffic.
func (e Entry) Continuous() bool {
	return e.runs > 0 && e.onTotal/time.Duration(e.runs) >= continuousRun
}

// Suggest picks, from entries, the frequencies worth adding: heard at least
// minHits times today (0 = DefaultMinHits), not continuous, not dismissed, and
// farther than ExcludeHz from every configured frequency.
func Suggest(entries []Entry, configured []int64, minHits int) []Entry {
	if minHits <= 0 {
		minHits = DefaultMinHits
	}
	out := []Entry{}
	for _, e := range entries {
		if e.HitsToday < minHits || e.Dismissed || e.Continuous() {
			continue
		}
		near := false
		for _, f := range configured {
			if d := e.FreqHz - f; d > -ExcludeHz && d < ExcludeHz {
				near = true
				break
			}
		}
		if !near {
			out = append(out, e)
		}
	}
	return out
}
