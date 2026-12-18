// Package side marks each transmission as "ground" (a fixed station: tower, ground, ATIS), "aircraft" or "uncertain".
// It is a cheap heuristic over the signal, with no model to train: a fixed transmitter reaches the receiver at the same
// level every time and steadily within one transmission, while an aircraft changes with its distance and attitude. Per channel
// the classifier remembers the latest levels, finds the level most transmissions share (the fixed station) and judges each new
// transmission against it. The mark is an indication, never a statement.
package side

import (
	"math"
	"sync"
)

// The marks.
const (
	Ground    = "ground"
	Aircraft  = "aircraft"
	Uncertain = "uncertain"
)

// Tuning of the heuristic.
const (
	history      = 200  // levels remembered per channel
	minHistory   = 20   // transmissions needed before a mark other than Uncertain
	binDB        = 2.0  // width of the level histogram bins
	minShare     = 0.25 // share of the history the dominant level must hold to stand for the fixed station
	groundNearDB = 2.0  // within this of the dominant level, and steady: ground
	groundStdDB  = 2.0  // steady = the level moved less than this within the transmission
	farDB        = 6.0  // this far from the dominant level: aircraft
	unsteadyDB   = 4.0  // a level that moved this much within one transmission: aircraft
	nearKm       = 5.0  // an aircraft this close to the channel's area breaks a tie towards aircraft
)

// Features describes one finished transmission.
type Features struct {
	LevelDB  float64 // the channel level (dBFS) of the transmission
	StdDB    float64 // standard deviation of the level within the transmission (0 when unknown)
	NearbyKm float64 // distance of the nearest airborne aircraft known near the channel's area (0 = none known)
}

// Classifier holds the per-channel statistics. Safe for concurrent use.
type Classifier struct {
	mu sync.Mutex
	ch map[string]*stats
}

type stats struct {
	levels []float64 // ring
	next   int
	full   bool
}

// New returns an empty classifier.
func New() *Classifier { return &Classifier{ch: map[string]*stats{}} }

// Classify returns the mark of a transmission on channel and learns its level.
func (c *Classifier) Classify(channel string, f Features) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.ch[channel]
	if s == nil {
		s = &stats{levels: make([]float64, 0, history)}
		c.ch[channel] = s
	}
	mark := s.judge(f)
	s.add(f.LevelDB)
	return mark
}

func (s *stats) add(v float64) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return
	}
	if len(s.levels) < history {
		s.levels = append(s.levels, v)
		return
	}
	s.levels[s.next] = v
	s.next = (s.next + 1) % history
}

// mode returns the centre of the most populated bin and the share of the history in it.
func (s *stats) mode() (centre, share float64) {
	bins := map[int]int{}
	best, bestN := 0, 0
	for _, v := range s.levels {
		b := int(math.Floor(v / binDB))
		bins[b]++
		if bins[b] > bestN || (bins[b] == bestN && b > best) {
			best, bestN = b, bins[b]
		}
	}
	// Average the levels of the winning bin and its neighbours for a centre that is not quantised.
	var sum float64
	var n int
	for _, v := range s.levels {
		if b := int(math.Floor(v / binDB)); b >= best-1 && b <= best+1 {
			sum += v
			n++
		}
	}
	if n == 0 {
		return 0, 0
	}
	return sum / float64(n), float64(bestN) / float64(len(s.levels))
}

func (s *stats) judge(f Features) string {
	if len(s.levels) < minHistory {
		return Uncertain
	}
	centre, share := s.mode()
	if share < minShare {
		if f.StdDB >= unsteadyDB {
			return Aircraft
		}
		return Uncertain
	}
	d := math.Abs(f.LevelDB - centre)
	switch {
	case d <= groundNearDB && f.StdDB < groundStdDB:
		return Ground
	case d >= farDB || f.StdDB >= unsteadyDB:
		return Aircraft
	case f.NearbyKm > 0 && f.NearbyKm <= nearKm && f.LevelDB < centre:
		return Aircraft
	}
	return Uncertain
}
