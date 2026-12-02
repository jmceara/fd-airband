package planner

import (
	"slices"
	"strings"
	"testing"
)

// A spare dongle receives the window of a diversity channel again; the
// channel lists both dongles, the other channels of the window keep one.
func TestBuild_DiversityUsesSpareDongle(t *testing.T) {
	chs := chans(118.1, 118.3, 132.0)
	chs[0].Diversity = true
	p := Build(chs, devs("a", "b", "c"), Options{})
	if p.Mode != ModeFixed || len(p.Windows) != 2 {
		t.Fatalf("plan %s with %d windows: %s", p.Mode, len(p.Windows), p.Summary)
	}
	s := state(p, "118_1")
	if s.State != StateLive || !slices.Equal(s.Branches, []string{s.Device, "c"}) {
		t.Fatalf("diversity channel %+v", s)
	}
	if b := state(p, "118_3").Branches; b != nil {
		t.Errorf("ordinary channel of the same window has branches %v", b)
	}
	dc := p.Devices[2]
	if dc.Device != "c" || dc.Mode != ModeFixed || !dc.Diversity || !slices.Equal(dc.Windows, []int{s.Window}) {
		t.Errorf("spare dongle %+v", dc)
	}
	if !strings.Contains(p.Summary, "1 with diversity") || !strings.Contains(dc.Reason, "diversity") {
		t.Errorf("summary %q, reason %q", p.Summary, dc.Reason)
	}
}

// No spare dongle: diversity is a wish, the plan is the ordinary one.
func TestBuild_DiversityWithoutSpareIsIgnored(t *testing.T) {
	chs := chans(118.1, 132.0)
	chs[0].Diversity = true
	p := Build(chs, devs("a", "b"), Options{})
	for _, d := range p.Devices {
		if d.Diversity {
			t.Errorf("device %+v marked diversity", d)
		}
	}
	if b := state(p, "118_1").Branches; b != nil {
		t.Errorf("branches %v without a spare dongle", b)
	}
	// One dongle scanning two windows: nothing to spare either.
	p1 := Build(chs, devs("a"), Options{})
	if p1.Mode != ModeScan || state(p1, "118_1").Branches != nil {
		t.Errorf("scan plan %s, branches %v", p1.Mode, state(p1, "118_1").Branches)
	}
}

// Several spares: priority windows first, then dealt round-robin, so one
// window can get three branches; the result is the same for any device order.
func TestBuild_DiversitySpreadsSpares(t *testing.T) {
	chs := chans(118.1, 132.0)
	chs[0].Diversity, chs[1].Diversity, chs[1].Priority = true, true, true
	p := Build(chs, devs("e", "d", "c", "b", "a"), Options{})
	prio, other := state(p, "132"), state(p, "118_1")
	if len(prio.Branches) != 3 || len(other.Branches) != 2 {
		t.Fatalf("branches: priority %v, other %v (%s)", prio.Branches, other.Branches, p.Summary)
	}
	again := Build(chs, devs("a", "b", "c", "d", "e"), Options{})
	if !slices.Equal(state(again, "132").Branches, prio.Branches) {
		t.Errorf("order dependent: %v vs %v", state(again, "132").Branches, prio.Branches)
	}
	for _, d := range p.Devices {
		if d.Mode == ModeIdle {
			t.Errorf("device %s left idle with diversity to serve", d.Device)
		}
	}
}
