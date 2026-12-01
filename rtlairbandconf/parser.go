package rtlairbandconf

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// Parse parses a libconfig-formatted RTLSDR-Airband .conf text into a Config.
//
// Supported syntax:
//   - Top-level scalar assignments: key = value;  or  key : value
//   - Top-level list:               devices = ( { ... }, { ... } );
//   - Nested lists:                 channels = ( { ... } );  outputs = ( { ... } );
//   - Comments:                     # …   // …   /* … */
//   - Frequency suffixes:           M (MHz), k (kHz), G (GHz); plain float = MHz
//   - Both = and : as assignment operators
//   - Optional trailing semicolons
//
// Unknown keys are silently ignored.
func Parse(text string) (*Config, error) {
	p := &parser{src: text}
	return p.parseConfig()
}

// ── tokeniser ─────────────────────────────────────────────────────────────────

type parser struct {
	src  string
	pos  int
	line int
}

func (p *parser) parseConfig() (*Config, error) {
	cfg := &Config{FftSize: 2048}
	for {
		p.skipWS()
		if p.pos >= len(p.src) {
			break
		}
		key, err := p.readIdent()
		if err != nil {
			return nil, err
		}
		p.skipWS()
		if err := p.expectAssign(); err != nil {
			return nil, err
		}
		p.skipWS()

		switch key {
		case "fft_size":
			v, err := p.readInt()
			if err != nil {
				return nil, err
			}
			cfg.FftSize = v
		case "log_scan_active":
			v, err := p.readBool()
			if err != nil {
				return nil, err
			}
			cfg.LogScanActive = v
		case "localtime":
			v, err := p.readBool()
			if err != nil {
				return nil, err
			}
			cfg.LocalTime = v
		case "devices":
			devs, err := p.readDeviceList()
			if err != nil {
				return nil, err
			}
			cfg.Devices = devs
		case "mixers":
			mixers, err := p.readMixers()
			if err != nil {
				return nil, err
			}
			cfg.Mixers = mixers
		default:
			if err := p.skipValue(); err != nil {
				return nil, err
			}
		}
		p.skipWS()
		p.consumeChar(';')
	}
	return cfg, nil
}

// ── device list ───────────────────────────────────────────────────────────────

func (p *parser) readDeviceList() ([]Device, error) {
	if err := p.expectChar('('); err != nil {
		return nil, err
	}
	var devs []Device
	for {
		p.skipWS()
		if p.peek() == ')' {
			p.pos++
			break
		}
		if p.peek() == ',' {
			p.pos++
			continue
		}
		dev, err := p.readDevice()
		if err != nil {
			return nil, err
		}
		devs = append(devs, dev)
	}
	return devs, nil
}

func (p *parser) readDevice() (Device, error) {
	dev := Device{Mode: "multichannel", SampleRate: 2560000, Buffers: 10}
	if err := p.expectChar('{'); err != nil {
		return dev, err
	}
	for {
		p.skipWS()
		if p.peek() == '}' {
			p.pos++
			break
		}
		key, err := p.readIdent()
		if err != nil {
			return dev, err
		}
		p.skipWS()
		if err := p.expectAssign(); err != nil {
			return dev, err
		}
		p.skipWS()
		switch key {
		case "type":
			v, err := p.readString()
			if err != nil {
				return dev, err
			}
			dev.Type = v
		case "index":
			v, err := p.readInt()
			if err != nil {
				return dev, err
			}
			dev.Index = v
		case "serial":
			v, err := p.readString()
			if err != nil {
				return dev, err
			}
			dev.Serial = v
		case "gain":
			v, err := p.readFloat()
			if err != nil {
				return dev, err
			}
			dev.Gain = v
		case "centerfreq":
			v, err := p.readFreqMHz()
			if err != nil {
				return dev, err
			}
			dev.CenterFreq = v
		case "correction":
			v, err := p.readInt()
			if err != nil {
				return dev, err
			}
			dev.Correction = v
		case "mode":
			v, err := p.readString()
			if err != nil {
				return dev, err
			}
			dev.Mode = v
		case "sample_rate":
			v, err := p.readInt()
			if err != nil {
				return dev, err
			}
			dev.SampleRate = v
		case "buffers":
			v, err := p.readInt()
			if err != nil {
				return dev, err
			}
			dev.Buffers = v
		case "tau":
			v, err := p.readInt()
			if err != nil {
				return dev, err
			}
			dev.Tau = v
		case "channels":
			chs, err := p.readChannelList()
			if err != nil {
				return dev, err
			}
			dev.Channels = chs
		default:
			if err := p.skipValue(); err != nil {
				return dev, err
			}
		}
		p.skipWS()
		p.consumeChar(';')
	}
	return dev, nil
}

// ── channel list ──────────────────────────────────────────────────────────────

func (p *parser) readChannelList() ([]Channel, error) {
	if err := p.expectChar('('); err != nil {
		return nil, err
	}
	var chs []Channel
	for {
		p.skipWS()
		if p.peek() == ')' {
			p.pos++
			break
		}
		if p.peek() == ',' {
			p.pos++
			continue
		}
		ch, err := p.readChannel()
		if err != nil {
			return nil, err
		}
		chs = append(chs, ch)
	}
	return chs, nil
}

func (p *parser) readChannel() (Channel, error) {
	ch := Channel{
		Modulation: "am",
		AmpFactor:  1.0,
		NotchQ:     10.0,
		Highpass:   100,
		Lowpass:    2500,
	}
	if err := p.expectChar('{'); err != nil {
		return ch, err
	}
	for {
		p.skipWS()
		if p.peek() == '}' {
			p.pos++
			break
		}
		key, err := p.readIdent()
		if err != nil {
			return ch, err
		}
		p.skipWS()
		if err := p.expectAssign(); err != nil {
			return ch, err
		}
		p.skipWS()
		switch key {
		case "freq":
			v, err := p.readFreqMHz()
			if err != nil {
				return ch, err
			}
			ch.Freq = v
		case "freqs":
			err := p.readList(func() error {
				v, err := p.readFreqMHz()
				ch.Freqs = append(ch.Freqs, v)
				return err
			})
			if err != nil {
				return ch, err
			}
		case "labels":
			err := p.readList(func() error {
				v, err := p.readString()
				ch.Labels = append(ch.Labels, v)
				return err
			})
			if err != nil {
				return ch, err
			}
		case "modulations":
			err := p.readList(func() error {
				v, err := p.readString()
				ch.Modulations = append(ch.Modulations, v)
				return err
			})
			if err != nil {
				return ch, err
			}
		case "modulation":
			v, err := p.readString()
			if err != nil {
				return ch, err
			}
			ch.Modulation = v
		case "label":
			v, err := p.readString()
			if err != nil {
				return ch, err
			}
			ch.Label = v
		case "ampfactor":
			v, err := p.readFloat()
			if err != nil {
				return ch, err
			}
			ch.AmpFactor = v
		case "afc":
			v, err := p.readInt()
			if err != nil {
				return ch, err
			}
			ch.AFC = v
		case "ctcss":
			v, err := p.readFloat()
			if err != nil {
				return ch, err
			}
			ch.CTCSS = v
		case "notch":
			v, err := p.readFloat()
			if err != nil {
				return ch, err
			}
			ch.Notch = v
		case "notch_q":
			v, err := p.readFloat()
			if err != nil {
				return ch, err
			}
			ch.NotchQ = v
		case "bandwidth":
			v, err := p.readInt()
			if err != nil {
				return ch, err
			}
			ch.Bandwidth = v
		case "highpass":
			v, err := p.readInt()
			if err != nil {
				return ch, err
			}
			ch.Highpass = v
		case "lowpass":
			v, err := p.readInt()
			if err != nil {
				return ch, err
			}
			ch.Lowpass = v
		case "squelch_threshold":
			v, err := p.readInt()
			if err != nil {
				return ch, err
			}
			ch.SquelchThreshold = v
		case "squelch_snr_threshold":
			v, err := p.readFloat()
			if err != nil {
				return ch, err
			}
			if v != -1 { // -1 is the program's "use the default"
				ch.SquelchSNRThreshold = &v
			}
		case "tau":
			v, err := p.readInt()
			if err != nil {
				return ch, err
			}
			ch.Tau = v
		case "outputs":
			outs, err := p.readOutputList()
			if err != nil {
				return ch, err
			}
			ch.Outputs = outs
		default:
			if err := p.skipValue(); err != nil {
				return ch, err
			}
		}
		p.skipWS()
		p.consumeChar(';')
	}
	return ch, nil
}

// readList reads a libconfig list of scalars "( a, b, c )", calling elem for
// each element with the parser positioned on it.
func (p *parser) readList(elem func() error) error {
	if err := p.expectChar('('); err != nil {
		return err
	}
	for {
		p.skipWS()
		switch p.peek() {
		case ')':
			p.pos++
			return nil
		case ',':
			p.pos++
			continue
		case 0:
			return fmt.Errorf("line %d: unterminated list", p.line+1)
		}
		if err := elem(); err != nil {
			return err
		}
	}
}

// ── output list ───────────────────────────────────────────────────────────────

func (p *parser) readOutputList() ([]Output, error) {
	if err := p.expectChar('('); err != nil {
		return nil, err
	}
	var outs []Output
	for {
		p.skipWS()
		if p.peek() == ')' {
			p.pos++
			break
		}
		if p.peek() == ',' {
			p.pos++
			continue
		}
		out, err := p.readOutput()
		if err != nil {
			return nil, err
		}
		outs = append(outs, out)
	}
	return outs, nil
}

func (p *parser) readOutput() (Output, error) {
	out := Output{}
	if err := p.expectChar('{'); err != nil {
		return out, err
	}
	for {
		p.skipWS()
		if p.peek() == '}' {
			p.pos++
			break
		}
		key, err := p.readIdent()
		if err != nil {
			return out, err
		}
		p.skipWS()
		if err := p.expectAssign(); err != nil {
			return out, err
		}
		p.skipWS()
		switch key {
		case "type":
			v, err := p.readString()
			if err != nil {
				return out, err
			}
			out.Type = v
		case "server":
			v, err := p.readString()
			if err != nil {
				return out, err
			}
			out.Server = v
		case "port":
			v, err := p.readInt()
			if err != nil {
				return out, err
			}
			out.Port = v
		case "mountpoint":
			v, err := p.readString()
			if err != nil {
				return out, err
			}
			out.Mountpoint = v
		case "username":
			v, err := p.readString()
			if err != nil {
				return out, err
			}
			out.Username = v
		case "password":
			v, err := p.readString()
			if err != nil {
				return out, err
			}
			out.Password = v
		case "name":
			v, err := p.readString()
			if err != nil {
				return out, err
			}
			out.Name = v
		case "description":
			v, err := p.readString()
			if err != nil {
				return out, err
			}
			out.Description = v
		case "genre":
			v, err := p.readString()
			if err != nil {
				return out, err
			}
			out.Genre = v
		case "tls":
			v, err := p.readString()
			if err != nil {
				return out, err
			}
			out.TLS = v
		case "send_scan_freq_tags":
			v, err := p.readBool()
			if err != nil {
				return out, err
			}
			out.SendScanFreqTags = v
		case "directory":
			v, err := p.readString()
			if err != nil {
				return out, err
			}
			out.Directory = v
		case "filename_template":
			v, err := p.readString()
			if err != nil {
				return out, err
			}
			out.FilenameTemplate = v
		case "continuous":
			v, err := p.readBool()
			if err != nil {
				return out, err
			}
			out.Continuous = v
		case "split_on_transmission":
			v, err := p.readBool()
			if err != nil {
				return out, err
			}
			out.SplitOnTransmission = v
		case "include_freq":
			v, err := p.readBool()
			if err != nil {
				return out, err
			}
			out.IncludeFreq = v
		case "append":
			v, err := p.readBool()
			if err != nil {
				return out, err
			}
			out.Append = &v
		case "dated_subdirectories":
			v, err := p.readBool()
			if err != nil {
				return out, err
			}
			out.DatedSubdirectories = v
		case "dest_address":
			v, err := p.readString()
			if err != nil {
				return out, err
			}
			out.DestAddress = v
		case "dest_port":
			v, err := p.readInt()
			if err != nil {
				return out, err
			}
			out.DestPort = v
		case "ampfactor":
			v, err := p.readFloat()
			if err != nil {
				return out, err
			}
			out.AmpFactor = v
		case "balance":
			v, err := p.readFloat()
			if err != nil {
				return out, err
			}
			out.Balance = v
		default:
			if err := p.skipValue(); err != nil {
				return out, err
			}
		}
		p.skipWS()
		p.consumeChar(';')
	}
	return out, nil
}

// ── mixers ────────────────────────────────────────────────────────────────────

// readMixers reads the top-level group `mixers: { name: { outputs: (…); }; … }`.
func (p *parser) readMixers() ([]Mixer, error) {
	if err := p.expectChar('{'); err != nil {
		return nil, err
	}
	var mixers []Mixer
	for {
		p.skipWS()
		switch p.peek() {
		case '}':
			p.pos++
			return mixers, nil
		case ',', ';':
			p.pos++
			continue
		case 0:
			return nil, fmt.Errorf("line %d: unterminated mixers group", p.line+1)
		}
		name, err := p.readIdent()
		if err != nil {
			return nil, err
		}
		p.skipWS()
		if err := p.expectAssign(); err != nil {
			return nil, err
		}
		p.skipWS()
		m, err := p.readMixer(name)
		if err != nil {
			return nil, err
		}
		mixers = append(mixers, m)
	}
}

func (p *parser) readMixer(name string) (Mixer, error) {
	m := Mixer{Name: name}
	if err := p.expectChar('{'); err != nil {
		return m, err
	}
	for {
		p.skipWS()
		if p.peek() == '}' {
			p.pos++
			return m, nil
		}
		if p.peek() == 0 {
			return m, fmt.Errorf("line %d: unterminated mixer %q", p.line+1, name)
		}
		key, err := p.readIdent()
		if err != nil {
			return m, err
		}
		p.skipWS()
		if err := p.expectAssign(); err != nil {
			return m, err
		}
		p.skipWS()
		if key == "outputs" {
			outs, err := p.readOutputList()
			if err != nil {
				return m, err
			}
			m.Outputs = outs
		} else if err := p.skipValue(); err != nil {
			return m, err
		}
		p.skipWS()
		p.consumeChar(';')
	}
}

// ── low-level readers ─────────────────────────────────────────────────────────

// skipWS skips whitespace and comments (#, //, /* */).
func (p *parser) skipWS() {
	for p.pos < len(p.src) {
		c := p.src[p.pos]
		if c == '\n' {
			p.line++
			p.pos++
		} else if unicode.IsSpace(rune(c)) {
			p.pos++
		} else if strings.HasPrefix(p.src[p.pos:], "//") {
			for p.pos < len(p.src) && p.src[p.pos] != '\n' {
				p.pos++
			}
		} else if c == '#' {
			for p.pos < len(p.src) && p.src[p.pos] != '\n' {
				p.pos++
			}
		} else if strings.HasPrefix(p.src[p.pos:], "/*") {
			p.pos += 2
			for p.pos < len(p.src)-1 {
				if p.src[p.pos] == '*' && p.src[p.pos+1] == '/' {
					p.pos += 2
					break
				}
				if p.src[p.pos] == '\n' {
					p.line++
				}
				p.pos++
			}
		} else {
			break
		}
	}
}

func (p *parser) peek() byte {
	if p.pos >= len(p.src) {
		return 0
	}
	return p.src[p.pos]
}

func (p *parser) expectChar(c byte) error {
	p.skipWS()
	if p.pos >= len(p.src) || p.src[p.pos] != c {
		return fmt.Errorf("line %d: expected %q, got %q", p.line+1, c, p.peek())
	}
	p.pos++
	return nil
}

func (p *parser) consumeChar(c byte) {
	if p.pos < len(p.src) && p.src[p.pos] == c {
		p.pos++
	}
}

func (p *parser) expectAssign() error {
	if p.pos >= len(p.src) {
		return fmt.Errorf("line %d: expected = or :", p.line+1)
	}
	c := p.src[p.pos]
	if c == '=' || c == ':' {
		p.pos++
		return nil
	}
	return fmt.Errorf("line %d: expected = or :, got %q", p.line+1, c)
}

func (p *parser) readIdent() (string, error) {
	start := p.pos
	for p.pos < len(p.src) && (p.src[p.pos] == '_' || unicode.IsLetter(rune(p.src[p.pos])) || (p.pos > start && unicode.IsDigit(rune(p.src[p.pos])))) {
		p.pos++
	}
	if p.pos == start {
		return "", fmt.Errorf("line %d: expected identifier, got %q", p.line+1, p.peek())
	}
	return p.src[start:p.pos], nil
}

// readString reads a quoted string or an unquoted token.
func (p *parser) readString() (string, error) {
	if p.peek() == '"' {
		p.pos++
		var b strings.Builder
		for p.pos < len(p.src) {
			c := p.src[p.pos]
			p.pos++
			if c == '"' {
				return b.String(), nil
			}
			if c == '\\' && p.pos < len(p.src) {
				b.WriteByte(p.src[p.pos])
				p.pos++
				continue
			}
			b.WriteByte(c)
		}
		return "", fmt.Errorf("line %d: unterminated string", p.line+1)
	}
	// unquoted token
	start := p.pos
	for p.pos < len(p.src) && !unicode.IsSpace(rune(p.src[p.pos])) && p.src[p.pos] != ';' && p.src[p.pos] != ',' && p.src[p.pos] != ')' && p.src[p.pos] != '}' {
		p.pos++
	}
	if p.pos == start {
		return "", fmt.Errorf("line %d: expected string value", p.line+1)
	}
	return p.src[start:p.pos], nil
}

func (p *parser) readBool() (bool, error) {
	tok, err := p.readString()
	if err != nil {
		return false, err
	}
	switch strings.ToLower(tok) {
	case "true", "yes", "1":
		return true, nil
	case "false", "no", "0":
		return false, nil
	}
	return false, fmt.Errorf("line %d: expected bool, got %q", p.line+1, tok)
}

func (p *parser) readInt() (int, error) {
	tok, err := p.readRawNumber()
	if err != nil {
		return 0, err
	}
	// strip trailing M/k/G if present (shouldn't be for int fields, but be tolerant)
	tok = strings.TrimRight(tok, "MkKgG")
	v, err := strconv.Atoi(tok)
	if err != nil {
		// try as float and truncate
		f, ferr := strconv.ParseFloat(tok, 64)
		if ferr != nil {
			return 0, fmt.Errorf("line %d: expected int, got %q", p.line+1, tok)
		}
		return int(f), nil
	}
	return v, nil
}

func (p *parser) readFloat() (float64, error) {
	tok, err := p.readRawNumber()
	if err != nil {
		return 0, err
	}
	f, err := strconv.ParseFloat(tok, 64)
	if err != nil {
		return 0, fmt.Errorf("line %d: expected float, got %q", p.line+1, tok)
	}
	return f, nil
}

// readFreqMHz reads a frequency value and normalises it to MHz.
// Accepted formats:
//
//	121500000     → integer Hz → divide by 1e6
//	121.5         → bare float → treat as MHz
//	"121.5M"      → quoted with M suffix → MHz
//	"121500k"     → quoted with k/K suffix → divide by 1000
//	"0.1215G"     → quoted with G suffix → multiply by 1000
func (p *parser) readFreqMHz() (float64, error) {
	var raw string
	if p.peek() == '"' {
		s, err := p.readString()
		if err != nil {
			return 0, err
		}
		raw = s
	} else {
		s, err := p.readRawNumber()
		if err != nil {
			return 0, err
		}
		raw = s
	}
	return parseFreqMHz(raw)
}

// parseFreqMHz converts a frequency string (with or without suffix) to MHz.
func parseFreqMHz(raw string) (float64, error) {
	raw = strings.TrimSpace(raw)
	if len(raw) == 0 {
		return 0, fmt.Errorf("empty frequency value")
	}

	last := raw[len(raw)-1]
	var suffix byte
	numStr := raw
	if last == 'M' || last == 'k' || last == 'K' || last == 'G' || last == 'g' {
		suffix = last
		numStr = raw[:len(raw)-1]
	}

	f, err := strconv.ParseFloat(numStr, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid frequency %q: %v", raw, err)
	}

	switch suffix {
	case 0:
		// No suffix: the program reads a float as MHz and an integer as Hz.
		// A small integer (< 1000) is taken as MHz too, being no usable Hz value.
		if strings.Contains(numStr, ".") {
			return f, nil
		}
		if f >= 1000 {
			return f / 1e6, nil
		}
		return f, nil
	case 'M':
		return f, nil
	case 'k', 'K':
		return f / 1000, nil
	case 'G', 'g':
		return f * 1000, nil
	}
	return f, nil
}

// readRawNumber reads a numeric token (digits, dots, signs, and suffix letters like M/k/G).
func (p *parser) readRawNumber() (string, error) {
	start := p.pos
	// optional sign
	if p.pos < len(p.src) && (p.src[p.pos] == '-' || p.src[p.pos] == '+') {
		p.pos++
	}
	for p.pos < len(p.src) {
		c := p.src[p.pos]
		if unicode.IsDigit(rune(c)) || c == '.' || c == 'M' || c == 'k' || c == 'K' || c == 'G' || c == 'g' {
			p.pos++
		} else {
			break
		}
	}
	if p.pos == start {
		return "", fmt.Errorf("line %d: expected number, got %q", p.line+1, p.peek())
	}
	return p.src[start:p.pos], nil
}

// skipValue skips an unknown value (scalar, group, or list).
func (p *parser) skipValue() error {
	switch p.peek() {
	case '{':
		return p.skipGroup()
	case '(':
		return p.skipList()
	case '"':
		_, err := p.readString()
		return err
	default:
		// skip until ; , ) }
		for p.pos < len(p.src) {
			c := p.src[p.pos]
			if c == ';' || c == ',' || c == ')' || c == '}' || c == '\n' {
				break
			}
			p.pos++
		}
		return nil
	}
}

func (p *parser) skipGroup() error {
	if err := p.expectChar('{'); err != nil {
		return err
	}
	depth := 1
	for p.pos < len(p.src) && depth > 0 {
		c := p.src[p.pos]
		if c == '{' {
			depth++
		} else if c == '}' {
			depth--
		} else if c == '\n' {
			p.line++
		}
		p.pos++
	}
	return nil
}

func (p *parser) skipList() error {
	if err := p.expectChar('('); err != nil {
		return err
	}
	depth := 1
	for p.pos < len(p.src) && depth > 0 {
		c := p.src[p.pos]
		if c == '(' {
			depth++
		} else if c == ')' {
			depth--
		} else if c == '\n' {
			p.line++
		}
		p.pos++
	}
	return nil
}
