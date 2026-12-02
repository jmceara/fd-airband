package engine

import (
	"testing"
	"time"
)

// Chains run on the pipeline goroutine until they cost more than half of real
// time, then on the pool until they fall below a quarter (hysteresis).
func TestAdaptParallel_Hysteresis(t *testing.T) {
	p := &pipeline{rate: 2048000}
	block := 32768 // 16 ms at 2.048 MS/s
	dur := time.Duration(float64(block) / float64(p.rate) * float64(time.Second))
	feed := func(load float64, n int) {
		for range n {
			p.adaptParallel(time.Duration(load*float64(dur)), block)
		}
	}
	feed(0.2, 200)
	if p.parallel {
		t.Fatal("light chains went to the pool")
	}
	feed(0.4, 200)
	if p.parallel {
		t.Fatal("40 % load went to the pool (threshold 50 %)")
	}
	feed(0.8, 200)
	if !p.parallel {
		t.Fatal("80 % load stayed on the pipeline goroutine")
	}
	feed(0.4, 200)
	if !p.parallel {
		t.Fatal("left the pool at 40 % (hysteresis down to 25 %)")
	}
	feed(0.1, 200)
	if p.parallel {
		t.Fatal("10 % load stayed on the pool")
	}
	p.adaptParallel(time.Second, 0) // no samples: ignored
}
