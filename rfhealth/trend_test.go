package rfhealth

import (
	"testing"
	"time"
)

var t0 = time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)

// feed adds one reading per second from second `from` to `to` (exclusive) at db, and returns the changes.
func feed(tr *Trend, from, to int, db func(s int) float64) []Change {
	var out []Change
	for s := from; s < to; s++ {
		if c, ok := tr.Add(t0.Add(time.Duration(s)*time.Second), db(s)); ok {
			out = append(out, c)
		}
	}
	return out
}

// A floor that steps up by more than RiseDB raises the alarm after two buckets, and clears it when it falls back.
func TestTrend_StepRiseAlarmsAndClears(t *testing.T) {
	tr := New(Config{RiseDB: 6, Window: 5 * time.Minute, Bucket: 10 * time.Second})
	if c := feed(tr, 0, 120, func(int) float64 { return -60 }); len(c) != 0 {
		t.Fatalf("quiet floor: %+v", c)
	}
	if st := tr.State(); !st.Ready || st.FloorDB != -60 || st.Alarm {
		t.Fatalf("state %+v", st)
	}
	c := feed(tr, 120, 200, func(int) float64 { return -52 })
	if len(c) != 1 || !c[0].Alarm || c[0].State.RiseDB < 7.9 || c[0].State.BaselineDB != -60 {
		t.Fatalf("rise: %+v", c)
	}
	if at := c[0].At.Sub(t0); at > 150*time.Second {
		t.Fatalf("alarm only at %v", at)
	}
	// the alarm holds while the floor stays up, past the window (the baseline is the floor before the rise)
	if c := feed(tr, 200, 600, func(int) float64 { return -52 }); len(c) != 0 || !tr.State().Alarm {
		t.Fatalf("held: %+v %+v", c, tr.State())
	}
	c = feed(tr, 600, 640, func(int) float64 { return -59 })
	if len(c) != 1 || c[0].Alarm || c[0].Rebased {
		t.Fatalf("clear: %+v", c)
	}
}

// Slow drift (1 dB per minute) and a rise smaller than RiseDB never alarm; nor does a single noisy bucket.
func TestTrend_DriftAndBlipsDoNotAlarm(t *testing.T) {
	tr := New(Config{RiseDB: 6, Window: 2 * time.Minute, Bucket: 10 * time.Second})
	if c := feed(tr, 0, 1200, func(s int) float64 { return -70 + float64(s)/60 }); len(c) != 0 {
		t.Fatalf("drift: %+v", c)
	}
	tr = New(Config{RiseDB: 6, Bucket: 10 * time.Second})
	c := feed(tr, 0, 300, func(s int) float64 {
		if s >= 100 && s < 110 {
			return -40 // one bucket
		}
		if s >= 200 {
			return -56
		}
		return -60
	})
	if len(c) != 0 {
		t.Fatalf("blip or small rise: %+v", c)
	}
}

// Rebase (a gain step) starts the history over: the jump it causes is not a rise, and an alarm in force is cleared as
// rebased.
func TestTrend_RebaseHidesDesignedSteps(t *testing.T) {
	tr := New(Config{RiseDB: 6, Bucket: 10 * time.Second})
	feed(tr, 0, 100, func(int) float64 { return -60 })
	if _, ok := tr.Rebase(t0.Add(100 * time.Second)); ok {
		t.Fatal("rebase without an alarm reported a change")
	}
	if c := feed(tr, 100, 400, func(int) float64 { return -50 }); len(c) != 0 {
		t.Fatalf("gain step taken for a rise: %+v", c)
	}
	feed(tr, 400, 500, func(int) float64 { return -40 })
	if !tr.State().Alarm {
		t.Fatal("no alarm on a real rise after the rebase")
	}
	c, ok := tr.Rebase(t0.Add(500 * time.Second))
	if !ok || c.Alarm || !c.Rebased || tr.State().Alarm {
		t.Fatalf("rebase in alarm: %+v %v", c, ok)
	}
}

func TestTrend_AddAllocatesNothing(t *testing.T) {
	tr := New(Config{})
	at := t0
	if a := testing.AllocsPerRun(1000, func() { at = at.Add(time.Second); tr.Add(at, -60) }); a != 0 {
		t.Fatalf("%v allocations", a)
	}
}
