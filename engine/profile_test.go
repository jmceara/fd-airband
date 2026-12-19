package engine

import (
	"github.com/jmceara/fd-airband/internal/testtmp"
	"os"
	"path/filepath"
	"testing"
)

func TestProfileFor_Boards(t *testing.T) {
	cases := map[string]string{
		"Raspberry Pi 4 Model B Rev 1.4":      BoardPi4,
		"Raspberry Pi 3 Model B Plus Rev 1.3": BoardPi3,
		"Raspberry Pi 5 Model B Rev 1.0":      BoardPi5,
		"Raspberry Pi Compute Module 4 Rev":   BoardPi4,
		"Raspberry Pi Zero 2 W Rev 1.0":       BoardPi3,
		"":                                    BoardPC,
		"Some x86 board":                      BoardPC,
	}
	for model, want := range cases {
		if got := ProfileFor(model).Board; got != want {
			t.Errorf("%q: board %q, want %q", model, got, want)
		}
	}
	if p := ProfileFor(""); p.MinProcs != 0 || p.spectrumBinHz() != 125 || p.maxSpectrumFPS() != MaxSpectrumFPS {
		t.Errorf("PC profile changed the defaults: %+v", p)
	}
	if p := ProfileFor("Raspberry Pi 3 Model B"); p.MinProcs != 1 || p.spectrumBinHz() != 250 || p.maxSpectrumFPS() != 10 {
		t.Errorf("Pi 3 profile: %+v", p)
	}
}

func TestDetectProfile_ReadsDeviceTree(t *testing.T) {
	old := modelPath
	t.Cleanup(func() { modelPath = old })
	modelPath = filepath.Join(testtmp.Dir(t), "model")
	if DetectProfile().Board != BoardPC {
		t.Fatal("missing device tree is not a PC")
	}
	if err := os.WriteFile(modelPath, []byte("Raspberry Pi 4 Model B Rev 1.4\x00"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := DetectProfile().Board; got != BoardPi4 {
		t.Fatalf("board %q", got)
	}
}

func TestProcsFor_Hysteresis(t *testing.T) {
	cases := []struct {
		cur, min, cpus int
		load           float64
		want           int
	}{
		{1, 1, 4, 0.2, 1},  // light: stay
		{1, 1, 4, 0.7, 2},  // above 60 % of one P: raise
		{2, 1, 4, 0.7, 2},  // 35 % of two: stay
		{2, 1, 4, 0.25, 1}, // under 30 % of one: lower
		{2, 1, 4, 0.35, 2}, // between: stay (hysteresis)
		{4, 1, 4, 3.5, 4},  // never above the CPUs
		{1, 2, 4, 0, 2},    // never below the minimum
		{3, 0, 1, 0, 1},    // a minimum of 0 means 1; one CPU
	}
	for _, c := range cases {
		if got := ProcsFor(c.cur, c.min, c.cpus, c.load); got != c.want {
			t.Errorf("ProcsFor(%d, %d, %d, %.2f) = %d, want %d", c.cur, c.min, c.cpus, c.load, got, c.want)
		}
	}
}
