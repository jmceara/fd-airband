package config

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

var portableNow = time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

// roundTrip sends the document through JSON, as a file does.
func roundTrip(t *testing.T, p *Portable) *Portable {
	t.Helper()
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var out Portable
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return &out
}

func export(t *testing.T, c *Config, sections ...string) *Portable {
	t.Helper()
	p, _, err := ExportPortable(c, sections, portableNow)
	if err != nil {
		t.Fatal(err)
	}
	return roundTrip(t, p)
}

func mustValid(t *testing.T, c *Config) {
	t.Helper()
	c.ApplyDefaults()
	if err := c.Validate(); err != nil {
		t.Fatalf("merged config invalid: %v", err)
	}
}

// Export then import into an empty configuration gives the same channels and settings back.
func TestPortable_RoundTripIntoEmptyConfig(t *testing.T) {
	src := sample()
	src.Watch.VAD = true
	src.Scan.DwellMs = 150
	src.Station = &Station{Lat: -21.1, Lon: -47.7, RadiusKm: 80}
	p := export(t, src, SectionChannels, SectionSettings, SectionOutputs)
	dst := Default()
	rep, err := dst.MergePortable(p, PortableOptions{})
	if err != nil {
		t.Fatal(err)
	}
	mustValid(t, dst)
	if !rep.Changed {
		t.Error("an import into an empty configuration changed nothing")
	}
	if !sameJSON(SortedChannels(src.Channels), SortedChannels(dst.Channels)) {
		t.Errorf("channels differ:\n%v\n%v", src.Channels, dst.Channels)
	}
	if dst.Scan.DwellMs != 150 || !dst.Watch.VAD || dst.Station == nil || dst.Station.RadiusKm != 80 {
		t.Errorf("settings lost: %+v %+v %+v", dst.Scan, dst.Watch, dst.Station)
	}
	if len(dst.Mixers) != 1 || len(dst.Outputs) != 3 {
		t.Fatalf("mixers %d, outputs %d", len(dst.Mixers), len(dst.Outputs))
	}
	for _, o := range dst.Outputs {
		if o.Enabled {
			t.Errorf("output %s arrived switched on", o.ID)
		}
	}
	// a second import of the same file changes nothing
	again, err := dst.MergePortable(p, PortableOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if again.Changed || len(again.Added)+len(again.Updated) != 0 {
		t.Errorf("a repeated import changed things: %+v", again)
	}
}

// No secret, no pipe command and no program path ever leaves the file or enters from it.
func TestPortable_NeverCarriesSecretsOrCommands(t *testing.T) {
	src := sample()
	src.Web.Auth.PasswordHash = "hash-of-the-admin"
	src.Transcription.Binary = "/opt/whisper/whisper-server"
	src.Outputs = append(src.Outputs, Output{ID: "pp", Type: "pipe", Enabled: true, Sources: []string{"twr"}, Pipe: &PipeOut{Command: "rm -rf /"}})
	p, notes, err := ExportPortable(src, []string{SectionChannels, SectionDevices, SectionSettings, SectionOutputs}, portableNow)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(p)
	for _, bad := range []string{"s3cret", "hash-of-the-admin", "whisper-server", "rm -rf", `"web"`, "password_hash"} {
		if strings.Contains(string(data), bad) {
			t.Errorf("the document contains %q", bad)
		}
	}
	if len(notes) < 2 {
		t.Errorf("notes %v: want the pipe and the Icecast password named", notes)
	}
	// a hand-written file with a pipe output and a binary is ignored on import
	hand := &Portable{Format: PortableFormat, Version: 1, Sections: []string{SectionSettings, SectionOutputs},
		Settings: &PortableSettings{Transcription: &Transcription{Mode: "local", Model: "auto", Language: "auto", Binary: "/tmp/evil"}},
		Outputs:  []Output{{ID: "pp", Type: "pipe", Enabled: true, Pipe: &PipeOut{Command: "evil"}}}}
	dst := sample()
	dst.Transcription.Binary = "/usr/bin/whisper"
	rep, err := dst.MergePortable(roundTrip(t, hand), PortableOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if dst.Transcription.Binary != "/usr/bin/whisper" || dst.Transcription.Mode != "local" {
		t.Errorf("transcription after import: %+v", dst.Transcription)
	}
	for _, o := range dst.Outputs {
		if o.Type == "pipe" {
			t.Error("a pipe output was imported")
		}
	}
	if !slices.Contains(rep.Skipped, "output:pp") {
		t.Errorf("the pipe output is not reported as skipped: %+v", rep)
	}
}

// Merge: the same frequency and mode updates the channel here (our id stays), a new frequency is added, an id used by
// another frequency gets a suffix, and the outputs follow the renamed channel.
func TestPortable_MergeChannelsByFrequencyAndMode(t *testing.T) {
	dst := sample() // twr 118.050 am, gnd 121.900 am
	doc := &Portable{Format: PortableFormat, Version: 1, Sections: []string{SectionChannels, SectionOutputs},
		Channels: []Channel{
			{ID: "tower", Label: "Torre SBSP", FreqHz: 118050000, Mode: "am", Enabled: true, Squelch: Squelch{Mode: "snr"}, Priority: true},
			{ID: "gnd", Label: "Other", FreqHz: 130000000, Mode: "am", Enabled: true}, // our "gnd" id, another frequency
			{ID: "apron", FreqHz: 121900000, Mode: "nfm", Enabled: true},              // same frequency, another mode: a new channel
		},
		Outputs: []Output{{ID: "rec2", Type: "file", Enabled: true, Sources: []string{"gnd", "tower", "ghost"},
			File: &FileOut{Dir: "r", Format: "wav", MaxAgeDays: 1, MaxGB: 1}}}}
	rep, err := dst.MergePortable(roundTrip(t, doc), PortableOptions{})
	if err != nil {
		t.Fatal(err)
	}
	mustValid(t, dst)
	byID := map[string]Channel{}
	for _, c := range dst.Channels {
		byID[c.ID] = c
	}
	if len(dst.Channels) != 4 {
		t.Fatalf("channels %d: %v", len(dst.Channels), dst.Channels)
	}
	if c := byID["twr"]; c.Label != "Torre SBSP" || !c.Priority || c.Squelch.Mode != "snr" {
		t.Errorf("twr not updated in place: %+v", c)
	}
	if c := byID["gnd"]; c.FreqHz != 121900000 {
		t.Errorf("our gnd was overwritten: %+v", c)
	}
	if c, ok := byID["gnd-2"]; !ok || c.FreqHz != 130000000 {
		t.Errorf("the clashing id was not suffixed: %v", byID)
	}
	var out Output
	for _, o := range dst.Outputs {
		if o.ID == "rec2" {
			out = o
		}
	}
	if !slices.Equal(out.Sources, []string{"gnd-2", "twr"}) || out.Enabled {
		t.Errorf("output sources %v enabled %v (want [gnd-2 twr], off; ghost left out)", out.Sources, out.Enabled)
	}
	if !slices.Contains(rep.Updated, "channel:twr") || !slices.Contains(rep.Added, "channel:gnd-2") || !slices.Contains(rep.Added, "channel:apron") {
		t.Errorf("report %+v", rep)
	}
}

// Replace makes the channel list the document's.
func TestPortable_ReplaceChannels(t *testing.T) {
	dst := sample()
	doc := &Portable{Format: PortableFormat, Version: 1, Sections: []string{SectionChannels},
		Channels: []Channel{{ID: "x", FreqHz: 119100000, Mode: "am", Enabled: true}}}
	rep, err := dst.MergePortable(roundTrip(t, doc), PortableOptions{Replace: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(dst.Channels) != 1 || dst.Channels[0].ID != "x" || len(rep.Skipped) != 2 {
		t.Errorf("channels %v report %+v", dst.Channels, rep)
	}
	// the outputs of the old channels now point at nothing: the caller's validation says so
	if err := dst.Validate(); err == nil {
		t.Error("outputs of removed channels were accepted")
	}
}

// Dongles: matched by serial (our id and address stay) and a new one arrives switched off.
func TestPortable_DevicesBySerial(t *testing.T) {
	dst := Default()
	dst.Devices = []Device{{ID: "mine", Driver: "rtlsdr", Serial: "00000040", Enabled: true, Gain: "auto"}}
	doc := &Portable{Format: PortableFormat, Version: 1, Sections: []string{SectionDevices}, Devices: []Device{
		{ID: "theirs", Driver: "rtlsdr", Serial: "00000040", Enabled: true, Gain: "38.6", PPM: 3, SampleRate: 2048000},
		{ID: "second", Driver: "rtlsdr", Serial: "00000001", Enabled: true, Gain: "auto"},
	}}
	rep, err := dst.MergePortable(roundTrip(t, doc), PortableOptions{})
	if err != nil {
		t.Fatal(err)
	}
	mustValid(t, dst)
	if len(dst.Devices) != 2 {
		t.Fatalf("devices %+v", dst.Devices)
	}
	if d := dst.Devices[0]; d.ID != "mine" || d.Gain != "38.6" || d.PPM != 3 || !d.Enabled {
		t.Errorf("serial match: %+v", d)
	}
	if d := dst.Devices[1]; d.Serial != "00000001" || d.Enabled {
		t.Errorf("new dongle: %+v (want added switched off)", d)
	}
	if !slices.Contains(rep.Updated, "device:mine") || !slices.Contains(rep.Added, "device:second") || len(rep.Notes) == 0 {
		t.Errorf("report %+v", rep)
	}
}

// An import never switches a dongle on: not one switched off here, not one new to this machine. A receiver on
// the network keeps what the document says.
func TestPortable_ImportNeverSwitchesADongleOn(t *testing.T) {
	for _, replace := range []bool{false, true} {
		dst := Default()
		dst.Devices = []Device{
			{ID: "off", Driver: "rtlsdr", Serial: "00000001", Gain: "auto"},
			{ID: "on", Driver: "rtlsdr", Serial: "00000002", Gain: "auto", Enabled: true},
		}
		doc := &Portable{Format: PortableFormat, Version: 1, Sections: []string{SectionDevices}, Devices: []Device{
			{ID: "off", Driver: "rtlsdr", Serial: "00000001", Gain: "auto", Enabled: true},
			{ID: "on", Driver: "rtlsdr", Serial: "00000002", Gain: "auto", Enabled: true},
			{ID: "new", Driver: "airspy", Serial: "a1", Gain: "auto", Enabled: true},
			{ID: "net", Driver: "rtltcp", URL: "tcp://receiver.example:1234", Gain: "auto", Enabled: true},
		}}
		if _, err := dst.MergePortable(roundTrip(t, doc), PortableOptions{Replace: replace}); err != nil {
			t.Fatal(err)
		}
		on := map[string]bool{}
		for _, d := range dst.Devices {
			on[d.ID] = d.Enabled
		}
		if on["off"] || !on["on"] || on["new"] || !on["net"] {
			t.Errorf("replace=%v: switched on %v", replace, on)
		}
	}
}

func TestPortable_RefusesWhatItCannotRead(t *testing.T) {
	c := sample()
	for name, p := range map[string]*Portable{
		"other format": {Format: "rtl_airband", Version: 1},
		"no version":   {Format: PortableFormat},
		"newer":        {Format: PortableFormat, Version: PortableVersion + 1},
		"bad section":  {Format: PortableFormat, Version: 1, Sections: []string{"everything"}},
	} {
		if _, err := c.MergePortable(p, PortableOptions{}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := c.MergePortable(&Portable{Format: PortableFormat, Version: 1}, PortableOptions{Sections: []string{"x"}}); err == nil {
		t.Error("an unknown chosen section was accepted")
	}
	if _, _, err := ExportPortable(c, []string{"x"}, portableNow); err == nil {
		t.Error("export of an unknown section")
	}
}

// Only the chosen sections are taken.
func TestPortable_ChosenSectionsOnly(t *testing.T) {
	src := sample()
	src.Scan.DwellMs = 222
	p := export(t, src, SectionChannels, SectionSettings)
	dst := Default()
	if _, err := dst.MergePortable(p, PortableOptions{Sections: []string{SectionChannels}}); err != nil {
		t.Fatal(err)
	}
	if len(dst.Channels) != 2 || dst.Scan.DwellMs == 222 {
		t.Errorf("channels %d dwell %d", len(dst.Channels), dst.Scan.DwellMs)
	}
}
