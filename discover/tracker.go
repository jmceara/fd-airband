// Package discover finds active frequencies nobody configured: inside the
// windows a dongle already receives, it watches the channelizer's forward FFT
// (which exists anyway) on the 8.33 kHz airband raster, notices carriers that
// come and go, and counts them per day. A carrier heard again and again on a
// frequency without a channel becomes a suggestion ("118.875 MHz heard 12×
// today — add?").
//
// Tracker runs on one pipeline goroutine and allocates nothing per tick; Book
// is shared by every dongle (a mutex, touched only when a carrier starts or
// stops) and merges what several dongles see of the same frequency.
package discover

import (
	"math"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/freq"
)

// RasterHz is the airband channel raster: 25 kHz split in three (8.33 kHz
// channels); every 25 kHz channel is on it too.
const RasterHz = 25_000.0 / 3

// Tracker defaults (Config fields left at zero).
const (
	DefaultThresholdDB = 10.0                   // above the window's floor
	DefaultHysteresDB  = 3.0                    // a carrier ends below threshold − this
	DefaultMinOn       = 300 * time.Millisecond // shorter blips are not counted
	DefaultHalfBandHz  = 1000.0                 // carrier power is summed over ±this
	DefaultEdge        = 0.8                    // share of the span used (the tuner filter rolls off at the edges)
	DefaultDCGuardHz   = 10_000.0               // the DC line and its neighbourhood are never a candidate
)

// Config tunes a Tracker.
type Config struct {
	ThresholdDB float64
	HysteresDB  float64
	MinOn       time.Duration
	HalfBandHz  float64
	Edge        float64
	DCGuardHz   float64
}

func (c Config) withDefaults() Config {
	if c.ThresholdDB <= 0 {
		c.ThresholdDB = DefaultThresholdDB
	}
	if c.HysteresDB <= 0 {
		c.HysteresDB = DefaultHysteresDB
	}
	if c.MinOn <= 0 {
		c.MinOn = DefaultMinOn
	}
	if c.HalfBandHz <= 0 {
		c.HalfBandHz = DefaultHalfBandHz
	}
	if c.Edge <= 0 || c.Edge > 1 {
		c.Edge = DefaultEdge
	}
	if c.DCGuardHz <= 0 {
		c.DCGuardHz = DefaultDCGuardHz
	}
	return c
}

// Change is a carrier that started (On, after MinOn) or ended on a candidate
// frequency.
type Change struct {
	FreqHz int64
	On     bool
	At     time.Time     // when it started (On) or ended
	SNRDB  float64       // On: above the window floor; off: the peak of the run
	Dur    time.Duration // off: how long it was on
}

type cand struct {
	hz      int64
	k0, nb  int // first FFT bin and bin count (contiguous: a band never crosses DC or Nyquist)
	on      bool
	counted bool // its On was reported
	since   time.Time
	peak    float64
}

// Tracker detects carriers on the raster frequencies of one tuned window.
// One goroutine only.
type Tracker struct {
	cfg     Config
	centre  int64
	rate    float64
	n       int
	cands   []cand
	pw      []float64
	scratch []float64
	floor   float64 // mean power per bin of the window's quiet candidates (FFT units)
	changes []Change
}

// NewTracker returns a tracker with cfg (zero fields take the defaults).
func NewTracker(cfg Config) *Tracker { return &Tracker{cfg: cfg.withDefaults()} }

// SetMinOn changes how long a carrier must stay on to be counted (0 or less: DefaultMinOn). It applies to carriers
// that are not counted yet, so a raise takes effect at once.
func (t *Tracker) SetMinOn(d time.Duration) {
	if d <= 0 {
		d = DefaultMinOn
	}
	t.cfg.MinOn = d
}

// Reset places the tracker on a window: centre frequency, sample rate and FFT
// size. Carriers in progress are forgotten (the caller tells the Book with
// Leave). It allocates only when the window has more candidates than any
// window before.
func (t *Tracker) Reset(centre int64, rate float64, n int) {
	t.centre, t.rate, t.n, t.floor = centre, rate, n, 0
	t.cands = t.cands[:0]
	if rate <= 0 || n <= 0 {
		return
	}
	binHz := rate / float64(n)
	half := rate / 2 * t.cfg.Edge
	h := max(1, int(math.Round(t.cfg.HalfBandHz/binHz)))
	lo := float64(centre) - half
	first := int64(math.Ceil(lo / RasterHz))
	for m := first; ; m++ {
		hz := int64(math.Round(float64(m) * RasterHz))
		off := float64(hz - centre)
		if off > half {
			break
		}
		if math.Abs(off) < t.cfg.DCGuardHz || !freq.InAirband(hz) {
			continue
		}
		k := int(math.Round(off / binHz))
		if k < 0 {
			k += n
		}
		t.cands = append(t.cands, cand{hz: hz, k0: k - h, nb: 2*h + 1})
	}
	if cap(t.pw) < len(t.cands) {
		t.pw = make([]float64, len(t.cands))
		t.scratch = make([]float64, len(t.cands))
	}
}

// Candidates is the number of raster frequencies watched in the window.
func (t *Tracker) Candidates() int { return len(t.cands) }

// Bands calls fn with the first bin and the bin count of every candidate:
// the only bins Tick reads (a caller may fill just these).
func (t *Tracker) Bands(fn func(k0, nb int)) {
	for _, c := range t.cands {
		fn(c.k0, c.nb)
	}
}

// Tick reads one forward FFT of the window (unnormalised, DC at index 0, the
// size given to Reset) taken at `at` and returns the carriers that started or
// ended (valid until the next Tick).
func (t *Tracker) Tick(bins []complex64, at time.Time) []Change {
	t.changes = t.changes[:0]
	if len(t.cands) == 0 || len(bins) != t.n {
		return t.changes
	}
	pw := t.pw[:len(t.cands)]
	for i := range t.cands {
		c := &t.cands[i]
		var s float64
		for _, x := range bins[c.k0 : c.k0+c.nb] {
			re, im := float64(real(x)), float64(imag(x))
			s += re*re + im*im
		}
		pw[i] = s / float64(c.nb)
	}
	// The floor is the median candidate: most raster frequencies are quiet at any moment.
	sc := t.scratch[:len(pw)]
	copy(sc, pw)
	t.floor = max(median(sc), 1e-30)
	on, off := t.cfg.ThresholdDB, t.cfg.ThresholdDB-t.cfg.HysteresDB
	for i := range t.cands {
		c := &t.cands[i]
		snr := 10 * math.Log10(max(pw[i], 1e-30)/t.floor)
		switch {
		case !c.on && snr >= on:
			c.on, c.counted, c.since, c.peak = true, false, at, snr
		case c.on && snr < off:
			if c.counted {
				t.changes = append(t.changes, Change{FreqHz: c.hz, At: at, SNRDB: c.peak, Dur: at.Sub(c.since)})
			}
			c.on, c.counted = false, false
		case c.on:
			c.peak = max(c.peak, snr)
		}
		if c.on && !c.counted && at.Sub(c.since) >= t.cfg.MinOn {
			c.counted = true
			t.changes = append(t.changes, Change{FreqHz: c.hz, On: true, At: c.since, SNRDB: c.peak})
		}
	}
	return t.changes
}

// FloorDBFS is the window's noise floor from the last Tick, per FFT bin, in dB
// relative to a full-scale sine (FFT power N²); NaN before the first Tick.
func (t *Tracker) FloorDBFS() float64 {
	if t.floor == 0 || t.n == 0 {
		return math.NaN()
	}
	return 10 * math.Log10(t.floor/(float64(t.n)*float64(t.n)))
}

// median returns the median of v, reordering it (quickselect, no allocation).
func median(v []float64) float64 {
	k := len(v) / 2
	lo, hi := 0, len(v)-1
	for lo < hi {
		p := v[(lo+hi)/2]
		i, j := lo, hi
		for i <= j {
			for v[i] < p {
				i++
			}
			for v[j] > p {
				j--
			}
			if i <= j {
				v[i], v[j] = v[j], v[i]
				i++
				j--
			}
		}
		switch {
		case k <= j:
			hi = j
		case k >= i:
			lo = i
		default:
			return v[k]
		}
	}
	return v[k]
}
