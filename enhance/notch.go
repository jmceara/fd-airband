package enhance

import (
	"math"

	"git.jonis.com.br/jmaurin/fd-sdr/dsp/simd"
)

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
	notchPiece    = 256 // samples per NLMS pass (simd.NLMS16)
)

// Notch removes heterodyne whistles (offset carriers, birdies): an adaptive
// line enhancer predicts x[n] from x[n−D−k]; periodic components are
// predictable, voice and noise much less so (its pitch moves faster than the
// slow μ adapts), so the prediction error e = x − y is the signal without the
// whistle. In auto mode the output switches to e (10 ms cross-fade) only
// while the predicted share of the power stays above 0.5 for 150 ms, and back
// after 300 ms below 0.25 — voice passes untouched when no whistle is present.
type Notch struct {
	mode NotchMode
	w    [notchTaps]float32
	// line holds the last delay+notchTaps inputs, then the piece being
	// processed: the window of sample i of the piece is line[i:i+notchTaps]
	// (the notchTaps samples ending delay+1 samples before it).
	line    []float32
	y       []float32 // predictions of the piece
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
	n := &Notch{mode: mode, line: make([]float32, d+notchTaps+notchPiece),
		y: make([]float32, notchPiece), delay: d,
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
	clear(n.line)
	n.px, n.py, n.timer = 0, 0, 0
	n.active, n.mix = n.mode == NotchOn, 0
	if n.active {
		n.mix = 1
	}
}

// Process notches x in place. The adaptive filter runs as one vector pass
// per piece (simd.NLMS16: prediction, error, normalised step and update per
// sample); the decision and the cross-fade follow on its predictions.
func (n *Notch) Process(x []float32) {
	if n.mode == NotchOff {
		return
	}
	h := n.delay + notchTaps
	for len(x) > 0 {
		k := min(len(x), notchPiece)
		piece := x[:k]
		copy(n.line[h:], piece)
		// NLMS step normalised by the window energy plus L·x[n]²: a sample
		// far above its past (an AGC transient, a click) cannot blow the
		// weights up, while in steady state it only halves the step.
		simd.NLMS16(&n.w, n.line, piece, n.y, notchMu, notchEps)
		px, py, mix, timer, active := n.px, n.py, n.mix, n.timer, n.active
		for i, v := range piece {
			y := n.y[i]
			px += n.ra * (v*v - px)
			py += n.ra * (y*y - py)
			// Auto: the predicted share py/px engages above notchOnShare for
			// onHold samples and releases below notchOffShare for offHold
			// (compared without dividing; px ≤ 0 counts as share 0).
			if n.mode == NotchAuto {
				switch {
				case !active && px > 0 && py > notchOnShare*px:
					if timer++; timer >= n.onHold {
						active, timer = true, 0
					}
				case active && (px <= 0 || py < notchOffShare*px):
					if timer++; timer >= n.offHold {
						active, timer = false, 0
					}
				default:
					timer = 0
				}
			}
			if active {
				mix = min(mix+n.mixStep, 1)
			} else {
				mix = max(mix-n.mixStep, 0)
			}
			piece[i] = v - mix*y // v + mix·(e − v), e = v − y
		}
		n.px, n.py, n.mix, n.timer, n.active = px, py, mix, timer, active
		copy(n.line, n.line[k:k+h])
		x = x[k:]
	}
}
