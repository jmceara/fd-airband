package output

import "testing"

// Opus recordings are written as .ogg: retention has to see every format.
func TestSweep_RegressionOggNeverDeleted(t *testing.T) {
	for _, f := range []string{FormatWAV, FormatOpus, FormatMP3} {
		if name := "x" + formatExt(f); !isRecording(name) {
			t.Errorf("retention ignores %s", name)
		}
	}
}
