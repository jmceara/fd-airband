package rtlairbandconf

import (
	"testing"
)

const minimalConf = `
# minimal test config
fft_size = 4096;
log_scan_active = false;
localtime = true;

devices = (
  {
    type = "rtlsdr";
    index = 0;
    gain = 30.0;
    centerfreq = "124.0M";
    correction = 5;
    mode = "multichannel";
    sample_rate = 2560000;
    buffers = 10;
    tau = 0;

    channels = (
      {
        freq = "121.5M";
        modulation = "am";
        label = "ATIS";
        squelch_threshold = -35;

        outputs = (
          {
            type = "icecast";
            server = "localhost";
            port = 8000;
            mountpoint = "atis.mp3";
            username = "source";
            password = "hackme";
          }
        );
      }
    );
  }
);
`

func TestParse_Minimal(t *testing.T) {
	cfg, err := Parse(minimalConf)
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}

	if cfg.FftSize != 4096 {
		t.Errorf("fft_size: got %d, want 4096", cfg.FftSize)
	}
	if cfg.LogScanActive {
		t.Errorf("log_scan_active: got true, want false")
	}
	if !cfg.LocalTime {
		t.Errorf("localtime: got false, want true")
	}
	if len(cfg.Devices) != 1 {
		t.Fatalf("devices: got %d, want 1", len(cfg.Devices))
	}

	dev := cfg.Devices[0]
	if dev.Type != "rtlsdr" {
		t.Errorf("device type: got %q, want rtlsdr", dev.Type)
	}
	if dev.Gain != 30.0 {
		t.Errorf("device gain: got %v, want 30.0", dev.Gain)
	}
	if dev.CenterFreq != 124.0 {
		t.Errorf("centerfreq: got %v, want 124.0", dev.CenterFreq)
	}
	if dev.Correction != 5 {
		t.Errorf("correction: got %d, want 5", dev.Correction)
	}
	if len(dev.Channels) != 1 {
		t.Fatalf("channels: got %d, want 1", len(dev.Channels))
	}

	ch := dev.Channels[0]
	if ch.Freq != 121.5 {
		t.Errorf("channel freq: got %v, want 121.5", ch.Freq)
	}
	if ch.Modulation != "am" {
		t.Errorf("modulation: got %q, want am", ch.Modulation)
	}
	if ch.Label != "ATIS" {
		t.Errorf("label: got %q, want ATIS", ch.Label)
	}
	if ch.SquelchThreshold != -35 {
		t.Errorf("squelch_threshold: got %d, want -35", ch.SquelchThreshold)
	}
	if len(ch.Outputs) != 1 {
		t.Fatalf("outputs: got %d, want 1", len(ch.Outputs))
	}

	out := ch.Outputs[0]
	if out.Type != "icecast" {
		t.Errorf("output type: got %q, want icecast", out.Type)
	}
	if out.Server != "localhost" {
		t.Errorf("server: got %q, want localhost", out.Server)
	}
	if out.Port != 8000 {
		t.Errorf("port: got %d, want 8000", out.Port)
	}
	if out.Mountpoint != "atis.mp3" {
		t.Errorf("mountpoint: got %q, want atis.mp3", out.Mountpoint)
	}
	if out.Password != "hackme" {
		t.Errorf("password: got %q, want hackme", out.Password)
	}
}

func TestParse_FrequencyFormats(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  float64
	}{
		{"integer Hz", "121500000", 121.5},
		{"bare float MHz", "121.5", 121.5},
		{"quoted M suffix", `"121.5M"`, 121.5},
		{"quoted k suffix", `"121500k"`, 121.5},
		{"quoted G suffix", `"0.1215G"`, 121.5},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := `devices = ( { type = "rtlsdr"; gain = 30.0; centerfreq = "124.0M"; channels = ( { freq = ` + tc.input + `; outputs = (); } ); } );`
			cfg, err := Parse(src)
			if err != nil {
				t.Fatalf("Parse error: %v", err)
			}
			if len(cfg.Devices) == 0 || len(cfg.Devices[0].Channels) == 0 {
				t.Fatal("no devices or channels parsed")
			}
			got := cfg.Devices[0].Channels[0].Freq
			// allow small floating-point tolerance
			if got < tc.want-0.0001 || got > tc.want+0.0001 {
				t.Errorf("freq: got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestParse_UnknownKeys(t *testing.T) {
	src := `
fft_size = 2048;
totally_unknown_key = "some value";
another_unknown = 42;
yet_another = { nested = true; };
devices = ();
`
	_, err := Parse(src)
	if err != nil {
		t.Errorf("Parse should ignore unknown keys, got error: %v", err)
	}
}

func TestSerialise_RoundTrip(t *testing.T) {
	cfg1, err := Parse(minimalConf)
	if err != nil {
		t.Fatalf("first Parse error: %v", err)
	}

	serialised := Serialise(cfg1)

	cfg2, err := Parse(serialised)
	if err != nil {
		t.Fatalf("second Parse error: %v\nserialised:\n%s", err, serialised)
	}

	// Compare key fields
	if cfg1.FftSize != cfg2.FftSize {
		t.Errorf("fft_size: %d → %d", cfg1.FftSize, cfg2.FftSize)
	}
	if cfg1.LocalTime != cfg2.LocalTime {
		t.Errorf("localtime: %v → %v", cfg1.LocalTime, cfg2.LocalTime)
	}
	if len(cfg1.Devices) != len(cfg2.Devices) {
		t.Fatalf("devices count: %d → %d", len(cfg1.Devices), len(cfg2.Devices))
	}
	d1, d2 := cfg1.Devices[0], cfg2.Devices[0]
	if d1.Type != d2.Type {
		t.Errorf("device type: %q → %q", d1.Type, d2.Type)
	}
	if d1.Gain != d2.Gain {
		t.Errorf("gain: %v → %v", d1.Gain, d2.Gain)
	}
	if d1.CenterFreq != d2.CenterFreq {
		t.Errorf("centerfreq: %v → %v", d1.CenterFreq, d2.CenterFreq)
	}
	if d1.Correction != d2.Correction {
		t.Errorf("correction: %d → %d", d1.Correction, d2.Correction)
	}
	if len(d1.Channels) != len(d2.Channels) {
		t.Fatalf("channels count: %d → %d", len(d1.Channels), len(d2.Channels))
	}
	c1, c2 := d1.Channels[0], d2.Channels[0]
	if c1.Freq != c2.Freq {
		t.Errorf("channel freq: %v → %v", c1.Freq, c2.Freq)
	}
	if c1.Label != c2.Label {
		t.Errorf("label: %q → %q", c1.Label, c2.Label)
	}
	if len(c1.Outputs) != len(c2.Outputs) {
		t.Fatalf("outputs count: %d → %d", len(c1.Outputs), len(c2.Outputs))
	}
	o1, o2 := c1.Outputs[0], c2.Outputs[0]
	if o1.Type != o2.Type {
		t.Errorf("output type: %q → %q", o1.Type, o2.Type)
	}
	if o1.Server != o2.Server {
		t.Errorf("server: %q → %q", o1.Server, o2.Server)
	}
	if o1.Password != o2.Password {
		t.Errorf("password: %q → %q", o1.Password, o2.Password)
	}
}

func TestSerialise_Defaults(t *testing.T) {
	cfg := &Config{
		Devices: []Device{
			{
				Type:       "rtlsdr",
				Gain:       30.0,
				CenterFreq: 124.0,
				Channels: []Channel{
					{
						Freq:                121.5,
						Modulation:          "am", // default — should NOT appear
						AmpFactor:           1.0,  // default — should NOT appear
						Highpass:            100,  // default — should NOT appear
						Lowpass:             2500, // default — should NOT appear
						SquelchThreshold:    0,    // automatic — should NOT appear
						SquelchSNRThreshold: nil,  // program default — should NOT appear
						NotchQ:              10.0, // default — should NOT appear
						Outputs:             []Output{},
					},
				},
			},
		},
	}

	out := Serialise(cfg)

	// Fields with default values must not appear in the output
	defaults := []string{
		`modulation = "am"`,
		`ampfactor =`,
		`highpass = 100`,
		`lowpass = 2500`,
		`squelch_threshold`,
		`squelch_snr_threshold`,
		`notch_q =`,
	}
	for _, d := range defaults {
		if containsStr(out, d) {
			t.Errorf("default field emitted: %q\noutput:\n%s", d, out)
		}
	}

	// Required fields must always appear
	required := []string{
		`type = "rtlsdr"`,
		`gain =`,
		`centerfreq =`,
		`freq =`,
	}
	for _, r := range required {
		if !containsStr(out, r) {
			t.Errorf("required field missing: %q\noutput:\n%s", r, out)
		}
	}
}

func containsStr(haystack, needle string) bool {
	return len(haystack) >= len(needle) && (haystack == needle ||
		len(haystack) > 0 && containsSubstr(haystack, needle))
}

func containsSubstr(s, sub string) bool {
	for i := 0; i <= len(s)-len(sub); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
