package planner

import (
	"cmp"
	"fmt"
	"slices"
)

// spreadDiversity gives the dongles left without a window to the windows that
// hold diversity channels: each spare dongle receives the same window again
// (another antenna) for those channels only. Spares exist only when every
// window already has its own dongle, so the windows served are all fixed.
// Candidates go priority first, then by the number of diversity channels,
// then in frequency order; spares are dealt round-robin over them, so three
// spares on one candidate make four branches. Every diversity channel served
// lists its branches (primary dongle first). A spare only takes a window that
// fits it (fit); one that fits none of the candidates stays idle.
func spreadDiversity(p *Plan, chs []Channel, fit fitFunc) int {
	div := map[string]bool{}
	for _, c := range chs {
		if c.Diversity {
			div[c.ID] = true
		}
	}
	if len(div) == 0 {
		return 0
	}
	primary := map[int]string{} // window → its fixed dongle
	var spare []int             // indices into p.Devices
	for i, dp := range p.Devices {
		switch {
		case dp.Mode == ModeFixed && len(dp.Windows) == 1:
			primary[dp.Windows[0]] = dp.Device
		case dp.Mode == ModeIdle && len(dp.Windows) == 0:
			spare = append(spare, i)
		}
	}
	count := func(wi int) int {
		n := 0
		for _, id := range p.Windows[wi].Channels {
			if div[id] {
				n++
			}
		}
		return n
	}
	var cand []int
	for wi := range p.Windows {
		if _, ok := primary[wi]; ok && count(wi) > 0 {
			cand = append(cand, wi)
		}
	}
	if len(cand) == 0 || len(spare) == 0 {
		return 0
	}
	slices.SortStableFunc(cand, func(a, b int) int {
		pa, pb := p.Windows[a].Priority, p.Windows[b].Priority
		if pa != pb {
			if pa {
				return -1
			}
			return 1
		}
		return cmp.Compare(count(b), count(a))
	})
	byID := map[string]*ChannelPlan{}
	for i := range p.Channels {
		byID[p.Channels[i].ID] = &p.Channels[i]
	}
	served := 0
	k := 0
	for _, di := range spare {
		dp := &p.Devices[di]
		wi := -1
		for j := range cand {
			if c := cand[(k+j)%len(cand)]; fit == nil || fit(c, dp.Device) {
				wi = c
				k += j + 1
				break
			}
		}
		if wi < 0 {
			continue
		}
		w := p.Windows[wi]
		dp.Mode, dp.Windows, dp.Diversity = ModeFixed, []int{wi}, true
		n := count(wi)
		dp.Reason = fmt.Sprintf("diversity: second antenna for %d channel(s) on %.3f MHz", n, float64(w.CentreHz)/1e6)
		for _, id := range w.Channels {
			if !div[id] {
				continue
			}
			cp := byID[id]
			if len(cp.Branches) == 0 {
				cp.Branches = []string{primary[wi]}
				served++
			}
			cp.Branches = append(cp.Branches, dp.Device)
		}
	}
	return served
}
