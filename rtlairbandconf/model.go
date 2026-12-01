// Package rtlairbandconf implements a pure-Go parser and serialiser for the
// RTLSDR-Airband libconfig (.conf) format.
package rtlairbandconf

// Config is the top-level RTLSDR-Airband configuration.
type Config struct {
	FftSize       int      `json:"fft_size"`        // power of 2; default 2048
	LogScanActive bool     `json:"log_scan_active"` // default false
	LocalTime     bool     `json:"localtime"`       // default false
	Devices       []Device `json:"devices"`
	// Mixers are the top-level "mixers" groups. A channel feeds one through
	// an output of type "mixer" naming it (with ampfactor and balance).
	Mixers []Mixer `json:"mixers,omitempty"`
}

// Mixer is one named entry of the top-level "mixers" group: the sum of the
// channels whose "mixer" outputs name it, sent to its own outputs.
type Mixer struct {
	Name    string   `json:"name"`
	Outputs []Output `json:"outputs"`
}

// Device represents one SDR receiver.
type Device struct {
	Type       string    `json:"type"`        // rtlsdr | mirisdr | soapysdr
	Index      int       `json:"index"`       // device index; default 0
	Serial     string    `json:"serial"`      // optional; overrides Index when non-empty
	Gain       float64   `json:"gain"`        // dB 0.0–49.6
	CenterFreq float64   `json:"centerfreq"`  // MHz
	Correction int       `json:"correction"`  // ppm; default 0
	Mode       string    `json:"mode"`        // multichannel | scan; default multichannel
	SampleRate int       `json:"sample_rate"` // Hz; default 2560000
	Buffers    int       `json:"buffers"`     // default 10
	Tau        int       `json:"tau"`         // NFM deemphasis µs: 0 | 50 | 75; default 0
	Channels   []Channel `json:"channels"`
}

// Channel represents one demodulated channel within a device.
type Channel struct {
	Freq       float64 `json:"freq"`       // MHz; required in multichannel mode
	Modulation string  `json:"modulation"` // am | nfm; default am
	Label      string  `json:"label"`      // optional display label
	// Scan mode: the frequencies the device hops through (MHz), with an
	// optional label and modulation per frequency (same index). The program
	// reads "freqs" instead of "freq" in scan mode and allows one channel.
	Freqs       []float64 `json:"freqs,omitempty"`
	Labels      []string  `json:"labels,omitempty"`
	Modulations []string  `json:"modulations,omitempty"`
	AmpFactor   float64   `json:"ampfactor"` // default 1.0
	AFC         int       `json:"afc"`       // 0 = off; default 0
	CTCSS       float64   `json:"ctcss"`     // Hz; 0 = disabled
	Notch       float64   `json:"notch"`     // Hz; 0 = disabled
	NotchQ      float64   `json:"notch_q"`   // default 10.0
	Bandwidth   int       `json:"bandwidth"` // Hz; 0 = disabled
	Highpass    int       `json:"highpass"`  // Hz; default 100
	Lowpass     int       `json:"lowpass"`   // Hz; default 2500
	// SquelchThreshold is a manual squelch level in dBFS (≤ 0). 0 = no manual
	// level: the program's automatic squelch (noise floor + SNR), its default.
	SquelchThreshold int `json:"squelch_threshold"`
	// SquelchSNRThreshold is the automatic squelch's SNR in dB. nil = the
	// program's default (9.54 dB, key not written); 0 = squelch always open.
	SquelchSNRThreshold *float64 `json:"squelch_snr_threshold"`
	Tau                 int      `json:"tau"` // overrides device-level tau
	Outputs             []Output `json:"outputs"`
}

// Output is one audio output sink for a channel.
// Fields are shared across output types; only the fields relevant to the
// selected Type are populated.
type Output struct {
	Type string `json:"type"` // icecast | udp_stream | file | pulseaudio | mixer

	// Icecast fields
	Server           string `json:"server,omitempty"`
	Port             int    `json:"port,omitempty"`
	Mountpoint       string `json:"mountpoint,omitempty"`
	Username         string `json:"username,omitempty"`
	Password         string `json:"password,omitempty"`
	Name             string `json:"name,omitempty"`
	Description      string `json:"description,omitempty"`
	Genre            string `json:"genre,omitempty"`
	TLS              string `json:"tls,omitempty"`
	SendScanFreqTags bool   `json:"send_scan_freq_tags,omitempty"`

	// File output fields
	Directory           string `json:"directory,omitempty"`
	FilenameTemplate    string `json:"filename_template,omitempty"`
	Continuous          bool   `json:"continuous,omitempty"`
	SplitOnTransmission bool   `json:"split_on_transmission,omitempty"`
	IncludeFreq         bool   `json:"include_freq,omitempty"`
	// Append defaults to true; use a pointer so JSON omitempty works correctly
	// for explicit false values. Use DefaultAppend() when constructing new outputs.
	Append              *bool `json:"append,omitempty"`
	DatedSubdirectories bool  `json:"dated_subdirectories,omitempty"`

	// UDP stream fields
	DestAddress string `json:"dest_address,omitempty"`
	DestPort    int    `json:"dest_port,omitempty"`

	// Mixer input fields (type "mixer"; Name names the mixer).
	AmpFactor float64 `json:"ampfactor,omitempty"` // 0 = default 1.0
	Balance   float64 `json:"balance,omitempty"`   // -1 (left) .. 1 (right)
}

// DefaultAppend returns a *bool pointing to true, matching the libconfig
// default for the file output "append" field.
func DefaultAppend() *bool {
	v := true
	return &v
}

// AppendEnabled returns the effective value of Append, treating nil as true.
func (o *Output) AppendEnabled() bool {
	if o.Append == nil {
		return true
	}
	return *o.Append
}

// Normalize replaces every nil slice in the Config tree with an empty
// non-nil slice. This ensures the JSON serialisation emits [] instead of
// null for Devices, Channels and Outputs, preventing Alpine.js from
// crashing when it accesses .length on the received value.
func (c *Config) Normalize() {
	if c.Devices == nil {
		c.Devices = []Device{}
	}
	for i := range c.Devices {
		if c.Devices[i].Channels == nil {
			c.Devices[i].Channels = []Channel{}
		}
		for j := range c.Devices[i].Channels {
			if c.Devices[i].Channels[j].Outputs == nil {
				c.Devices[i].Channels[j].Outputs = []Output{}
			}
		}
	}
}
