package config

// Default returns an empty but valid configuration: no devices, no channels,
// the standard scan timing and the web server on 0.0.0.0:8090 with login enabled.
func Default() *Config {
	c := &Config{Version: CurrentVersion}
	c.Web.Auth.Enabled = true // a bool has no zero-value default: set here, not in ApplyDefaults
	c.ApplyDefaults()
	return c
}

// ApplyDefaults fills every unset (zero) field that has a default and turns
// nil lists into empty ones so they serialise as [] and not null. It never
// touches Advanced: absent means automatic.
func (c *Config) ApplyDefaults() {
	if c.Version == 0 {
		c.Version = CurrentVersion
	}
	if c.Audio.RateHz == 0 {
		c.Audio.RateHz = 8000
	}
	if c.Audio.StreamCodec == "" {
		c.Audio.StreamCodec = "adpcm"
	}
	if c.Scan.DwellMs == 0 {
		c.Scan.DwellMs = 120
	}
	if c.Scan.MaxHoldS == 0 {
		c.Scan.MaxHoldS = 30
	}
	if c.Scan.PriorityRevisit == 0 {
		c.Scan.PriorityRevisit = 1000
	}
	if c.Transcription.Mode == "" {
		c.Transcription.Mode = "off"
	}
	if c.Transcription.Model == "" {
		c.Transcription.Model = "auto"
	}
	if c.Transcription.Language == "" {
		c.Transcription.Language = "auto"
	}
	if c.Web.Listen == "" {
		c.Web.Listen = "0.0.0.0:8090"
	}
	for i := range c.Devices {
		if c.Devices[i].Gain == "" {
			c.Devices[i].Gain = "auto"
		}
	}
	for i := range c.Channels {
		ch := &c.Channels[i]
		if ch.Mode == "" {
			ch.Mode = "am"
		}
		if ch.Squelch.Mode == "" {
			ch.Squelch.Mode = "auto"
		}
	}
	if c.Devices == nil {
		c.Devices = []Device{}
	}
	if c.Channels == nil {
		c.Channels = []Channel{}
	}
	if c.Mixers == nil {
		c.Mixers = []Mixer{}
	}
	if c.Outputs == nil {
		c.Outputs = []Output{}
	}
	if c.Transcription.Channels == nil {
		c.Transcription.Channels = []string{}
	}
	for i := range c.Outputs {
		if c.Outputs[i].Sources == nil {
			c.Outputs[i].Sources = []string{}
		}
	}
}
