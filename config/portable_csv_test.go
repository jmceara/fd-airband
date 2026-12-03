package config

import (
	"strings"
	"testing"
)

// The spreadsheet form: commas or semicolons, comma or dot decimals, accents, a BOM, bad rows named and left out.
func TestParseChannelsCSV(t *testing.T) {
	data := "\xef\xbb\xbfFrequência;Nome;Modo;Prioridade;Squelch\n" +
		"118,100;Torre São Paulo;AM;sim;snr\n" +
		"121.5;Emergência;nfm;;\n" +
		"118.005;Torre 8.33;am;não;\n" + // an 8.33 designator
		"abc;Quebrada;am;;\n" + // not a frequency
		"120.0;Ruim;fm;;\n" + // bad mode
		"\n" +
		"119,1;Torre São Paulo;am;;\n" // same name again: the id gets a suffix
	chs, notes, err := ParseChannelsCSV([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	if len(chs) != 4 || len(notes) != 2 {
		t.Fatalf("%d channels, %d notes: %v / %v", len(chs), len(notes), chs, notes)
	}
	c := chs[0]
	if c.FreqHz != 118_100_000 || c.Label != "Torre São Paulo" || c.ID != "torre-sao-paulo" || c.Mode != "am" || !c.Priority ||
		c.Squelch.Mode != "snr" || !c.Enabled || c.Spacing != "25k" {
		t.Errorf("first row: %+v", c)
	}
	if chs[1].Mode != "nfm" || chs[1].Priority || chs[1].Squelch.Mode != "auto" || chs[1].ID != "emergencia" {
		t.Errorf("second row: %+v", chs[1])
	}
	if chs[2].Spacing != "8.33k" || chs[2].FreqHz != 118_000_000 {
		t.Errorf("8.33 row: %+v", chs[2])
	}
	if chs[3].ID != "torre-sao-paulo-2" {
		t.Errorf("repeated name: %q", chs[3].ID)
	}
	if !strings.HasPrefix(notes[0].Path, "line 5") || !strings.HasPrefix(notes[1].Path, "line 6") {
		t.Errorf("notes %+v", notes)
	}
	c2 := Default()
	c2.Channels = chs
	if err := c2.Validate(); err != nil {
		t.Errorf("the parsed channels do not validate: %v", err)
	}
}

func TestParseChannelsCSV_Errors(t *testing.T) {
	for name, data := range map[string]string{
		"empty":         "",
		"no freq":       "name,mode\nTorre,am\n",
		"header only":   "freq_mhz,name\n",
		"all rows bad":  "freq_mhz\nx\ny\n",
		"quote problem": "freq_mhz,name\n118.1,\"open\n",
	} {
		if _, _, err := ParseChannelsCSV([]byte(data)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// Export then parse gives the channels back (frequency, name, mode, spacing, priority, squelch).
func TestChannelsCSV_RoundTrip(t *testing.T) {
	src := sample()
	src.Channels[0].Priority = true
	src.Channels[1].Label = "Solo, com vírgula"
	out := ExportChannelsCSV(src.Channels)
	if !strings.HasPrefix(string(out), "freq_mhz,name,mode,spacing,priority,squelch\n118.05,Tower,am,25k,yes,auto\n") {
		t.Fatalf("csv:\n%s", out)
	}
	back, notes, err := ParseChannelsCSV(out)
	if err != nil || len(notes) != 0 || len(back) != 2 {
		t.Fatalf("%v %v %v", back, notes, err)
	}
	if back[0].FreqHz != 118_050_000 || !back[0].Priority || back[1].Label != "Solo, com vírgula" || back[1].FreqHz != 121_900_000 {
		t.Errorf("round trip: %+v", back)
	}
}
