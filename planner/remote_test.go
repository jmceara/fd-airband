package planner

import (
	"slices"
	"testing"
)

// narrow is a remote receiver whose stream shows 750 kHz (a SpyServer decimation stage): usable ±300 kHz.
func narrow(id string) Device { return Device{ID: id, SampleRate: 750_000, MaxSpanHz: 750_000} }

// checkFits fails when a device of the plan received a window wider than its span allows.
func checkFits(t *testing.T, p Plan, chs []Channel, ds []Device) {
	t.Helper()
	half := map[string]int64{}
	for _, d := range ds {
		sp := d.SampleRate
		if sp == 0 {
			sp = DefaultSampleRate
		}
		if d.MaxSpanHz > 0 && d.MaxSpanHz < sp {
			sp = d.MaxSpanHz
		}
		half[d.ID] = usableHalfSpan(sp, DefaultSpanFraction)
	}
	freq := map[string]int64{}
	for _, c := range chs {
		freq[c.ID] = c.FreqHz
	}
	for _, dp := range p.Devices {
		g := geometry{half: half[dp.Device], guard: DefaultDCGuardHz, width: DefaultChannelHz}
		for _, wi := range dp.Windows {
			var fs []int64
			for _, id := range p.Windows[wi].Channels {
				fs = append(fs, freq[id])
			}
			slices.Sort(fs)
			if !g.fits(p.Windows[wi].CentreHz, fs) {
				t.Errorf("%s got window %d (%d–%d Hz) wider than its span", dp.Device, wi, p.Windows[wi].LoHz, p.Windows[wi].HiHz)
			}
		}
	}
}

func TestBuild_NarrowRemoteTakesOnlyWindowsThatFit(t *testing.T) {
	chs := chans(118.0, 118.6, 127.0)
	ds := []Device{narrow("a-remote"), {ID: "z-local"}}
	p := Build(chs, ds, Options{})
	if len(p.Windows) != 2 {
		t.Fatalf("the local dongle sizes the windows: got %d windows", len(p.Windows))
	}
	checkFits(t, p, chs, ds)
	if p.Mode != ModeFixed {
		t.Fatalf("mode %s: %+v", p.Mode, p.Devices)
	}
	for _, c := range p.Channels {
		if c.State != StateLive {
			t.Fatalf("channel %s %s", c.ID, c.State)
		}
	}
	byDev := map[string]DevicePlan{}
	for _, dp := range p.Devices {
		byDev[dp.Device] = dp
	}
	if byDev["a-remote"].SpanHz != 750_000 || byDev["z-local"].SpanHz != 0 {
		t.Fatalf("span reported: %+v", p.Devices)
	}
	if w := p.Windows[byDev["a-remote"].Windows[0]]; w.Channels[0] != "127" {
		t.Fatalf("remote got %+v", w)
	}
}

func TestBuild_OnlyRemoteSizesTheWindows(t *testing.T) {
	chs := chans(118.0, 118.6)
	p := Build(chs, []Device{narrow("r")}, Options{})
	if len(p.Windows) != 2 || p.Mode != ModeScan {
		t.Fatalf("got %d windows, mode %s", len(p.Windows), p.Mode)
	}
	checkFits(t, p, chs, []Device{narrow("r")})
}

func TestBuild_NarrowRemoteWhileScanning(t *testing.T) {
	// Four wide windows for the local dongle and narrow single-channel ones; the remote scans only the latter.
	chs := chans(118.0, 118.9, 121.5, 122.4, 127.0, 128.0, 131.0, 132.0)
	ds := []Device{narrow("a"), {ID: "b"}}
	p := Build(chs, ds, Options{})
	checkFits(t, p, chs, ds)
	for _, c := range p.Channels {
		if c.State == StateUncovered {
			t.Fatalf("channel %s uncovered: %+v", c.ID, p.Devices)
		}
	}
	// With equal dongles the plan is the one the planner always made.
	q := Build(chs, devs("a", "b"), Options{})
	if len(q.Devices[0].Windows) == 0 || len(q.Devices[1].Windows) == 0 {
		t.Fatalf("unlimited plan %+v", q.Devices)
	}
}

func TestBuild_NarrowSpareIsNoDiversityBranchOfAWideWindow(t *testing.T) {
	chs := chans(118.0, 118.6)
	for i := range chs {
		chs[i].Diversity = true
	}
	ds := []Device{narrow("a"), {ID: "b"}}
	p := Build(chs, ds, Options{})
	for _, dp := range p.Devices {
		if dp.Device == "a" && (dp.Mode != ModeIdle || dp.Diversity) {
			t.Fatalf("narrow spare took the wide window: %+v", dp)
		}
	}
	checkFits(t, p, chs, ds)
	// A window that fits it does get the second antenna.
	chs = chans(127.0)
	chs[0].Diversity = true
	p = Build(chs, ds, Options{})
	if len(p.Channels[0].Branches) != 2 {
		t.Fatalf("branches %+v", p.Channels[0])
	}
}
