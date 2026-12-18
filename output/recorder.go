package output

import (
	"context"
	"errors"
	"fmt"
	"github.com/jmceara/fd-airband/fingerprint"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jmceara/fd-airband/audio"
	"github.com/jmceara/fd-airband/config"
	"github.com/jmceara/fd-airband/opus"
)

// Recording is a finished (or, on Stop, cut) recording file.
type Recording struct {
	Source   string
	Start    time.Time // capture time of its first block (= the squelch open event time per transmission)
	Path     string
	Duration time.Duration
	Bytes    int64
}

// RecorderOptions are the parts of a file output that come from the host,
// not from airband.json.
type RecorderOptions struct {
	// BaseDir resolves a relative file.dir (the config directory in practice).
	BaseDir string
	// Guard, when set, stops new recordings while the disk is low. Unset,
	// the recorder guards its own disk with file.min_free_gb (default 1 GB).
	Guard DiskGuard
	// FFmpeg is the MP3 encoder program (format "mp3"; default "ffmpeg").
	FFmpeg string
	// Logf receives operational messages (nil = discarded).
	Logf func(format string, args ...any)
	// OnFile is called (on the output goroutine) when a recording is complete;
	// the activity log attaches it to its transmission. Must not block.
	OnFile func(Recording)
	// OnRemove is called (on the retention goroutine) for each file retention
	// deleted, so the activity log can drop its link. Must not block.
	OnRemove func(path string)
	// SweepEvery is the retention cadence (default 10 min). A sweep also runs
	// at Start and whenever the bytes written since the last one would exceed
	// max_gb.
	SweepEvery time.Duration
	// IdleClose closes a per-transmission recording whose source sent nothing
	// for this long (channel removed, engine stopped). Default 5 s.
	IdleClose time.Duration
	// SkipRepeats says whether source drops a recording that repeats an earlier one (an automatic bulletin heard again).
	// Nil = never. The host must answer false for an emergency watch channel.
	SkipRepeats func(source string) bool
	// OnRepeat is called (on the output goroutine) for a recording dropped as a repeat of orig. Must not block.
	OnRepeat func(repeat, orig Recording)
	// Now is the wall clock (tests); default time.Now.
	Now func() time.Time
}

// FileFactory returns the Factory of the "file" type.
func FileFactory(o RecorderOptions) Factory {
	return func(c config.Output) (Output, error) {
		if c.File == nil {
			return nil, errors.New("file output without a \"file\" block")
		}
		return NewRecorder(c.ID, *c.File, o), nil
	}
}

// Recorder is the "file" output: a WAV per transmission (default) or a
// continuous WAV per source split hourly, kept within max_age_days and max_gb.
// Files live in <dir>/<YYYY-MM-DD>/<source>_<YYYYMMDDTHHMMSS.mmm>Z.wav (UTC).
type Recorder struct {
	memory map[string]*fingerprint.Memory // the latest bulletins of each source (output goroutine only)
	id     string
	cfg    config.FileOut
	o      RecorderOptions
	dir    string
	recs   map[string]*recording // by source (output goroutine only)
	mono   []float32             // downmix scratch (output goroutine only)

	sweepKick chan struct{}
	ctx       context.Context // encoder processes (mp3) live within it
	cancel    context.CancelFunc
	wg        sync.WaitGroup

	afterMkdir  func() // tests: runs between making a day directory and creating the file
	afterCreate func() // tests: runs as soon as a recording file exists

	bytes, files, skipped, removed, repeats atomic.Uint64
	active                                  atomic.Int32
	diskLow                                 atomic.Bool
	sinceSweep, lastTotal                   atomic.Int64
}

type recording struct {
	fp      *fingerprint.Builder
	w       track
	release func() // lets retention have the file again
	path    string
	start   time.Time
	last    time.Time // wall time of the last frame (idle close)
	hour    time.Time // continuous: the hour this file covers
}

// NewRecorder returns a file output; Start opens nothing until audio arrives.
func NewRecorder(id string, c config.FileOut, o RecorderOptions) *Recorder {
	if o.SweepEvery <= 0 {
		o.SweepEvery = 10 * time.Minute
	}
	if o.IdleClose <= 0 {
		o.IdleClose = 5 * time.Second
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.FFmpeg == "" {
		o.FFmpeg = "ffmpeg"
	}
	if o.Logf == nil {
		o.Logf = func(string, ...any) {}
	}
	dir := c.Dir
	if !filepath.IsAbs(dir) && o.BaseDir != "" {
		dir = filepath.Join(o.BaseDir, dir)
	}
	if o.Guard == nil {
		o.Guard = newFreeGuard(dir, c.MinFree(), o.Now)
	}
	return &Recorder{id: id, cfg: c, o: o, dir: dir, recs: map[string]*recording{}, memory: map[string]*fingerprint.Memory{},
		sweepKick: make(chan struct{}, 1)}
}

// Dir is the resolved recordings directory.
func (r *Recorder) Dir() string { return r.dir }

// Start creates the directory and starts the retention goroutine.
func (r *Recorder) Start(ctx context.Context) error {
	switch r.cfg.Format {
	case "", FormatWAV:
	case FormatOpus:
		if err := opus.Available(); err != nil {
			return fmt.Errorf("file format opus: %w", err)
		}
	case FormatMP3:
		if err := lookProgram(r.o.FFmpeg, "the mp3 file format encodes with an external ffmpeg"); err != nil {
			return err
		}
	default:
		return fmt.Errorf("file format %q: must be wav, opus or mp3", r.cfg.Format)
	}
	if err := os.MkdirAll(r.dir, 0o755); err != nil {
		return err
	}
	ctx, r.cancel = context.WithCancel(ctx)
	r.ctx = ctx
	r.wg.Add(1)
	go r.retentionLoop(ctx)
	return nil
}

// Stop closes every open recording (a cut transmission is kept and reported)
// and stops retention.
func (r *Recorder) Stop() error {
	var err error
	for src := range r.recs {
		err = errors.Join(err, r.finish(src, false))
	}
	if r.cancel != nil {
		r.cancel()
	}
	r.wg.Wait()
	return err
}

// Write records one frame. A stereo frame (a mixer) is recorded as its mono
// downmix: recordings are mono WAV.
func (r *Recorder) Write(f *Frame) error {
	if f.Channels == 2 {
		g := *f
		r.mono = audio.Downmix(r.mono, f.Samples)
		g.Samples, g.Channels = r.mono, 1
		f = &g
	}
	low := r.o.Guard != nil && r.o.Guard.Low()
	if r.diskLow.Swap(low) != low {
		if low {
			r.o.Logf("airband output %s: disk low (under %.1f GB free in %s): recording paused", r.id, r.cfg.MinFree(), r.dir)
		} else {
			r.o.Logf("airband output %s: disk space back: recording resumed", r.id)
		}
	}
	if r.cfg.PerTransmission {
		return r.writeTx(f, low)
	}
	return r.writeContinuous(f, low)
}

func (r *Recorder) writeTx(f *Frame, low bool) error {
	rec := r.recs[f.Source]
	if rec != nil && (f.First || rec.w.Rate() != f.Rate) {
		// A new transmission (or a rate change) while one is open: close it.
		if err := r.finish(f.Source, false); err != nil {
			return err
		}
		rec = nil
	}
	// A block that is open (or opens and closes at once) starts a file; an
	// open block without First means the output joined mid-transmission
	// (just started or restarted): record from here.
	if rec == nil && (f.Open || f.First) && len(f.Samples) > 0 {
		if low {
			if f.First {
				r.skipped.Add(1)
			}
			return nil
		}
		var err error
		if rec, err = r.create(f.Source, f.At, f.Rate); err != nil {
			return err
		}
	}
	if rec == nil {
		return nil
	}
	if err := r.append(rec, f.Samples); err != nil {
		r.finish(f.Source, false)
		return err
	}
	if f.Closed || !f.Open {
		return r.finish(f.Source, f.Short)
	}
	return nil
}

func (r *Recorder) writeContinuous(f *Frame, low bool) error {
	rec := r.recs[f.Source]
	hour := f.At.UTC().Truncate(time.Hour)
	if rec != nil && (low || !rec.hour.Equal(hour) || rec.w.Rate() != f.Rate) {
		if err := r.finish(f.Source, false); err != nil {
			return err
		}
		rec = nil
	}
	if low || len(f.Samples) == 0 {
		return nil
	}
	if rec == nil {
		var err error
		if rec, err = r.create(f.Source, f.At, f.Rate); err != nil {
			return err
		}
		rec.hour = hour
	}
	if err := r.append(rec, f.Samples); err != nil {
		r.finish(f.Source, false)
		return err
	}
	return nil
}

// Tick closes per-transmission recordings whose source went quiet.
func (r *Recorder) Tick(time.Time) {
	now := r.o.Now()
	for src, rec := range r.recs {
		if now.Sub(rec.last) >= r.o.IdleClose {
			r.finish(src, false)
		}
	}
}

func (r *Recorder) create(source string, at time.Time, rate int) (*recording, error) {
	if at.IsZero() {
		at = r.o.Now()
	}
	at = at.UTC()
	day := filepath.Join(r.dir, at.Format("2006-01-02"))
	base := safeName(source) + "_" + at.Format("20060102T150405.000") + "Z"
	ext := formatExt(r.cfg.Format)
	var path string
	var w track
	var release func()
	// open creates the file, claimed first so that no sweep sees it unclaimed.
	open := func(p string) (err error) {
		path, release = p, claimFile(p)
		if w, err = r.createTrack(p, rate); err != nil {
			release()
		}
		return err
	}
	err := inDayDir(day, r.afterMkdir, func() error {
		err := open(filepath.Join(day, base+ext))
		for i := 1; errors.Is(err, os.ErrExist) && i < 100; i++ {
			err = open(filepath.Join(day, fmt.Sprintf("%s_%d%s", base, i, ext)))
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if r.afterCreate != nil {
		r.afterCreate()
	}
	rec := &recording{w: w, release: release, path: path, start: at, last: r.o.Now()}
	if r.cfg.PerTransmission && r.o.SkipRepeats != nil && r.o.SkipRepeats(source) {
		rec.fp = fingerprint.NewBuilder(rate)
	}
	r.recs[source] = rec
	r.active.Add(1)
	r.bytes.Add(uint64(w.FileBytes()))
	return rec, nil
}

func (r *Recorder) createTrack(path string, rate int) (track, error) {
	switch r.cfg.Format {
	case FormatOpus:
		return createOpus(path, rate)
	case FormatMP3:
		ctx := r.ctx
		if ctx == nil {
			ctx = context.Background()
		}
		return createMP3(ctx, r.o.FFmpeg, path, rate)
	}
	w, err := audio.CreateWAV(path, rate)
	if err != nil {
		return nil, err
	}
	return wavTrack{w}, nil
}

func (r *Recorder) append(rec *recording, s []float32) error {
	rec.last = r.o.Now()
	if len(s) == 0 {
		return nil
	}
	if rec.fp != nil {
		rec.fp.Feed(s)
	}
	before := rec.w.FileBytes()
	err := rec.w.WriteFloat(s)
	n := rec.w.FileBytes() - before
	r.bytes.Add(uint64(n))
	if r.cfg.MaxGB > 0 && r.sinceSweep.Add(n)+r.lastTotal.Load() > int64(r.cfg.MaxGB*(1<<30)) {
		select {
		case r.sweepKick <- struct{}{}:
		default:
		}
	}
	return err
}

// finish closes source's recording; discard deletes it (a transmission
// shorter than min_tx).
func (r *Recorder) finish(source string, discard bool) error {
	rec := r.recs[source]
	if rec == nil {
		return nil
	}
	delete(r.recs, source)
	r.active.Add(-1)
	err := rec.w.Close()
	rec.release()
	if discard || rec.w.Samples() == 0 {
		os.Remove(rec.path)
		r.skipped.Add(1)
		return err
	}
	if err != nil {
		return err
	}
	done := Recording{Source: source, Start: rec.start, Path: rec.path, Bytes: rec.w.FileBytes(),
		Duration: time.Duration(rec.w.Samples()) * time.Second / time.Duration(rec.w.Rate())}
	if rec.fp != nil {
		mem := r.memory[source]
		if mem == nil {
			mem = fingerprint.NewMemory(8)
			r.memory[source] = mem
		}
		if orig, repeat := mem.Check(rec.fp.Finish(), done); repeat {
			os.Remove(rec.path)
			r.repeats.Add(1)
			if r.o.OnRepeat != nil {
				r.o.OnRepeat(done, orig.(Recording))
			}
			return nil
		}
	}
	r.files.Add(1)
	if r.o.OnFile != nil {
		r.o.OnFile(done)
	}
	return nil
}

// Status is the recorder's live detail.
func (r *Recorder) Status() Detail {
	return Detail{Bytes: r.bytes.Load(), Files: r.files.Load(), Active: int(r.active.Load()),
		Repeats: r.repeats.Load(), Skipped: r.skipped.Load(), Removed: r.removed.Load(), DiskLow: r.diskLow.Load()}
}

func (r *Recorder) retentionLoop(ctx context.Context) {
	defer r.wg.Done()
	t := time.NewTicker(r.o.SweepEvery)
	defer t.Stop()
	for {
		r.sweep()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-r.sweepKick:
		}
	}
}

func (r *Recorder) sweep() {
	maxAge := time.Duration(r.cfg.MaxAgeDays) * 24 * time.Hour
	maxBytes := int64(r.cfg.MaxGB * (1 << 30))
	res, err := Sweep(r.dir, Retention{MaxAge: maxAge, MaxBytes: maxBytes, Now: r.o.Now(), OnRemove: r.o.OnRemove})
	r.removed.Add(uint64(res.Removed))
	r.lastTotal.Store(res.Kept)
	r.sinceSweep.Store(0)
	_ = err // best effort: an unreadable entry is retried on the next sweep
}

// safeName makes a source id usable in a file name ("mix:sbsp" → "mix-sbsp").
func safeName(s string) string {
	return strings.Map(func(c rune) rune {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_', c == '.':
			return c
		}
		return '-'
	}, s)
}
