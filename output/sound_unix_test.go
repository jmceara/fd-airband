//go:build unix

package output

import (
	"slices"
	"testing"
)

func TestSoundcardPlayerArgs(t *testing.T) {
	if got := aplayArgs("default", 8000, 1); slices.Contains(got, "-D") || !slices.Contains(got, "S16_LE") {
		t.Fatalf("aplay default device args %v", got)
	}
	if got := aplayArgs("hw:1,0", 16000, 2); !slices.Contains(got, "hw:1,0") || !slices.Contains(got, "16000") ||
		got[slices.Index(got, "-c")+1] != "2" {
		t.Fatalf("aplay args %v", got)
	}
	if got := ffplayArgs(8000, 2); !slices.Contains(got, "stereo") || !slices.Contains(got, "-nodisp") {
		t.Fatalf("ffplay args %v", got)
	}
}
