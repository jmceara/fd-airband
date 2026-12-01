package rtlairbandconf

import (
	"strings"
	"testing"
)

// The suggestion must be a file RTLSDR-Airband accepts: no Validate errors,
// and it survives Serialise → Parse unchanged.
func assertAccepted(t *testing.T, c *Config) string {
	t.Helper()
	if errs, _ := c.Validate(); len(errs) > 0 {
		t.Fatalf("suggestion has errors the program would refuse: %v", errs)
	}
	text := Serialise(c)
	back, err := Parse(text)
	if err != nil {
		t.Fatalf("suggested file does not parse: %v\n%s", err, text)
	}
	back.Normalize()
	if errs, _ := back.Validate(); len(errs) > 0 {
		t.Fatalf("re-parsed suggestion has errors: %v\n%s", errs, text)
	}
	return text
}

func TestSuggest_FromNothingIsAValidReference(t *testing.T) {
	c, warnings := Suggest(nil)
	text := assertAccepted(t, c)
	if len(warnings) != 0 {
		t.Fatalf("warnings: %v", warnings)
	}
	for _, want := range []string{`type = "rtlsdr";`, `centerfreq = "121.5M";`, `freq = "121.5M";`, `type = "file";`, `directory = "/tmp";`, `filename_template = "airband";`, `include_freq = true;`} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %s in:\n%s", want, text)
		}
	}
}

// Regression: "118.000" typed into a number field in a pt-BR browser became
// 118000 (the dot read as a thousands separator) and was saved as MHz.
func TestSuggest_KeepsTheFormAndFixesKHz_Regression118000(t *testing.T) {
	in := &Config{Devices: []Device{{Type: "rtlsdr", Serial: "00000030", Gain: 30, CenterFreq: 118000,
		Channels: []Channel{{Freq: 118000, Label: "Torre"}, {Freq: 119550000, Label: "Controle"}, {Freq: 0}}}}}
	c, warnings := Suggest(in)
	assertAccepted(t, c)
	d := c.Devices[0]
	if d.Serial != "00000030" || d.Gain != 30 || d.Mode != "multichannel" || len(d.Channels) != 2 {
		t.Fatalf("form content lost: %+v", d)
	}
	if d.Channels[0].Freq != 118 || d.Channels[1].Freq != 119.55 || d.CenterFreq != 118.775 {
		t.Fatalf("frequencies: ch=%g,%g centre=%g", d.Channels[0].Freq, d.Channels[1].Freq, d.CenterFreq)
	}
	if len(warnings) != 0 {
		t.Fatalf("118.000 and 119.550 fit one 2.56 MHz band: %v", warnings)
	}
	if in.Devices[0].Channels[0].Freq != 118000 {
		t.Fatal("Suggest modified its input")
	}
}

func TestSuggest_WarnsWhenChannelsDoNotFitOneSDR(t *testing.T) {
	_, warnings := Suggest(&Config{Devices: []Device{{Type: "rtlsdr", Channels: []Channel{{Freq: 118}, {Freq: 136}}}}})
	if len(warnings) == 0 {
		t.Fatal("118 and 136 MHz cannot share one 2.56 MHz band")
	}
}

func TestValidate_RefusesWhatTheProgramRefuses(t *testing.T) {
	c := &Config{Devices: []Device{{Type: "rtlsdr", CenterFreq: 120, Channels: []Channel{
		{Freq: 120},
		{Freq: 120.1, Outputs: []Output{{Type: "file", Directory: "/tmp"}}},
		{Freq: 120.2, Outputs: []Output{{Type: "udp_stream"}}},
	}}, {Type: "rtlsdr", Mode: "scan", Channels: []Channel{{Freq: 120, Outputs: []Output{{Type: "file", Directory: "/tmp", FilenameTemplate: "x"}}}}},
		{Type: "rtlsdr", Mode: "scan", Channels: []Channel{
			{Freqs: []float64{118, 119.55}, Labels: []string{"a"}, Modulations: []string{"am", "fm"}, Outputs: []Output{{Type: "file", Directory: "/tmp", FilenameTemplate: "x"}}},
			{Freqs: []float64{120}, Outputs: []Output{{Type: "file", Directory: "/tmp", FilenameTemplate: "x"}}},
		}}}}
	errs, _ := c.Validate()
	got := strings.Join(errs, "\n")
	for _, want := range []string{"channels[0]: no outputs defined", "both directory and filename_template", "missing dest_address", "missing dest_port",
		"devices[1].channels[0]: freqs should be a list with at least one element", "devices[2]: only one channel is allowed in scan mode",
		"1 labels for 2 frequencies", `"fm" is neither am nor nfm`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}

func TestNormalizeFreqMHz(t *testing.T) {
	for in, want := range map[float64]float64{118: 118, 119.55: 119.55, 118000: 118, 119550: 119.55, 119550000: 119.55, 1090: 1090} {
		if got := NormalizeFreqMHz(in); got != want {
			t.Errorf("%g → %g, want %g", in, got, want)
		}
	}
}
