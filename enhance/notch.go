package enhance

import "math"

// NotchMode selects the adaptive notch behaviour (airband.json "notch").
type NotchMode uint8

const (
	// NotchAuto engages the notch only while a steady whistle dominates.
	NotchAuto NotchMode = iota
	// NotchOff bypasses it (no cost).
	NotchOff
	// NotchOn always outputs the notched signal.
	NotchOn
)

// ParseNotch maps "auto" (or ""), "off", "on".
func ParseNotch(s string) (NotchMode, bool) {
	switch s {
	case "", "auto":
		return NotchAuto, true
	case "off":
		return NotchOff, true
	case "on":
		return NotchOn, true
	}
	return 0, false
}

// Notch parameters: adaptive line enhancer of 16 taps behind a 1.5 ms
// decorrelation delay, normalised LMS with μ = 0.004 (B. Widrow, S. D.
// Stearns, Adaptive Signal Processing, 1985, ch. 12).
const (
	notchTaps     = 16
	notchDelayS   = 0.0015
	notchMu       = 0.004
	notchEps      = 1e-9
	notchRatioTau = 0.1  // s, smoothing of the predicted share
	notchOnShare  = 0.5  // predicted share that engages (auto)
	notchOffShare = 0.25 // predicted share that releases (auto)
	notchOnHold   = 0.15 // s above notchOnShare before engaging
	notchOffHold  = 0.3  // s below notchOffShare before releasing
	notchFadeS    = 0.01
)

// Notch removes heterodyne whistles (offset carriers, birdies): an adaptive
// line enhancer predicts x[n] from x[n−D−k]; periodic components are
// predictable, voice and noise much less so (its pitch moves faster than the
// slow μ adapts), so the prediction error e = x − y is the signal without the
// whistle. In auto mode the output switches to e (10 ms cross-fade) only
// while the predicted share of the power stays above 0.5 for 150 ms, and back
// after 300 ms below 0.25 — voice passes untouched when no whistle is present.
type Notch struct {
	mode    NotchMode
	w       [notchTaps]float32
	hist    []float32 // ring of past inputs (delay + taps), stored twice
	pos     int
	delay   int
	px, py  float32 // smoothed input / prediction power
	ra      float32
	active  bool
	timer   int
	onHold  int
	offHold int
	mix     float32
	mixStep float32
}

// NewNotch returns a notch at rate samples/s.
func NewNotch(rate float64, mode NotchMode) (*Notch, error) {
	if !(rate >= 4000) || math.IsInf(rate, 0) || mode > NotchOn {
		return nil, ErrInvalidParameter
	}
	d := int(math.Round(notchDelayS * rate))
	n := &Notch{mode: mode, hist: make([]float32, 2*(d+notchTaps)), delay: d,
		ra:      float32(1 - math.Exp(-1/(notchRatioTau*rate))),
		onHold:  int(notchOnHold * rate),
		offHold: int(notchOffHold * rate),
		mixStep: float32(1 / (notchFadeS * rate))}
	if mode == NotchOn {
		n.active, n.mix = true, 1
	}
	return n, nil
}

// Share returns the smoothed predicted share of the power.
func (n *Notch) Share() float32 {
	if n.px == 0 {
		return 0
	}
	return n.py / n.px
}

// Active reports whether the notch is currently applied.
func (n *Notch) Active() bool { return n.active }

// Reset clears the filter and the decision.
func (n *Notch) Reset() {
	n.w = [notchTaps]float32{}
	clear(n.hist)
	n.pos, n.px, n.py, n.timer = 0, 0, 0, 0
	n.active, n.mix = n.mode == NotchOn, 0
	if n.active {
		n.mix = 1
	}
}

// Process notches x in place.
func (n *Notch) Process(x []float32) {
	if n.mode == NotchOff {
		return
	}
	h := n.hist
	size := len(h) / 2
	w := &n.w
	// Recompute the window energy once per call so float32 drift of the
	// running sum cannot build up.
	var energy float32
	for _, v := range h[n.pos : n.pos+notchTaps] {
		energy += v * v
	}
	for i, v := range x {
		// hist is stored twice (h[k] = h[k+size]) so the window — the
		// notchTaps samples ending `delay` samples ago, oldest at pos — is
		// one contiguous slice.
		pos := n.pos
		win := h[pos : pos+notchTaps : pos+notchTaps]
		var y float32
		for k, u := range win {
			y += w[k] * u
		}
		e := v - y
		// NLMS step, normalised by the window energy plus L·x[n]²: a sample
		// far above its past (an AGC transient, a click) cannot blow the
		// weights up, while in steady state it only halves the step.
		g := notchMu * e / (energy + notchTaps*v*v + notchEps)
		for k, u := range win {
			w[k] += g * u
		}
		n.px += n.ra * (v*v - n.px)
		n.py += n.ra * (y*y - n.py)
		n.decide()
		x[i] = v + n.mix*(e-v)
		// Slide: the oldest leaves the window, x[n−delay] enters it, x[n]
		// overwrites the oldest slot (both copies).
		old, in := win[0], h[pos+notchTaps]
		energy += in*in - old*old
		if energy < 0 {
			energy = 0
		}
		h[pos], h[pos+size] = v, v
		if pos++; pos == size {
			pos = 0
		}
		n.pos = pos
	}
}

func (n *Notch) decide() {
	if n.mode == NotchAuto {
		share := float32(0)
		if n.px > 0 {
			share = n.py / n.px
		}
		switch {
		case !n.active && share > notchOnShare:
			if n.timer++; n.timer >= n.onHold {
				n.active, n.timer = true, 0
			}
		case n.active && share < notchOffShare:
			if n.timer++; n.timer >= n.offHold {
				n.active, n.timer = false, 0
			}
		default:
			n.timer = 0
		}
	}
	if n.active {
		n.mix = min(n.mix+n.mixStep, 1)
	} else {
		n.mix = max(n.mix-n.mixStep, 0)
	}
}
