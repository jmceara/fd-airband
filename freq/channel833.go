package freq

import "fmt"

// 8.33 kHz channel designators (ICAO Annex 10 Vol V, channel naming).
//
// The 25 kHz grid is subdivided into three 8.33 kHz channels. For a 25 kHz
// block starting at B kHz, the three channels are named B+5, B+10 and B+15 kHz
// (written in MHz with three decimals) and sit at B, B+8.333 and B+16.667 kHz.
// The name B itself (offset 0 inside the block) is the 25 kHz channel. So
// 118.000 is a 25 kHz channel, while 118.005, 118.010 and 118.015 are the
// 8.33 channels at 118.0000, 118.00833 and 118.01667 MHz; 118.025 is 25 kHz
// again and 118.030/035/040 are the 8.33 channels of the next block.

// designatorOffsets maps the designator's offset inside its 25 kHz block
// (kHz) to the channel's offset from the block start in Hz.
var designatorOffsets = map[int]int64{
	5:  0,
	10: 8333,
	15: 16667,
}

// Voice band where 8.33 kHz channel naming applies (MHz bounds, inclusive
// lower, exclusive upper), in kHz.
const (
	band833MinKHz = 118000
	band833MaxKHz = 137000
)

// designatorToHz converts a designator given in kHz (118005 for "118.005")
// into the real channel frequency in Hz. ok is false when the value is not an
// 8.33 designator (a 25 kHz name, an unused offset, or outside 118-137 MHz).
func designatorToHz(kHz int64) (hz int64, ok bool) {
	if kHz < band833MinKHz || kHz >= band833MaxKHz {
		return 0, false
	}
	off, found := designatorOffsets[int(kHz%25)]
	if !found {
		return 0, false
	}
	base := kHz - kHz%25
	return base*1000 + off, true
}

// Designator833 returns the 8.33 kHz channel designator ("118.010") of the
// channel at hz, and true when hz lies (within 50 Hz) on the 8.33 grid inside
// 118-137 MHz. A frequency on a 25 kHz boundary is also the first 8.33 channel
// of that block, so it returns the "+5" designator.
func Designator833(hz int64) (string, bool) {
	kHzFloor := hz / 1000
	if hz < band833MinKHz*1000-50 || hz >= band833MaxKHz*1000 {
		return "", false
	}
	// Candidate blocks: the one containing hz and the next (rounding of the last channel).
	for _, blockKHz := range []int64{kHzFloor - kHzFloor%25, kHzFloor - kHzFloor%25 + 25} {
		for off, rel := range designatorOffsets {
			ch := blockKHz*1000 + rel
			d := hz - ch
			if d < 0 {
				d = -d
			}
			if d <= 50 {
				return formatKHz(blockKHz + int64(off)), true
			}
		}
	}
	return "", false
}

// formatKHz renders a kHz value as MHz with three decimals ("118005" -> "118.005").
func formatKHz(kHz int64) string {
	return fmt.Sprintf("%d.%03d", kHz/1000, kHz%1000)
}
