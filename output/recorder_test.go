package output

import (
	"context"
	"github.com/jmceara/fd-airband/internal/testtmp"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jmceara/fd-airband/audio"
	"github.com/jmceara/fd-airband/config"
	"github.com/jmceara/fd-airband/opus"
)

type guardFlag struct{ low atomic.Bool }

func (g *guardFlag) Low() bool { return g.low.Load() }

type recSink struct {
	mu   sync.Mutex
	recs []Recording
}

func (s *recSink) add(r Recording) { s.mu.Lock(); s.recs = append(s.recs, r); s.mu.Unlock() }
func (s *recSink) list() []Recording {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Recording(nil), s.recs...)
}

var t0 = time.Date(2026, 11, 29, 10, 59, 58, 500e6, time.UTC)

func frame(src string, at time.Time, n int, open, first, closed bool) *Frame {
	s := make([]float32, n)
	for i := range s {
		s[i] = 0.25
	}
	return &Frame{Source: src, Rate: 8000, Samples: s, Open: open, First: first, Closed: closed, At: at}
}

func newRec(t *testing.T, c config.FileOut, o RecorderOptions) (*Recorder, *recSink) {
	t.Helper()
	sink := &recSink{}
	o.OnFile = sink.add
	if c.Dir == "" {
		c.Dir = testtmp.Dir(t)
	}
	r := NewRecorder("rec", c, o)
	if err := r.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Stop() })
	return r, sink
}

func readSamples(t *testing.T, path string) int {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rate, pcm, err := audio.ReadWAV(f)
	if err != nil || rate != 8000 {
		t.Fatalf("%s: rate %d err %v", path, rate, err)
	}
	return len(pcm)
}

func wavFiles(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".wav") {
			out = append(out, p)
		}
		return nil
	})
	sort.Strings(out)
	return out
}

// Per transmission: a file from the First block to the close; a short one is
// discarded; a cut (empty Closed frame) ends the file; sources do not mix.
func TestRecorder_PerTransmission(t *testing.T) {
	r, sink := newRec(t, config.FileOut{PerTransmission: true}, RecorderOptions{})
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(r.Write(frame("twr", t0, 160, false, false, false))) // squelch closed: nothing
	must(r.Write(frame("twr", t0, 160, true, true, false)))
	must(r.Write(frame("app", t0, 80, true, true, false)))
	must(r.Write(frame("twr", t0, 160, true, false, false)))
	must(r.Write(frame("twr", t0, 160, false, false, true))) // closes twr: 480 samples
	must(r.Write(frame("twr", t0, 160, false, false, false)))
	// A short transmission is discarded.
	short := frame("twr", t0.Add(5*time.Second), 160, true, true, false)
	must(r.Write(short))
	f := frame("twr", t0.Add(5*time.Second), 160, false, false, true)
	f.Short = true
	must(r.Write(f))
	// app is cut by the scan: an empty Closed frame.
	must(r.Write(&Frame{Source: "app", Rate: 8000, Closed: true, At: t0}))

	recs := sink.list()
	if len(recs) != 2 {
		t.Fatalf("recordings %+v, want twr and app", recs)
	}
	if recs[0].Source != "twr" || !recs[0].Start.Equal(t0) || readSamples(t, recs[0].Path) != 480 ||
		recs[0].Duration != 60*time.Millisecond {
		t.Errorf("twr recording %+v", recs[0])
	}
	if recs[1].Source != "app" || readSamples(t, recs[1].Path) != 80 {
		t.Errorf("app recording %+v", recs[1])
	}
	if want := filepath.Join(r.Dir(), "2026-11-29", "twr_20261129T105958.500Z.wav"); recs[0].Path != want {
		t.Errorf("path %s, want %s", recs[0].Path, want)
	}
	if files := wavFiles(t, r.Dir()); len(files) != 2 {
		t.Errorf("files on disk %v (short one must be deleted)", files)
	}
	if d := r.Status(); d.Files != 2 || d.Skipped != 1 || d.Active != 0 {
		t.Errorf("status %+v", d)
	}
}

// A low disk skips new transmissions but finishes the one in progress.
func TestRecorder_DiskGuard(t *testing.T) {
	g := &guardFlag{}
	r, sink := newRec(t, config.FileOut{PerTransmission: true}, RecorderOptions{Guard: g})
	r.Write(frame("twr", t0, 160, true, true, false))
	g.low.Store(true)
	r.Write(frame("twr", t0, 160, true, false, false))
	r.Write(frame("twr", t0, 160, false, false, true))
	r.Write(frame("twr", t0.Add(time.Minute), 160, true, true, false))
	r.Write(frame("twr", t0.Add(time.Minute), 160, false, false, true))
	if recs := sink.list(); len(recs) != 1 || readSamples(t, recs[0].Path) != 480 {
		t.Fatalf("recordings %+v", recs)
	}
	if d := r.Status(); !d.DiskLow || d.Skipped != 1 {
		t.Errorf("status %+v", d)
	}
}

// Continuous: everything is written (squelch closed too), split at the hour.
func TestRecorder_ContinuousHourly(t *testing.T) {
	r, sink := newRec(t, config.FileOut{PerTransmission: false}, RecorderOptions{})
	r.Write(frame("twr", t0, 160, false, false, false))
	r.Write(frame("twr", t0.Add(time.Second), 160, true, true, false))
	r.Write(frame("twr", t0.Add(2*time.Second), 160, false, false, true)) // 11:00:00.5
	r.Write(frame("twr", t0.Add(3*time.Second), 160, false, false, false))
	r.Stop()
	recs := sink.list()
	if len(recs) != 2 || readSamples(t, recs[0].Path) != 320 || readSamples(t, recs[1].Path) != 320 {
		t.Fatalf("recordings %+v", recs)
	}
}

// Idle close: a source that stops sending is closed by Tick.
func TestRecorder_IdleClose(t *testing.T) {
	var now atomic.Int64
	now.Store(t0.UnixNano())
	clock := func() time.Time { return time.Unix(0, now.Load()) }
	r, sink := newRec(t, config.FileOut{PerTransmission: true}, RecorderOptions{Now: clock, IdleClose: 5 * time.Second})
	r.Write(frame("twr", t0, 160, true, true, false))
	now.Add(int64(4 * time.Second))
	r.Tick(clock())
	if len(sink.list()) != 0 {
		t.Fatal("closed before IdleClose")
	}
	now.Add(int64(2 * time.Second))
	r.Tick(clock())
	if len(sink.list()) != 1 {
		t.Fatal("not closed after IdleClose")
	}
}

func TestRecorder_RejectsUnavailableFormat(t *testing.T) {
	r := NewRecorder("x", config.FileOut{Dir: testtmp.Dir(t), Format: "mp3"},
		RecorderOptions{FFmpeg: filepath.Join(testtmp.Dir(t), "no-ffmpeg")})
	if err := r.Start(context.Background()); err == nil || !strings.Contains(err.Error(), "not found") {
		r.Stop()
		t.Fatalf("mp3 without an encoder: %v", err)
	}
	r2 := NewRecorder("y", config.FileOut{Dir: testtmp.Dir(t), Format: "flac"}, RecorderOptions{})
	if err := r2.Start(context.Background()); err == nil {
		r2.Stop()
		t.Fatal("flac accepted")
	}
}

// format mp3: each transmission is an .mp3 written by the (stand-in) ffmpeg
// from the PCM on its stdin; the file path is its last argument.
func TestRecorder_MP3ThroughFFmpeg(t *testing.T) {
	exe, outPath := fakeProgram(t, "ok")
	r, sink := newRec(t, config.FileOut{PerTransmission: true, Format: "mp3"}, RecorderOptions{FFmpeg: exe, Guard: &guardFlag{}})
	r.Write(frame("twr", t0, 800, true, true, false))
	r.Write(frame("twr", t0, 800, false, false, true))
	recs := sink.list()
	if len(recs) != 1 || !strings.HasSuffix(recs[0].Path, ".mp3") || recs[0].Duration != 200*time.Millisecond {
		t.Fatalf("recordings %+v", recs)
	}
	pcm, _ := os.ReadFile(outPath)
	args, _ := os.ReadFile(outPath + ".args")
	if len(pcm) != 3200 || !strings.HasSuffix(strings.TrimSpace(string(args)), recs[0].Path) {
		t.Fatalf("encoder got %d bytes, args %q", len(pcm), args)
	}
}

// format opus: a valid .ogg per transmission, encoded in process.
func TestRecorder_OpusFile(t *testing.T) {
	if err := opus.Available(); err != nil {
		t.Skipf("libopus not available here: %v", err)
	}
	r, sink := newRec(t, config.FileOut{PerTransmission: true, Format: "opus"}, RecorderOptions{Guard: &guardFlag{}})
	r.Write(frame("twr", t0, 8000, true, true, false))
	r.Write(frame("twr", t0, 800, false, false, true))
	recs := sink.list()
	if len(recs) != 1 || !strings.HasSuffix(recs[0].Path, ".ogg") || recs[0].Duration != 1100*time.Millisecond {
		t.Fatalf("recordings %+v", recs)
	}
	b, err := os.ReadFile(recs[0].Path)
	if err != nil || !strings.HasPrefix(string(b), "OggS") || !strings.Contains(string(b[:80]), "OpusHead") ||
		int64(len(b)) != recs[0].Bytes {
		t.Fatalf("file %d bytes (reported %d), err %v", len(b), recs[0].Bytes, err)
	}
}

// The built-in guard: under min_free_gb the recorder stands down (status
// disk_low, a log line), and resumes by itself when space is back; the free
// space is read at most every 5 s.
func TestRecorder_FreeSpaceGuard(t *testing.T) {
	var free atomic.Uint64
	free.Store(500 << 20)  // 0.5 GB
	var nowNs atomic.Int64 // read by the retention goroutine too
	nowNs.Store(t0.UnixNano())
	now := func() time.Time { return time.Unix(0, nowNs.Load()).UTC() }
	var reads atomic.Int32
	var logs []string
	r := NewRecorder("rec", config.FileOut{Dir: testtmp.Dir(t), PerTransmission: true},
		RecorderOptions{Now: now, Logf: func(f string, a ...any) { logs = append(logs, f) }})
	g := r.o.Guard.(*freeGuard)
	g.free = func(string) (uint64, error) { reads.Add(1); return free.Load(), nil }
	if err := r.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Stop() })
	r.Write(frame("twr", now(), 800, true, true, true))
	r.Write(frame("twr", now(), 800, true, true, true))
	if st := r.Status(); !st.DiskLow || st.Files != 0 || st.Skipped != 2 || reads.Load() != 1 || len(logs) != 1 {
		t.Fatalf("low disk: status %+v, %d reads, logs %v", st, reads.Load(), logs)
	}
	free.Store(2 << 30)
	nowNs.Add(int64(6 * time.Second))
	r.Write(frame("twr", now(), 800, true, true, true))
	if st := r.Status(); st.DiskLow || st.Files != 1 || len(logs) != 2 {
		t.Fatalf("space back: status %+v, logs %v", st, logs)
	}
}

func touch(t *testing.T, path string, size int, mod time.Time) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
}

// Retention: by age, then oldest first down to the size limit; open files
// and non-recordings are never touched; empty day directories go.
func TestSweep_AgeThenSize(t *testing.T) {
	dir := testtmp.Dir(t)
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	old := filepath.Join(dir, "2026-11-01", "a.wav")
	touch(t, old, 100, now.Add(-28*24*time.Hour))
	f1 := filepath.Join(dir, "2026-11-28", "b.wav")
	f2 := filepath.Join(dir, "2026-11-28", "c.wav")
	f3 := filepath.Join(dir, "2026-11-29", "d.wav")
	open := filepath.Join(dir, "2026-11-27", "open.wav")
	note := filepath.Join(dir, "2026-11-01", "..", "notes.txt")
	touch(t, open, 100, now.Add(-50*time.Hour))
	touch(t, f1, 100, now.Add(-30*time.Hour))
	touch(t, f2, 100, now.Add(-20*time.Hour))
	touch(t, f3, 100, now.Add(-time.Hour))
	touch(t, note, 100, now.Add(-90*24*time.Hour))
	var removed []string
	res, err := Sweep(dir, Retention{MaxAge: 7 * 24 * time.Hour, MaxBytes: 250, Now: now,
		Skip: func(p string) bool { return p == open }, OnRemove: func(p string) { removed = append(removed, p) }})
	if err != nil {
		t.Fatal(err)
	}
	// a: too old. Then 400 bytes > 250: open (oldest) is skipped, b and c go → 200.
	want := []string{old, f1, f2}
	if res.Removed != 3 || res.Freed != 300 || res.Kept != 200 || strings.Join(removed, ",") != strings.Join(want, ",") {
		t.Fatalf("result %+v removed %v", res, removed)
	}
	for _, p := range []string{open, f3, note} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s removed: %v", p, err)
		}
	}
	for _, d := range []string{"2026-11-01", "2026-11-28"} {
		if _, err := os.Stat(filepath.Join(dir, d)); !os.IsNotExist(err) {
			t.Errorf("empty dir %s kept", d)
		}
	}
	if res, _ := Sweep(filepath.Join(dir, "missing"), Retention{MaxAge: time.Hour, Now: now}); res.Removed != 0 {
		t.Error("missing dir")
	}
}

// The recorder's own sweep honours max_gb and reports removals.
func TestRecorder_RetentionBySize(t *testing.T) {
	dir := testtmp.Dir(t)
	for i, d := range []string{"2026-11-20", "2026-11-21", "2026-11-22"} {
		touch(t, filepath.Join(dir, d, "x.wav"), 400<<10, t0.Add(time.Duration(i-10)*time.Hour))
	}
	var removed atomic.Int32
	r, _ := newRec(t, config.FileOut{Dir: dir, PerTransmission: true, MaxGB: 1.0 / 1024}, // 1 MiB
		RecorderOptions{OnRemove: func(string) { removed.Add(1) }})
	waitUntil(t, "the start-up sweep", func() bool { return r.Status().Removed == 1 })
	if removed.Load() != 1 || len(wavFiles(t, dir)) != 2 {
		t.Fatalf("removed %d, files %v", removed.Load(), wavFiles(t, dir))
	}
}
