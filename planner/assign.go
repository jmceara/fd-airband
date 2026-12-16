package planner

import (
	"cmp"
	"slices"
)

// Device is one dongle available to the plan (present and enabled).
type Device struct {
	ID         string `json:"id"`
	SampleRate int    `json:"sample_rate"` // 0 = Options.DefaultSampleRate
	// MaxSpanHz is the band a remote receiver can deliver (its stream's rate, or less when the server
	// says so); 0 for a local dongle, whose span is its sample rate. A remote receiver's span never
	// narrows the windows of the local dongles: it only takes the windows that fit it.
	MaxSpanHz int `json:"max_span_hz,omitempty"`
}

// assignment is the windows one device receives (plan indices).
type assignment struct {
	device  string
	windows []int
}

// fitFunc reports whether device dev can receive window wi.
type fitFunc func(wi int, dev string) bool

// assign gives every window a device when there are enough; otherwise
// priority windows get dedicated devices first (keeping at least one device
// to scan the rest) and the remaining windows are split, in frequency order,
// into balanced contiguous groups, one per scanning device. Devices are taken
// in ID order so the same input always gives the same plan. A window only goes
// to a device that fits it (a remote receiver of narrow span); a window no
// free device fits is scanned by the fitting device with the fewest windows.
func assign(ws []Window, devs []Device, fit fitFunc) []assignment {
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
	fits := func(wi, k int) bool { return fit == nil || fit(wi, ids[k]) }
	if len(ws) <= len(ids) {
		// Windows with the fewest candidates choose first; with no limit this is window i → device i.
		order := make([]int, len(ws))
		cands := make([]int, len(ws))
		for wi := range ws {
			order[wi] = wi
			for k := range ids {
				if fits(wi, k) {
					cands[wi]++
				}
			}
		}
		slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(cands[a], cands[b]) })
		var left []int
		for _, wi := range order {
			k := -1
			for j := range out {
				if len(out[j].windows) == 0 && fits(wi, j) {
					k = j
					break
				}
			}
			if k < 0 {
				left = append(left, wi)
				continue
			}
			out[k].windows = []int{wi}
		}
		placeLeft(out, left, fits, nil)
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
	dedicated := make([]bool, len(ids))
	taken := make([]bool, len(ws))
	ded := 0
	for _, wi := range prio {
		if ded >= len(ids)-1 {
			break
		}
		for k := range ids {
			if !dedicated[k] && fits(wi, k) {
				dedicated[k], taken[wi] = true, true
				out[k].windows = []int{wi}
				ded++
				break
			}
		}
	}
	var rest, scanners []int
	for i := range ws {
		if !taken[i] {
			rest = append(rest, i)
		}
	}
	for k := range ids {
		if !dedicated[k] {
			scanners = append(scanners, k)
		}
	}
	var left []int
	for s, k := range scanners {
		a, b := s*len(rest)/len(scanners), (s+1)*len(rest)/len(scanners)
		for _, wi := range rest[a:b] {
			if fits(wi, k) {
				out[k].windows = append(out[k].windows, wi)
			} else {
				left = append(left, wi)
			}
		}
	}
	placeLeft(out, left, fits, scanners)
	return out
}

// placeLeft gives each window no device took to the fitting device with the fewest windows (the
// scanners first, when given, so a dedicated device keeps its window alone); ties go in ID order.
// A window no device fits stays uncovered. Every device's windows end in frequency order.
func placeLeft(out []assignment, left []int, fits func(wi, k int) bool, scanners []int) {
	if len(left) == 0 {
		return
	}
	pick := func(wi int, among []int) int {
		best := -1
		for _, k := range among {
			if fits(wi, k) && (best < 0 || len(out[k].windows) < len(out[best].windows)) {
				best = k
			}
		}
		return best
	}
	all := make([]int, len(out))
	for k := range out {
		all[k] = k
	}
	for _, wi := range left {
		k := -1
		if scanners != nil {
			k = pick(wi, scanners)
		}
		if k < 0 {
			k = pick(wi, all)
		}
		if k >= 0 {
			out[k].windows = append(out[k].windows, wi)
		}
	}
	for k := range out {
		slices.Sort(out[k].windows)
	}
}
