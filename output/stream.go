package output

import (
	"context"
	"encoding/binary"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/audio"
	"git.jonis.com.br/jmaurin/fd-airband/config"
)

// Stream defaults for StreamOptions fields left at zero.
const (
	DefaultStreamChunk   = 20 * time.Millisecond
	DefaultStreamLatency = 250 * time.Millisecond
)

// onAirTimeout frees the air when its holder stops sending frames altogether.
const onAirTimeout = 500 * time.Millisecond

// idleChunk is the write cadence of an audible-only stream (udp) while it has
// nothing to send: every wake-up costs the scheduler more than the check, and
// the first audio after silence is still due by the clock, so it goes out in
// one larger write within the latency buffer.
const idleChunk = 100 * time.Millisecond

// StreamOptions configures the stream output types (icecast, soundcard, udp,
// pipe). External programs are looked up in PATH unless a path is given.
type StreamOptions struct {
	FFmpeg string // icecast encoder (default "ffmpeg"); MP3 encoders are LGPL: run, never linked
	Aplay  string // Linux soundcard player (default "aplay", alsa-utils)
	FFplay string // macOS soundcard player (default "ffplay")
	// Chunk is the write cadence; Latency is the jitter buffer between the
	// sources' bursty blocks and the steady stream written out.
	Chunk, Latency time.Duration
	// Logf receives operational messages (nil = discarded).
	Logf func(format string, args ...any)
	// Now is the clock (tests); default time.Now.
	Now func() time.Time
	// Title is the name sent as the stream title for a source (nil = the
	// source id).
	Title func(source string) string
	// Priority reports whether a source may take the air from a normal one
	// (nil = none).
	Priority func(source string) bool
}

func (o StreamOptions) withDefaults() StreamOptions {
	if o.FFmpeg == "" {
		o.FFmpeg = "ffmpeg"
	}
	if o.Aplay == "" {
		o.Aplay = "aplay"
	}
	if o.FFplay == "" {
		o.FFplay = "ffplay"
	}
	if o.Chunk <= 0 {
		o.Chunk = DefaultStreamChunk
	}
	if o.Latency <= 0 {
		o.Latency = DefaultStreamLatency
	}
	if o.Logf == nil {
		o.Logf = func(string, ...any) {}
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return o
}

// StreamFactories returns the factories of the stream types, to merge with
// FileFactory into RouterOptions.Factories.
func StreamFactories(o StreamOptions) map[string]Factory {
	o = o.withDefaults()
	return map[string]Factory{
		"icecast":   func(c config.Output) (Output, error) { return newIcecast(c, o) },
		"soundcard": func(c config.Output) (Output, error) { return newSoundcard(c, o) },
		"udp":       func(c config.Output) (Output, error) { return newUDP(c, o) },
		"pipe":      func(c config.Output) (Output, error) { return newPipe(c, o) },
	}
}

// pcmSink receives the stream's little-endian PCM16 bytes.
type pcmSink interface {
	Write(p []byte) error
	Close() error
	Note() string // what is behind it, for Status ("ffmpeg pid 123 → icecast …")
}

// titleSink is a sink that can change the title of its stream. It is called
// from the stream's own goroutine, like Write.
type titleSink interface {
	SetTitle(title string) error
}

// listenerSink is a sink that knows how many people are listening.
type listenerSink interface {
	Listeners() (n int, known bool)
}

// sinkOpener opens a sink once the stream knows its format. check runs at
// Start (the program exists, the address resolves) so a misconfiguration
// shows at once instead of on the first audio.
type sinkOpener struct {
	check func() error
	open  func(ctx context.Context, rate, channels int) (pcmSink, error)
}

// Stream is the common core of the stream outputs. Channel sources take turns:
// only one is on air at a time (see onAir), a squelched one is silent. Mixer
// sources are always summed in; a mixer makes the stream stereo. It writes a
// steady PCM16 stream on a clock, so an encoder or a sound card is fed
// continuously whatever the channels do. The sink opens on the first frame,
// whose rate (and the sources: any mixer ⇒ stereo) fixes the format; a rate
// change makes Write fail so the router restarts it with the new one. Writes
// to the sink happen on the stream's own goroutine: a stalled encoder never
// blocks the router.
type Stream struct {
	id       string
	o        StreamOptions
	opener   sinkOpener
	channels int
	audible  bool // write only windows with sound (udp)

	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}

	mu      sync.Mutex
	rate    int
	t0      time.Time
	written int64
	fifos   map[string]*fifo
	scratch []float32
	pcm     []int16
	out     []byte
	sink    pcmSink
	fail    error

	holder     string    // channel source on air ("" = free)
	holderSeen time.Time // when the holder last sent a frame
	busy       int       // fifo samples, from the read position, still owned by an ended transmission

	tags        bool   // send channel titles
	title       string // of the channel on air (or last on air)
	sentTitle   string // already given to the sink
	connectedAt time.Time

	bytes atomic.Uint64

	heard bool // the last pump had sound (loop goroutine only)
}

type fifo struct {
	buf  []float32 // interleaved in the stream's layout
	head int
}

func newStream(c config.Output, o StreamOptions, op sinkOpener, audibleOnly bool) *Stream {
	ch := 1
	for _, s := range c.Sources {
		if strings.HasPrefix(s, MixerSourcePrefix) {
			ch = 2
		}
	}
	return &Stream{id: c.ID, o: o, opener: op, channels: ch, audible: audibleOnly, fifos: map[string]*fifo{}}
}

// Start checks the configuration and starts the clock.
func (s *Stream) Start(ctx context.Context) error {
	if s.opener.check != nil {
		if err := s.opener.check(); err != nil {
			return err
		}
	}
	s.ctx, s.cancel = context.WithCancel(ctx)
	s.done = make(chan struct{})
	go s.loop()
	return nil
}

// Write queues a frame of one source; it fails once the sink failed.
func (s *Stream) Write(f *Frame) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		return s.fail
	}
	if len(f.Samples) == 0 {
		return nil
	}
	if s.rate == 0 {
		s.rate = f.Rate
		s.t0 = s.o.Now()
	} else if f.Rate != s.rate {
		return fmt.Errorf("audio rate changed from %d to %d Hz", s.rate, f.Rate)
	}
	q := s.fifos[f.Source]
	if q == nil {
		q = &fifo{}
		s.fifos[f.Source] = q
	}
	if q.head > 0 && q.head >= len(q.buf)/2 {
		n := copy(q.buf, q.buf[q.head:])
		q.buf, q.head = q.buf[:n], 0
	}
	audible := f.Open || f.Closed
	// A channel is heard only while it is on air, and never over the tail of
	// the transmission that had the air before it.
	skip := 0 // leading samples of this frame to silence
	if !strings.HasPrefix(f.Source, MixerSourcePrefix) {
		if audible = s.onAir(f, audible); audible {
			skip = max(s.busy-(len(q.buf)-q.head), 0)
		}
	}
	start := len(q.buf)
	in := max(f.Channels, 1)
	switch {
	case in == s.channels:
		for _, v := range f.Samples {
			q.buf = append(q.buf, gate(v, audible))
		}
	case in == 1: // mono channel into a stereo stream: centre
		for _, v := range f.Samples {
			v = gate(v, audible)
			q.buf = append(q.buf, v, v)
		}
	default: // stereo mixer into a mono stream: downmix
		for k := 0; k+1 < len(f.Samples); k += 2 {
			q.buf = append(q.buf, gate((f.Samples[k]+f.Samples[k+1])/2, audible))
		}
	}
	if skip > 0 {
		clear(q.buf[start:min(start+skip, len(q.buf))])
	}
	if f.Closed && s.holder == f.Source {
		s.holder = ""
		s.busy = len(q.buf) - q.head // its queued audio plays out first
	}
	// Bound the queue: a producer ahead of the clock (a file replay) loses
	// its oldest audio, never grows memory.
	maxLen := s.channels * s.rate * int(3*s.o.Latency+time.Second) / int(time.Second)
	if over := len(q.buf) - q.head - maxLen; over > 0 {
		q.head += over
	}
	return nil
}

// onAir arbitrates the channel sources and reports whether f may be heard. The
// first channel that opens keeps the air until its transmission ends; nothing
// is queued for later, so a channel still talking then takes over from that
// point. A priority channel interrupts a normal one. The caller holds s.mu.
func (s *Stream) onAir(f *Frame, audible bool) bool {
	now := s.o.Now()
	if s.holder != "" && now.Sub(s.holderSeen) >= onAirTimeout {
		s.holder = "" // it stopped sending frames, for example the scan moved away
	}
	if s.holder == f.Source {
		s.holderSeen = now
		if !audible {
			s.holder = ""
		}
		return audible
	}
	if !audible {
		return false
	}
	if s.holder != "" {
		if !s.priority(f.Source) || s.priority(s.holder) {
			return false
		}
		if old := s.fifos[s.holder]; old != nil {
			clear(old.buf[old.head:]) // interrupted: drop what it still had queued
		}
		s.busy = 0
	}
	s.holder, s.holderSeen = f.Source, now
	if s.tags {
		s.title = f.Source
		if s.o.Title != nil {
			if t := s.o.Title(f.Source); t != "" {
				s.title = t
			}
		}
	}
	return true
}

func (s *Stream) priority(source string) bool {
	return s.o.Priority != nil && s.o.Priority(source)
}

func gate(v float32, audible bool) float32 {
	if audible {
		return v
	}
	return 0
}

// Stop ends the clock and closes the sink (killing its process).
func (s *Stream) Stop() error {
	if s.cancel != nil {
		s.cancel()
	}
	s.mu.Lock()
	sink := s.sink
	s.mu.Unlock()
	var err error
	if sink != nil {
		err = sink.Close() // unblocks a write stuck in the sink
	}
	if s.done != nil {
		<-s.done
	}
	return err
}

// Status reports bytes written and what the sink is.
func (s *Stream) Status() Detail {
	s.mu.Lock()
	sink, failed, at := s.sink, s.fail != nil, s.connectedAt
	s.mu.Unlock()
	d := Detail{Bytes: s.bytes.Load()}
	if sink != nil && !failed {
		d.Connected, d.ConnectedAt = true, &at
		if ls, ok := sink.(listenerSink); ok {
			if n, known := ls.Listeners(); known {
				d.Listeners = &n
			}
		}
	}
	if sink != nil {
		d.Note = sink.Note()
	} else {
		d.Note = "waiting for audio"
	}
	return d
}

func (s *Stream) loop() {
	defer close(s.done)
	t := time.NewTicker(s.o.Chunk)
	defer t.Stop()
	idle := false
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-t.C:
			err := s.pump(s.o.Now())
			if s.audible && s.o.Chunk < idleChunk && s.heard == idle {
				idle = !s.heard
				if idle {
					t.Reset(idleChunk)
				} else {
					t.Reset(s.o.Chunk)
				}
			}
			if err != nil {
				s.mu.Lock()
				if s.fail == nil {
					s.fail = err
				}
				sink := s.sink
				s.mu.Unlock()
				if sink != nil {
					sink.Close()
				}
				return
			}
		}
	}
}

// pump writes the audio due by now (minus the latency). It returns the
// sink's error, which fails the output at its next Write.
func (s *Stream) pump(now time.Time) error {
	s.mu.Lock()
	if s.rate == 0 {
		s.mu.Unlock()
		return nil // no audio yet: the format is unknown
	}
	rate, ch := int64(s.rate), s.channels
	due := int64(now.Sub(s.t0)-s.o.Latency) * rate / int64(time.Second)
	n := due - s.written
	if n <= 0 {
		s.mu.Unlock()
		return nil
	}
	if n > rate {
		s.written = due - rate/10 // the clock jumped: resynchronise
		n = rate / 10
	}
	s.written += n
	want := int(n) * ch
	s.busy = max(s.busy-want, 0)
	if cap(s.scratch) < want {
		s.scratch = make([]float32, want)
	}
	mix := s.scratch[:want]
	clear(mix)
	sound := false
	for _, q := range s.fifos {
		w := q.buf[q.head:min(q.head+want, len(q.buf))]
		for k, v := range w {
			mix[k] += v
			if v != 0 {
				sound = true
			}
		}
		q.head += len(w)
	}
	sink := s.sink
	s.mu.Unlock()

	s.heard = sound
	if s.audible && !sound {
		return nil
	}
	if sink == nil {
		var err error
		if sink, err = s.opener.open(s.ctx, int(rate), ch); err != nil {
			return err
		}
		s.mu.Lock()
		if s.ctx.Err() != nil {
			s.mu.Unlock()
			sink.Close()
			return nil
		}
		s.sink, s.connectedAt, s.sentTitle = sink, s.o.Now(), ""
		s.mu.Unlock()
	}
	s.mu.Lock()
	title := s.title
	changed := title != "" && title != s.sentTitle
	s.sentTitle = title
	s.mu.Unlock()
	if ts, ok := sink.(titleSink); ok && changed {
		if err := ts.SetTitle(title); err != nil {
			if s.ctx.Err() != nil {
				return nil
			}
			return err
		}
	}
	for k, v := range mix {
		mix[k] = min(max(v, -1), 1)
	}
	s.pcm = audio.ToPCM16(s.pcm[:0], mix)
	s.out = s.out[:0]
	for _, v := range s.pcm {
		s.out = binary.LittleEndian.AppendUint16(s.out, uint16(v))
	}
	if err := sink.Write(s.out); err != nil {
		if s.ctx.Err() != nil {
			return nil // stopping: the sink was closed under us
		}
		return err
	}
	s.bytes.Add(uint64(len(s.out)))
	return nil
}
