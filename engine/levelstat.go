package engine

import "math"

// levelStat accumulates the mean and the spread of a level (Welford) over one transmission.
type levelStat struct {
	n        int
	mean, m2 float64
}

func (s *levelStat) reset() { *s = levelStat{} }

func (s *levelStat) add(v float64) {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < -150 {
		return
	}
	s.n++
	d := v - s.mean
	s.mean += d / float64(s.n)
	s.m2 += d * (v - s.mean)
}

// std is the standard deviation so far (0 with fewer than two blocks).
func (s *levelStat) std() float64 {
	if s.n < 2 {
		return 0
	}
	return math.Sqrt(s.m2 / float64(s.n-1))
}
