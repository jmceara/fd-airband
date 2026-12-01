package api

import "testing"

func TestRecordingType_RegressionOggServedAsWAV(t *testing.T) {
	for path, want := range map[string]string{
		"a/x.wav": "audio/wav", "a/x.ogg": "audio/ogg", "a/x.OPUS": "audio/ogg", "a/x.mp3": "audio/mpeg",
	} {
		if got := recordingType(path); got != want {
			t.Errorf("recordingType(%q) = %q, want %q", path, got, want)
		}
	}
}
