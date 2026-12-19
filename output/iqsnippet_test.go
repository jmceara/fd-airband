package output

import (
	"context"
	"encoding/binary"
	"github.com/jmceara/fd-airband/internal/testtmp"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jmceara/fd-airband/engine"
	"github.com/jmceara/fd-sdr/driver/iqfile"
)

type guardFunc func() bool

func (g guardFunc) Low() bool { return g() }

const snipRate = 1000 // a small channel rate keeps the test cheap; the code is rate-agnostic

// feed sends n samples of channel ch in blocks of 100, sample value = its index
// (scaled into ±1), with first marking the block that starts at sample open.
func feed(s *IQSnippets, ch string, from, n, open int, t0 time.Time) {
	for i := from; i < from+n; i += 100 {
		b := make([]complex64, 100)
		for k := range b {
			v := float32(i+k) / 32767
			b[k] = complex(v, -v)
		}
		s.IQ(engine.IQBlock{Channel: ch, Device: "d0", FreqHz: 121_500_000, Rate: snipRate, Samples: b,
			At: t0.Add(time.Duration(i) * time.Second / snipRate), First: i == open, Open: i >= open})
	}
}

func newSnips(t *testing.T, o IQSnippetOptions) (*IQSnippets, chan string) {
	t.Helper()
	files := make(chan string, 16)
	o.Dir = testtmp.Dir(t)
	if o.Guard == nil {
		o.Guard = guardFunc(func() bool { return false })
	}
	o.OnFile = func(p string) { files <- p }
	s := NewIQSnippets(o)
	s.Start(context.Background())
	t.Cleanup(s.Close)
	return s, files
}

func waitFile(t *testing.T, files chan string) string {
	t.Helper()
	select {
	case p := <-files:
		return p
	case <-time.After(10 * time.Second):
		t.Fatal("no snippet written")
		return ""
	}
}

// A snippet holds Pre before the opening and Post after it, in order, as a
// cs16 file with a sidecar the iqfile driver accepts.
func TestIQSnippets_PrePostAndFormat(t *testing.T) {
	s, files := newSnips(t, IQSnippetOptions{})
	s.SetEnabled(true, 0)
	t0 := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	feed(s, "emg", 0, 6000, 3000, t0) // open at 3 s: keeps 1..3 s before and 3..5 s after
	path := waitFile(t, files)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) != 4*4000 {
		t.Fatalf("%d bytes, want 4 s × 1000 S/s × 4 B", len(raw))
	}
	for i := 0; i < 4000; i++ {
		re := int16(binary.LittleEndian.Uint16(raw[4*i:]))
		im := int16(binary.LittleEndian.Uint16(raw[4*i+2:]))
		if re != int16(1000+i) || im != -re {
			t.Fatalf("sample %d = (%d,%d), want %d", i, re, im, 1000+i)
		}
	}
	side, err := iqfile.ReadSidecar(iqfile.SidecarPath(path))
	if err != nil {
		t.Fatal(err)
	}
	if side.Rate != snipRate || side.CenterHz != 121_500_000 || side.Format != "cs16" || side.Samples != 4000 ||
		!side.CapturedAt.Equal(t0.Add(time.Second)) || side.Source != "d0" {
		t.Fatalf("sidecar %+v", side)
	}
	if filepath.Base(filepath.Dir(path)) != "2026-12-02" || filepath.Base(path) != "emg_20261202T100001.000Z.cs16" {
		t.Fatalf("path %s", path)
	}
	list, err := s.List()
	if err != nil || len(list) != 1 || list[0].Channel != "emg" || list[0].Bytes != 16000 ||
		list[0].Path != "2026-12-02/emg_20261202T100001.000Z.cs16" {
		t.Fatalf("list %+v %v", list, err)
	}
	if p, err := s.Resolve(list[0].Path); err != nil || p != path {
		t.Fatalf("resolve %q %v", p, err)
	}
	for _, bad := range []string{"", "../x.cs16", "/etc/x.cs16", "2026-12-02/emg.wav", "../../a.json"} {
		if _, err := s.Resolve(bad); err == nil {
			t.Errorf("Resolve(%q) accepted", bad)
		}
	}
	if st := s.Stats(); !st.Enabled || st.Files != 1 || st.Bytes != 16000 || st.Skipped != 0 {
		t.Fatalf("stats %+v", st)
	}
}

// Memory stays bounded: a ring never holds more than Pre, rings stop at
// MaxChannels, captures stop at MaxPending (the rest are counted as skipped),
// and switching off releases everything.
func TestIQSnippets_Bounds(t *testing.T) {
	s := NewIQSnippets(IQSnippetOptions{Dir: testtmp.Dir(t), MaxChannels: 2, MaxPending: 1,
		Guard: guardFunc(func() bool { return false })}) // writer not started: captures stay pending
	s.SetEnabled(true, 0)
	t0 := time.Unix(0, 0)
	feed(s, "a", 0, 10_000, -1, t0)
	s.mu.Lock()
	r := s.rings["a"]
	s.mu.Unlock()
	if len(r.buf) != 2*2000 || r.filled != 2000 {
		t.Fatalf("ring of %d values, %d samples: want 2 s at 1000 S/s", len(r.buf), r.filled)
	}
	feed(s, "b", 0, 500, 200, t0)         // takes the only capture slot
	feed(s, "c", 0, 500, 200, t0)         // a third channel: no ring
	feed(s, "a", 10_000, 500, 10_100, t0) // slot busy: skipped
	s.mu.Lock()
	n := len(s.rings)
	s.mu.Unlock()
	if n != 2 {
		t.Fatalf("%d rings, want MaxChannels = 2", n)
	}
	if st := s.Stats(); st.Skipped != 1 {
		t.Fatalf("skipped %d, want 1", st.Skipped)
	}
	s.SetEnabled(false, 0)
	s.mu.Lock()
	n = len(s.rings)
	s.mu.Unlock()
	if n != 0 || len(s.slots) != 0 {
		t.Fatalf("off: %d rings, %d slots held", n, len(s.slots))
	}
	feed(s, "a", 0, 500, 100, t0) // off: nothing kept
	s.mu.Lock()
	n = len(s.rings)
	s.mu.Unlock()
	if n != 0 {
		t.Fatal("a disabled capturer kept a ring")
	}
}

// The disk guard stops snippets; the byte budget keeps the newest.
func TestIQSnippets_DiskGuardAndBudget(t *testing.T) {
	var low atomic.Bool
	low.Store(true)
	asked := make(chan bool, 16)
	s, files := newSnips(t, IQSnippetOptions{Pre: time.Second, Post: time.Second, Guard: guardFunc(func() bool {
		v := low.Load()
		asked <- v
		return v
	})})
	s.SetEnabled(true, 0)
	t0 := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	feed(s, "emg", 0, 3000, 1500, t0)
	feed(s, "emg", 3000, 3000, 4500, t0)
	for range 2 {
		select {
		case <-asked:
		case <-time.After(10 * time.Second):
			t.Fatal("the writer did not consult the disk guard")
		}
	}
	low.Store(false)
	// Budget of 1.5 snippets (8000 B each): after three, only the newest stays.
	s.SetEnabled(true, 12_000)
	var last string
	for i := range 3 {
		start := 10_000 + 3000*i
		feed(s, "emg", start, 3000, start+1500, t0)
		last = waitFile(t, files)
	}
	s.Close() // the writer is idle and gone: sweep here, deterministically
	if st := s.Stats(); st.Skipped != 2 || st.Files != 3 || st.DiskLow {
		t.Fatalf("stats %+v", st)
	}
	s.sweep()
	list, err := s.List()
	if err != nil || len(list) != 1 {
		t.Fatalf("%d snippets left over the budget (%v)", len(list), err)
	}
	if p, _ := s.Resolve(list[0].Path); p != last {
		t.Fatalf("kept %s, want the newest %s", p, last)
	}
	if _, err := os.Stat(iqfile.SidecarPath(last)); err != nil {
		t.Fatalf("the newest lost its sidecar: %v", err)
	}
	all, _ := filepath.Glob(filepath.Join(s.Dir(), "*", "*.json"))
	if len(all) != 1 {
		t.Fatalf("sidecars left: %v", all)
	}
}
