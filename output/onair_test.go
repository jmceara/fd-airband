package output

import (
	"testing"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/config"
)

// 16-bit levels of the amplitudes the tests use (0.25, 0.5, 0.125 full scale).
const (
	lvlQuarter = 8191
	lvlHalf    = 16383
	lvlEighth  = 4095
)

func near(got int16, want int) bool { return int(got) > want-200 && int(got) < want+200 }

// feed writes 50 ms (400 samples) of every frame, then pumps the stream by the
// same 50 ms and returns the level of the last sample sent.
func (r *streamRig) feed(t *testing.T, frames ...*Frame) int16 {
	t.Helper()
	for _, f := range frames {
		if err := r.s.Write(f); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.s.pump(r.clk.Add(50 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	got := r.sink.samples()
	if len(got) == 0 {
		return 0
	}
	return got[len(got)-1]
}

// onAirRig has no latency buffer to reason about: what is fed is what is sent.
func onAirRig(t *testing.T, priority ...string) *streamRig {
	t.Helper()
	r := newStreamRig(t, []string{"a", "b", "p"}, false)
	r.s.o.Latency = time.Nanosecond
	r.s.o.Priority = func(source string) bool {
		for _, p := range priority {
			if p == source {
				return true
			}
		}
		return false
	}
	return r
}

// Without a mixer, two channels talking at once are never summed: the first one
// keeps the air; when it ends, a channel still talking takes over.
func TestStream_OneChannelOnAir_Regression20261201(t *testing.T) {
	r := onAirRig(t)
	r.feed(t, frameOf("a", 1, true, 0.25, 400)) // start the clock
	for i := range 3 {
		if got := r.feed(t, frameOf("a", 1, true, 0.25, 400), frameOf("b", 1, true, 0.5, 400)); !near(got, lvlQuarter) {
			t.Fatalf("block %d: level %d, want only the first channel (%d)", i, got, lvlQuarter)
		}
	}
	end := frameOf("a", 1, false, 0.25, 400)
	end.Closed = true // the last block of a's transmission still belongs to a
	if got := r.feed(t, end, frameOf("b", 1, true, 0.5, 400)); !near(got, lvlQuarter) {
		t.Fatalf("closing block: level %d, want %d", got, lvlQuarter)
	}
	if got := r.feed(t, frameOf("a", 1, false, 0, 400), frameOf("b", 1, true, 0.5, 400)); !near(got, lvlHalf) {
		t.Fatalf("after the first ended: level %d, want the second channel (%d)", got, lvlHalf)
	}
}

// A priority channel takes the air from a normal one; a second priority channel
// does not take it from the first.
func TestStream_PriorityInterrupts(t *testing.T) {
	r := onAirRig(t, "p", "b")
	r.feed(t, frameOf("a", 1, true, 0.25, 400))
	if got := r.feed(t, frameOf("a", 1, true, 0.25, 400), frameOf("p", 1, true, 0.125, 400)); !near(got, lvlEighth) {
		t.Fatalf("priority: level %d, want %d", got, lvlEighth)
	}
	if got := r.feed(t, frameOf("p", 1, true, 0.125, 400), frameOf("b", 1, true, 0.5, 400)); !near(got, lvlEighth) {
		t.Fatalf("second priority channel: level %d, want %d", got, lvlEighth)
	}
}

// A channel that stops sending frames (the scan moved away) does not keep the air.
func TestStream_SilentHolderReleasesTheAir(t *testing.T) {
	r := onAirRig(t)
	r.feed(t, frameOf("a", 1, true, 0.25, 400))
	if err := r.s.pump(r.clk.Add(onAirTimeout)); err != nil { // nothing arrives for a while
		t.Fatal(err)
	}
	if got := r.feed(t, frameOf("b", 1, true, 0.5, 400)); !near(got, lvlHalf) {
		t.Fatalf("level %d, want %d", got, lvlHalf)
	}
}

// The title follows the channel on air, not the last one detected.
func TestStream_TitleFollowsTheChannelOnAir(t *testing.T) {
	o := StreamOptions{Title: func(s string) string { return "name of " + s }}.withDefaults()
	out := config.Output{ID: "s", Sources: []string{"a", "b"}}
	s := newStream(out, o, sinkOpener{}, false)
	s.tags = true
	s.Write(frameOf("a", 1, true, 0.25, 80))
	s.Write(frameOf("b", 1, true, 0.5, 80))
	if s.title != "name of a" {
		t.Errorf("title = %q", s.title)
	}
}

// An audible-only stream (udp) records whether its last pump had sound, which
// slows its cadence to idleChunk while silent.
func TestStream_HeardFollowsSound(t *testing.T) {
	r := newStreamRig(t, []string{"a"}, true)
	r.s.o.Latency = time.Nanosecond
	r.feed(t, frameOf("a", 1, false, 0, 400))
	r.feed(t, frameOf("a", 1, false, 0, 400))
	if r.s.heard {
		t.Fatal("silence reported as heard")
	}
	r.feed(t, frameOf("a", 1, true, 0.25, 400))
	if !r.s.heard {
		t.Fatal("sound not reported")
	}
	r.feed(t, frameOf("a", 1, false, 0, 400))
	r.feed(t, frameOf("a", 1, false, 0, 400)) // the pump runs one frame behind the writes
	if r.s.heard {
		t.Fatal("silence after sound reported as heard")
	}
}
