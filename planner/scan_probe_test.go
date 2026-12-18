package planner

import (
	"testing"
	"time"
)

func ms(n int) time.Duration { return time.Duration(n) * time.Millisecond }

func TestScanner_ProbeLeavesAnEmptyWindowEarly(t *testing.T) {
	s := NewScanner([]int{0, 1}, []bool{false, false}, ScanConfig{Dwell: ms(120), Probe: ms(40)})
	s.StepProbe(0, false, false, true)
	if _, ch := s.StepProbe(ms(30), false, true, false); ch {
		t.Fatal("left before the probe time")
	}
	if _, ch := s.StepProbe(ms(60), false, false, true); ch {
		t.Fatal("left a window that is not measured yet")
	}
	if w, ch := s.StepProbe(ms(60), false, true, false); !ch || w != 1 {
		t.Fatalf("empty measured window not left after the probe: %d %v", w, ch)
	}
}

func TestScanner_ProbeKeepsAWindowWithACarrierForTheDwell(t *testing.T) {
	s := NewScanner([]int{0, 1}, []bool{false, false}, ScanConfig{Dwell: ms(120), Probe: ms(40)})
	s.StepProbe(0, false, false, true)
	if _, ch := s.StepProbe(ms(60), false, true, true); ch {
		t.Fatal("left a window that shows a carrier")
	}
	if _, ch := s.StepProbe(ms(60), true, true, false); ch {
		t.Fatal("left a window with the squelch open")
	}
	if _, ch := s.StepProbe(ms(120), false, true, true); !ch {
		t.Fatal("did not move on after the dwell")
	}
}

func TestScanner_ProbeOffIsTheOldBehaviour_Regression2026(t *testing.T) {
	s := NewScanner([]int{0, 1}, []bool{false, false}, ScanConfig{Dwell: ms(120)})
	s.StepProbe(0, false, false, true)
	if _, ch := s.StepProbe(ms(100), false, true, false); ch {
		t.Fatal("probe off must keep the whole dwell")
	}
	if _, ch := s.Step(ms(120), false); !ch {
		t.Fatal("dwell elapsed")
	}
}

func TestScanner_ByActivityVisitsTheBusyWindowMoreOften(t *testing.T) {
	cfg := ScanConfig{Dwell: ms(100), ByActivity: true}
	s := NewScanner([]int{0, 1, 2}, []bool{false, false, false}, cfg)
	counts := map[int]int{}
	now := time.Duration(0)
	s.Step(now, false)
	for range 400 {
		now += ms(25)
		w := s.Window()
		busy := w == 1 // window 1 always holds a transmission for one step, then goes quiet
		nw, ch := s.Step(now, busy && s.entered == now-ms(25))
		_ = nw
		if ch {
			counts[s.Window()]++
		}
	}
	if counts[1] <= counts[0] || counts[1] <= counts[2] {
		t.Errorf("busy window not favoured: %v", counts)
	}
	if counts[0] == 0 || counts[2] == 0 {
		t.Errorf("a quiet window starved: %v", counts)
	}
}

func TestScanner_ByActivityQuietPlanIsRoundRobin(t *testing.T) {
	s := NewScanner([]int{0, 1, 2}, []bool{false, false, false}, ScanConfig{Dwell: ms(100), ByActivity: true})
	s.Step(0, false)
	var order []int
	for i := 1; i <= 6; i++ {
		w, ch := s.Step(ms(100*i), false)
		if !ch {
			t.Fatal("no move")
		}
		order = append(order, w)
	}
	for i, w := range order {
		if want := (i + 1) % 3; w != want {
			t.Fatalf("order %v: not round-robin", order)
		}
	}
}

func TestBuild_FasterDonglesNeedFewerWindows(t *testing.T) {
	cs := chans(118.1, 121.5, 124.3, 127.0, 130.4, 133.0, 135.9)
	slow := Build(cs, []Device{{ID: "a", SampleRate: 2_048_000}}, Options{})
	fast := Build(cs, []Device{{ID: "a", SampleRate: 10_000_000}}, Options{})
	if len(fast.Windows) >= len(slow.Windows) || len(fast.Windows) != 3 {
		t.Errorf("windows at 2.048 MS/s: %d, at 10 MS/s: %d (want 3: 17.8 MHz over an 8 MHz span)", len(slow.Windows), len(fast.Windows))
	}
}

func TestBuild_RevisitIsExplained(t *testing.T) {
	cs := chans(118.1, 132.0)
	if p := Build(cs, devs("a"), Options{}); p.Revisit != "round-robin" {
		t.Errorf("revisit %q", p.Revisit)
	}
	if p := Build(cs, devs("a"), Options{Scan: ScanConfig{ByActivity: true}}); p.Revisit != "activity" {
		t.Errorf("revisit %q", p.Revisit)
	}
}
