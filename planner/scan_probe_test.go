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
