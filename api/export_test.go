package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"git.jonis.com.br/jmaurin/fd-airband/config"
)

func exportRigConfig() *config.Config {
	c := config.Default()
	c.Channels = []config.Channel{testChannel("gnd", 121_900_000), testChannel("twr", 118_100_000)}
	c.Outputs = []config.Output{
		{ID: "ice", Type: "icecast", Enabled: false, Sources: []string{"twr"},
			Icecast: &config.IcecastOut{URL: "http://icecast.example:8000/x", User: "source", Password: "s3cret", BitrateKbps: 32}},
		{ID: "pp", Type: "pipe", Enabled: false, Sources: []string{"twr"}, Pipe: &config.PipeOut{Command: "cat"}},
	}
	c.Scan.DwellMs = 200
	return c
}

// GET export: a JSON attachment, channels in frequency order, no secret, no pipe command; ?sections= picks.
func TestHTTP_Export(t *testing.T) {
	r := newRig(t, rigOpts{initial: exportRigConfig()})
	got := r.expect("GET", "export", nil, http.StatusOK)
	if !strings.Contains(got.hdr.Get("Content-Disposition"), "attachment; filename=\"airband-config-") {
		t.Errorf("Content-Disposition %q", got.hdr.Get("Content-Disposition"))
	}
	if strings.Contains(string(got.body), "s3cret") || strings.Contains(string(got.body), `"cat"`) {
		t.Fatalf("a secret or a command in the document: %s", got.body)
	}
	if !strings.Contains(got.hdr.Get("X-Export-Notes"), "pipe") {
		t.Errorf("X-Export-Notes %q", got.hdr.Get("X-Export-Notes"))
	}
	var p config.Portable
	got.json(t, &p)
	if p.Format != config.PortableFormat || p.Version != 1 || len(p.Channels) != 2 || p.Channels[0].ID != "twr" ||
		len(p.Devices) != 0 || p.Settings == nil || p.Settings.Scan.DwellMs != 200 || len(p.Outputs) != 1 {
		t.Fatalf("document %+v", p)
	}
	var only config.Portable
	r.expect("GET", "export?sections=devices", nil, http.StatusOK).json(t, &only)
	if len(only.Channels) != 0 || only.Settings != nil || !slices.Equal(only.Sections, []string{"devices"}) {
		t.Errorf("sections=devices: %+v", only)
	}
	r.expect("GET", "export?sections=everything", nil, http.StatusBadRequest)
}

// POST import/config: a dry run reports and changes nothing; apply saves; the same document again is 409; replace
// makes the list the document's; bad documents are 400, a document that would not validate is 422.
func TestHTTP_ImportConfig(t *testing.T) {
	src := newRig(t, rigOpts{initial: exportRigConfig()})
	doc := src.expect("GET", "export", nil, http.StatusOK).body

	r := newRig(t, rigOpts{})
	var dry portableReply
	r.expect("POST", "import/config", string(doc), http.StatusOK).json(t, &dry)
	if dry.Applied || !dry.Report.Changed || len(dry.Report.Added) < 3 {
		t.Fatalf("dry run %+v", dry.Report)
	}
	if len(r.cfg.Current().Channels) != 0 {
		t.Fatal("dry run changed the configuration")
	}

	var applied portableReply
	r.expect("POST", "import/config?apply=true&sections=channels,settings", string(doc), http.StatusOK).json(t, &applied)
	cur := r.cfg.Current()
	if !applied.Applied || len(cur.Channels) != 2 || cur.Scan.DwellMs != 200 || len(cur.Outputs) != 0 {
		t.Fatalf("applied %+v: channels %d dwell %d outputs %d", applied.Report, len(cur.Channels), cur.Scan.DwellMs, len(cur.Outputs))
	}
	r.expect("POST", "import/config?apply=true&sections=channels,settings", string(doc), http.StatusConflict)

	// the outputs come in switched off and without the password
	r.expect("POST", "import/config?apply=true&sections=outputs", string(doc), http.StatusOK)
	if o := r.cfg.Current().Outputs; len(o) != 1 || o[0].Enabled || o[0].Icecast == nil || o[0].Icecast.Password != "" {
		t.Errorf("outputs %+v", o)
	}

	// replace with a one-channel document leaves the outputs of the removed channels without a source: 422
	var one config.Portable
	one.Format, one.Version, one.Sections = config.PortableFormat, 1, []string{config.SectionChannels}
	one.Channels = []config.Channel{testChannel("x", 119_100_000)}
	data, _ := json.Marshal(one)
	r.expect("POST", "import/config?apply=true&mode=replace", string(data), http.StatusUnprocessableEntity)
	r.expect("POST", "import/config?apply=true&mode=replace&sections=channels,outputs", string(data), http.StatusOK)

	r.expect("POST", "import/config", "not json", http.StatusBadRequest)
	r.expect("POST", "import/config", `{"format":"other","version":1}`, http.StatusBadRequest)
	r.expect("POST", "import/config", `{"format":"airband-config","version":99}`, http.StatusBadRequest)
	r.expect("POST", "import/config?mode=sideways", string(doc), http.StatusBadRequest)
	r.expect("POST", "import/config?sections=nope", string(doc), http.StatusBadRequest)
}

// GET export?format=csv and POST import/channels-csv: the spreadsheet form of the channel list, merged like the JSON.
func TestHTTP_ChannelsCSV(t *testing.T) {
	src := newRig(t, rigOpts{initial: exportRigConfig()})
	got := src.expect2("GET", "export?format=csv")
	if !strings.HasPrefix(got.ct, "text/csv") || !strings.Contains(got.hdr.Get("Content-Disposition"), "airband-channels-") ||
		!strings.HasPrefix(string(got.body), "freq_mhz,name,mode,spacing,priority,squelch\n118.1,") {
		t.Fatalf("csv: %q %q %s", got.ct, got.hdr.Get("Content-Disposition"), got.body)
	}

	r := newRig(t, rigOpts{})
	var dry portableReply
	res := r.postText("import/channels-csv", "Freq;Nome\n118,1;Torre\nabc;x\n121,9;Solo\n")
	if res.code != http.StatusOK {
		t.Fatalf("dry run: %d %s", res.code, res.body)
	}
	res.json(t, &dry)
	if dry.Applied || len(dry.Report.Added) != 2 || len(dry.Report.Notes) != 1 || len(r.cfg.Current().Channels) != 0 {
		t.Fatalf("dry run %+v", dry.Report)
	}
	if res := r.postText("import/channels-csv?apply=true", string(got.body)); res.code != http.StatusOK {
		t.Fatalf("apply: %d %s", res.code, res.body)
	}
	if n := len(r.cfg.Current().Channels); n != 2 {
		t.Fatalf("%d channels after the import", n)
	}
	if res := r.postText("import/channels-csv?apply=true", string(got.body)); res.code != http.StatusConflict {
		t.Fatalf("again: %d %s", res.code, res.body)
	}
	if res := r.postText("import/channels-csv", "name\nTorre\n"); res.code != http.StatusBadRequest {
		t.Fatalf("no frequency column: %d", res.code)
	}
}

// expect2 is a plain GET returning the raw answer (any content type).
func (r *rig) expect2(method, path string) resp {
	r.t.Helper()
	got := r.do(method, path, nil)
	if got.code != http.StatusOK {
		r.t.Fatalf("%s %s: %d %s", method, path, got.code, got.body)
	}
	return got
}
