package transcribe

import (
	"strconv"
	"strings"
	"sync"
)

// cpuSampler turns cumulative CPU times (busy, total) into the busy fraction since the previous call.
type cpuSampler struct {
	mu          sync.Mutex
	read        func() (busy, total uint64, ok bool)
	busy, total uint64
	primed      bool
}

func (c *cpuSampler) sample() (float64, bool) {
	b, t, ok := c.read()
	if !ok {
		return 0, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	prevB, prevT, primed := c.busy, c.total, c.primed
	c.busy, c.total, c.primed = b, t, true
	if !primed || t <= prevT || b < prevB {
		return 0, false
	}
	return float64(b-prevB) / float64(t-prevT), true
}

// parseProcStat reads the aggregate "cpu" line of /proc/stat: busy = user+nice+system+irq+softirq+steal,
// total = busy + idle + iowait.
func parseProcStat(s string) (busy, total uint64, ok bool) {
	line, _, _ := strings.Cut(s, "\n")
	f := strings.Fields(line)
	if len(f) < 8 || f[0] != "cpu" {
		return 0, 0, false
	}
	var v [8]uint64
	for i := range v {
		n, err := strconv.ParseUint(f[i+1], 10, 64)
		if err != nil {
			return 0, 0, false
		}
		v[i] = n
	}
	busy = v[0] + v[1] + v[2] + v[5] + v[6] + v[7]
	return busy, busy + v[3] + v[4], true
}
