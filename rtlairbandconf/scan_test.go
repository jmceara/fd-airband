package rtlairbandconf

import (
	"strings"
	"testing"
)

// Scan mode, the user's main use: one channel, a "freqs" list, labels and
// modulations per frequency — written the way the program reads them.
func TestScanMode_RoundTripAndProgramRules(t *testing.T) {
	in := &Config{Devices: []Device{{Type: "rtlsdr", Serial: "00000030", Gain: 30, Mode: "scan", Channels: []Channel{{
		Freqs: []float64{118, 119.55}, Labels: []string{"Torre", "Controle"}, Modulations: []string{"am", "am"},
		Outputs: []Output{{Type: "file", Directory: "/tmp", FilenameTemplate: "airband", IncludeFreq: true}},
	}}}}}
	text := assertAccepted(t, in)
	for _, want := range []string{`mode = "scan";`, `freqs = ( "118M", "119.55M" );`, `labels = ( "Torre", "Controle" );`} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %s in:\n%s", want, text)
		}
	}
	for _, bad := range []string{"centerfreq", "modulations", " freq = "} {
		if strings.Contains(text, bad) {
			t.Errorf("%q must not be written in scan mode (ignored or refused by the program):\n%s", bad, text)
		}
	}
	back, _ := Parse(text)
	ch := back.Devices[0].Channels[0]
	if len(ch.Freqs) != 2 || ch.Freqs[1] != 119.55 || len(ch.Labels) != 2 || ch.Labels[1] != "Controle" {
		t.Fatalf("parsed back: %+v", ch)
	}

	in.Devices[0].Channels[0].Modulations = []string{"am", "nfm"}
	if text := assertAccepted(t, in); !strings.Contains(text, `modulations = ( "am", "nfm" );`) || strings.Contains(text, "modulation = ") {
		t.Fatalf("mixed modulations must be one list, never both keys:\n%s", text)
	}
	in.Devices[0].Channels[0].Labels = []string{"", ""}
	if text := assertAccepted(t, in); strings.Contains(text, "labels") {
		t.Fatalf("empty labels must not be written:\n%s", text)
	}
}

// A scan-mode form with several channels (or single "freq" values) becomes
// the one channel the program allows, keeping every frequency and label.
func TestSuggest_ScanFoldsChannelsIntoOne(t *testing.T) {
	in := &Config{Devices: []Device{{Type: "rtlsdr", Mode: "scan", Channels: []Channel{
		{Freq: 118000, Label: "Torre"},
		{Freqs: []float64{119.55, 0}, Labels: []string{"Controle", "x"}, Modulations: []string{"nfm"}},
	}}}}
	c, _ := Suggest(in)
	assertAccepted(t, c)
	d := c.Devices[0]
	if d.Mode != "scan" || len(d.Channels) != 1 {
		t.Fatalf("got %+v", d)
	}
	ch := d.Channels[0]
	if len(ch.Freqs) != 2 || ch.Freqs[0] != 118 || ch.Freqs[1] != 119.55 || ch.Labels[0] != "Torre" || ch.Labels[1] != "Controle" || ch.Modulations[1] != "nfm" || len(ch.Outputs) != 1 {
		t.Fatalf("got %+v", ch)
	}
	if in.Devices[0].Channels[1].Freqs[0] != 119.55 || in.Devices[0].Channels[0].Freq != 118000 {
		t.Fatal("Suggest modified its input")
	}
	empty, _ := Suggest(&Config{Devices: []Device{{Type: "rtlsdr", Mode: "scan"}}})
	assertAccepted(t, empty)
	if f := empty.Devices[0].Channels[0].Freqs; len(f) != 1 || f[0] != SuggestedFreqMHz {
		t.Fatalf("empty scan device: %v", f)
	}
}

// The program reads a bare float as MHz: "1090.0" is 1090 MHz, not Hz.
func TestParseFreq_BareFloatIsMHz(t *testing.T) {
	for raw, want := range map[string]float64{"1090.0": 1090, "118.5": 118.5, "118500000": 118.5, "118.5M": 118.5, "118500k": 118.5} {
		if got, err := parseFreqMHz(raw); err != nil || got != want {
			t.Errorf("%s → %g (%v), want %g", raw, got, err, want)
		}
	}
}
