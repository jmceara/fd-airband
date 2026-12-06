package output

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jmceara/fd-airband/config"
	"github.com/jmceara/fd-airband/engine"
	"github.com/jmceara/fd-sdr/driver/iqfile"
)

// IQ snippets: when a channel's squelch opens, its baseband IQ from Pre before
// the opening to Post after it is written as an IQ file (.cs16 + JSON sidecar,
// the fd-sdr iqfile format, so a snippet replays through the iqfile driver)
// for debugging a squelch or a demodulation problem.
//
// Memory is bounded: one ring of Pre per channel (at most MaxChannels rings,
// 4 bytes per complex sample: about 128 KB per channel at 16 kS/s) and at most
// MaxPending captures in flight; an opening while every capture slot is busy is
// skipped and counted. The disk is bounded like a file output's: a free-space
// floor (MinFreeGB) stops new snippets, and a sweep keeps the directory under
// the byte budget and MaxAge, oldest first.

// IQSnippetOptions configures NewIQSnippets.
type IQSnippetOptions struct {
	Dir         string        // required: snippets go to <Dir>/<YYYY-MM-DD>/
	Pre, Post   time.Duration // default 2 s each
	MaxAge      time.Duration // default 7 days
	MinFreeGB   float64       // default config.DefaultMinFreeGB
	MaxChannels int           // rings kept at most (default 64)
	MaxPending  int           // captures in flight at most (default 4)
	SweepEvery  time.Duration // default 10 min
	Guard       DiskGuard     // default: a free-space guard on Dir with MinFreeGB
	Now         func() time.Time
	Logf        func(format string, args ...any)
	// OnFile is told each snippet written (tests).
	OnFile func(path string)
}

// IQSnippetStats are the counters shown in the status.
type IQSnippetStats struct {
	Enabled bool   `json:"enabled"`
	Files   uint64 `json:"files"`   // written since start
	Bytes   uint64 `json:"bytes"`   // written since start
	Skipped uint64 `json:"skipped"` // openings not captured (slots busy, disk low, write error)
	DiskLow bool   `json:"disk_low,omitempty"`
}

// IQSnippets captures snippets; it is the engine's IQSink. Safe for concurrent use.
type IQSnippets struct {
	o IQSnippetOptions

	enabled  atomic.Bool
	maxBytes atomic.Int64

	mu    sync.Mutex
	rings map[string]*iqRing

	slots chan struct{}   // one token per capture in flight
	queue chan *iqCapture // finished captures for the writer

	cancel context.CancelFunc
	wg     sync.WaitGroup
	kick   chan struct{}

	files, bytes, skipped atomic.Uint64
	diskLow               atomic.Bool
	afterMkdir            func()       // tests: runs between making a day directory and writing the file
	total                 atomic.Int64 // bytes in Dir after the last sweep plus those written since
}

type iqRing struct {
	mu     sync.Mutex
	rate   int
	buf    []int16 // interleaved I,Q; len = 2·samples of Pre
	pos    int     // next complex sample written
	filled int     // complex samples held
	cap    *iqCapture
}

type iqCapture struct {
	ch, dev string
	freqHz  int64
	rate    int
	start   time.Time // capture time of the first sample
	data    []int16
	need    int // complex samples still wanted after the opening
}

// NewIQSnippets returns a capturer, disabled until SetEnabled; call Start.
func NewIQSnippets(o IQSnippetOptions) *IQSnippets {
	if o.Pre <= 0 {
		o.Pre = 2 * time.Second
	}
	if o.Post <= 0 {
		o.Post = 2 * time.Second
	}
	if o.MaxAge <= 0 {
		o.MaxAge = 7 * 24 * time.Hour
	}
	if o.MinFreeGB <= 0 {
		o.MinFreeGB = config.DefaultMinFreeGB
	}
	if o.MaxChannels <= 0 {
		o.MaxChannels = 64
	}
	if o.MaxPending <= 0 {
		o.MaxPending = 4
	}
	if o.SweepEvery <= 0 {
		o.SweepEvery = 10 * time.Minute
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logf == nil {
		o.Logf = func(string, ...any) {}
	}
	if o.Guard == nil {
		o.Guard = newFreeGuard(o.Dir, o.MinFreeGB, o.Now)
	}
	s := &IQSnippets{o: o, rings: map[string]*iqRing{}, slots: make(chan struct{}, o.MaxPending),
		queue: make(chan *iqCapture, o.MaxPending), kick: make(chan struct{}, 1)}
	s.maxBytes.Store(512 << 20)
	return s
}

// Dir is the snippets directory.
func (s *IQSnippets) Dir() string { return s.o.Dir }

// SetEnabled switches the capture on or off and sets the disk budget (bytes;
// ≤ 0 keeps the previous one). Off releases every ring and drops the captures
// not finished yet.
func (s *IQSnippets) SetEnabled(on bool, maxBytes int64) {
	if maxBytes > 0 {
		s.maxBytes.Store(maxBytes)
	}
	if s.enabled.Swap(on) == on || on {
		return
	}
	s.mu.Lock()
	rings := s.rings
	s.rings = map[string]*iqRing{}
	s.mu.Unlock()
	for _, r := range rings {
		r.mu.Lock()
		if r.cap != nil {
			r.cap = nil
			<-s.slots
		}
		r.mu.Unlock()
	}
}

// Stats returns the counters.
func (s *IQSnippets) Stats() IQSnippetStats {
	return IQSnippetStats{Enabled: s.enabled.Load(), Files: s.files.Load(), Bytes: s.bytes.Load(),
		Skipped: s.skipped.Load(), DiskLow: s.diskLow.Load()}
}

// IQ takes one block of a channel (engine.IQSink). It copies what it keeps and
// never blocks.
func (s *IQSnippets) IQ(b engine.IQBlock) {
	if !s.enabled.Load() || len(b.Samples) == 0 {
		return
	}
	rate := int(math.Round(b.Rate))
	if rate <= 0 {
		return
	}
	s.mu.Lock()
	r := s.rings[b.Channel]
	if r == nil {
		if len(s.rings) >= s.o.MaxChannels {
			s.mu.Unlock()
			return
		}
		r = &iqRing{}
		s.rings[b.Channel] = r
	}
	s.mu.Unlock()

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.rate != rate {
		if r.cap != nil {
			r.cap = nil
			<-s.slots
		}
		r.rate, r.pos, r.filled = rate, 0, 0
		r.buf = make([]int16, 2*int(s.o.Pre.Seconds()*float64(rate)+0.5))
	}
	if r.cap == nil && b.First {
		s.begin(r, b)
	}
	if c := r.cap; c != nil {
		n := min(len(b.Samples), c.need)
		c.data = appendCS16(c.data, b.Samples[:n])
		if c.need -= n; c.need == 0 {
			r.cap = nil
			s.queue <- c // never blocks: one queue place per slot
		}
	}
	r.push(b.Samples)
}

// begin starts a capture with the ring's history (r.mu held).
func (s *IQSnippets) begin(r *iqRing, b engine.IQBlock) {
	select {
	case s.slots <- struct{}{}:
	default:
		s.skipped.Add(1)
		return
	}
	post := int(s.o.Post.Seconds()*float64(r.rate) + 0.5)
	c := &iqCapture{ch: b.Channel, dev: b.Device, freqHz: b.FreqHz, rate: r.rate, need: post,
		data: make([]int16, 0, 2*(r.filled+post))}
	start := b.At
	if start.IsZero() {
		start = s.o.Now()
	}
	c.start = start.Add(-time.Duration(float64(r.filled) / float64(r.rate) * float64(time.Second)))
	n := len(r.buf) / 2
	first := (r.pos - r.filled + n) % n
	for i := 0; i < r.filled; i++ {
		j := 2 * ((first + i) % n)
		c.data = append(c.data, r.buf[j], r.buf[j+1])
	}
	r.cap = c
}

func (r *iqRing) push(iq []complex64) {
	n := len(r.buf) / 2
	if n == 0 {
		return
	}
	if len(iq) > n {
		iq = iq[len(iq)-n:]
	}
	for _, v := range iq {
		r.buf[2*r.pos], r.buf[2*r.pos+1] = toS16(real(v)), toS16(imag(v))
		if r.pos++; r.pos == n {
			r.pos = 0
		}
	}
	r.filled = min(r.filled+len(iq), n)
}

func appendCS16(dst []int16, iq []complex64) []int16 {
	for _, v := range iq {
		dst = append(dst, toS16(real(v)), toS16(imag(v)))
	}
	return dst
}

// toS16 scales full scale ±1 to int16, clipped.
func toS16(v float32) int16 {
	x := math.Round(float64(v) * 32767)
	return int16(max(-32768, min(32767, x)))
}

// Start runs the writer and the retention sweep until Close.
func (s *IQSnippets) Start(ctx context.Context) {
	ctx, s.cancel = context.WithCancel(ctx)
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer func() {
			if p := recover(); p != nil {
				s.o.Logf("airband: IQ snippet writer stopped: %v", p)
			}
		}()
		t := time.NewTicker(s.o.SweepEvery)
		defer t.Stop()
		s.sweep()
		for {
			select {
			case <-ctx.Done():
				return
			case c := <-s.queue:
				s.write(c)
				<-s.slots
				if s.total.Load() > s.maxBytes.Load() {
					s.sweep()
				}
			case <-t.C:
				s.sweep()
			case <-s.kick:
				s.sweep()
			}
		}
	}()
}

// Close stops the writer; captures not written yet are dropped.
func (s *IQSnippets) Close() {
	if s.cancel != nil {
		s.cancel()
	}
	s.wg.Wait()
}

func (s *IQSnippets) write(c *iqCapture) {
	low := s.o.Guard.Low()
	s.diskLow.Store(low)
	if low {
		s.skipped.Add(1)
		return
	}
	path, err := s.writeFile(c)
	if err != nil {
		s.skipped.Add(1)
		s.o.Logf("airband: IQ snippet of %s: %v", c.ch, err)
		return
	}
	n := uint64(2 * len(c.data))
	s.files.Add(1)
	s.bytes.Add(n)
	s.total.Add(int64(n))
	if s.o.OnFile != nil {
		s.o.OnFile(path)
	}
}

func (s *IQSnippets) writeFile(c *iqCapture) (string, error) {
	at := c.start.UTC()
	day := filepath.Join(s.o.Dir, at.Format("2006-01-02"))
	base := safeName(c.ch) + "_" + at.Format("20060102T150405.000") + "Z"
	raw := make([]byte, 2*len(c.data))
	for i, v := range c.data {
		binary.LittleEndian.PutUint16(raw[2*i:], uint16(v))
	}
	var path string
	err := inDayDir(day, s.afterMkdir, func() error {
		path = filepath.Join(day, base+snippetExt)
		for i := 1; i < 100; i++ {
			if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
				break
			}
			path = filepath.Join(day, fmt.Sprintf("%s_%d%s", base, i, snippetExt))
		}
		return os.WriteFile(path, raw, 0o644)
	})
	if err != nil {
		return "", err
	}
	side := iqfile.Sidecar{CenterHz: c.freqHz, Rate: c.rate, Format: "cs16", CapturedAt: at,
		Samples: int64(len(c.data) / 2), Source: c.dev}
	if err := iqfile.WriteSidecar(iqfile.SidecarPath(path), side); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

const snippetExt = ".cs16"

func isSnippet(name string) bool { return strings.EqualFold(filepath.Ext(name), snippetExt) }

func (s *IQSnippets) sweep() {
	res, _ := Sweep(s.o.Dir, Retention{MaxAge: s.o.MaxAge, MaxBytes: s.maxBytes.Load(), Now: s.o.Now(),
		Match: isSnippet, OnRemove: func(p string) { _ = os.Remove(iqfile.SidecarPath(p)) }})
	s.total.Store(res.Kept)
}

// IQSnippetFile is one snippet on disk.
type IQSnippetFile struct {
	Path    string    `json:"path"` // relative to Dir, slash-separated ("2026-12-02/twr_20261202T101500.000Z.cs16")
	Channel string    `json:"channel"`
	Start   time.Time `json:"start"`
	Bytes   int64     `json:"bytes"`
}

// List returns the snippets on disk, newest first.
func (s *IQSnippets) List() ([]IQSnippetFile, error) {
	var out []IQSnippetFile
	err := filepath.WalkDir(s.o.Dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == s.o.Dir && errors.Is(err, fs.ErrNotExist) {
				return filepath.SkipAll
			}
			return nil
		}
		if d.IsDir() || !isSnippet(d.Name()) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(s.o.Dir, p)
		if err != nil {
			return nil
		}
		f := IQSnippetFile{Path: filepath.ToSlash(rel), Bytes: info.Size(), Start: info.ModTime().UTC()}
		name := strings.TrimSuffix(d.Name(), filepath.Ext(d.Name()))
		if i := strings.LastIndex(name, "_"); i > 0 {
			f.Channel = name[:i]
			if t, err := time.Parse("20060102T150405.000Z", name[i+1:]); err == nil {
				f.Start = t
			}
		}
		out = append(out, f)
		return nil
	})
	slices.SortFunc(out, func(a, b IQSnippetFile) int { return b.Start.Compare(a.Start) })
	return out, err
}

// ErrBadSnippet means a path that is not a snippet (or its sidecar) inside Dir.
var ErrBadSnippet = errors.New("output: not an IQ snippet")

// Resolve maps a relative path from List (or its .json sidecar) to the file on
// disk, refusing anything outside Dir.
func (s *IQSnippets) Resolve(rel string) (string, error) {
	if strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, `\`) || strings.Contains(rel, ":") {
		return "", ErrBadSnippet
	}
	rel = filepath.FromSlash(rel)
	ext := strings.ToLower(filepath.Ext(rel))
	if rel == "" || filepath.IsAbs(rel) || (ext != snippetExt && ext != ".json") {
		return "", ErrBadSnippet
	}
	p := filepath.Join(s.o.Dir, rel)
	r, err := filepath.Rel(s.o.Dir, p)
	if err != nil || r == "." || strings.HasPrefix(r, "..") || filepath.IsAbs(r) {
		return "", ErrBadSnippet
	}
	return p, nil
}
