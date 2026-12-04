package engine

import (
	"maps"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/config"
	"git.jonis.com.br/jmaurin/fd-airband/planner"
	"git.jonis.com.br/jmaurin/fd-airband/squelch"
	"git.jonis.com.br/jmaurin/fd-airband/vad"
)

// Diversity reception: one channel received by two or more dongles, each on
// its own antenna (planner.ChannelPlan.Branches). Every dongle runs its own
// voice chain for the channel (a branch); the branches hand their audio to the
// channel's combiner instead of the sinks. The combiner puts the branches on a
// common timeline, picks per 20 ms frame the branch with the best SNR (2 dB
// hysteresis, 5 ms crossfade on a switch) and is the only source of the
// channel's audio, IQ and squelch/emergency events: one recording, one
// snippet, one alert and one activity row per transmission, whatever the
// number of branches.
//
// Alignment. Each audio chunk is placed by its capture time on the timeline
// (time since the first chunk × audio rate); the chunks of one branch follow
// each other by sample count, so USB timing jitter does not move them. The
// distance between where the capture time says a chunk belongs and where the
// count put it is followed (moving average): a jump beyond divResync
// (dropped blocks) re-anchors the branch at once, a slow drift (the two
// crystals differ by tens of ppm) is corrected in steps of divSlew while the
// channel is closed, so no correction is heard. During a transmission
// received well by every branch, a short correlation of the audio envelopes
// (512 ms, ±64 ms) measures the residual delay of each branch against the
// first one; it is also applied while closed.
//
// Maximal-ratio combining (summing the branches weighted by SNR) would need
// phase-coherent dongles (a shared clock); it stays a future idea.
const (
	divFrame           = 20 * time.Millisecond
	divCrossfade       = 5 * time.Millisecond
	divHysteresisDB    = 2.0
	divResync          = 60 * time.Millisecond
	divSlew            = 2 * time.Millisecond
	divBacklog         = 300 * time.Millisecond // a branch this far ahead goes on without the late ones
	divBacklogLossless = 30 * time.Second       // IQ replay as fast as possible: the pipelines run at their own pace
	divCorrSpan        = 512 * time.Millisecond
	divCorrLag         = 64 * time.Millisecond
	divCorrMinSNR      = 6.0 // dB, every branch, for a frame to count in the correlation
	divCorrMin         = 0.5 // correlation coefficient needed to trust a delay
	divNoSignal        = -200.0
)

// divSeg is one chunk's metadata: it covers the timeline up to end.
type divSeg struct {
	end      int64
	at       time.Time // capture time of the sample at atPos
	atPos    int64
	snr, lvl float64
	open     bool
	closeDur time.Duration // the branch's squelch closed in this chunk (its transmission length)
}

// divBranch is one dongle's copy of the channel inside the combiner.
type divBranch struct {
	dev      string
	buf      []float32 // unread audio is buf[off:], buf[off] at timeline position start
	off      int
	start    int64
	segs     []divSeg
	anchored bool    // placed on the timeline; false until its first chunk or after a cut
	lag      int64   // correction measured by the correlation (samples)
	errAvg   float64 // moving average of capture-time position − counted position (samples)
	pending  int64   // shift waiting for the channel to close
	hist     []float32

	// this frame
	present bool
	frame   []float32
	snr     float64
	lvl     float64
	open    bool
	at      time.Time
}

func (b *divBranch) end() int64 { return b.start + int64(len(b.buf)-b.off) }

// reset empties the branch and places it at pos.
func (b *divBranch) reset(pos int64) {
	b.buf, b.off, b.start = b.buf[:0], 0, pos
	b.segs = b.segs[:0]
	b.errAvg, b.pending = 0, 0
}

// shiftTail moves what comes next by s samples: s > 0 pads silence, s < 0
// takes back the newest unread samples (or, past them, moves the end back).
func (b *divBranch) shiftTail(s int64, at time.Time) {
	switch {
	case s > 0:
		pos := b.end()
		for range s {
			b.buf = append(b.buf, 0)
		}
		b.segs = append(b.segs, divSeg{end: b.end(), at: at, atPos: pos, snr: divNoSignal, lvl: divNoSignal})
	case s < 0:
		unread := int64(len(b.buf) - b.off)
		if -s >= unread {
			b.reset(b.end() + s)
			return
		}
		b.buf = b.buf[:len(b.buf)+int(s)]
		e := b.end()
		for i := range b.segs {
			b.segs[i].end = min(b.segs[i].end, e)
		}
	}
}

// dropBefore discards what lies before pos.
func (b *divBranch) dropBefore(pos int64) {
	if n := pos - b.start; n > 0 {
		unread := int64(len(b.buf) - b.off)
		if n >= unread {
			b.buf, b.off = b.buf[:0], 0
		} else {
			b.off += int(n)
			if b.off > 4096 && b.off > len(b.buf)/2 { // compact: the buffer keeps its capacity
				k := copy(b.buf, b.buf[b.off:])
				b.buf, b.off = b.buf[:k], 0
			}
		}
		b.start = pos
	}
	i := 0
	for i < len(b.segs) && b.segs[i].end <= pos {
		i++
	}
	if i > 0 {
		b.segs = b.segs[:copy(b.segs, b.segs[i:])]
	}
}

// combiner selects, per frame, the best branch of one diversity channel.
// push, iq and cut are called by the branches' pipelines (different
// goroutines); everything runs under mu, sinks and events included, so the
// channel's outputs stay in order.
type combiner struct {
	e  *Engine
	id string

	mu       sync.Mutex
	freqHz   int64
	watch    bool
	rate     int
	frame    int
	xfade    int
	backlog  int64
	resync   int64
	slew     int64
	corrN    int // frames per correlation
	corrLag  int
	minTx    time.Duration
	branches []*divBranch
	haveT0   bool
	t0       time.Time
	pos      int64
	cur      int
	open     bool
	openPos  int64
	durMax   time.Duration
	iqFirst  bool
	lastAt   time.Time
	out      []float32
	filled   int // frames in the correlation history
	xs, ys   []float64
	closed   bool

	vad *vad.Detector // nil: every opening is kept

	transmissions uint64
	noVoice       uint64
	switches      uint64
	active        atomic.Pointer[string]

	onFrame func() // tests: after the branch frames are read, under mu
}

func newCombiner(e *Engine, id string, freqHz int64, watch bool, rate int, devs []string) *combiner {
	frame := max(1, int(float64(rate)*divFrame.Seconds()))
	c := &combiner{e: e, id: id, freqHz: freqHz, watch: watch, rate: rate, frame: frame,
		xfade:   max(1, int(float64(rate)*divCrossfade.Seconds())),
		backlog: int64(float64(rate) * divBacklog.Seconds()),
		resync:  int64(float64(rate) * divResync.Seconds()),
		slew:    max(1, int64(float64(rate)*divSlew.Seconds())),
		corrN:   max(4, int(divCorrSpan/divFrame)),
		corrLag: max(1, int(float64(rate)*divCorrLag.Seconds())),
		minTx:   squelch.DefaultMinTx, cur: -1, out: make([]float32, frame)}
	if e != nil && e.o.Lossless {
		c.backlog = int64(float64(rate) * divBacklogLossless.Seconds())
	}
	c.setBranches(devs)
	return c
}

// same reports whether c serves exactly devs at rate.
func (c *combiner) same(rate int, devs []string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.rate != rate || len(c.branches) != len(devs) {
		return false
	}
	for i, b := range c.branches {
		if b.dev != devs[i] {
			return false
		}
	}
	return true
}

// setBranches keeps the branches of devs that exist and adds the others.
func (c *combiner) setBranches(devs []string) {
	keep := c.branches
	c.branches = make([]*divBranch, 0, len(devs))
	for _, d := range devs {
		var b *divBranch
		for _, k := range keep {
			if k.dev == d {
				b = k
			}
		}
		if b == nil {
			b = &divBranch{dev: d, hist: make([]float32, c.corrN*c.frame)}
		}
		c.branches = append(c.branches, b)
	}
	c.cur = -1
	if n := c.corrN * c.frame / c.decim(); cap(c.xs) < n {
		c.xs, c.ys = make([]float64, n), make([]float64, n)
	}
}

// update follows a configuration change that keeps the branches. vadOn: the
// channel's openings are judged by voice-activity detection (on the combined
// stream: one decision per transmission, never one per branch).
func (c *combiner) update(freqHz int64, watch, vadOn bool, minMs, shortMs int) {
	c.mu.Lock()
	c.freqHz, c.watch = freqHz, watch
	if vadOn && c.vad == nil {
		c.vad = vad.New(c.rate)
	} else if !vadOn {
		c.vad = nil
	}
	if c.vad != nil {
		c.vad.SetMinAudio(minMs)
		c.vad.SetShortOpen(shortMs)
	}
	c.mu.Unlock()
}

// decim is the envelope decimation of the coarse correlation (~1 kHz).
func (c *combiner) decim() int { return max(1, c.rate/1000) }

func (c *combiner) branch(dev string) *divBranch {
	for _, b := range c.branches {
		if b.dev == dev {
			return b
		}
	}
	return nil
}

func (c *combiner) posOf(at time.Time) int64 {
	return int64(math.Round(at.Sub(c.t0).Seconds() * float64(c.rate)))
}

// activeDev is the branch selected now ("" before the first frame).
func (c *combiner) activeDev() string {
	if p := c.active.Load(); p != nil {
		return *p
	}
	return ""
}

// push hands one chunk of a branch's audio: at is the capture time of its
// first sample, open/snr/lvl the branch squelch at the end of the chunk,
// closeDur the length of a transmission its squelch closed in the chunk.
func (c *combiner) push(dev string, samples []float32, at time.Time, open bool, snr, lvl float64, closeDur time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b := c.branch(dev)
	if c.closed || b == nil {
		return
	}
	if !c.haveT0 {
		c.haveT0, c.t0, c.pos = true, at, 0
	}
	expected := c.posOf(at) + b.lag
	if !b.anchored {
		b.reset(expected) // what lies before the read position is dropped by the next frame
		b.anchored = true
	} else {
		dev := expected - (b.end() + b.pending)
		if dev > c.resync || dev < -c.resync {
			b.pending, b.errAvg = 0, 0
			if s := expected - b.end(); s > c.backlog {
				b.reset(expected) // far ahead: what is buffered will never be needed
			} else {
				b.shiftTail(s, at)
			}
		} else {
			b.errAvg += (float64(dev) - b.errAvg) / 16
			if !c.open {
				s := b.pending
				b.pending = 0
				if math.Abs(b.errAvg) >= float64(c.slew) {
					r := int64(math.Round(b.errAvg))
					s += r
					b.errAvg -= float64(r)
				}
				if s != 0 {
					b.shiftTail(s, at)
				}
			}
		}
	}
	pos := b.end()
	b.buf = append(b.buf, samples...)
	b.segs = append(b.segs, divSeg{end: b.end(), at: at, atPos: pos, snr: snr, lvl: lvl, open: open, closeDur: closeDur})
	c.emit()
}

// cut takes a branch off the timeline (its dongle left the window or
// stopped); it is placed again by its next chunk. With every branch cut, an
// open transmission is closed.
func (c *combiner) cut(dev string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b := c.branch(dev)
	if c.closed || b == nil {
		return
	}
	b.anchored = false
	b.reset(c.pos)
	c.emit()
	for _, x := range c.branches {
		if x.anchored {
			return
		}
	}
	c.closeOpen(true)
}

// close ends the combiner (the plan no longer has the channel on several
// dongles): an open transmission is closed as cut.
func (c *combiner) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	c.closeOpen(true)
	c.closed = true
}

// iq forwards the IQ of the selected branch only, with the channel's squelch
// state, so the IQ sink sees one stream.
func (c *combiner) iq(s IQSink, b IQBlock) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.cur < 0 || c.branches[c.cur].dev != b.Device {
		return
	}
	b.Open, b.First = c.open, c.iqFirst
	c.iqFirst = false
	s.IQ(b)
}

// emit outputs every frame that the live branches cover, or that one branch
// is far enough ahead to give alone.
func (c *combiner) emit() {
	for {
		live, ready := 0, true
		var ahead int64
		for _, b := range c.branches {
			if !b.anchored {
				continue
			}
			live++
			av := b.end() - c.pos
			if av < int64(c.frame) {
				ready = false
			}
			ahead = max(ahead, av)
		}
		if live == 0 || (!ready && ahead < c.backlog) {
			return
		}
		c.emitFrame()
	}
}

// emitFrame selects the branch of the frame at c.pos and delivers it.
func (c *combiner) emitFrame() {
	f := int64(c.frame)
	end := c.pos + f
	anyOpen, present := false, 0
	for _, b := range c.branches {
		b.present = false
		if !b.anchored {
			continue
		}
		b.dropBefore(c.pos)
		if b.start > c.pos || b.end() < end || len(b.segs) == 0 {
			continue
		}
		b.present, b.frame = true, b.buf[b.off:b.off+c.frame]
		present++
		s := b.segs[0] // dropBefore left first the segment holding c.pos
		b.snr, b.lvl, b.open = s.snr, s.lvl, s.open
		b.at = s.at.Add(time.Duration(float64(c.pos-s.atPos) / float64(c.rate) * float64(time.Second)))
		anyOpen = anyOpen || b.open
		if c.open || b.open {
			for _, x := range b.segs { // the segments over this frame: a branch's squelch closing in it
				c.durMax = max(c.durMax, x.closeDur)
				if x.end >= end {
					break
				}
			}
		}
	}
	if c.onFrame != nil {
		c.onFrame()
	}
	prev := c.cur
	c.cur = c.choose(anyOpen)
	out := c.out[:c.frame]
	at := c.lastAt.Add(divFrame)
	if c.cur < 0 {
		clear(out)
	} else {
		sel := c.branches[c.cur]
		copy(out, sel.frame)
		at = sel.at
		if prev >= 0 && prev != c.cur && prev < len(c.branches) && c.branches[prev].present {
			old := c.branches[prev].frame
			n := min(c.xfade, c.frame)
			for i := range n {
				g := float32(i+1) / float32(n+1)
				out[i] = old[i]*(1-g) + out[i]*g
			}
		}
	}
	c.lastAt = at
	dev := ""
	if c.cur >= 0 {
		dev = c.branches[c.cur].dev
		if prev != c.cur {
			d := dev
			c.active.Store(&d)
			if prev >= 0 {
				c.switches++
				c.e.hub.publish(Event{Kind: EventBranch, Device: dev, Channel: c.id, Time: at,
					SNRDB: c.branches[c.cur].snr, LevelDB: c.branches[c.cur].lvl})
			}
		}
	}
	first, closed, short, noVoice := false, false, false, false
	if c.vad != nil && c.open {
		c.vad.Feed(out)
	}
	if present > 0 {
		switch {
		case anyOpen && !c.open:
			c.open, c.openPos, c.durMax, first, c.iqFirst = true, c.pos, 0, true, true
			if c.vad != nil {
				c.vad.Start()
				c.vad.Feed(out)
			}
			sel := c.branches[c.cur]
			c.publishSquelch(Event{Kind: EventSquelch, Device: dev, Channel: c.id, Time: at, StreamAt: c.streamAt(c.pos),
				Open: true, LevelDB: sel.lvl, SNRDB: sel.snr})
		case !anyOpen && c.open:
			d := c.durMax
			if d <= 0 {
				d = c.streamAt(c.pos) - c.streamAt(c.openPos)
			}
			c.open, closed, short = false, true, d < c.minTx
			if !short && c.vad != nil && !c.vad.Stop() {
				short, noVoice = true, true
				c.noVoice++
			}
			if !short {
				c.transmissions++
			}
			c.publishSquelch(Event{Kind: EventSquelch, Device: dev, Channel: c.id, Time: at, StreamAt: c.streamAt(c.pos),
				Duration: d, Short: short, NoVoice: noVoice, LevelDB: c.branches[c.cur].lvl, SNRDB: c.branches[c.cur].snr})
		}
	}
	if s := c.e.o.Audio; s != nil {
		s.Audio(AudioBlock{Channel: c.id, Device: dev, Samples: out, Rate: c.rate, Open: c.open, First: first,
			Closed: closed, Short: short, At: at})
	}
	c.correlate(present)
	for _, b := range c.branches {
		if b.present {
			b.dropBefore(end)
		}
	}
	c.pos = end
}

// choose picks the frame's branch: among the open branches (any branch when
// none is open) the best SNR, but the current one stays unless another beats
// it by divHysteresisDB, and a closed channel never switches away from a
// present branch.
func (c *combiner) choose(anyOpen bool) int {
	cur := c.cur
	curOK := cur >= 0 && cur < len(c.branches) && c.branches[cur].present
	best := -1
	for i, b := range c.branches {
		if !b.present || (anyOpen && !b.open) {
			continue
		}
		if best < 0 || b.snr > c.branches[best].snr {
			best = i
		}
	}
	switch {
	case best < 0:
		if curOK {
			return cur
		}
		return -1
	case !anyOpen && curOK:
		return cur
	case curOK && c.branches[cur].open && c.branches[best].snr <= c.branches[cur].snr+divHysteresisDB:
		return cur
	}
	return best
}

func (c *combiner) streamAt(pos int64) time.Duration {
	return time.Duration(float64(pos) / float64(c.rate) * float64(time.Second))
}

// publishSquelch publishes the channel's squelch event and, on an emergency
// watch channel with the watch on, the emergency event after it.
func (c *combiner) publishSquelch(ev Event) {
	h := &c.e.hub
	h.publish(ev)
	if c.watch && c.e.emergency.Load() {
		ev.Kind, ev.FreqHz = EventEmergency, c.freqHz
		h.publish(ev)
	}
}

// closeOpen closes an open transmission now (every branch cut, or the
// combiner ends).
func (c *combiner) closeOpen(cut bool) {
	if !c.open {
		return
	}
	at := c.lastAt
	d := c.streamAt(c.pos) - c.streamAt(c.openPos)
	c.open = false
	noVoice := c.vad != nil && !c.vad.Stop()
	if noVoice {
		c.noVoice++
	} else {
		c.transmissions++
	}
	dev := c.activeDev()
	c.publishSquelch(Event{Kind: EventSquelch, Device: dev, Channel: c.id, Time: at, StreamAt: c.streamAt(c.pos),
		Duration: d, Cut: cut, Short: noVoice, NoVoice: noVoice, LevelDB: divNoSignal})
	if s := c.e.o.Audio; s != nil {
		s.Audio(AudioBlock{Channel: c.id, Device: dev, Rate: c.rate, Closed: true, Short: noVoice, At: at})
	}
}

// correlate keeps the envelope of the frames every branch received well and,
// once divCorrSpan of them follow each other, measures each branch's delay
// against the first; a delay found is applied while the channel is closed.
func (c *combiner) correlate(present int) {
	ok := c.open && present == len(c.branches) && present >= 2
	for _, b := range c.branches {
		ok = ok && b.open && b.snr >= divCorrMinSNR && b.pending == 0
	}
	if !ok {
		c.filled = 0
		return
	}
	o := c.filled * c.frame
	for _, b := range c.branches {
		h := b.hist[o : o+c.frame]
		for i, v := range b.frame {
			h[i] = float32(math.Abs(float64(v)))
		}
	}
	if c.filled++; c.filled < c.corrN {
		return
	}
	c.filled = 0
	ref := c.branches[0]
	for _, b := range c.branches[1:] {
		if d, coef := c.delay(ref.hist, b.hist); coef >= divCorrMin && d != 0 {
			b.lag -= int64(d)
			b.pending = -int64(d)
		}
	}
}

// delay returns by how many samples y lags x (y[n+d] ≈ x[n]) and the
// correlation coefficient there: a coarse search on the ~1 kHz envelope
// within ±divCorrLag, refined at the audio rate. Ties go to the smaller
// delay, so a periodic signal (a test tone) never moves a branch.
func (c *combiner) delay(x, y []float32) (int, float64) {
	dec := c.decim()
	n := len(x) / dec
	xs, ys := c.xs[:n], c.ys[:n]
	for k := range n {
		var sx, sy float64
		for _, v := range x[k*dec : (k+1)*dec] {
			sx += float64(v)
		}
		for _, v := range y[k*dec : (k+1)*dec] {
			sy += float64(v)
		}
		xs[k], ys[k] = sx, sy
	}
	lc, coef := bestLag(xs, ys, c.corrLag/dec)
	if coef < divCorrMin || dec == 1 {
		return lc, coef
	}
	return bestLagRaw(x, y, lc*dec, dec)
}

// bestLag searches lags ±span of mean-removed xs, ys by increasing distance
// from 0; a farther lag must beat the best by 2 %.
func bestLag(xs, ys []float64, span int) (int, float64) {
	mx, my := mean(xs), mean(ys)
	best, bestC := 0, math.Inf(-1)
	for k := 0; k <= 2*span; k++ {
		l := (k + 1) / 2 * sign(k)
		cc := corrAt(xs, ys, mx, my, l)
		if k == 0 || cc > bestC+0.02*math.Abs(bestC) {
			best, bestC = l, cc
		}
	}
	return best, bestC
}

// bestLagRaw refines around centre (±span) on the full-rate envelope.
func bestLagRaw(x, y []float32, centre, span int) (int, float64) {
	var mx, my float64
	for i := range x {
		mx += float64(x[i])
		my += float64(y[i])
	}
	mx /= float64(len(x))
	my /= float64(len(y))
	best, bestC := centre, math.Inf(-1)
	for k := 0; k <= 2*span; k++ {
		l := centre + (k+1)/2*sign(k)
		var sxy, sxx, syy float64
		for i := range x {
			j := i + l
			if j < 0 || j >= len(y) {
				continue
			}
			a, b := float64(x[i])-mx, float64(y[j])-my
			sxy += a * b
			sxx += a * a
			syy += b * b
		}
		cc := 0.0
		if sxx > 0 && syy > 0 {
			cc = sxy / math.Sqrt(sxx*syy)
		}
		if k == 0 || cc > bestC+0.02*math.Abs(bestC) {
			best, bestC = l, cc
		}
	}
	return best, bestC
}

// sign alternates the search: 0, −1, +1, −2, +2…
func sign(k int) int {
	if k%2 == 1 {
		return -1
	}
	return 1
}

func mean(v []float64) float64 {
	var s float64
	for _, x := range v {
		s += x
	}
	return s / float64(max(len(v), 1))
}

// corrAt is the correlation coefficient of xs[n] and ys[n+l] over their overlap.
func corrAt(xs, ys []float64, mx, my float64, l int) float64 {
	var sxy, sxx, syy float64
	for i := range xs {
		j := i + l
		if j < 0 || j >= len(ys) {
			continue
		}
		a, b := xs[i]-mx, ys[j]-my
		sxy += a * b
		sxx += a * a
		syy += b * b
	}
	if sxx <= 0 || syy <= 0 {
		return 0
	}
	return sxy / math.Sqrt(sxx*syy)
}

// BranchMetrics is one dongle's copy of a diversity channel.
type BranchMetrics struct {
	Device string  `json:"device"`
	Active bool    `json:"active"` // the branch heard now
	Open   bool    `json:"open"`
	SNRDB  float64 `json:"snr_db"`
}

// metrics returns the selected branch, the branches, the transmissions and the
// openings voice-activity detection dropped.
func (c *combiner) metrics() (string, []BranchMetrics, uint64, uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]BranchMetrics, len(c.branches))
	act := ""
	for i, b := range c.branches {
		out[i] = BranchMetrics{Device: b.dev, Active: i == c.cur, Open: b.anchored && b.open, SNRDB: b.snr}
		if i == c.cur {
			act = b.dev
		}
	}
	return act, out, c.transmissions, c.noVoice
}

// syncDiversityLocked keeps one combiner per diversity channel of plan: an
// unchanged channel keeps its combiner (and its alignment), a changed one gets
// a new one, a channel no longer on several dongles has its combiner closed.
func (e *Engine) syncDiversityLocked(plan planner.Plan, chs map[string]config.Channel, rate int) {
	next := map[string]*combiner{}
	for _, cp := range plan.Channels {
		if len(cp.Branches) < 2 {
			continue
		}
		c := chs[cp.ID]
		vadOn := c.VAD != nil && *c.VAD
		if old := e.divs[cp.ID]; old != nil && old.same(rate, cp.Branches) {
			old.update(c.FreqHz, c.WatchOn(), vadOn, vadMinMs(c), vadShortMs(c))
			next[cp.ID] = old
			continue
		}
		next[cp.ID] = newCombiner(e, cp.ID, c.FreqHz, c.WatchOn(), rate, cp.Branches)
		next[cp.ID].update(c.FreqHz, c.WatchOn(), vadOn, vadMinMs(c), vadShortMs(c))
	}
	for id, old := range e.divs {
		if next[id] != old {
			old.close()
		}
	}
	e.divs = next
	view := maps.Clone(next)
	e.divView.Store(&view)
}

// branchChain hands one block of a diversity branch to its combiner. The
// stuck-carrier events stay per dongle (each antenna has its own); openings
// and closings become the combiner's, so the channel has one transmission.
func (p *pipeline) branchChain(cs *chanState, k int) {
	sq := cs.chain.Squelch()
	var closeDur time.Duration
	for _, ev := range cs.ev {
		switch ev.Kind {
		case squelch.EventClose:
			closeDur = max(closeDur, ev.Duration, 1)
		case squelch.EventStuckRaised, squelch.EventStuckCleared:
			p.e.hub.publish(Event{Kind: EventStuck, Device: p.id, Channel: cs.id, Time: cs.at, StreamAt: ev.At,
				LevelDB: sq.LevelDBFS(), SNRDB: sq.SNRDB(), ValueDB: ev.ValueDB})
		}
	}
	if p.drift != nil {
		p.trackCarrier(cs, sq.Open(), sq.SNRDB())
	}
	cs.audioSamples += uint64(k)
	cs.div.push(p.id, cs.out[:k], cs.at, sq.Open(), sq.SNRDB(), sq.LevelDBFS(), closeDur)
	if s := p.e.o.IQ; s != nil {
		cs.div.iq(s, IQBlock{Channel: cs.id, Device: p.id, FreqHz: cs.freqHz, Rate: p.chRate, Samples: cs.iq, At: cs.at})
	}
	cs.first, cs.closed, cs.short = false, false, false
}

// divOf returns the combiner of a diversity channel in force (nil: none).
func (e *Engine) divOf(id string) *combiner {
	if m := e.divView.Load(); m != nil {
		return (*m)[id]
	}
	return nil
}

// vadOn reports whether the channel's openings are judged by voice-activity detection.
func (c *combiner) vadOn() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.vad != nil
}
