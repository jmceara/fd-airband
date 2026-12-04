// Package squelch decides when a channel carries a transmission:
// modes auto / snr / level / off, hysteresis, open delay, hang, minimum
// transmission length, automatic threshold tuning, a 10 s "learn" of a quiet
// channel, stuck-carrier protection, and the noise floor it all rests on
// (minimum statistics combined with the channelizer's neighbouring bins, with
// birdies masked out).
//
// The noise floor never learns from a transmission: it is frozen while the
// squelch is open (hang included) and, while closed, rises at most
// noiseRiseDBPerS after riseHold has passed since the last close (it falls
// at once). Without that limit a long or weak
// transmission that dipped below the close threshold for one hang was taken
// as the new floor within the 3 s minimum-statistics window, and the channel
// stayed shut for the rest of it ("audio cutting"). For the first
// settleFor after New/Reset the squelch only measures, so a channel that just
// started does not open on the filters' warm-up.
//
// The squelch measures IQ in fixed 2 ms blocks counted from the start of the
// stream, so its decisions do not depend on how the samples are split into
// calls. The decision power is the mean of the last decideBlocks blocks
// (10 ms): one 2 ms block can fall in the trough of a deeply modulated,
// low-pitched voice (AM at 100 % on a 150 Hz fundamental), which used to
// shut the gate on every syllable of a weak transmission. It writes a
// per-sample audio gate (0..1, ramped over one block); the gate follows the
// carrier closely (it shuts ~12 ms after the carrier drops)
// while the transmission state keeps the hang time, so recordings stay in one
// piece and the hang carries no noise burst.
package squelch

import (
	"errors"
	"math"
	"time"
)

// ErrInvalidParameter is returned by New given a value outside its range.
var ErrInvalidParameter = errors.New("squelch: invalid parameter")

// Mode selects the squelch strategy.
type Mode uint8

const (
	// Auto opens on SNR with a threshold tuned from the observed noise.
	Auto Mode = iota
	// SNR opens on a fixed SNR threshold.
	SNR
	// Level opens on a fixed channel power in dBFS.
	Level
	// Off is always open.
	Off
)

var modeNames = [...]string{"auto", "snr", "level", "off"}

// String returns the airband.json name of the mode.
func (m Mode) String() string {
	if int(m) < len(modeNames) {
		return modeNames[m]
	}
	return "invalid"
}

// ParseMode maps an airband.json name ("" = auto) to a Mode.
func ParseMode(s string) (Mode, bool) {
	if s == "" {
		return Auto, true
	}
	for i, n := range modeNames {
		if n == s {
			return Mode(i), true
		}
	}
	return 0, false
}

// Defaults.
const (
	DefaultSNROpenDB    = 9
	DefaultLevelDB      = -60
	DefaultHysteresisDB = 3
	DefaultOpenDelay    = 20 * time.Millisecond
	// DefaultHang bridges the carrier gaps of a keyed relay (measured on real hardware,
	// a 35 dB carrier dropping to the noise for 0.5–0.9 s mid-message
	// split it in pieces and the 20 ms open delay clipped each re-key). The
	// gate still shuts ~12 ms after the carrier, so a long hang passes no noise.
	DefaultHang       = time.Second
	DefaultMinTx      = 300 * time.Millisecond
	DefaultStuckAfter = 120 * time.Second
	DefaultTuneEvery  = 60 * time.Second
	DefaultLearnFor   = 10 * time.Second

	blockDur     = 2 * time.Millisecond
	fastTauS     = 0.005 // power smoothing for the decision
	noiseTauS    = 0.020 // power smoothing feeding minimum statistics
	noiseWindowS = 3     // minimum-statistics window
	noiseSubs    = 10
	gateHold     = 2 * time.Millisecond // after decideBlocks: the window already bridges troughs
	decideBlocks = 5                    // decision power = mean of this many blocks (10 ms)
	stuckStep    = 10 * time.Second
	stuckStepDB  = 3
	stuckMaxDB   = 45
	stuckRelease = 60 * time.Second
	tuneMarginDB = 3
	tuneMinDB    = 6
	tuneMaxDB    = 20
	tuneQuantile = 0.9999
	learnMargin  = 3
	learnQuant   = 0.999
	floorDB      = -150

	noiseRiseDBPerS = 0.5                    // fastest rise of the floor while closed
	riseHold        = 2 * time.Second        // no rise at all this long after a close
	settleFor       = 500 * time.Millisecond // measure only, never open, after New/Reset
)

// Config configures a Squelch. Zero durations and thresholds take the defaults.
type Config struct {
	Rate         float64 // channel rate, samples/s
	Mode         Mode
	SNROpenDB    float64 // initial (auto) or fixed (snr) open threshold
	LevelDB      float64 // level-mode threshold, dBFS (0 = DefaultLevelDB)
	HysteresisDB float64
	OpenDelay    time.Duration
	Hang         time.Duration
	MinTx        time.Duration
	StuckAfter   time.Duration // negative disables stuck-carrier protection
	TuneEvery    time.Duration // auto mode: observation per threshold update
}

func (c *Config) defaults() {
	if c.SNROpenDB == 0 {
		c.SNROpenDB = DefaultSNROpenDB
	}
	if c.LevelDB == 0 {
		c.LevelDB = DefaultLevelDB
	}
	if c.HysteresisDB == 0 {
		c.HysteresisDB = DefaultHysteresisDB
	}
	if c.OpenDelay == 0 {
		c.OpenDelay = DefaultOpenDelay
	}
	if c.Hang == 0 {
		c.Hang = DefaultHang
	}
	if c.MinTx == 0 {
		c.MinTx = DefaultMinTx
	}
	if c.StuckAfter == 0 {
		c.StuckAfter = DefaultStuckAfter
	}
	if c.TuneEvery == 0 {
		c.TuneEvery = DefaultTuneEvery
	}
}

// EventKind classifies an Event.
type EventKind uint8

const (
	// EventOpen: a transmission started.
	EventOpen EventKind = iota + 1
	// EventClose: a transmission ended (Duration, Short set).
	EventClose
	// EventStuckRaised: the carrier stayed open too long; ValueDB is the new offset.
	EventStuckRaised
	// EventStuckCleared: the stuck offset went back to 0.
	EventStuckCleared
	// EventTuned: auto mode moved its threshold to ValueDB.
	EventTuned
	// EventLearned: a learn finished with threshold ValueDB.
	EventLearned
)

// Event is something the engine logs or shows.
type Event struct {
	Kind     EventKind
	At       time.Duration // stream time of the block that caused it
	Duration time.Duration // EventClose: transmission length (without hang)
	Short    bool          // EventClose: shorter than MinTx (not worth recording)
	ValueDB  float64
}

const eventCap = 32

// pendingCap bounds the blocks held back from auto-tuning (DefaultOpenDelay
// is 10 blocks).
const pendingCap = 32

// Squelch is one channel's squelch. Not safe for concurrent use.
type Squelch struct {
	cfg      Config
	blockLen int
	fastA    float32
	noiseA   float32
	rampStep float32

	// block accumulation
	acc    float32
	accN   int
	blocks int64
	win    [decideBlocks]float32 // last block powers (decision window)
	winSum float32
	winN   int

	fast, slow float32 // smoothed powers
	noise      *MinStats
	spectral   float32
	floor      float32 // noise floor in use: rate-limited rise, frozen while open
	riseK      float32 // per-block rise factor of floor

	open        bool // transmission state (with hang)
	carrier     bool // metric above the close threshold
	above       time.Duration
	hangLeft    time.Duration
	gateLeft    time.Duration
	openedAt    time.Duration
	lastCarrier time.Duration
	gate        float32
	shut        bool // the last Process wrote zeros only (Shut)
	target      float32

	baseDB   float64 // open threshold before the stuck offset
	gainDB   float64 // receiver gain moved since New (ShiftGain); kept across Reset
	stuckDB  float64
	stuckAt  time.Duration // when the next stuck step is due
	closedAt time.Duration
	tune     histogram
	tuneFor  time.Duration
	tuned    bool // auto threshold anchored by Learn

	learnLeft time.Duration
	learnHist histogram

	snrDB float64
	// levelP is the channel power behind LevelDBFS, converted to dB only
	// when read (one logarithm per block less in SNR and Auto modes).
	levelP   float32
	pending  [pendingCap]float64 // auto-tune blocks awaiting the open delay
	nPending int
	events   [eventCap]Event
	nEvents  int
}

// New returns a squelch for cfg.
func New(cfg Config) (*Squelch, error) {
	cfg.defaults()
	if !(cfg.Rate >= 1000) || math.IsInf(cfg.Rate, 0) || cfg.Mode > Off || !(cfg.HysteresisDB >= 0) ||
		cfg.OpenDelay < 0 || cfg.Hang < 0 || cfg.MinTx < 0 || cfg.TuneEvery < time.Second {
		return nil, ErrInvalidParameter
	}
	bl := int(math.Round(cfg.Rate * blockDur.Seconds()))
	perSec := 1 / blockDur.Seconds()
	s := &Squelch{
		cfg:      cfg,
		blockLen: bl,
		fastA:    float32(1 - math.Exp(-blockDur.Seconds()/fastTauS)),
		noiseA:   float32(1 - math.Exp(-blockDur.Seconds()/noiseTauS)),
		rampStep: 1 / float32(bl),
		noise:    NewMinStats(int(noiseWindowS*perSec), noiseSubs),
		riseK:    float32(math.Pow(10, noiseRiseDBPerS*blockDur.Seconds()/10)),
		baseDB:   cfg.SNROpenDB,
		snrDB:    floorDB,
	}
	if cfg.Mode == Level {
		s.baseDB = cfg.LevelDB
	}
	if cfg.Mode == Off {
		s.open, s.gate, s.target = true, 1, 1
	}
	return s, nil
}

// Reset returns the squelch to its state after New (noise, thresholds,
// timers, stuck offset and pending events), e.g. after a retune.
func (s *Squelch) Reset() {
	noise := s.noise
	noise.Reset()
	fresh, _ := New(s.cfg)
	fresh.noise = noise
	if g := s.gainDB; g != 0 {
		fresh.gainDB = g
		if fresh.cfg.Mode == Level {
			fresh.baseDB += g
		}
	}
	*s = *fresh
}

// ShiftGain tells the squelch the receiver gain changed by db (a known step,
// such as the smart gain's). Every power it holds — noise floor, minimum
// statistics, smoothed and windowed powers — moves by the same factor, so the
// SNR is unchanged: a step up does not look like a carrier (the floor alone
// rises at most noiseRiseDBPerS and would let a few steps open the squelch on
// noise). In level mode the threshold, a dBFS value at the old gain, moves
// with it.
func (s *Squelch) ShiftGain(db float64) {
	if db == 0 || math.IsNaN(db) || math.IsInf(db, 0) {
		return
	}
	k := float32(math.Pow(10, db/10))
	s.floor *= k
	s.fast *= k
	s.slow *= k
	s.spectral *= k
	s.acc *= k
	s.winSum *= k
	for i := range s.win {
		s.win[i] *= k
	}
	s.noise.Scale(k)
	s.gainDB += db
	if s.cfg.Mode == Level {
		s.baseDB += db
	}
	if s.fast > 0 {
		s.levelP = s.fast
	}
}

// Mode returns the configured mode.
func (s *Squelch) Mode() Mode { return s.cfg.Mode }

// Open reports whether a transmission is in progress (hang included).
func (s *Squelch) Open() bool { return s.open }

// Gate returns the current audio gate (0..1).
func (s *Squelch) Gate() float32 { return s.gate }

// SNRDB returns the last SNR estimate in dB.
func (s *Squelch) SNRDB() float64 { return s.snrDB }

// LevelDBFS returns the last channel power in dBFS.
func (s *Squelch) LevelDBFS() float64 { return toDB(s.levelP) }

// NoiseDBFS returns the noise floor estimate in dBFS.
func (s *Squelch) NoiseDBFS() float64 { return toDB(s.noiseFloor()) }

// ThresholdDB returns the open threshold in use (SNR dB, or dBFS in level
// mode), stuck offset included.
func (s *Squelch) ThresholdDB() float64 { return s.baseDB + s.stuckDB }

// StuckOffsetDB returns the stuck-carrier offset added to the threshold.
func (s *Squelch) StuckOffsetDB() float64 { return s.stuckDB }

// Now returns the stream time of the blocks processed so far.
func (s *Squelch) Now() time.Duration { return time.Duration(s.blocks) * blockDur }

// Events appends the events since the last call to dst and returns it.
func (s *Squelch) Events(dst []Event) []Event {
	dst = append(dst, s.events[:s.nEvents]...)
	s.nEvents = 0
	return dst
}

func (s *Squelch) emit(e Event) {
	if s.nEvents == eventCap { // drop the oldest
		copy(s.events[:], s.events[1:])
		s.nEvents--
	}
	s.events[s.nEvents] = e
	s.nEvents++
}

func toDB(p float32) float64 {
	if p <= 0 {
		return floorDB
	}
	return max(10*math.Log10(float64(p)), floorDB)
}

func (s *Squelch) noiseFloor() float32 { return s.floor }

// rawNoise combines minimum statistics and the spectral estimate (the lower).
func (s *Squelch) rawNoise() float32 {
	n := s.noise.Value()
	if s.spectral > 0 && (n == 0 || s.spectral < n) {
		return s.spectral
	}
	return n
}

// Process measures iq and writes the audio gate of each sample into gate
// (len ≥ len(iq)). spectralNoise is the noise power from the channelizer
// bins next to the channel, in the same units as the channel power (mean
// |x|² at the channel rate), or 0 when not available; it is combined with
// minimum statistics by taking the lower of the two (an adjacent-channel
// signal lifts the spectral estimate, a long carrier lifts the statistical
// one).
func (s *Squelch) Process(iq []complex64, spectralNoise float32, gate []float32) {
	if spectralNoise > 0 {
		s.spectral = spectralNoise
	}
	g, t, step := s.gate, s.target, s.rampStep
	gate = gate[:len(iq)]
	shut := g == 0 && t == 0
	// Block by block: the power sum and the gate ramp run as plain loops; the
	// last sample of a block takes the target its decision set.
	for len(iq) > 0 {
		n := min(len(iq), s.blockLen-s.accN)
		s.acc += power(iq[:n])
		s.accN += n
		if s.accN < s.blockLen {
			g = ramp(gate[:n], g, t, step)
		} else {
			g = ramp(gate[:n-1], g, t, step)
			s.block(s.acc / float32(s.blockLen))
			s.acc, s.accN = 0, 0
			t = s.target
			shut = shut && t == 0
			g = ramp(gate[n-1:n], g, t, step)
		}
		iq, gate = iq[n:], gate[n:]
	}
	s.gate, s.shut = g, shut
}

// Shut reports whether the last Process wrote a gate of zeros only (the
// gate was shut and stayed shut).
func (s *Squelch) Shut() bool { return s.shut }

// power returns Σ|x|², in four running sums: one sum is a chain of
// dependent adds, four keep the floating-point unit busy.
func power(x []complex64) float32 {
	var a, b, c, d float32
	for len(x) >= 2 {
		a += real(x[0]) * real(x[0])
		b += imag(x[0]) * imag(x[0])
		c += real(x[1]) * real(x[1])
		d += imag(x[1]) * imag(x[1])
		x = x[2:]
	}
	if len(x) == 1 {
		a += real(x[0])*real(x[0]) + imag(x[0])*imag(x[0])
	}
	return (a + c) + (b + d)
}

// ramp writes the gate moving from g toward t by step per sample into dst
// and returns the last value.
func ramp(dst []float32, g, t, step float32) float32 {
	if g == t {
		if g == 0 {
			clear(dst)
		} else {
			for i := range dst {
				dst[i] = g
			}
		}
		return g
	}
	for i := range dst {
		if g < t {
			g = min(g+step, t)
		} else if g > t {
			g = max(g-step, t)
		}
		dst[i] = g
	}
	return g
}

// block runs the decision for one 2 ms block of mean power p.
func (s *Squelch) block(p float32) {
	now := s.Now()
	i := int(s.blocks % decideBlocks)
	s.blocks++
	s.winSum += p - s.win[i]
	s.win[i] = p
	s.winN = min(s.winN+1, decideBlocks)
	d := max(s.winSum/float32(s.winN), 0) // the running sum may drift below 0 by rounding
	if s.blocks%4096 == 0 {               // and re-summing bounds that drift
		s.winSum = 0
		for _, v := range s.win[:s.winN] {
			s.winSum += v
		}
	}
	if s.blocks == 1 {
		s.fast, s.slow = d, p
	}
	// Rises are smoothed; a drop of more than 6 dB is taken at once so the
	// gate shuts as soon as the window has left the carrier.
	if d < s.fast/4 {
		s.fast = d
	} else {
		s.fast += s.fastA * (d - s.fast)
	}
	s.slow += s.noiseA * (p - s.slow)
	if !s.open || s.cfg.Mode == Off {
		s.noise.Update(s.slow)
	}
	if now == settleFor/2 {
		// Forget the first half of the settle: the channel filters were
		// still filling and would anchor the minimum several dB low.
		s.noise.Reset()
		s.noise.Update(s.slow)
		s.floor = 0
	}
	s.trackFloor(now)
	n := s.floor
	s.levelP = s.fast
	if n > 0 {
		s.snrDB = toDB(max(s.fast/n-1, 1e-15))
	}
	if s.learnLeft > 0 {
		s.learnStep(now)
	}
	if s.cfg.Mode == Off {
		return
	}
	metric := s.snrDB
	if s.cfg.Mode == Level {
		metric = s.LevelDBFS()
	}
	thr := s.ThresholdDB()
	if !s.open {
		s.closedStep(now, metric, thr)
	} else {
		s.openStep(now, metric, thr)
	}
}

// trackFloor moves floor toward the raw estimate: down at once, up at most
// noiseRiseDBPerS while closed, never up while open or within riseHold of a
// close (the end of a transmission, a weak reply) (Off mode: free).
func (s *Squelch) trackFloor(now time.Duration) {
	raw := s.rawNoise()
	switch {
	case s.floor == 0 || raw <= s.floor || s.cfg.Mode == Off:
		s.floor = raw
	case !s.open && (s.closedAt == 0 || now-s.closedAt >= riseHold):
		s.floor = min(raw, s.floor*s.riseK)
	}
}

func (s *Squelch) closedStep(now time.Duration, metric, thr float64) {
	if now < settleFor && s.cfg.Mode != Level {
		return // still learning the noise of a channel that just started
	}
	autoTune := s.cfg.Mode == Auto && !s.tuned
	if autoTune {
		// A block above the threshold is held back until the open delay
		// decides: the onset of a real transmission must not count as noise
		// (each one would add ~10 high blocks, enough to push the 99.99th
		// percentile to the transmission's SNR and deafen the channel).
		if metric < thr {
			s.commitPending()
			s.tune.add(metric)
		} else {
			s.holdPending(metric)
		}
		if s.tuneFor += blockDur; s.tuneFor >= s.cfg.TuneEvery {
			s.retune(now)
		}
	}
	s.stuckClosed(now)
	if metric < thr {
		s.above = 0
		return
	}
	if s.above += blockDur; s.above < s.cfg.OpenDelay && s.cfg.OpenDelay > 0 {
		return
	}
	s.nPending = 0 // a transmission: its onset is not noise
	s.open, s.carrier, s.above = true, true, 0
	s.openedAt = now - s.cfg.OpenDelay
	s.lastCarrier = now
	s.hangLeft, s.gateLeft = s.cfg.Hang, gateHold
	s.target = 1
	s.stuckAt = s.openedAt + s.cfg.StuckAfter
	s.emit(Event{Kind: EventOpen, At: s.openedAt})
}

func (s *Squelch) openStep(now time.Duration, metric, thr float64) {
	if metric >= thr-s.cfg.HysteresisDB {
		s.carrier, s.lastCarrier = true, now
		s.hangLeft, s.gateLeft = s.cfg.Hang, gateHold
		s.target = 1
	} else {
		s.carrier = false
		if s.gateLeft -= blockDur; s.gateLeft <= 0 {
			s.target = 0
		}
		if s.hangLeft -= blockDur; s.hangLeft <= 0 {
			s.open, s.target = false, 0
			s.closedAt = now
			d := s.lastCarrier + blockDur - s.openedAt
			s.emit(Event{Kind: EventClose, At: now, Duration: d, Short: d < s.cfg.MinTx})
			return
		}
	}
	s.stuckOpen(now)
}

// holdPending keeps an above-threshold block until the open delay decides;
// when the buffer is full the oldest one is counted after all.
func (s *Squelch) holdPending(db float64) {
	if s.nPending == len(s.pending) {
		s.tune.add(s.pending[0])
		copy(s.pending[:], s.pending[1:])
		s.nPending--
	}
	s.pending[s.nPending] = db
	s.nPending++
}

// commitPending counts the held blocks as noise (a spike that did not open).
func (s *Squelch) commitPending() {
	for _, v := range s.pending[:s.nPending] {
		s.tune.add(v)
	}
	s.nPending = 0
}

// retune moves the auto threshold to the 99.99th percentile of the SNR seen
// while closed plus a 3 dB margin, bounded to 6..20 dB.
func (s *Squelch) retune(now time.Duration) {
	q, ok := s.tune.quantile(tuneQuantile)
	s.tune.reset()
	s.tuneFor = 0
	if !ok {
		return
	}
	nb := min(max(q+tuneMarginDB, tuneMinDB), tuneMaxDB)
	if nb != s.baseDB {
		s.baseDB = nb
		s.emit(Event{Kind: EventTuned, At: now, ValueDB: nb})
	}
}
