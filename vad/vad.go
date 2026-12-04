// Package vad decides whether a transmission carried a voice, from the audio
// at the end of the voice chain. An opening with nothing to hear — an empty
// carrier, a burst of noise that got past the squelch, a steady tone — is not
// worth a recording.
//
// The cue is the syllable rhythm. Speech comes and goes several times a
// second: each 20 ms frame's level is compared with a short running mean of
// the levels before it (about 160 ms), and a voice makes many frames jump far
// from it (syllable onsets, the gaps between words). Noise, a demodulated
// empty carrier and a tone keep a steady level whatever the audio AGC does to
// it, and the slow gain moves of the AGC are followed by the running mean. The
// detector also wants audible audio: a carrier with a clean, silent audio is no
// voice either. Frames the squelch gate shut (exact silence) are skipped.
//
// It costs one multiply-add per sample and allocates nothing.
package vad

import "math"

// Decision constants.
const (
	FrameS     = 0.020 // analysis frame
	skipFrames = 5     // the first 100 ms of an opening: the gate ramps and the AGC attacks
	meanFrames = 8     // running mean of the frame levels (~160 ms)
	jumpDB     = 6.0   // a frame this far from the running mean counts as a jump
	floorDB    = -80.0 // levels are clamped here (a pause after the noise reducer)
	gatedDB    = -110.0
	audibleDB  = -50.0 // a voice after the audio AGC sits around −20 dBFS
	minFrames  = 10    // 200 ms of open audio to judge; less is kept (undecided)
	minAudible = 10
	minJumps   = 5
	jumpShare  = 0.08 // jumps per judged frame
	// An opening with less than shortOpen of audio (1.5 s) has few frames, and a short call is mostly speech, so it
	// must show a stronger rhythm than a long one: the end-of-exchange noise that closes a conversation jumps in 7-26 %
	// of its frames, short real speech in 35-70 %.
	DefaultShortOpenMs = 1500 // the default length under which an opening counts as short (SetShortOpen)
	shortJumpShare     = 0.20
)

// Detector judges one transmission at a time. One goroutine only.
type Detector struct {
	frame   int
	acc     float64
	k       int
	active  bool
	skip    int
	mean    float64
	init    bool
	n       int // frames judged
	loud    int // frames above audibleDB
	jumps   int
	open    int // frames with the gate open (what was heard), the opening's audio time
	minOpen int // frames an opening must have open to be a voice (0: no minimum)
	// shortOpen is the frames under which an opening is short and needs the stronger rhythm (0: the rule is off).
	shortOpen int
}

// New returns a detector for audio at rate samples/s.
func New(rate int) *Detector {
	d := &Detector{frame: max(1, int(math.Round(float64(rate)*FrameS)))}
	d.SetShortOpen(DefaultShortOpenMs)
	return d
}

// SetMinAudio sets the least audio an opening must carry to count as a voice (0: no minimum). The time counted is the
// audio the gate let through, the squelch hang included. It applies from the next Start.
func (d *Detector) SetMinAudio(ms int) {
	d.minOpen = 0
	if ms > 0 {
		d.minOpen = int(math.Ceil(float64(ms) / (FrameS * 1000)))
	}
}

// SetShortOpen sets how much audio, in ms, an opening needs to be judged by the ordinary rhythm rule: a shorter one must
// show a stronger rhythm (at least 20 % of its frames jumping). 0 turns the stronger rule off. It applies from the next Start.
func (d *Detector) SetShortOpen(ms int) {
	d.shortOpen = 0
	if ms > 0 {
		d.shortOpen = int(math.Ceil(float64(ms) / (FrameS * 1000)))
	}
}

// Start begins a transmission (the squelch opened).
func (d *Detector) Start() {
	*d = Detector{frame: d.frame, active: true, skip: skipFrames, minOpen: d.minOpen, shortOpen: d.shortOpen}
}

// Counts returns what the current (or last) transmission measured: frames with the gate open, frames judged, frames
// audible and frames that jumped. For measurement tools and tests.
func (d *Detector) Counts() (open, judged, audible, jumps int) { return d.open, d.n, d.loud, d.jumps }

// Active reports whether a transmission is being judged.
func (d *Detector) Active() bool { return d.active }

// Feed takes the transmission's audio (ignored while not Active).
func (d *Detector) Feed(x []float32) {
	if !d.active {
		return
	}
	for _, v := range x {
		d.acc += float64(v) * float64(v)
		if d.k++; d.k == d.frame {
			d.endFrame(d.acc / float64(d.frame))
			d.acc, d.k = 0, 0
		}
	}
}

func (d *Detector) endFrame(p float64) {
	db := 10 * math.Log10(p+1e-14)
	if db < gatedDB {
		return // the gate is shut: not part of what was heard
	}
	d.open++
	if d.skip > 0 {
		d.skip--
		return
	}
	db = max(db, floorDB)
	if !d.init {
		d.mean, d.init = db, true
	}
	if math.Abs(db-d.mean) >= jumpDB {
		d.jumps++
	}
	d.mean += (db - d.mean) / meanFrames
	d.n++
	if db >= audibleDB {
		d.loud++
	}
}

// Stop ends the transmission and returns whether it carried a voice. A
// transmission too short to judge (under ~300 ms of open audio) is given the
// benefit of the doubt.
func (d *Detector) Stop() bool {
	if !d.active {
		return true
	}
	d.active = false
	if d.open < d.minOpen {
		return false // too little audio to be a voice, whatever it sounded like
	}
	if d.n < minFrames {
		return true
	}
	if d.open < d.shortOpen && d.jumps < int(math.Ceil(shortJumpShare*float64(d.n))) {
		return false
	}
	return Voice(d.n, d.loud, d.jumps)
}

// Voice is the decision from the counts of a transmission: frames judged,
// frames audible, frames that jumped.
func Voice(frames, audible, jumps int) bool {
	return audible >= minAudible && jumps >= max(minJumps, int(math.Ceil(jumpShare*float64(frames))))
}
