package rtlairbandconf

import (
	"fmt"
	"math"
)

// Frequency limits of an RTL-SDR tuner, in MHz.
const (
	minFreqMHz = 24
	maxFreqMHz = 1766
)

// NormalizeFreqMHz turns a frequency typed in kHz or Hz into MHz. Every value
// this editor stores is MHz, and the tuner only covers 24–1766 MHz, so a
// number above that range can only be kHz (118000 → 118.0) or Hz
// (118000000 → 118.0) — the usual result of "118.000" typed into a number
// field whose locale reads "." as a thousands separator. Anything else is
// returned unchanged.
func NormalizeFreqMHz(v float64) float64 {
	switch {
	case v > maxFreqMHz && v <= maxFreqMHz*1e3:
		return v / 1e3
	case v > maxFreqMHz*1e3 && v <= maxFreqMHz*1e6:
		return v / 1e6
	}
	return v
}

// NormalizeFrequencies applies NormalizeFreqMHz to every device centre and
// channel frequency.
func (c *Config) NormalizeFrequencies() {
	for i := range c.Devices {
		d := &c.Devices[i]
		d.CenterFreq = NormalizeFreqMHz(d.CenterFreq)
		for j := range d.Channels {
			ch := &d.Channels[j]
			ch.Freq = NormalizeFreqMHz(ch.Freq)
			for k := range ch.Freqs {
				ch.Freqs[k] = NormalizeFreqMHz(ch.Freqs[k])
			}
		}
	}
}

// Validate reports the problems RTLSDR-Airband itself refuses to start with
// (errors) and the ones it only warns about (warnings), so a file this editor
// writes is one the program accepts. The rules follow the program's own
// configuration checks: every channel needs at least one output, a file
// output needs directory and filename_template, a UDP stream needs
// dest_address and dest_port, an Icecast output needs server and mountpoint;
// a multichannel channel at or beyond 90% of half the sample rate from the
// centre frequency is outside the usable band (a warning there);
// squelch_threshold is ≤ 0 dBFS and squelch_snr_threshold ≥ 0 dB.
func (c *Config) Validate() (errs, warnings []string) {
	if len(c.Devices) == 0 {
		errs = append(errs, "no devices defined")
	}
	for i, d := range c.Devices {
		where := fmt.Sprintf("devices[%d]", i)
		if d.Type == "" {
			errs = append(errs, where+": type is required")
		}
		scan := d.Mode == "scan"
		switch {
		case d.Mode != "" && d.Mode != "scan" && d.Mode != "multichannel":
			errs = append(errs, fmt.Sprintf("%s: mode %q is neither scan nor multichannel", where, d.Mode))
		case scan:
			// Scan mode tunes from the frequency list; centerfreq is ignored.
			if len(d.Channels) > 1 {
				errs = append(errs, where+": only one channel is allowed in scan mode — put every frequency in that channel's list")
			}
		case d.CenterFreq < minFreqMHz || d.CenterFreq > maxFreqMHz:
			errs = append(errs, fmt.Sprintf("%s: centerfreq %g MHz is outside %d–%d MHz", where, d.CenterFreq, minFreqMHz, maxFreqMHz))
		}
		if len(d.Channels) == 0 {
			errs = append(errs, where+": no channels defined")
		}
		sr := d.SampleRate
		if sr == 0 {
			sr = 2560000
		}
		half := 0.9 * float64(sr) / 2 / 1e6 // MHz
		for j, ch := range d.Channels {
			cw := fmt.Sprintf("%s.channels[%d]", where, j)
			if scan {
				errs = append(errs, validateScanChannel(cw, ch)...)
			} else if ch.Freq < minFreqMHz || ch.Freq > maxFreqMHz {
				errs = append(errs, fmt.Sprintf("%s: freq %g MHz is outside %d–%d MHz", cw, ch.Freq, minFreqMHz, maxFreqMHz))
			} else if math.Abs(ch.Freq-d.CenterFreq) >= half {
				warnings = append(warnings, fmt.Sprintf("%s: %g MHz is outside the band the SDR receives around %g MHz (%g–%g MHz)",
					cw, ch.Freq, d.CenterFreq, round3(d.CenterFreq-half), round3(d.CenterFreq+half)))
			}
			if ch.SquelchThreshold > 0 {
				errs = append(errs, fmt.Sprintf("%s: squelch_threshold %d must be 0 (automatic) or negative dBFS", cw, ch.SquelchThreshold))
			}
			if s := ch.SquelchSNRThreshold; s != nil && *s < 0 {
				errs = append(errs, fmt.Sprintf("%s: squelch_snr_threshold %g must be 0 (always open) or positive dB", cw, *s))
			}
			if len(ch.Outputs) == 0 {
				errs = append(errs, cw+": no outputs defined")
			}
			for k, o := range ch.Outputs {
				ow := fmt.Sprintf("%s.outputs[%d]", cw, k)
				switch o.Type {
				case "file":
					if o.Directory == "" || o.FilenameTemplate == "" {
						errs = append(errs, ow+": both directory and filename_template required for file")
					}
				case "udp_stream":
					if o.DestAddress == "" {
						errs = append(errs, ow+": missing dest_address")
					}
					if o.DestPort == 0 {
						errs = append(errs, ow+": missing dest_port")
					}
				case "icecast":
					if o.Server == "" || o.Mountpoint == "" {
						errs = append(errs, ow+": icecast needs server and mountpoint")
					}
				case "":
					errs = append(errs, ow+": type is required")
				}
			}
		}
	}
	return errs, warnings
}

// validateScanChannel applies the program's scan-mode channel rules: a
// "freqs" list with at least one frequency; "labels" and "modulations", when
// present, at least as long as it; modulations only am or nfm.
func validateScanChannel(cw string, ch Channel) []string {
	var errs []string
	if len(ch.Freqs) == 0 {
		return append(errs, cw+": freqs should be a list with at least one element")
	}
	for k, f := range ch.Freqs {
		if f < minFreqMHz || f > maxFreqMHz {
			errs = append(errs, fmt.Sprintf("%s: freqs[%d] %g MHz is outside %d–%d MHz", cw, k, f, minFreqMHz, maxFreqMHz))
		}
	}
	if len(ch.Labels) > 0 && len(ch.Labels) < len(ch.Freqs) {
		errs = append(errs, fmt.Sprintf("%s: %d labels for %d frequencies", cw, len(ch.Labels), len(ch.Freqs)))
	}
	if len(ch.Modulations) > 0 && len(ch.Modulations) < len(ch.Freqs) {
		errs = append(errs, fmt.Sprintf("%s: %d modulations for %d frequencies", cw, len(ch.Modulations), len(ch.Freqs)))
	}
	for k, m := range ch.Modulations {
		if m != "" && m != "am" && m != "nfm" {
			errs = append(errs, fmt.Sprintf("%s: modulations[%d] %q is neither am nor nfm", cw, k, m))
		}
	}
	return errs
}

func round3(v float64) float64 { return math.Round(v*1000) / 1000 }
