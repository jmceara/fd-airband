package engine

import (
	"math"
	"testing"
)

func TestLevelStat(t *testing.T) {
	var s levelStat
	for _, v := range []float64{-30, -32, -28, -30} {
		s.add(v)
	}
	if got := s.std(); math.Abs(got-1.633) > 0.01 {
		t.Errorf("std %.3f", got)
	}
	s.add(math.NaN())
	s.add(-200) // the squelch's floor value: not a level
	if s.n != 4 {
		t.Errorf("n %d: invalid levels must be ignored", s.n)
	}
	s.reset()
	if s.std() != 0 {
		t.Error("reset")
	}
}
