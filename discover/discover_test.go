package discover

import (
	"math"
	"testing"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/internal/siggen"
	"git.jonis.com.br/jmaurin/fd-sdr/dsp/fft"
)

var t0 = time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)

// tone is a carrier at an absolute frequency, on during [from, to) of every
// period seconds (period 0 = once).
type tone struct {
	hz            int64
	db            float64
	from, to, per float64
}

func (c tone) on(t float64) bool {
	if c.per > 0 {
		t = math.Mod(t, c.per)
	}
	return t >= c.from && t < c.to
}

// run feeds a tracker every 100 ms for seconds with noise and the tones, and
// reports every change to book as dev.
func run(t *testing.T, tr *Tracker, book *Book, dev string, centre int64, rate float64, n int, seconds float64, tones ...tone) {
	t.Helper()
	plan, err := fft.NewPlan(n)
	if err != nil {
		t.Fatal(err)
	}
	g := siggen.New(rate, 7)
	buf := make([]complex64, n)
	tr.Reset(centre, rate, n)
	for k := 0; float64(k)*0.1 < seconds; k++ {
		ts := float64(k) * 0.1
		clear(buf)
		g.Noise(buf, -50)
		for _, c := range tones {
			if c.on(ts) {
				g.AM(buf, float64(c.hz-centre), 900, 0.5, siggen.DB(c.db), 0, 0)
			}
		}
		plan.Forward(buf, buf)
		for _, ch := range tr.Tick(buf, t0.Add(time.Duration(ts*float64(time.Second)))) {
			book.Report(dev, ch)
		}
	}
}

// A carrier that comes and goes on a frequency nobody configured is suggested with its count; a configured one, a
// one-off and a carrier that never stops are not.
func TestTracker_FindsRecurringUnconfiguredCarrier(t *testing.T) {
	const centre, rate, n = 118_900_000, 256_000.0, 2048
	book := NewBook(time.UTC)
	tr := NewTracker(Config{})
	run(t, tr, book, "d0", centre, rate, n, 30,
		tone{hz: 118_875_000, db: -30, from: 1, to: 2.5, per: 4}, // recurring: 8 transmissions
		tone{hz: 118_925_000, db: -30, from: 0.5, to: 2, per: 4}, // recurring but configured
		tone{hz: 118_833_333, db: -30, from: 5, to: 7},           // once
		tone{hz: 118_966_667, db: -35, from: 0, to: 1e9},         // always on
	)
	if c := tr.Candidates(); c < 20 || c > 26 {
		t.Fatalf("%d candidates in a 256 kHz window", c)
	}
	if f := tr.FloorDBFS(); math.IsNaN(f) || f > -40 {
		t.Fatalf("floor %v dBFS", f)
	}
	got := Suggest(book.Entries(t0.Add(30*time.Second)), []int64{118_925_000}, 0)
	if len(got) != 1 || got[0].FreqHz != 118_875_000 || got[0].HitsToday < 7 || got[0].HitsToday > 8 || got[0].Devices[0] != "d0" {
		t.Fatalf("suggestions %+v", got)
	}
	if got[0].PeakSNRDB < 15 {
		t.Fatalf("peak %v dB", got[0].PeakSNRDB)
	}
	all := book.Entries(t0.Add(30 * time.Second))
	for _, e := range all {
		switch e.FreqHz {
		case 118_825_000:
			if e.Hits != 1 {
				t.Fatalf("one-off counted %d", e.Hits)
			}
		case 118_975_000:
			if e.Hits != 1 || !e.OnNow {
				t.Fatalf("continuous carrier %+v", e)
			}
		case 118_875_000, 118_925_000:
		default:
			t.Fatalf("a carrier where there is none: %+v", e)
		}
	}
}

// The DC neighbourhood and frequencies outside the airband are never candidates.
func TestTracker_SkipsDCAndOutOfBand(t *testing.T) {
	tr := NewTracker(Config{})
	tr.Reset(118_000_000, 2_048_000, 16384)
	for _, c := range tr.cands {
		if c.hz < 108_000_000 || c.hz > 137_000_000 || math.Abs(float64(c.hz-118_000_000)) < DefaultDCGuardHz {
			t.Fatalf("candidate %d", c.hz)
		}
		if c.k0 < 0 || c.k0+c.nb > 16384 || (c.k0 < 16384/2 && c.k0+c.nb > 16384/2) {
			t.Fatalf("band %d..%d", c.k0, c.k0+c.nb)
		}
	}
	tr.Reset(107_000_000, 2_048_000, 16384) // 107.0 ± 0.82 MHz: below 108 MHz
	if tr.Candidates() != 0 {
		t.Fatalf("%d candidates below the airband", tr.Candidates())
	}
}

// Two dongles on the same window (diversity) report the same transmission a moment apart: it counts once. A relay's
// short gap does not make a second transmission either.
func TestBook_DeduplicatesDongles(t *testing.T) {
	b := NewBook(time.UTC)
	at := func(s float64) time.Time { return t0.Add(time.Duration(s * float64(time.Second))) }
	b.Report("d0", Change{FreqHz: 118_000_000, On: true, At: at(0)})
	b.Report("d1", Change{FreqHz: 118_000_000, On: true, At: at(0.02)})
	b.Report("d0", Change{FreqHz: 118_000_000, At: at(3), Dur: 3 * time.Second})
	b.Report("d1", Change{FreqHz: 118_000_000, At: at(3.1), Dur: 3 * time.Second})
	b.Report("d0", Change{FreqHz: 118_000_000, On: true, At: at(3.5)}) // 0.4 s later: the same
	b.Report("d0", Change{FreqHz: 118_000_000, At: at(5), Dur: 1500 * time.Millisecond})
	b.Report("d1", Change{FreqHz: 118_000_000, On: true, At: at(9)}) // a new one
	b.Leave("d1", at(10))
	e := b.Entries(at(11))
	if len(e) != 1 || e[0].Hits != 2 || e[0].HitsToday != 2 || len(e[0].Devices) != 2 || e[0].OnNow {
		t.Fatalf("%+v", e)
	}
	// the next day starts from zero today
	if e := b.Entries(at(86400)); e[0].HitsToday != 0 || e[0].Hits != 2 {
		t.Fatalf("next day %+v", e)
	}
	if !b.Dismiss(118_000_000) || b.Dismiss(2) {
		t.Fatal("dismiss")
	}
	if s := Suggest(b.Entries(at(11)), nil, 1); len(s) != 0 {
		t.Fatalf("dismissed suggested: %+v", s)
	}
}

// A signal on the air most of the time (runs of minutes) is not traffic.
func TestBook_ContinuousIsNotSuggested(t *testing.T) {
	b := NewBook(time.UTC)
	s := 0.0
	for i := 0; i < 4; i++ {
		b.Report("d0", Change{FreqHz: 118_500_000, On: true, At: t0.Add(time.Duration(s) * time.Second)})
		s += 600
		b.Report("d0", Change{FreqHz: 118_500_000, At: t0.Add(time.Duration(s) * time.Second), Dur: 600 * time.Second})
		s += 5
	}
	e := b.Entries(t0.Add(time.Hour))
	if !e[0].Continuous() || len(Suggest(e, nil, 1)) != 0 {
		t.Fatalf("%+v", e)
	}
	// near a configured channel: never
	b.Report("d0", Change{FreqHz: 118_008_333, On: true, At: t0})
	for _, x := range Suggest(b.Entries(t0), []int64{118_000_000}, 1) {
		if x.FreqHz == 118_000_000 {
			t.Fatal("suggested next to a configured channel")
		}
	}
}

func TestMedian(t *testing.T) {
	for _, v := range [][]float64{{3}, {2, 1}, {5, 1, 4, 2, 3}, {1, 1, 1, 9, 9}, {7, 3, 3, 3, 8, 1}} {
		w := append([]float64(nil), v...)
		got := median(w)
		s := append([]float64(nil), v...)
		for i := range s {
			for j := i + 1; j < len(s); j++ {
				if s[j] < s[i] {
					s[i], s[j] = s[j], s[i]
				}
			}
		}
		if got != s[len(s)/2] {
			t.Fatalf("median %v = %v want %v", v, got, s[len(s)/2])
		}
	}
}

func TestTracker_TickAllocatesNothing(t *testing.T) {
	tr := NewTracker(Config{})
	tr.Reset(125_000_000, 2_048_000, 16384)
	bins := make([]complex64, 16384)
	for i := range bins {
		bins[i] = complex(float32(i%7), 1)
	}
	at := t0
	if a := testing.AllocsPerRun(50, func() { at = at.Add(100 * time.Millisecond); tr.Tick(bins, at) }); a != 0 {
		t.Fatalf("%v allocations per tick", a)
	}
}

// BenchmarkTracker_Tick is the cost of one tick on a 2.048 MS/s window (16384-point FFT, ~200 candidates); the engine
// runs it at most 10 times a second per dongle.
func BenchmarkTracker_Tick(b *testing.B) {
	tr := NewTracker(Config{})
	tr.Reset(125_000_000, 2_048_000, 16384)
	bins := make([]complex64, 16384)
	g := siggen.New(2_048_000, 1)
	g.Noise(bins, -40)
	at := t0
	b.ReportAllocs()
	for b.Loop() {
		at = at.Add(100 * time.Millisecond)
		tr.Tick(bins, at)
	}
}

// SetMinOn: a carrier that is on for 1 s is counted by default and not with a 2 s minimum; one that is on for 3 s is
// counted with both.
func TestTracker_SetMinOn(t *testing.T) {
	const centre, rate, n = 118_900_000, 256_000.0, 2048
	hits := func(minOn time.Duration, from, to float64) int {
		book := NewBook(time.UTC)
		tr := NewTracker(Config{})
		tr.SetMinOn(minOn)
		run(t, tr, book, "d0", centre, rate, n, 20, tone{hz: 118_875_000, db: -30, from: from, to: to, per: 5})
		for _, e := range book.Entries(t0.Add(20 * time.Second)) {
			if e.FreqHz == 118_875_000 {
				return e.Hits
			}
		}
		return 0
	}
	if h := hits(0, 1, 2); h < 3 {
		t.Errorf("1 s carrier: %d hits by default", h)
	}
	if h := hits(2*time.Second, 1, 2); h != 0 {
		t.Errorf("1 s carrier: %d hits with a 2 s minimum", h)
	}
	if h := hits(2*time.Second, 0.5, 3.5); h < 3 {
		t.Errorf("3 s carrier: %d hits with a 2 s minimum", h)
	}
}

// Report snaps what the FFT heard to the 25 kHz channel grid, merges the neighbouring slots of one carrier
// and drops what falls outside 118.000-136.975 MHz (119.5333 is not a channel).
func TestBook_SnapsToChannelGrid(t *testing.T) {
	cases := []struct {
		in   int64
		want int64
		ok   bool
	}{
		{119_533_333, 119_525_000, true}, {119_566_667, 119_575_000, true}, {119_550_000, 119_550_000, true},
		{118_008_333, 118_000_000, true}, {117_991_667, 118_000_000, true}, {117_980_000, 117_975_000, false},
		{136_975_000, 136_975_000, true}, {136_991_667, 137_000_000, false}, {88_000_000, 88_000_000, false},
	}
	for _, c := range cases {
		if got, ok := Snap(c.in); ok != c.ok || (ok && got != c.want) {
			t.Errorf("Snap(%d) = %d,%v want %d,%v", c.in, got, ok, c.want, c.ok)
		}
	}
	b := NewBook(time.UTC)
	for i, hz := range []int64{117_991_667, 118_000_000, 118_008_333} { // one strong carrier seen in three bins
		at := t0.Add(time.Duration(i) * 10 * time.Second)
		b.Report("d0", Change{FreqHz: hz, On: true, At: at, SNRDB: float64(10 + i)})
		b.Report("d0", Change{FreqHz: hz, At: at.Add(2 * time.Second), Dur: 2 * time.Second})
	}
	b.Report("d0", Change{FreqHz: 117_950_000, On: true, At: t0}) // below the band
	e := b.Entries(t0.Add(time.Minute))
	if len(e) != 1 || e[0].FreqHz != 118_000_000 || e[0].Hits != 3 || e[0].PeakSNRDB < 12 {
		t.Fatalf("%+v", e)
	}
}
