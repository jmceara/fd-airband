package rtlairbandconf

import (
	"strings"
	"testing"
)

// The operator set both squelch fields to 0 to hear everything while tuning
// the gain; Save dropped the zeros and the page came back with -35 / 20, two
// defaults the program does not have. RTLSDR-Airband: squelch_threshold 0 or
// absent = automatic squelch; squelch_snr_threshold absent or -1 = 9.54 dB,
// 0 = squelch always open.
func TestSquelch_RegressionZeroSNRSurvivesSave(t *testing.T) {
	zero := 0.0
	cfg := &Config{Devices: []Device{{
		Type: "rtlsdr", Mode: "scan", Gain: 16,
		Channels: []Channel{{
			Freqs: []float64{118.0}, SquelchThreshold: 0, SquelchSNRThreshold: &zero,
			Outputs: []Output{{Type: "file", Directory: "/tmp", FilenameTemplate: "x"}},
		}},
	}}}
	out := Serialise(cfg)
	if !strings.Contains(out, "squelch_snr_threshold = 0") {
		t.Fatalf("SNR 0 (always open) not written:\n%s", out)
	}
	if strings.Contains(out, "squelch_threshold =") {
		t.Errorf("squelch_threshold 0 (automatic) must not be written:\n%s", out)
	}
	back, err := Parse(out)
	if err != nil {
		t.Fatalf("parse back: %v", err)
	}
	ch := back.Devices[0].Channels[0]
	if ch.SquelchThreshold != 0 {
		t.Errorf("squelch_threshold read back as %d, want 0", ch.SquelchThreshold)
	}
	if ch.SquelchSNRThreshold == nil || *ch.SquelchSNRThreshold != 0 {
		t.Errorf("squelch_snr_threshold read back as %v, want 0", ch.SquelchSNRThreshold)
	}
}

func TestSquelch_AbsentIsProgramDefault(t *testing.T) {
	src := `devices: ({ type = "rtlsdr"; index = 0; gain = 20; centerfreq = 118.0;
  channels: ({ freq = 118.0; squelch_snr_threshold = -1; outputs: ({ type = "file"; directory = "/tmp"; filename_template = "x"; }); });
});`
	cfg, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ch := cfg.Devices[0].Channels[0]
	if ch.SquelchThreshold != 0 || ch.SquelchSNRThreshold != nil {
		t.Errorf("absent/-1 squelch = %d/%v, want 0/nil (program defaults)", ch.SquelchThreshold, ch.SquelchSNRThreshold)
	}
	if out := Serialise(cfg); strings.Contains(out, "squelch") {
		t.Errorf("default squelch written:\n%s", out)
	}
}

func TestValidate_SquelchRange(t *testing.T) {
	neg := -3.0
	cfg := &Config{Devices: []Device{{
		Type: "rtlsdr", Mode: "multichannel", CenterFreq: 118,
		Channels: []Channel{{
			Freq: 118, SquelchThreshold: 5, SquelchSNRThreshold: &neg,
			Outputs: []Output{{Type: "file", Directory: "/tmp", FilenameTemplate: "x"}},
		}},
	}}}
	errs, _ := cfg.Validate()
	joined := strings.Join(errs, "\n")
	if !strings.Contains(joined, "squelch_threshold") || !strings.Contains(joined, "squelch_snr_threshold") {
		t.Errorf("out-of-range squelch accepted: %v", errs)
	}
}
