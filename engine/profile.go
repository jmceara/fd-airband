package engine

import (
	"os"
	"strings"
)

// Board names the hardware families the receiver tunes itself for.
const (
	BoardPi3 = "pi3"
	BoardPi4 = "pi4"
	BoardPi5 = "pi5"
	BoardPC  = "pc"
)

// Profile holds the per-board settings: how far the standalone receiver lowers
// GOMAXPROCS and how heavy the spectrum display may be. The zero Profile is
// the desktop default (what the engine did before profiles existed).
type Profile struct {
	Board string `json:"board"`
	// MinProcs is the GOMAXPROCS the standalone binary starts with and never
	// goes below (0 = leave the Go default: one per CPU). On a Raspberry Pi
	// every wake-up of an idle P costs futex calls and spinning; one P until
	// the measured load needs more cut the 8-channel case by a fifth.
	MinProcs int `json:"min_procs"`
	// SpectrumBinHz is the display FFT bin width (0 = 125 Hz: 16384 bins at
	// 2.048 MS/s).
	SpectrumBinHz float64 `json:"spectrum_bin_hz"`
	// MaxSpectrumFPS caps the spectrum frame rate a client may ask for
	// (0 = MaxSpectrumFPS).
	MaxSpectrumFPS int `json:"max_spectrum_fps"`
}

// ProfileFor returns the profile of a /proc/device-tree/model string.
func ProfileFor(model string) Profile {
	m := strings.ToLower(model)
	switch {
	case strings.Contains(m, "raspberry pi 5"), strings.Contains(m, "compute module 5"):
		return Profile{Board: BoardPi5, MinProcs: 1, SpectrumBinHz: 125, MaxSpectrumFPS: 30}
	case strings.Contains(m, "raspberry pi 4"), strings.Contains(m, "compute module 4"), strings.Contains(m, "raspberry pi 400"):
		return Profile{Board: BoardPi4, MinProcs: 1, SpectrumBinHz: 125, MaxSpectrumFPS: 20}
	case strings.Contains(m, "raspberry pi 3"), strings.Contains(m, "compute module 3"), strings.Contains(m, "raspberry pi zero 2"):
		// Cortex-A53, 512 MB–1 GB: half the display FFT, fewer frames.
		return Profile{Board: BoardPi3, MinProcs: 1, SpectrumBinHz: 250, MaxSpectrumFPS: 10}
	}
	return Profile{Board: BoardPC}
}

// modelPath is read by DetectProfile (a variable for tests).
var modelPath = "/proc/device-tree/model"

// DetectProfile reads the board model (Linux device tree) and returns its
// profile; anything unknown, or no device tree, is a PC.
func DetectProfile() Profile {
	b, err := os.ReadFile(modelPath)
	if err != nil {
		return ProfileFor("")
	}
	return ProfileFor(strings.TrimRight(string(b), "\x00\n"))
}

// spectrumBinHz returns the display bin width of the profile.
func (p Profile) spectrumBinHz() float64 {
	if p.SpectrumBinHz > 0 {
		return p.SpectrumBinHz
	}
	return 125
}

// maxSpectrumFPS returns the frame-rate cap of the profile.
func (p Profile) maxSpectrumFPS() int {
	if p.MaxSpectrumFPS > 0 {
		return min(p.MaxSpectrumFPS, MaxSpectrumFPS)
	}
	return MaxSpectrumFPS
}

// ProcsFor returns the GOMAXPROCS a standalone receiver should run with:
// cur raised by one while the pipelines' load (sum of DeviceMetrics.Load.Total,
// in cores) exceeds 60 % of it, lowered by one while it would stay under 30 %
// of one P fewer, never below minProcs nor above cpus.
func ProcsFor(cur, minProcs, cpus int, load float64) int {
	minProcs = max(minProcs, 1)
	switch {
	case load > 0.6*float64(cur) && cur < cpus:
		cur++
	case cur > minProcs && load < 0.3*float64(cur-1):
		cur--
	}
	return min(max(cur, minProcs), max(cpus, 1))
}
