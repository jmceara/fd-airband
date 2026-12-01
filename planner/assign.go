package planner

import (
	"cmp"
	"slices"
)

// Device is one dongle available to the plan (present and enabled).
type Device struct {
	ID         string `json:"id"`
	SampleRate int    `json:"sample_rate"` // 0 = Options.DefaultSampleRate
}

// assignment is the windows one device receives (plan indices).
type assignment struct {
	device  string
	windows []int
}

// assign gives every window a device when there are enough; otherwise
// priority windows get dedicated devices first (keeping at least one device
// to scan the rest) and the remaining windows are split, in frequency order,
// into balanced contiguous groups, one per scanning device. Devices are taken
// in ID order so the same input always gives the same plan.
func assign(ws []Window, devs []Device) []assignment {
	ids := make([]string, len(devs))
	for i, d := range devs {
		ids[i] = d.ID
	}
	slices.Sort(ids)
	out := make([]assignment, len(ids))
	for i, id := range ids {
		out[i].device = id
	}
	if len(ids) == 0 || len(ws) == 0 {
		return out
	}
	if len(ws) <= len(ids) {
		for i := range ws {
			out[i].windows = []int{i}
		}
		return out
	}
	// Priority windows, the most crowded first, get dedicated devices.
	var prio []int
	for i, w := range ws {
		if w.Priority {
			prio = append(prio, i)
		}
	}
	slices.SortStableFunc(prio, func(a, b int) int { return cmp.Compare(len(ws[b].Channels), len(ws[a].Channels)) })
	ded := min(len(prio), len(ids)-1)
	taken := make([]bool, len(ws))
	for k := range ded {
		out[k].windows = []int{prio[k]}
		taken[prio[k]] = true
	}
	var rest []int
	for i := range ws {
		if !taken[i] {
			rest = append(rest, i)
		}
	}
	scanners := len(ids) - ded
	for s := range scanners {
		a, b := s*len(rest)/scanners, (s+1)*len(rest)/scanners
		out[ded+s].windows = rest[a:b]
	}
	return out
}
