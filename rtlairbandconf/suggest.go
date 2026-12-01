package rtlairbandconf

import "math"

// Defaults of the suggested reference configuration.
const (
	// SuggestedFreqMHz is the channel a suggestion starts with when the form
	// has none: 121.500 MHz, the international aeronautical emergency
	// frequency, monitored everywhere.
	SuggestedFreqMHz = 121.5
	// SuggestedRecordDir is where the suggested file output records. /tmp
	// always exists, so the program starts without any preparation; it is
	// emptied on reboot, so the operator moves it once the setup works.
	SuggestedRecordDir = "/tmp"
	suggestedGain      = 25.0
)

// Suggest returns a configuration RTLSDR-Airband accepts, built from the
// form's current content: what the operator already entered is kept and only
// what the program requires is filled in.
//
//   - no device: one rtlsdr device, index 0, gain 25 dB, multichannel;
//   - a device without channels gets one at SuggestedFreqMHz;
//   - a channel without outputs gets a file output recording each
//     transmission under SuggestedRecordDir, its name carrying the frequency;
//   - frequencies typed in kHz or Hz become MHz;
//   - scan mode keeps one channel holding every frequency in its list;
//   - multichannel: the centre frequency moves to the middle of the device's channels when
//     a channel would otherwise fall outside the band the SDR receives.
//
// Warnings from Validate (e.g. channels spread wider than one SDR can
// receive) are returned for the page to show; errors cannot remain.
func Suggest(in *Config) (*Config, []string) {
	c := &Config{FftSize: 2048}
	if in != nil {
		c = cloneConfig(in)
	}
	if c.FftSize == 0 {
		c.FftSize = 2048
	}
	c.NormalizeFrequencies()
	if len(c.Devices) == 0 {
		c.Devices = []Device{{Type: "rtlsdr", Gain: suggestedGain, Mode: "multichannel", SampleRate: 2560000, Buffers: 10}}
	}
	for i := range c.Devices {
		d := &c.Devices[i]
		if d.Type == "" {
			d.Type = "rtlsdr"
		}
		if d.Mode != "scan" {
			d.Mode = "multichannel"
		}
		if d.SampleRate == 0 {
			d.SampleRate = 2560000
		}
		if d.Gain == 0 {
			d.Gain = suggestedGain
		}
		if d.Mode == "scan" {
			d.Channels = []Channel{scanChannel(d.Channels)}
		} else {
			var kept []Channel
			for _, ch := range d.Channels {
				if ch.Freq >= minFreqMHz && ch.Freq <= maxFreqMHz {
					ch.Freqs, ch.Labels, ch.Modulations = nil, nil, nil
					kept = append(kept, ch)
				}
			}
			d.Channels = kept
			if len(d.Channels) == 0 {
				d.Channels = []Channel{{Freq: SuggestedFreqMHz, Modulation: "am", Label: "Emergency 121.5"}}
			}
		}
		for j := range d.Channels {
			ch := &d.Channels[j]
			if ch.Modulation == "" {
				ch.Modulation = "am"
			}
			if len(ch.Outputs) == 0 {
				ch.Outputs = []Output{{Type: "file", Directory: SuggestedRecordDir, FilenameTemplate: "airband", IncludeFreq: true}}
			}
		}
		if d.Mode != "scan" {
			recentre(d)
		}
	}
	c.Normalize()
	_, warnings := c.Validate()
	return c, warnings
}

// scanChannel folds a scan device's channels into the single channel scan
// mode allows: every valid frequency (a channel's "freqs" list, or its single
// "freq") in order, each with its label and modulation; the settings and
// outputs of the first channel. Without any frequency it scans 121.500 MHz.
func scanChannel(chs []Channel) Channel {
	var out Channel
	if len(chs) > 0 {
		out = chs[0]
		out.Outputs = nil
		for _, ch := range chs {
			if len(ch.Outputs) > 0 {
				out.Outputs = append([]Output(nil), ch.Outputs...)
				break
			}
		}
	}
	out.Freqs, out.Labels, out.Modulations, out.Freq, out.Label = nil, nil, nil, 0, ""
	add := func(f float64, label, mod string) {
		if f < minFreqMHz || f > maxFreqMHz {
			return
		}
		if mod == "" {
			mod = "am"
		}
		out.Freqs = append(out.Freqs, f)
		out.Labels = append(out.Labels, label)
		out.Modulations = append(out.Modulations, mod)
	}
	for _, ch := range chs {
		if len(ch.Freqs) == 0 {
			add(ch.Freq, ch.Label, ch.Modulation)
			continue
		}
		for k, f := range ch.Freqs {
			label, mod := "", ch.Modulation
			if k < len(ch.Labels) {
				label = ch.Labels[k]
			}
			if k < len(ch.Modulations) && ch.Modulations[k] != "" {
				mod = ch.Modulations[k]
			}
			add(f, label, mod)
		}
	}
	if len(out.Freqs) == 0 {
		add(SuggestedFreqMHz, "Emergency 121.5", "am")
	}
	return out
}

// recentre puts the centre frequency in the middle of the device's channels
// (rounded to 1 kHz) when it is unset or a channel lies outside the band.
func recentre(d *Device) {
	lo, hi := d.Channels[0].Freq, d.Channels[0].Freq
	for _, ch := range d.Channels[1:] {
		lo, hi = math.Min(lo, ch.Freq), math.Max(hi, ch.Freq)
	}
	half := 0.9 * float64(d.SampleRate) / 2 / 1e6
	inBand := d.CenterFreq >= minFreqMHz && d.CenterFreq <= maxFreqMHz &&
		math.Abs(lo-d.CenterFreq) < half && math.Abs(hi-d.CenterFreq) < half
	if !inBand {
		d.CenterFreq = math.Round((lo+hi)/2*1000) / 1000
	}
}

// cloneConfig deep-copies the slices Suggest modifies.
func cloneConfig(in *Config) *Config {
	c := *in
	c.Devices = make([]Device, len(in.Devices))
	for i, d := range in.Devices {
		c.Devices[i] = d
		c.Devices[i].Channels = make([]Channel, len(d.Channels))
		for j, ch := range d.Channels {
			cc := &c.Devices[i].Channels[j]
			*cc = ch
			cc.Outputs = append([]Output(nil), ch.Outputs...)
			cc.Freqs = append([]float64(nil), ch.Freqs...)
			cc.Labels = append([]string(nil), ch.Labels...)
			cc.Modulations = append([]string(nil), ch.Modulations...)
		}
	}
	return &c
}
