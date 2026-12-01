package engine

import (
	"testing"
	"time"
)

// TestStreamTime_NoOverflowRegression2026 pins the stream clock: samples*1e9 overflowed int64 after 75 minutes at
// 2.048 Msps, the time went negative, the status showed CPU 0 % and a scan dwell measured against it stood still.
func TestStreamTime_NoOverflowRegression2026(t *testing.T) {
	p := &pipeline{rate: 2048000}
	cases := []struct {
		samples int64
		want    time.Duration
	}{
		{0, 0},
		{2048000, time.Second},
		{1024, 500 * time.Microsecond},
		{2048000 * 4503, 4503 * time.Second},      // just before the old overflow (9.22e9 samples)
		{2048000 * 4504, 4504 * time.Second},      // just after it
		{2048000 * 9006 * 3, 27018 * time.Second}, // 7.5 hours
	}
	for _, c := range cases {
		p.samples = c.samples
		if got := p.streamTime(); got != c.want {
			t.Errorf("samples %d: streamTime = %v, want %v", c.samples, got, c.want)
		}
	}
	prev := time.Duration(-1)
	for s := int64(4400); s < 4600; s += 7 {
		p.samples = 2048000*s + 12345
		if got := p.streamTime(); got <= prev {
			t.Fatalf("stream time went backwards at %d s: %v after %v", s, got, prev)
		} else {
			prev = got
		}
	}
}
