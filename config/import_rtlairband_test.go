package config

import (
	"slices"
	"strings"
	"testing"

	"git.jonis.com.br/jmaurin/fd-airband/rtlairbandconf"
)

const sampleConf = `
devices: (
{
  type = "rtlsdr"; serial = "00000001"; gain = 38.6; correction = 2; centerfreq = 118.5;
  channels: (
    { freq = 118.05; label = "SBSP Tower"; squelch_threshold = -40;
      outputs: (
        { type = "file"; directory = "/var/rec"; filename_template = "twr"; },
        { type = "mixer"; name = "sbsp"; balance = -0.3; },
        { type = "icecast"; server = "ice.example"; port = 8000; mountpoint = "twr.mp3"; username = "source"; password = "pw"; }
      ); },
    { freq = 121.9; label = "SBSP Ground"; squelch_snr_threshold = 6.0; ctcss = 88.5;
      outputs: (
        { type = "file"; directory = "/var/rec"; },
        { type = "mixer"; name = "sbsp"; balance = 0.3; ampfactor = 0.5; },
        { type = "boondock_api"; }
      ); }
  );
},
{
  type = "rtlsdr"; index = 1; gain = 30; mode = "scan";
  channels: (
    { freqs = (118.05, 119.005, 123.45); labels = ("dup", "App 8.33", "Ops");
      outputs: ( { type = "udp_stream"; dest_address = "192.0.2.10"; dest_port = 6000; } ); }
  );
},
{ type = "mirisdr"; channels: ( { freq = 132.0; } ); }
);

mixers: {
  sbsp: { outputs: ( { type = "icecast"; server = "ice.example"; mountpoint = "sbsp"; password = "pw"; } ); };
  unused: { outputs: ( { type = "file"; directory = "/x"; } ); };
};
`

func TestImportRTLAirband(t *testing.T) {
	rc, err := rtlairbandconf.Parse(sampleConf)
	if err != nil {
		t.Fatal(err)
	}
	c := Default()
	c.Channels = []Channel{{ID: "emg", Label: "Emergency", FreqHz: 121500000, Mode: "am", Enabled: true, Squelch: Squelch{Mode: "auto"}}}
	c.Outputs = []Output{{ID: "rec", Type: "file", Enabled: true, Sources: []string{"emg"}, File: &FileOut{Dir: "recordings"}}}
	rep := ImportRTLAirband(c, rc)
	c.ApplyDefaults()
	if err := c.Validate(); err != nil {
		t.Fatalf("imported config does not validate: %v", err)
	}

	if !slices.Equal(rep.Devices, []string{"rtl-00000001", "rtl1"}) {
		t.Fatalf("devices %v", rep.Devices)
	}
	for _, d := range c.Devices {
		if d.Enabled {
			t.Errorf("imported dongle %q is switched on: only the operator turns a dongle on", d.ID)
		}
	}
	if d := c.Devices[0]; d.Gain != "38.6" || d.PPM != 2 || d.Serial != "00000001" || d.Driver != "rtlsdr" {
		t.Fatalf("device %+v", d)
	}
	// 2 channels + 3 scan frequencies, one of which (118.05) is already imported.
	if !slices.Equal(rep.Channels, []string{"sbsp-tower", "sbsp-ground", "app-8-33", "ops", "132-000"}) {
		t.Fatalf("channels %v", rep.Channels)
	}
	byID := map[string]Channel{}
	for _, ch := range c.Channels {
		byID[ch.ID] = ch
	}
	if s := byID["sbsp-tower"].Squelch; s.Mode != "level" || *s.LevelDB != -40 {
		t.Fatalf("tower squelch %+v", s)
	}
	if s := byID["sbsp-ground"].Squelch; s.Mode != "snr" || *s.LevelDB != 6 {
		t.Fatalf("ground squelch %+v", s)
	}
	if ch := byID["app-8-33"]; ch.FreqHz != 119005000 || ch.Spacing != "8.33k" {
		t.Fatalf("8.33 channel %+v", ch)
	}

	if len(c.Mixers) != 1 || c.Mixers[0].ID != "sbsp" || len(c.Mixers[0].Inputs) != 2 {
		t.Fatalf("mixers %+v", c.Mixers)
	}
	if in := c.Mixers[0].Inputs[1]; in.Ch != "sbsp-ground" || in.Pan != 0.3 || in.GainDB != -6 {
		t.Fatalf("ground mixer input %+v", in)
	}

	outs := map[string]Output{}
	for _, o := range c.Outputs {
		outs[o.ID] = o
	}
	// The two channels sharing /var/rec share one file output; the id "rec"
	// was taken by the existing output.
	if o := outs["rec-2"]; o.Type != "file" || !slices.Equal(o.Sources, []string{"sbsp-tower", "sbsp-ground"}) || o.File.Dir != "/var/rec" {
		t.Fatalf("file output %+v", o)
	}
	if o := outs["ice-twr"]; o.Icecast == nil || o.Icecast.URL != "http://ice.example:8000/twr.mp3" || o.Icecast.Password != "pw" {
		t.Fatalf("icecast output %+v", o)
	}
	if o := outs["ice-sbsp"]; !slices.Equal(o.Sources, []string{"mix:sbsp"}) {
		t.Fatalf("mixer icecast output %+v", o)
	}
	if o := outs["udp-6000"]; o.UDP.Addr != "192.0.2.10:6000" || !slices.Equal(o.Sources, []string{"sbsp-tower", "app-8-33", "ops"}) {
		t.Fatalf("udp output %+v", o)
	}

	notes := map[string]string{}
	for _, n := range rep.Notes {
		notes[n.Path] = n.Msg
	}
	for path, want := range map[string]string{
		"devices[0].channels[1].ctcss":                        "CTCSS",
		"devices[0].channels[1].outputs[2].type":              "boondock_api",
		"devices[1].index":                                    "serial",
		"devices[2].type":                                     "mirisdr",
		"mixers.unused":                                       "no channel feeds",
		"devices[1].channels[0].freqs[0]":                     "already configured",
		"devices[0].channels[0].outputs[0].filename_template": "naming",
	} {
		if !strings.Contains(notes[path], want) {
			t.Errorf("note at %s = %q, want it to mention %q", path, notes[path], want)
		}
	}
}

func TestSlug(t *testing.T) {
	for in, want := range map[string]string{
		"SBSP Tower":            "sbsp-tower",
		"  --Ops!! ":            "ops",
		"":                      "x",
		"Ünïcødé":               "n-c-d",
		strings.Repeat("a", 40): strings.Repeat("a", 32),
	} {
		if got := slug(in, ""); got != want {
			t.Errorf("slug(%q) = %q, want %q", in, got, want)
		}
	}
}
