package rtlairbandconf

import (
	"fmt"
	"strings"
)

// Serialise converts a Config struct into a human-readable libconfig .conf string.
//
// Rules:
//   - Only fields that differ from their zero/default value are emitted, except
//     type, gain, centerfreq, freq, and outputs which are always emitted for
//     devices and channels respectively.
//   - Frequencies are emitted with the M suffix (e.g. "121.5M").
//   - Booleans are emitted as true/false (lowercase).
//   - Strings are emitted with double quotes.
//   - Indentation is 2 spaces per level.
func Serialise(cfg *Config) string {
	var b strings.Builder

	if cfg.FftSize != 0 && cfg.FftSize != 2048 {
		fmt.Fprintf(&b, "fft_size = %d;\n", cfg.FftSize)
	}
	if cfg.LogScanActive {
		b.WriteString("log_scan_active = true;\n")
	}
	if cfg.LocalTime {
		b.WriteString("localtime = true;\n")
	}

	if len(cfg.Devices) > 0 {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("devices = (\n")
		for i, dev := range cfg.Devices {
			writeDevice(&b, dev, "  ")
			if i < len(cfg.Devices)-1 {
				b.WriteString(",\n")
			} else {
				b.WriteByte('\n')
			}
		}
		b.WriteString(");\n")
	}

	if len(cfg.Mixers) > 0 {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("mixers: {\n")
		for _, m := range cfg.Mixers {
			b.WriteString("  " + m.Name + ": {\n")
			b.WriteString("    outputs: (\n")
			for i, out := range m.Outputs {
				writeOutput(&b, out, "      ")
				if i < len(m.Outputs)-1 {
					b.WriteString(",\n")
				} else {
					b.WriteByte('\n')
				}
			}
			b.WriteString("    );\n")
			b.WriteString("  };\n")
		}
		b.WriteString("};\n")
	}

	return b.String()
}

func writeDevice(b *strings.Builder, dev Device, indent string) {
	b.WriteString(indent + "{\n")
	i2 := indent + "  "

	writeStr(b, i2, "type", dev.Type)
	if dev.Serial != "" {
		writeStr(b, i2, "serial", dev.Serial)
	} else if dev.Index != 0 {
		writeInt(b, i2, "index", dev.Index)
	}
	writeFloat(b, i2, "gain", dev.Gain)
	// Scan mode derives the tuning from the frequency list and ignores centerfreq.
	if dev.Mode != "scan" {
		writeFreq(b, i2, "centerfreq", dev.CenterFreq)
	}
	if dev.Correction != 0 {
		writeInt(b, i2, "correction", dev.Correction)
	}
	if dev.Mode != "" && dev.Mode != "multichannel" {
		writeStr(b, i2, "mode", dev.Mode)
	}
	if dev.SampleRate != 0 && dev.SampleRate != 2560000 {
		writeInt(b, i2, "sample_rate", dev.SampleRate)
	}
	if dev.Buffers != 0 && dev.Buffers != 10 {
		writeInt(b, i2, "buffers", dev.Buffers)
	}
	if dev.Tau != 0 {
		writeInt(b, i2, "tau", dev.Tau)
	}

	if len(dev.Channels) > 0 {
		b.WriteByte('\n')
		b.WriteString(i2 + "channels = (\n")
		for j, ch := range dev.Channels {
			writeChannel(b, ch, i2+"  ")
			if j < len(dev.Channels)-1 {
				b.WriteString(",\n")
			} else {
				b.WriteByte('\n')
			}
		}
		b.WriteString(i2 + ");\n")
	}

	b.WriteString(indent + "}")
}

func writeChannel(b *strings.Builder, ch Channel, indent string) {
	b.WriteString(indent + "{\n")
	i2 := indent + "  "

	if len(ch.Freqs) > 0 {
		writeScanLists(b, i2, ch)
	} else {
		writeFreq(b, i2, "freq", ch.Freq)
		if ch.Modulation != "" && ch.Modulation != "am" {
			writeStr(b, i2, "modulation", ch.Modulation)
		}
		if ch.Label != "" {
			writeStr(b, i2, "label", ch.Label)
		}
	}
	if ch.AmpFactor != 0 && ch.AmpFactor != 1.0 {
		writeFloat(b, i2, "ampfactor", ch.AmpFactor)
	}
	if ch.AFC != 0 {
		writeInt(b, i2, "afc", ch.AFC)
	}
	if ch.CTCSS != 0 {
		writeFloat(b, i2, "ctcss", ch.CTCSS)
	}
	if ch.Notch != 0 {
		writeFloat(b, i2, "notch", ch.Notch)
		if ch.NotchQ != 0 && ch.NotchQ != 10.0 {
			writeFloat(b, i2, "notch_q", ch.NotchQ)
		}
	}
	if ch.Bandwidth != 0 {
		writeInt(b, i2, "bandwidth", ch.Bandwidth)
	}
	if ch.Highpass != 0 && ch.Highpass != 100 {
		writeInt(b, i2, "highpass", ch.Highpass)
	}
	if ch.Lowpass != 0 && ch.Lowpass != 2500 {
		writeInt(b, i2, "lowpass", ch.Lowpass)
	}
	// Squelch: absent = the program's automatic squelch. 0 for the SNR is
	// meaningful (squelch always open), so it is written; nil is not.
	if ch.SquelchThreshold != 0 {
		writeInt(b, i2, "squelch_threshold", ch.SquelchThreshold)
	}
	if ch.SquelchSNRThreshold != nil {
		writeFloat(b, i2, "squelch_snr_threshold", *ch.SquelchSNRThreshold)
	}
	if ch.Tau != 0 {
		writeInt(b, i2, "tau", ch.Tau)
	}

	// outputs always emitted (even empty list, so the block is always valid)
	b.WriteByte('\n')
	b.WriteString(i2 + "outputs = (\n")
	for k, out := range ch.Outputs {
		writeOutput(b, out, i2+"  ")
		if k < len(ch.Outputs)-1 {
			b.WriteString(",\n")
		} else {
			b.WriteByte('\n')
		}
	}
	b.WriteString(i2 + ");\n")

	b.WriteString(indent + "}")
}

func writeOutput(b *strings.Builder, out Output, indent string) {
	b.WriteString(indent + "{\n")
	i2 := indent + "  "

	writeStr(b, i2, "type", out.Type)

	switch out.Type {
	case "icecast":
		if out.Server != "" {
			writeStr(b, i2, "server", out.Server)
		}
		if out.Port != 0 && out.Port != 8000 {
			writeInt(b, i2, "port", out.Port)
		} else if out.Port == 8000 {
			writeInt(b, i2, "port", out.Port)
		}
		if out.Mountpoint != "" {
			writeStr(b, i2, "mountpoint", out.Mountpoint)
		}
		if out.Username != "" && out.Username != "source" {
			writeStr(b, i2, "username", out.Username)
		} else if out.Username == "source" {
			writeStr(b, i2, "username", out.Username)
		}
		if out.Password != "" {
			writeStr(b, i2, "password", out.Password)
		}
		if out.Name != "" {
			writeStr(b, i2, "name", out.Name)
		}
		if out.Description != "" {
			writeStr(b, i2, "description", out.Description)
		}
		if out.Genre != "" {
			writeStr(b, i2, "genre", out.Genre)
		}
		if out.TLS != "" && out.TLS != "disabled" {
			writeStr(b, i2, "tls", out.TLS)
		}
		if out.SendScanFreqTags {
			writeBool(b, i2, "send_scan_freq_tags", true)
		}

	case "file":
		if out.Directory != "" {
			writeStr(b, i2, "directory", out.Directory)
		}
		if out.FilenameTemplate != "" {
			writeStr(b, i2, "filename_template", out.FilenameTemplate)
		}
		if out.Continuous {
			writeBool(b, i2, "continuous", true)
		}
		if out.SplitOnTransmission {
			writeBool(b, i2, "split_on_transmission", true)
		}
		if out.IncludeFreq {
			writeBool(b, i2, "include_freq", true)
		}
		// append: default is true, only emit when explicitly false
		if out.Append != nil && !*out.Append {
			writeBool(b, i2, "append", false)
		}
		if out.DatedSubdirectories {
			writeBool(b, i2, "dated_subdirectories", true)
		}

	case "mixer":
		if out.Name != "" {
			writeStr(b, i2, "name", out.Name)
		}
		if out.AmpFactor != 0 && out.AmpFactor != 1 {
			writeFloat(b, i2, "ampfactor", out.AmpFactor)
		}
		if out.Balance != 0 {
			writeFloat(b, i2, "balance", out.Balance)
		}

	case "udp_stream":
		if out.DestAddress != "" {
			writeStr(b, i2, "dest_address", out.DestAddress)
		}
		if out.DestPort != 0 {
			writeInt(b, i2, "dest_port", out.DestPort)
		}
		if out.Continuous {
			writeBool(b, i2, "continuous", true)
		}
	}

	b.WriteString(indent + "}")
}

// writeScanLists writes a scan-mode channel's frequency list. Labels are
// written only when one is set, padded to one per frequency (the program
// requires at least as many labels as frequencies). One modulation shared by
// all frequencies is written as "modulation"; differing ones as a
// "modulations" list — the program refuses both at once.
func writeScanLists(b *strings.Builder, indent string, ch Channel) {
	n := len(ch.Freqs)
	freqs := make([]string, n)
	for i, f := range ch.Freqs {
		freqs[i] = fmt.Sprintf("%q", fmt.Sprintf("%gM", f))
	}
	fmt.Fprintf(b, "%sfreqs = ( %s );\n", indent, strings.Join(freqs, ", "))

	labelAt := func(i int) string {
		if i < len(ch.Labels) {
			return ch.Labels[i]
		}
		return ""
	}
	anyLabel := false
	for i := 0; i < n; i++ {
		anyLabel = anyLabel || labelAt(i) != ""
	}
	if anyLabel {
		labels := make([]string, n)
		for i := range labels {
			labels[i] = fmt.Sprintf("%q", labelAt(i))
		}
		fmt.Fprintf(b, "%slabels = ( %s );\n", indent, strings.Join(labels, ", "))
	}

	modAt := func(i int) string {
		if i < len(ch.Modulations) && ch.Modulations[i] != "" {
			return ch.Modulations[i]
		}
		if ch.Modulation != "" {
			return ch.Modulation
		}
		return "am"
	}
	same := true
	for i := 1; i < n; i++ {
		same = same && modAt(i) == modAt(0)
	}
	if same {
		if modAt(0) != "am" {
			writeStr(b, indent, "modulation", modAt(0))
		}
		return
	}
	mods := make([]string, n)
	for i := range mods {
		mods[i] = fmt.Sprintf("%q", modAt(i))
	}
	fmt.Fprintf(b, "%smodulations = ( %s );\n", indent, strings.Join(mods, ", "))
}

// ── scalar writers ────────────────────────────────────────────────────────────

func writeStr(b *strings.Builder, indent, key, val string) {
	fmt.Fprintf(b, "%s%s = %q;\n", indent, key, val)
}

func writeInt(b *strings.Builder, indent, key string, val int) {
	fmt.Fprintf(b, "%s%s = %d;\n", indent, key, val)
}

func writeFloat(b *strings.Builder, indent, key string, val float64) {
	// Use %g to avoid trailing zeros, but ensure at least one decimal place
	s := fmt.Sprintf("%g", val)
	if !strings.Contains(s, ".") && !strings.Contains(s, "e") {
		s += ".0"
	}
	fmt.Fprintf(b, "%s%s = %s;\n", indent, key, s)
}

func writeFreq(b *strings.Builder, indent, key string, mhz float64) {
	// Format as MHz with M suffix; trim trailing zeros after decimal
	s := fmt.Sprintf("%gM", mhz)
	fmt.Fprintf(b, "%s%s = %q;\n", indent, key, s)
}

func writeBool(b *strings.Builder, indent, key string, val bool) {
	if val {
		fmt.Fprintf(b, "%s%s = true;\n", indent, key)
	} else {
		fmt.Fprintf(b, "%s%s = false;\n", indent, key)
	}
}
