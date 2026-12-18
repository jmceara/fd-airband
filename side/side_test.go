package side

import (
	"math/rand"
	"testing"
)

// A tower at a steady -30 dBFS (about half of the traffic) and aircraft anywhere from -45 to -35 dBFS.
func TestClassify_TowerSteadyAircraftScattered(t *testing.T) {
	c := New()
	rng := rand.New(rand.NewSource(1))
	ok, total := 0, 0
	for i := 0; i < 300; i++ {
		ground := i%2 == 0
		var f Features
		if ground {
			f = Features{LevelDB: -30 + rng.NormFloat64()*0.6, StdDB: 0.4 + rng.Float64()*0.6}
		} else {
			f = Features{LevelDB: -45 + rng.Float64()*10, StdDB: 1 + rng.Float64()*4}
		}
		got := c.Classify("twr", f)
		if i < 60 { // learning
			continue
		}
		total++
		if (ground && got == Ground) || (!ground && got == Aircraft) {
			ok++
		}
		if ground && got == Aircraft {
			t.Fatalf("a steady tower transmission marked aircraft: %+v", f)
		}
	}
	if share := float64(ok) / float64(total); share < 0.8 {
		t.Errorf("%d of %d right (%.0f%%): below the 80%% the heuristic aims at", ok, total, share*100)
	}
}

func TestClassify_UncertainWhileLearning(t *testing.T) {
	c := New()
	for i := 0; i < minHistory; i++ {
		if got := c.Classify("a", Features{LevelDB: -30, StdDB: 0.2}); got != Uncertain {
			t.Fatalf("transmission %d marked %q before enough history", i, got)
		}
	}
	if got := c.Classify("a", Features{LevelDB: -30, StdDB: 0.2}); got != Ground {
		t.Errorf("after learning: %q", got)
	}
}

func TestClassify_ChannelsAreIndependent(t *testing.T) {
	c := New()
	for i := 0; i < 40; i++ {
		c.Classify("a", Features{LevelDB: -30, StdDB: 0.2})
	}
	if got := c.Classify("b", Features{LevelDB: -30, StdDB: 0.2}); got != Uncertain {
		t.Errorf("a new channel inherits nothing: %q", got)
	}
}

func TestClassify_NearbyAircraftBreaksATie(t *testing.T) {
	c := New()
	for i := 0; i < 40; i++ {
		c.Classify("a", Features{LevelDB: -30, StdDB: 0.2})
	}
	in := Features{LevelDB: -33.5, StdDB: 2.5} // between the two rules
	if got := c.Classify("a", in); got != Uncertain {
		t.Fatalf("without ADS-B: %q", got)
	}
	in.NearbyKm = 3
	if got := c.Classify("a", in); got != Aircraft {
		t.Errorf("with an aircraft 3 km away and a weaker level: %q", got)
	}
}

func TestClassify_BadLevelsDoNotPoison(t *testing.T) {
	c := New()
	nan := 0.0
	nan = nan / nan
	for i := 0; i < 30; i++ {
		c.Classify("a", Features{LevelDB: nan})
	}
	if got := c.Classify("a", Features{LevelDB: -30}); got != Uncertain {
		t.Errorf("%q", got)
	}
}
