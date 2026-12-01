package freq

import (
	"fmt"
	"strings"
)

// Format renders hz for display: "118.050 MHz" (three decimals), or for the
// 8.33 grid "118.005 (8.33)" when spacing is Spacing833k and hz is on the
// 8.33 grid. Frequencies below 1 MHz or above 1 GHz use kHz/GHz.
func Format(hz int64, spacing Spacing) string {
	if spacing == Spacing833k {
		if d, ok := Designator833(hz); ok {
			return d + " (8.33)"
		}
	}
	switch {
	case hz >= 1000000000:
		return trimZeros(fmt.Sprintf("%.6f", float64(hz)/1e9)) + " GHz"
	case hz >= 1000000:
		if hz%1000 != 0 { // off the kHz grid (for example an 8.33 channel): show every digit
			return trimZeros(fmt.Sprintf("%d.%06d", hz/1000000, hz%1000000)) + " MHz"
		}
		return fmt.Sprintf("%d.%03d MHz", hz/1000000, hz%1000000/1000)
	case hz >= 1000:
		return trimZeros(fmt.Sprintf("%.3f", float64(hz)/1e3)) + " kHz"
	}
	return fmt.Sprintf("%d Hz", hz)
}

func trimZeros(s string) string {
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s
}
