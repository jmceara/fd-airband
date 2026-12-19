package activity

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/jmceara/fd-airband/engine"
)

// LoggerOptions configures NewLogger.
type LoggerOptions struct {
	// MaxAge prunes rows older than this (default 30 days; < 0 keeps forever).
	MaxAge time.Duration
	// Logf receives write failures (nil = discarded).
	Logf func(format string, args ...any)
	// Now is the wall clock (tests); default time.Now.
	Now func() time.Time
	// Aircraft, when set, lists the aircraft near channel's area at the moment a transmission opens (lowest
	// first, then nearest). Runs on the logger goroutine: it must answer from memory. Nil = none stored.
	Aircraft func(channel string, at time.Time) []Aircraft
	// Linked, when set, is told every row that got its recording (ID, Channel, Start, DurationMs, File): the
	// transcription queue. Runs on the logger goroutine: it must not block.
	Linked func(Entry)
	// Side, when set, marks each transmission "ground", "aircraft" or "uncertain" from its signal. Runs on the logger
	// goroutine and answers from memory.
	Side func(channel string, levelDB, stdDB float64, nearbyKm float64) string
}

// DefaultMaxAge is the activity retention when none is configured.
const DefaultMaxAge = 30 * 24 * time.Hour

// linkTTL is how long a transmission waits for its recording (or a
// recording for its transmission): the two arrive from different goroutines
// (engine events vs. the file output), in either order.
const linkTTL = 2 * time.Minute

// Logger writes one activity row per transmission from the engine's squelch
// events and links each row to its recording. All state lives on the Run
// goroutine; FileWritten/FileRemoved only enqueue.
type Logger struct {
	s *Store
	o LoggerOptions

	files chan fileNote

	written, dropped, failed atomic.Uint64

	open    map[string]*pending // by channel: transmission in progress
	recent  map[txKey]linked    // inserted rows still accepting their file
	orphans map[txKey]linked    // files whose transmission is not closed/known yet
}

type txKey struct {
	ch    string
	start int64 // UnixNano of the capture time where the squelch opened
}

type pending struct {
	origMs int64 // start (ms) of the transmission this one repeats, 0 = not a repeat
	e      Entry
	file   string
	stdDB  float64 // spread of the level within the transmission (from the close event)
}

type linked struct {
	orig int64 // a repeat note waiting for its row: start_ms of the original
	id   int64
	dur  int64 // duration_ms of the row
	file string
	at   time.Time
}

type fileNote struct {
	ch, path string
	start    time.Time
	removed  bool
	orig     time.Time // repeat: the start of the transmission this one repeats
	repeat   bool
}

// NewLogger returns a logger writing to s; call Run.
func NewLogger(s *Store, o LoggerOptions) *Logger {
	if o.MaxAge == 0 {
		o.MaxAge = DefaultMaxAge
	}
	if o.Logf == nil {
		o.Logf = func(string, ...any) {}
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Logger{s: s, o: o, files: make(chan fileNote, 256), open: map[string]*pending{},
		recent: map[txKey]linked{}, orphans: map[txKey]linked{}}
}

// FileWritten tells the logger a per-transmission recording of channel ch,
// which started at start, is complete at path. Never blocks.
func (l *Logger) FileWritten(ch string, start time.Time, path string) {
	l.enqueue(fileNote{ch: ch, start: start, path: path})
}

// Repeated tells the logger the transmission of channel ch that started at start repeats the one that started at orig:
// its recording was not kept. Never blocks.
func (l *Logger) Repeated(ch string, start, orig time.Time) {
	l.enqueue(fileNote{ch: ch, start: start, orig: orig, repeat: true})
}

// FileRemoved tells the logger path no longer exists. Never blocks.
func (l *Logger) FileRemoved(path string) {
	l.enqueue(fileNote{path: path, removed: true})
}

func (l *Logger) enqueue(n fileNote) {
	select {
	case l.files <- n:
	default:
		l.dropped.Add(1)
	}
}

// Stats are the logger's counters: rows written, notifications dropped,
// database failures.
func (l *Logger) Stats() (written, dropped, failed uint64) {
	return l.written.Load(), l.dropped.Load(), l.failed.Load()
}

// Run consumes events (from engine.Subscribe) until ctx ends or events is
// closed. What is already queued then is still processed, and transmissions
// left open are written as cut.
func (l *Logger) Run(ctx context.Context, events <-chan engine.Event) {
	housekeep := time.NewTicker(30 * time.Second)
	defer housekeep.Stop()
	// Database writes must not fail because shutdown began mid-select: ctx
	// only ends the loop, never a write.
	db := context.WithoutCancel(ctx)
	l.prune(db)
	lastPrune := l.o.Now()
	defer l.flushOpen()
	for {
		select {
		case <-ctx.Done():
			l.drain(events)
			return
		case ev, ok := <-events:
			if !ok {
				// The notes already queued are processed too: a repeat or file note sent before the
				// close must not be lost because select picked the closed channel first.
				l.drain(nil)
				return
			}
			if ev.Kind == engine.EventSquelch {
				l.squelch(db, ev)
			}
		case n := <-l.files:
			l.file(db, n)
		case <-housekeep.C:
			l.expire()
			if l.o.Now().Sub(lastPrune) >= time.Hour {
				l.prune(db)
				lastPrune = l.o.Now()
			}
		}
	}
}

// drain processes what is queued at shutdown, without waiting for more.
func (l *Logger) drain(events <-chan engine.Event) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				events = nil
				continue
			}
			if ev.Kind == engine.EventSquelch {
				l.squelch(ctx, ev)
			}
		case n := <-l.files:
			l.file(ctx, n)
		default:
			return
		}
	}
}

func (l *Logger) squelch(ctx context.Context, ev engine.Event) {
	if ev.Open {
		if p := l.open[ev.Channel]; p != nil {
			// The close of the previous one was lost (subscriber overflow).
			p.e.Cut = true
			p.e.DurationMs = max(ev.Time.Sub(p.e.Start).Milliseconds(), 0)
			l.insert(ctx, p)
		}
		p := &pending{e: Entry{Start: ev.Time, Channel: ev.Channel, Device: ev.Device,
			LevelDB: ev.LevelDB, SNRDB: ev.SNRDB}}
		if l.o.Aircraft != nil {
			p.e.Aircraft = l.o.Aircraft(ev.Channel, ev.Time)
		}
		l.open[ev.Channel] = p
		return
	}
	p := l.open[ev.Channel]
	delete(l.open, ev.Channel)
	if ev.Short {
		return // below min_tx: not a transmission worth a row
	}
	if p == nil {
		// The open event was lost: rebuild the start from the duration.
		p = &pending{e: Entry{Start: ev.Time.Add(-ev.Duration), Channel: ev.Channel, Device: ev.Device,
			LevelDB: ev.LevelDB, SNRDB: ev.SNRDB}}
	}
	p.e.DurationMs = ev.Duration.Milliseconds()
	if ev.Cut || ev.Duration <= 0 {
		p.e.Cut = ev.Cut
		p.e.DurationMs = max(ev.Time.Sub(p.e.Start).Milliseconds(), p.e.DurationMs)
	}
	// The onset carries the transmission's level; the close sees the tail.
	p.e.LevelDB = max(p.e.LevelDB, ev.LevelDB)
	p.e.SNRDB = max(p.e.SNRDB, ev.SNRDB)
	p.stdDB = ev.LevelStdDB
	l.insert(ctx, p)
}

func (l *Logger) insert(ctx context.Context, p *pending) {
	k := txKey{p.e.Channel, p.e.Start.UnixNano()}
	if o, ok := l.orphans[k]; ok && p.file == "" {
		p.file = o.file
		if o.orig != 0 {
			p.origMs = o.orig
		}
		delete(l.orphans, k)
	}
	p.e.File = p.file
	if l.o.Side != nil && p.e.Side == "" {
		near := 0.0
		for _, a := range p.e.Aircraft {
			if a.AltFt != nil && *a.AltFt > 0 && (near == 0 || a.DistKm < near) {
				near = a.DistKm
			}
		}
		p.e.Side = l.o.Side(p.e.Channel, p.e.LevelDB, p.stdDB, near)
	}
	if err := l.s.Insert(ctx, &p.e); err != nil {
		l.failed.Add(1)
		l.o.Logf("airband activity: insert %s: %v", p.e.Channel, err)
		return
	}
	l.written.Add(1)
	if p.origMs != 0 {
		if err := l.s.SetRepeat(ctx, p.e.ID, p.e.Channel, p.origMs); err != nil {
			l.failed.Add(1)
			l.o.Logf("airband activity: repeat %s: %v", p.e.Channel, err)
		}
		return
	}
	if p.e.File == "" {
		l.recent[k] = linked{id: p.e.ID, dur: p.e.DurationMs, at: l.o.Now()}
	} else if l.o.Linked != nil {
		l.o.Linked(p.e)
	}
}

func (l *Logger) file(ctx context.Context, n fileNote) {
	if n.repeat {
		l.repeat(ctx, n)
		return
	}
	if n.removed {
		if _, err := l.s.ClearFile(ctx, n.path); err != nil {
			l.failed.Add(1)
			l.o.Logf("airband activity: unlink %s: %v", n.path, err)
		}
		return
	}
	k := txKey{n.ch, n.start.UnixNano()}
	if p := l.open[n.ch]; p != nil && p.e.Start.UnixNano() == k.start {
		p.file = n.path
		return
	}
	if r, ok := l.recent[k]; ok {
		delete(l.recent, k)
		if err := l.s.SetFile(ctx, r.id, n.path); err != nil {
			l.failed.Add(1)
			l.o.Logf("airband activity: link %s: %v", n.path, err)
		} else if l.o.Linked != nil {
			l.o.Linked(Entry{ID: r.id, Channel: n.ch, Start: n.start, DurationMs: r.dur, File: n.path})
		}
		return
	}
	l.orphans[k] = linked{file: n.path, at: l.o.Now()}
}

func (l *Logger) expire() {
	now := l.o.Now()
	for k, v := range l.recent {
		if now.Sub(v.at) > linkTTL {
			delete(l.recent, k)
		}
	}
	for k, v := range l.orphans {
		if now.Sub(v.at) > linkTTL {
			delete(l.orphans, k) // a continuous file or a lost event: no row to link
		}
	}
}

func (l *Logger) prune(ctx context.Context) {
	if l.o.MaxAge < 0 {
		return
	}
	if _, err := l.s.Prune(ctx, l.o.Now().Add(-l.o.MaxAge)); err != nil {
		l.failed.Add(1)
		l.o.Logf("airband activity: prune: %v", err)
	}
}

// flushOpen writes transmissions still open at shutdown as cut.
func (l *Logger) flushOpen() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	now := l.o.Now()
	for ch, p := range l.open {
		p.e.Cut = true
		p.e.DurationMs = max(now.Sub(p.e.Start).Milliseconds(), 0)
		l.insert(ctx, p)
		delete(l.open, ch)
	}
}

// repeat links a repeated transmission to its original, whichever of the row and the note arrives first.
func (l *Logger) repeat(ctx context.Context, n fileNote) {
	k := txKey{n.ch, n.start.UnixNano()}
	if p := l.open[n.ch]; p != nil && p.e.Start.UnixNano() == k.start {
		p.origMs = n.orig.UnixMilli()
		return
	}
	if r, ok := l.recent[k]; ok {
		delete(l.recent, k)
		if err := l.s.SetRepeat(ctx, r.id, n.ch, n.orig.UnixMilli()); err != nil {
			l.failed.Add(1)
			l.o.Logf("airband activity: repeat %s: %v", n.ch, err)
		}
		return
	}
	l.orphans[k] = linked{orig: n.orig.UnixMilli(), at: l.o.Now()}
}
