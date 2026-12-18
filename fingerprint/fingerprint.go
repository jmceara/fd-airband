// Package fingerprint recognises the same automatic bulletin (ATIS, VOLMET) heard twice. A bulletin repeats
// word for word, so the energy of the voice in a few frequency bands, frame by frame, repeats too, whatever the noise
// of that reception. The fingerprint keeps one byte per 125 ms frame (which of four bands are active and which strong) and two fingerprints match when their frames agree overall and nowhere stay apart for long: a
// bulletin with a new information letter differs for a second, and that second is what keeps it from matching.
package fingerprint

import (
	"math"
	"sort"
)

// Tuning.
const (
	frameSec    = 0.125
	bands       = 4
	minFrames   = 48 // 6 s: shorter transmissions are not bulletins
	maxFrames   = 4800
	lengthSlack = 0.10 // the lengths of a repeat differ by at most 10 %
	maxShift    = 6    // frames of misalignment tried (the squelch opens a little earlier or later)
	minAgree    = 0.88 // share of equal bits over the whole bulletin
	gapFrames   = 8    // one second
	gapAgree    = 0.60 // no second of the bulletin may agree less than this
	energyFloor = 1e-9
	voicedNat   = 9 * math.Ln10 / 10 // 9 dB in natural-log units of power
	voicedBit   = 0x80
)

// bandEdges are the lower and upper edge of each band, in Hz (the voice band of an AM radio).
var bandEdges = [bands][2]float64{{300, 800}, {800, 1500}, {1500, 2400}, {2400, 3400}}

// biquad is a band-pass filter (constant 0 dB peak gain, RBJ cookbook).
type biquad struct{ b0, b2, a1, a2, z1, z2 float64 }

func newBandPass(rate int, lo, hi float64) biquad {
	f0 := math.Sqrt(lo * hi)
	q := f0 / (hi - lo)
	w := 2 * math.Pi * f0 / float64(rate)
	alpha := math.Sin(w) / (2 * q)
	a0 := 1 + alpha
	return biquad{b0: alpha / a0, b2: -alpha / a0, a1: -2 * math.Cos(w) / a0, a2: (1 - alpha) / a0}
}

func (f *biquad) step(x float64) float64 {
	y := f.b0*x + f.z1
	f.z1 = f.z2 - f.a1*y
	f.z2 = f.b2*x - f.a2*y
	return y
}

// FP is the fingerprint of one transmission: a byte of eight bits per frame.
type FP []byte

// Builder accumulates a fingerprint as the audio of a transmission arrives. The zero value is not usable: use NewBuilder.
type Builder struct {
	rate    int
	frameN  int
	n       int // samples in the current frame
	filt    [bands][2]biquad
	sum     [bands]float64
	energy  [][bands]float64 // log power per frame
	tooLong bool
}

// NewBuilder returns a builder for audio at rate (Hz).
func NewBuilder(rate int) *Builder {
	b := &Builder{rate: rate, frameN: int(float64(rate) * frameSec)}
	for i, e := range bandEdges {
		hi := math.Min(e[1], 0.45*float64(rate))
		if hi <= e[0] {
			continue // the rate is too low for this band: it stays silent
		}
		b.filt[i][0] = newBandPass(rate, e[0], hi)
		b.filt[i][1] = b.filt[i][0]
	}
	return b
}

// Feed adds samples (±1 full scale).
func (b *Builder) Feed(s []float32) {
	if b.frameN <= 0 || b.tooLong {
		return
	}
	for _, x := range s {
		v := float64(x)
		for i := range b.filt {
			y := b.filt[i][1].step(b.filt[i][0].step(v))
			b.sum[i] += y * y
		}
		b.n++
		if b.n == b.frameN {
			b.endFrame()
		}
	}
}

func (b *Builder) endFrame() {
	if len(b.energy) >= maxFrames {
		b.tooLong = true
		return
	}
	var e [bands]float64
	for i := range b.sum {
		e[i] = math.Log(b.sum[i]/float64(b.frameN) + energyFloor)
		b.sum[i] = 0
	}
	b.energy = append(b.energy, e)
	b.n = 0
}

// Finish returns the fingerprint, or nil when the transmission is too short (or too long) to be a bulletin.
func (b *Builder) Finish() FP {
	n := len(b.energy)
	if b.tooLong || n < minFrames {
		return nil
	}
	// A frame is voiced when its strongest band is 9 dB above the quiet level of the transmission (10th percentile of
	// the strongest band, the pauses and the noise). Only the voiced frames carry information.
	top := make([]float64, n)
	for t := range b.energy {
		top[t] = math.Max(math.Max(b.energy[t][0], b.energy[t][1]), math.Max(b.energy[t][2], b.energy[t][3]))
	}
	sorted := append([]float64(nil), top...)
	sort.Float64s(sorted)
	gate := sorted[n/10] + voicedNat
	fp := make(FP, n)
	for t := range b.energy {
		first, second := 0, -1
		for i := 1; i < bands; i++ {
			if b.energy[t][i] > b.energy[t][first] {
				first = i
			}
		}
		for i := 0; i < bands; i++ {
			if i != first && (second < 0 || b.energy[t][i] > b.energy[t][second]) {
				second = i
			}
		}
		bits := byte(first) | byte(second)<<2
		if top[t] > gate {
			bits |= voicedBit
		}
		fp[t] = bits
	}
	return fp
}

// Match reports whether a and b are the same bulletin.
func Match(a, b FP) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	la, lb := float64(len(a)), float64(len(b))
	if math.Abs(la-lb)/math.Max(la, lb) > lengthSlack {
		return false
	}
	for shift := -maxShift; shift <= maxShift; shift++ {
		if matchAt(a, b, shift) {
			return true
		}
	}
	return false
}

// score compares a[i] with b[i+shift] over the frames both have, giving the share of equal bits overall and the worst
// share over any window of gapFrames frames. A frame may agree with a neighbour of its partner (±1): the two receptions
// cut the frames at different instants.
func score(a, b FP, shift int) (overall, worst float64, ok bool) {
	lo, hi := 0, len(a)
	if shift < 0 {
		lo = -shift
	}
	if hi > len(b)-shift {
		hi = len(b) - shift
	}
	if hi-lo < minFrames/2 {
		return 0, 0, false
	}
	// Only frames voiced in at least one of the two count; a frame agrees when both are voiced with the same strongest
	// band (or the two strongest swapped).
	type pair struct{ ok, n int }
	win := make([]pair, 0, hi-lo)
	var tOK, tN int
	for i := lo; i < hi; i++ {
		// For each frame: agree if any neighbour (±1) of its partner agrees; else no information if one of them is silent in
		// both; else a mismatch.
		const (
			mismatch = iota
			skip
			agreed
		)
		verdict := -1
		for d := -1; d <= 1; d++ {
			j := i + shift + d
			if j < 0 || j >= len(b) {
				continue
			}
			x, y := a[i], b[j]
			v := mismatch
			switch {
			case x&voicedBit == 0 && y&voicedBit == 0:
				v = skip
			case x&voicedBit != 0 && y&voicedBit != 0:
				x1, x2, y1, y2 := x&3, x>>2&3, y&3, y>>2&3
				if x1 == y1 || (x1 == y2 && x2 == y1) {
					v = agreed
				}
			}
			verdict = max(verdict, v)
		}
		var bp pair
		switch verdict {
		case agreed:
			bp = pair{1, 1}
		case mismatch:
			bp = pair{0, 1}
		}
		tOK, tN = tOK+bp.ok, tN+bp.n
		win = append(win, bp)
	}
	ratio := func(ok, n int) float64 {
		if n == 0 {
			return 1
		}
		return float64(ok) / float64(n)
	}
	overall = ratio(tOK, tN)
	worst = 1
	var wOK, wN int
	for i, v := range win {
		wOK, wN = wOK+v.ok, wN+v.n
		if i >= gapFrames {
			wOK, wN = wOK-win[i-gapFrames].ok, wN-win[i-gapFrames].n
		}
		if i >= gapFrames-1 && wN >= 3 {
			worst = math.Min(worst, ratio(wOK, wN))
		}
	}
	return overall, worst, true
}

// matchAt: the whole bulletin agrees, and no second of it disagrees (a word that changed is the difference between two bulletins).
func matchAt(a, b FP, shift int) bool {
	overall, worst, ok := score(a, b, shift)
	return ok && overall >= minAgree && worst >= gapAgree
}

func bitsSet(x byte) int {
	n := 0
	for ; x != 0; x &= x - 1 {
		n++
	}
	return n
}

// Memory remembers the latest fingerprints of one source, bounded, to tell a repeat from a new bulletin.
type Memory struct {
	max   int
	items []Item
}

// Item is a remembered bulletin and what the caller wants back when it repeats.
type Item struct {
	FP  FP
	Ref any
}

// NewMemory returns a memory of at most max bulletins.
func NewMemory(max int) *Memory { return &Memory{max: max} }

// Check looks fp up: it returns the Ref of the bulletin it repeats (the oldest remembered one that matches), or remembers
// fp with ref and returns false. A nil fp is never remembered.
func (m *Memory) Check(fp FP, ref any) (orig any, repeat bool) {
	if fp == nil {
		return nil, false
	}
	for _, it := range m.items {
		if Match(it.FP, fp) {
			return it.Ref, true
		}
	}
	m.items = append(m.items, Item{fp, ref})
	if len(m.items) > m.max {
		m.items = m.items[len(m.items)-m.max:]
	}
	return nil, false
}
