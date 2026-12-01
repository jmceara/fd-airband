package rtlairbandconf

import "testing"

const mixerConf = `
devices: ({
  type = "rtlsdr"; index = 0; gain = 25; centerfreq = 118.5;
  channels: (
    { freq = 118.05; label = "Tower";
      outputs: ( { type = "mixer"; name = "sbsp"; balance = -0.6; ampfactor = 0.5; } ); },
    { freq = 121.9; label = "Ground";
      outputs: ( { type = "mixer"; name = "sbsp"; balance = 0.6; } ); }
  );
});

mixers: {
  sbsp: {
    outputs: (
      { type = "icecast"; server = "ice.example"; port = 8000; mountpoint = "sbsp.mp3";
        username = "source"; password = "pw"; },
      { type = "file"; directory = "/rec"; filename_template = "sbsp"; }
    );
  };
  other: { outputs: ( { type = "udp_stream"; dest_address = "192.0.2.1"; dest_port = 6000; } ); }
};
`

func TestParseMixers(t *testing.T) {
	cfg, err := Parse(mixerConf)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Mixers) != 2 || cfg.Mixers[0].Name != "sbsp" || cfg.Mixers[1].Name != "other" {
		t.Fatalf("mixers = %+v", cfg.Mixers)
	}
	if n := len(cfg.Mixers[0].Outputs); n != 2 || cfg.Mixers[0].Outputs[0].Mountpoint != "sbsp.mp3" {
		t.Fatalf("sbsp outputs = %+v", cfg.Mixers[0].Outputs)
	}
	in := cfg.Devices[0].Channels[0].Outputs[0]
	if in.Type != "mixer" || in.Name != "sbsp" || in.Balance != -0.6 || in.AmpFactor != 0.5 {
		t.Fatalf("mixer input = %+v", in)
	}
	if b := cfg.Devices[0].Channels[1].Outputs[0].Balance; b != 0.6 {
		t.Fatalf("ground balance = %v", b)
	}
}

func TestSerialiseMixersRoundTrip(t *testing.T) {
	cfg, err := Parse(mixerConf)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Parse(Serialise(cfg))
	if err != nil {
		t.Fatalf("re-parse: %v\n%s", err, Serialise(cfg))
	}
	if len(again.Mixers) != 2 || len(again.Mixers[0].Outputs) != 2 || again.Mixers[1].Outputs[0].DestPort != 6000 {
		t.Fatalf("mixers after round trip = %+v", again.Mixers)
	}
	in := again.Devices[0].Channels[0].Outputs[0]
	if in.Name != "sbsp" || in.Balance != -0.6 || in.AmpFactor != 0.5 {
		t.Fatalf("mixer input after round trip = %+v", in)
	}
}
