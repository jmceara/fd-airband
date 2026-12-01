package output

import (
	"sync"
	"time"
)

// freeGuard is the file output's own disk guard: Low while the disk holding
// dir has less than min bytes free. The free space is read at most every
// freeEvery (Low is called per frame). An unreadable disk counts as not low:
// the write itself then fails and the router backs off.
type freeGuard struct {
	dir  string
	min  uint64
	free func(dir string) (uint64, error)
	now  func() time.Time

	mu   sync.Mutex
	at   time.Time
	low  bool
	last uint64
}

const freeEvery = 5 * time.Second

func newFreeGuard(dir string, minGB float64, now func() time.Time) *freeGuard {
	return &freeGuard{dir: dir, min: uint64(minGB * (1 << 30)), free: diskFree, now: now}
}

// Low reports whether recording should stand down.
func (g *freeGuard) Low() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	if !g.at.IsZero() && now.Sub(g.at) < freeEvery {
		return g.low
	}
	g.at = now
	f, err := g.free(g.dir)
	if err != nil {
		g.low = false
		return false
	}
	g.last, g.low = f, f < g.min
	return g.low
}

// Free is the last free-space reading in bytes.
func (g *freeGuard) Free() uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.last
}
