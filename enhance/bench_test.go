package enhance

import (
	"math/rand/v2"
	"testing"
)

// BenchmarkStages runs each stage of the audio chain on 8 kHz noise in
// blocks of 160 samples (one 20 ms block of the airband chain); %core is the
// share of one core for one channel.
func BenchmarkStages(b *testing.B) {
	const rate, blk = 8000, 160
	rng := rand.New(rand.NewPCG(1, 2))
	x := make([]float32, 8*rate)
	for i := range x {
		x[i] = float32(rng.NormFloat64() * 0.05)
	}
	gate := make([]float32, blk)
	for i := range gate {
		gate[i] = 1
	}
	notch, _ := NewNotch(rate, NotchAuto)
	nr, _ := NewNR(rate, NRLight)
	agc, _ := NewAGC(rate, 0.3, 0.01, 0.5, 0.1, 100)
	band, _ := NewBandPass(rate, 300, 3000)
	lim, _ := NewLimiter(rate)
	tail, _ := NewTail(rate, 0.2)
	for _, s := range []struct {
		name string
		fn   func(a []float32)
	}{
		{"notch", notch.Process},
		{"nr", nr.Process},
		{"agc", agc.Process},
		{"band", band.Process},
		{"limiter", lim.Process},
		{"tail", func(a []float32) { tail.Process(a, gate) }},
	} {
		b.Run(s.name, func(b *testing.B) {
			buf := make([]float32, blk)
			for i := 0; b.Loop(); i++ {
				copy(buf, x[(i*blk)%len(x):])
				s.fn(buf)
			}
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N)*(rate/blk)/1e7, "%core")
		})
	}
}
