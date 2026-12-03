package planner

import (
	"encoding/json"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func mhz(f float64) int64 { return int64(f*1e6 + 0.5) }

// chans names each channel after its frequency: 118.1 → "118_1".
func chans(fs ...float64) []Channel {
	out := make([]Channel, len(fs))
	for i, f := range fs {
		out[i] = Channel{ID: strings.ReplaceAll(strconv.FormatFloat(f, 'f', -1, 64), ".", "_"), FreqHz: mhz(f)}
	}
	return out
}

func devs(ids ...string) []Device {
	out := make([]Device, len(ids))
	for i, id := range ids {
		out[i] = Device{ID: id}
	}
	return out
}

func state(p Plan, id string) ChannelPlan {
	for _, c := range p.Channels {
		if c.ID == id {
			return c
		}
	}
	return ChannelPlan{}
}

func TestBuild_Table(t *testing.T) {
	g118 := []float64{118.1, 118.3, 118.7, 119.1}
	g132 := []float64{132.0, 132.45}
	cases := []struct {
		name      string
		chs       []Channel
		devs      []Device
		mode      string
		windows   int
		states    map[string]string // channel id → state
		devModes  []string
		cycleMs   int // of the first scanning device, 0 = none
		summaryIn string
	}{
		{name: "all channels in one window, one dongle", chs: chans(g118...), devs: devs("a"),
			mode: ModeFixed, windows: 1, devModes: []string{ModeFixed},
			states: map[string]string{"118_1": StateLive, "119_1": StateLive}},
		{name: "two groups, one dongle: scan", chs: chans(append(g118, g132...)...), devs: devs("a"),
			mode: ModeScan, windows: 2, devModes: []string{ModeScan}, cycleMs: 240,
			states: map[string]string{"118_3": StateScan, "132_45": StateScan}},
		{name: "two groups, two dongles: fixed", chs: chans(append(g118, g132...)...), devs: devs("b", "a"),
			mode: ModeFixed, windows: 2, devModes: []string{ModeFixed, ModeFixed},
			states: map[string]string{"118_3": StateLive, "132_45": StateLive}},
		{name: "three dongles for two windows: one idle", chs: chans(append(g118, g132...)...),
			devs: devs("a", "b", "c"), mode: ModeFixed, windows: 2,
			devModes: []string{ModeFixed, ModeFixed, ModeIdle}},
		{name: "no dongle: everything uncovered", chs: chans(g118...), devs: nil, mode: ModeNone, windows: 1,
			states: map[string]string{"118_1": StateUncovered}, summaryIn: "4 uncovered"},
		{name: "no channel", chs: nil, devs: devs("a"), mode: ModeNone, windows: 0, devModes: []string{ModeIdle}},
	}
	for _, tc := range cases {
		p := Build(tc.chs, tc.devs, Options{})
		if p.Mode != tc.mode || len(p.Windows) != tc.windows {
			t.Errorf("%s: mode %s with %d windows, want %s with %d (%s)", tc.name, p.Mode, len(p.Windows),
				tc.mode, tc.windows, p.Summary)
			continue
		}
		for id, want := range tc.states {
			if got := state(p, id).State; got != want {
				t.Errorf("%s: channel %s %s, want %s", tc.name, id, got, want)
			}
		}
		for i, want := range tc.devModes {
			if p.Devices[i].Mode != want {
				t.Errorf("%s: device %s mode %s, want %s", tc.name, p.Devices[i].Device, p.Devices[i].Mode, want)
			}
		}
		if tc.cycleMs > 0 && p.Devices[0].CycleMs != tc.cycleMs {
			t.Errorf("%s: cycle %d ms, want %d", tc.name, p.Devices[0].CycleMs, tc.cycleMs)
		}
		if tc.summaryIn != "" && !strings.Contains(p.Summary, tc.summaryIn) {
			t.Errorf("%s: summary %q", tc.name, p.Summary)
		}
	}
}

// Priority wins a dedicated dongle; the others scan what is left.
func TestBuild_PriorityGetsDedicatedDongle(t *testing.T) {
	chs := chans(118.1, 118.3, 125.5, 132.0)
	chs[2].Priority = true
	p := Build(chs, devs("a", "b"), Options{})
	if p.Mode != ModeMixed {
		t.Fatalf("mode %s: %s", p.Mode, p.Summary)
	}
	if s := state(p, "125_5"); s.State != StateLive || s.Device != "a" {
		t.Errorf("priority channel %+v, want live on a", s)
	}
	for _, id := range []string{"118_1", "132"} {
		if s := state(p, id); s.State != StateScan || s.Device != "b" {
			t.Errorf("channel %s %+v, want scanned on b", id, s)
		}
	}
	// With one dongle the priority window is scanned like the rest.
	p1 := Build(chs, devs("a"), Options{})
	if s := state(p1, "125_5"); s.State != StateScan {
		t.Errorf("one dongle: priority channel %+v", s)
	}
}

// A dongle lost turns a fixed plan into a scan; back, it is fixed again.
func TestBuild_ReplanOnDongleLostAndBack(t *testing.T) {
	chs := chans(118.1, 121.5, 132.0)
	full := Build(chs, devs("a", "b", "c"), Options{})
	lost := Build(chs, devs("a", "c"), Options{})
	back := Build(chs, devs("a", "b", "c"), Options{})
	if full.Mode != ModeFixed || lost.Mode != ModeMixed || back.Mode != ModeFixed {
		t.Fatalf("modes %s → %s → %s", full.Mode, lost.Mode, back.Mode)
	}
	for _, c := range lost.Channels {
		if c.State == StateUncovered || c.Device == "b" {
			t.Errorf("after losing b: %+v", c)
		}
	}
	fj, _ := json.Marshal(full)
	bj, _ := json.Marshal(back)
	if string(fj) != string(bj) {
		t.Error("plan is not deterministic")
	}
}

// Windows are sized for the smallest sample rate among the dongles.
func TestBuild_SmallestSampleRateSizesWindows(t *testing.T) {
	chs := chans(118.0, 119.0) // 1 MHz + 16 kHz apart
	wide := Build(chs, []Device{{ID: "a", SampleRate: 2_400_000}}, Options{})
	if len(wide.Windows) != 1 {
		t.Fatalf("2.4 MS/s (usable 1.92 MHz): %d windows", len(wide.Windows))
	}
	mixed := Build(chs, []Device{{ID: "a", SampleRate: 2_400_000}, {ID: "b", SampleRate: 1_024_000}}, Options{})
	if len(mixed.Windows) != 2 || mixed.Mode != ModeFixed {
		t.Fatalf("1.024 MS/s in the set: %d windows, %s", len(mixed.Windows), mixed.Mode)
	}
}

// Property: every channel is in exactly one window, every window fits the
// span and keeps every channel off the DC guard.
func TestWindows_CoverAndRespectDCGuard(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	g := geometry{half: usableHalfSpan(DefaultSampleRate, DefaultSpanFraction), guard: DefaultDCGuardHz,
		width: DefaultChannelHz}
	for trial := range 300 {
		n := 1 + r.IntN(30)
		chs := make([]Channel, n)
		for i := range chs {
			// 8.33 kHz raster between 118 and 137 MHz, clustered sometimes.
			base := 118.0 + float64(r.IntN(4))*4
			chs[i] = Channel{ID: string(rune('A'+i%26)) + string(rune('a'+i/26)),
				FreqHz: mhz(base) + int64(r.IntN(240))*8333}
		}
		ws := windows(chs, g)
		seen := map[string]int{}
		for _, w := range ws {
			var fs []int64
			for _, id := range w.Channels {
				seen[id]++
				i := slices.IndexFunc(chs, func(c Channel) bool { return c.ID == id })
				fs = append(fs, chs[i].FreqHz)
			}
			slices.Sort(fs)
			if !g.fits(w.CentreHz, fs) {
				t.Fatalf("trial %d: window %+v does not fit", trial, w)
			}
		}
		for _, c := range chs {
			if seen[c.ID] != 1 {
				t.Fatalf("trial %d: channel %s in %d windows", trial, c.ID, seen[c.ID])
			}
		}
	}
}

func TestPlan_JSON(t *testing.T) {
	chs := chans(118.1, 132.0)
	p := Build(chs, devs("a"), Options{})
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{`"mode":"scan"`, `"centre_hz":`, `"cycle_ms":240`, `"state":"scan"`, `"revisit_ms":240`, `"summary":`} {
		if !strings.Contains(string(b), k) {
			t.Errorf("JSON lacks %s: %s", k, b)
		}
	}
	var back Plan
	if err := json.Unmarshal(b, &back); err != nil || back.Mode != p.Mode || len(back.Channels) != 2 {
		t.Errorf("round trip: %v %+v", err, back)
	}
}

// run steps the scanner every 10 ms from `from` to `to`, open(t) giving the
// squelch, and returns the window entered at each change.
func run(s *Scanner, from, to time.Duration, open func(time.Duration) bool) []int {
	var seq []int
	for t := from; t <= to; t += 10 * time.Millisecond {
		if w, ch := s.Step(t, open(t)); ch {
			seq = append(seq, w)
		}
	}
	return seq
}

func never(time.Duration) bool { return false }

func TestScanner_DwellAndRoundRobin(t *testing.T) {
	s := NewScanner([]int{4, 5, 6}, []bool{false, false, false}, ScanConfig{})
	seq := run(s, 0, 600*time.Millisecond, never)
	// Changes at 120, 240, 360, 480, 600 ms.
	if !slices.Equal(seq, []int{5, 6, 4, 5, 6}) {
		t.Fatalf("sequence %v", seq)
	}
}

func TestScanner_HoldAndMaxHold(t *testing.T) {
	s := NewScanner([]int{0, 1}, []bool{false, false}, ScanConfig{MaxHold: time.Second})
	// Window 0 busy for 3 s: hold, but only for MaxHold.
	busy := func(t time.Duration) bool { return t < 3*time.Second }
	seq := run(s, 0, 1500*time.Millisecond, func(t time.Duration) bool { return busy(t) && s.Window() == 0 })
	if len(seq) == 0 || seq[0] != 1 {
		t.Fatalf("did not leave the busy window after max hold: %v", seq)
	}
	s2 := NewScanner([]int{0, 1}, []bool{false, false}, ScanConfig{})
	if seq := run(s2, 0, 5*time.Second, func(time.Duration) bool { return s2.Window() == 0 }); len(seq) != 0 {
		t.Fatalf("left a busy window before max hold: %v", seq)
	}
	if !s2.Holding() {
		t.Error("not holding")
	}
}

func TestScanner_PriorityHeldAndRevisited(t *testing.T) {
	// Window 9 is priority among 8 normal windows: 9 × 120 ms > 1 s, so the
	// revisit puts it back in the cycle every second.
	idx := []int{9, 1, 2, 3, 4, 5, 6, 7, 8}
	prio := []bool{true, false, false, false, false, false, false, false, false}
	s := NewScanner(idx, prio, ScanConfig{MaxHold: time.Second})
	var visits []time.Duration
	for t := time.Duration(0); t <= 10*time.Second; t += 10 * time.Millisecond {
		if w, ch := s.Step(t, false); ch && w == 9 {
			visits = append(visits, t)
		}
	}
	for i := 1; i < len(visits); i++ {
		if d := visits[i] - visits[i-1]; d > 1200*time.Millisecond {
			t.Fatalf("priority revisited after %v", d)
		}
	}
	// A busy priority window is held past MaxHold.
	s2 := NewScanner(idx, prio, ScanConfig{MaxHold: time.Second})
	if seq := run(s2, 0, 5*time.Second, func(time.Duration) bool { return s2.Window() == 9 }); len(seq) != 0 {
		t.Fatalf("left a busy priority window: %v", seq)
	}
}

func TestScanner_SingleWindowNeverMoves(t *testing.T) {
	s := NewScanner([]int{3}, []bool{false}, ScanConfig{})
	if seq := run(s, 0, time.Second, never); len(seq) != 0 || s.Window() != 3 {
		t.Fatalf("moved: %v", seq)
	}
}

// TestWindows_SameFrequencyShareOneWindow: two channels on one frequency (another mode, or just a copy) are allowed and
// land in the same window, in id order.
func TestWindows_SameFrequencyShareOneWindow(t *testing.T) {
	g := geometry{half: usableHalfSpan(DefaultSampleRate, DefaultSpanFraction), guard: DefaultDCGuardHz, width: DefaultChannelHz}
	ws := windows([]Channel{{ID: "b", FreqHz: 118_000_000}, {ID: "a", FreqHz: 118_000_000}, {ID: "c", FreqHz: 118_500_000}}, g)
	if len(ws) != 1 || len(ws[0].Channels) != 3 || ws[0].Channels[0] != "a" || ws[0].Channels[1] != "b" {
		t.Fatalf("windows = %+v", ws)
	}
}
