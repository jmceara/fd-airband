package web

import (
	"strings"
	"testing"
)

// the Outputs tab. The pure parts (card view, form <-> output, the matrix) run in node with the browser stubbed
// (b5Stub); the markup is checked as text. The API itself is tested in api/handler_test.go.

const b6Script = b5Stub + `
win.AB.t = (k, p) => p ? k + JSON.stringify(p) : k;
load("config.js", "outputs.js");
const O = AB.outputs;
const names = { sbsp: "SBSP Torre", emg: "Emergencia", "mix:sbsp": "Mixer SBSP" };
const rec = { id: "rec", label: "Gravacao local", type: "file", enabled: true, sources: ["sbsp", "emg"],
  file: { dir: "recordings", per_transmission: true, format: "wav", max_age_days: 7, max_gb: 2 },
  status: { state: "running", detail: { files: 3, active: 0, bytes: 1536 }, errors: 0 } };
const ice = { id: "ice", type: "icecast", enabled: true, sources: ["mix:sbsp"], icecast: { url: "https://ice.example:8000/sbsp", user: "source", bitrate_kbps: 32 }, password_set: true,
  status: { state: "backoff", last_err: "ffmpeg not found", errors: 6, restarts: 5, dropped: 10, detail: { bytes: 0 } } };
const v = O.view(rec, names);
out.recView = [v.title, v.pillText, v.pillCls, v.rows.map(r => r.k + "=" + r.v), v.chips.map(c => c.text), v.err];
out.recCounters = v.counters.map(r => r.k + "=" + r.v);
const w = O.view(ice, names);
out.iceView = [w.title, w.pillText, w.pillCls, w.rows.map(r => r.v), w.err, w.counters.map(r => r.k)];
// live pill per state
const st = (type, s, detail, extra) => O.status(Object.assign({ type, enabled: true, status: Object.assign({ state: s, detail: detail || {} }, extra) }, {})).text;
out.pills = [
  st("icecast", "running", { listeners: 3, connected: true }), st("icecast", "running", { listeners: 1, connected: true }), st("file", "running", { active: 1, files: 2 }), st("file", "running", {}),
  st("udp", "running"), st("udp", "starting"), st("udp", "unsupported"), st("file", "running", { disk_low: true }),
  O.status({ type: "udp", enabled: false, status: { state: "running" } }).text, O.status({ type: "udp", enabled: true }).text
];
out.bytes = [O.bytes(0), O.bytes(1536), O.bytes(5 * 1024 * 1024)];
// the matrix
out.sourceRows = O.sourceRows([{ id: "a", name: "A" }, { id: "b" }], [{ id: "m1", label: "Torre + Solo" }, { id: "m2" }]);
out.toggle = [O.toggleSource(["a"], "b", true), O.toggleSource(["a", "b"], "a", false), O.toggleSource(["a"], "a", true), O.toggleSource(undefined, "z", true)];
// forms
out.formOfIce = O.formOf(ice);
out.formOfRec = O.formOf(rec);
out.check = [O.check("file", { dir: " " }), O.check("icecast", { url: "" }), O.check("udp", { addr: "host" }), O.check("udp", { addr: "192.0.2.10:7355" }), O.check("pipe", { command: "" }), O.check("soundcard", {})];
// a new output: unique id from the name, on, no channels, retention copied from another recording
const nf = Object.assign(O.defaults("file"), { label: "Gravação extra", dir: "extra" });
const n1 = O.build("file", nf, null, ["rec", "gravacao-extra"], rec.file);
out.newFile = n1;
out.newIce = O.build("icecast", Object.assign(O.defaults("icecast"), { url: " http://x:8000/m ", password: "pw", bitrate: "64" }), null, [], null);
out.newUdp = O.build("udp", Object.assign(O.defaults("udp"), { addr: "192.0.2.1:9" }), null, ["udp"], null);
out.newSound = O.build("soundcard", Object.assign(O.defaults("soundcard"), { device: "" }), null, [], null);
out.newPipe = O.build("pipe", Object.assign(O.defaults("pipe"), { command: "cat > /dev/null" }), null, [], null);
// an edit keeps id, switch, sources, the settings the form does not show and the stored password (empty field = keep)
const f2 = O.formOf(ice); f2.bitrate = 64; f2.label = "Torre";
out.editIce = O.build("icecast", f2, ice, ["ice"]);
const f3 = O.formOf(rec); f3.dir = "gravacoes";
out.editRec = O.build("file", f3, rec, ["rec"]);
out.body = O.body(ice);
out.bitrates = [O.bitrates(32), O.bitrates(40)];
out.slug = [O.slug("Rádio na bancada"), O.slug("  ??  ")];
console.log(JSON.stringify(out));
`

func TestOutputsViewsFormsAndMatrix(t *testing.T) {
	got := runNode(t, b6Script)
	expect(t, got, map[string]any{
		"recView": []any{"Gravacao local", `out.st_on · out.st_n{"n":3}`, "ok",
			[]any{"out.k_kind=out.t_file", "out.k_dir=recordings/", "out.k_format=out.codec_wav · out.fmt_file_tx"}, []any{"SBSP Torre", "Emergencia"}, ""},
		"recCounters": []any{"out.k_sent=1,5 KB"},
		"iceView": []any{"ice", "out.st_backoff", "bad", []any{"out.t_icecast", "ice.example:8000/sbsp", `out.codec_opus · out.fmt_ice{"n":32}`}, "ffmpeg not found",
			[]any{"out.k_sent", "out.k_dropped", "out.k_errors", "out.k_restarts"}},
		"pills": []any{`out.st_stream{"n":3}`, `out.st_stream_one{"n":1}`, `out.st_rec_now · out.st_n{"n":2}`, "out.st_on", "out.st_on", "out.st_starting", "out.st_unsupported", "out.st_disk",
			"out.st_off", "out.st_idle"},
		"bytes": []any{"0 B", "1,5 KB", "5,0 MB"},
		"sourceRows": []any{map[string]any{"id": "a", "name": "A"}, map[string]any{"id": "b", "name": "b"},
			map[string]any{"id": "mix:m1", "name": `out.mixer_row{"name":"Torre + Solo"}`}, map[string]any{"id": "mix:m2", "name": `out.mixer_row{"name":"m2"}`}},
		"toggle":    []any{[]any{"a", "b"}, []any{"b"}, []any{"a"}, []any{"z"}},
		"formOfIce": map[string]any{"label": "", "dir": "recordings", "url": "https://ice.example:8000/sbsp", "user": "source", "password": "", "bitrate": 32, "device": "default", "addr": "", "command": "", "format": "opus", "send_tags": false},
		"formOfRec": map[string]any{"label": "Gravacao local", "dir": "recordings", "url": "", "user": "source", "password": "", "bitrate": 32, "device": "default", "addr": "", "command": "", "format": "wav", "send_tags": false},
		"check":     []any{"out.err_dir", "out.err_url", "out.err_addr", "", "out.err_cmd", ""},
		"newFile": map[string]any{"id": "gravacao-extra-2", "label": "Gravação extra", "type": "file", "enabled": true, "sources": []any{},
			"file": map[string]any{"per_transmission": true, "format": "wav", "max_age_days": 7, "max_gb": 2, "dir": "extra"}},
		"newIce": map[string]any{"id": "icecast", "label": "out.t_icecast", "type": "icecast", "enabled": true, "sources": []any{},
			"icecast": map[string]any{"url": "http://x:8000/m", "user": "source", "bitrate_kbps": 64, "password": "pw", "format": "opus"}},
		"newUdp":   map[string]any{"id": "udp-2", "label": "out.t_udp", "type": "udp", "enabled": true, "sources": []any{}, "udp": map[string]any{"addr": "192.0.2.1:9"}},
		"newSound": map[string]any{"id": "speaker", "label": "out.t_sound", "type": "soundcard", "enabled": true, "sources": []any{}, "soundcard": map[string]any{"device": "default"}},
		"newPipe":  map[string]any{"id": "pipe", "label": "out.t_pipe", "type": "pipe", "enabled": true, "sources": []any{}, "pipe": map[string]any{"command": "cat > /dev/null"}},
		// no "password" key: the server keeps the stored one; id, switch and sources are the output's own
		"editIce": map[string]any{"id": "ice", "label": "Torre", "type": "icecast", "enabled": true, "sources": []any{"mix:sbsp"},
			"icecast": map[string]any{"url": "https://ice.example:8000/sbsp", "user": "source", "bitrate_kbps": 64, "format": "opus"}},
		"editRec": map[string]any{"id": "rec", "label": "Gravacao local", "type": "file", "enabled": true, "sources": []any{"sbsp", "emg"},
			"file": map[string]any{"dir": "gravacoes", "per_transmission": true, "format": "wav", "max_age_days": 7, "max_gb": 2}},
		"body": map[string]any{"id": "ice", "type": "icecast", "enabled": true, "sources": []any{"mix:sbsp"},
			"icecast": map[string]any{"url": "https://ice.example:8000/sbsp", "user": "source", "bitrate_kbps": 32}},
		"bitrates": []any{[]any{16, 24, 32, 48, 64, 96, 128}, []any{16, 24, 32, 40, 48, 64, 96, 128}},
		"slug":     []any{"radio-na-bancada", ""},
	})
}

// The markup: the type picker offers the five types with the external program advanced-only, the cards bind the live
// status, the matrix writes through route(), and every key the tab uses exists in all three languages.
func TestOutputsMarkup(t *testing.T) {
	html := readAll(t)["index.html"]
	a := strings.Index(html, `data-panel="outputs"`)
	b := strings.Index(html[a:], "</section>")
	if a < 0 || b < 0 {
		t.Fatal("no Outputs panel")
	}
	panel := html[a : a+b]
	for _, want := range []string{
		`x-data="abOutputs"`, `id="newOut"`, `<option value="pipe" class="adv"`, `@click="startNew()"`, `id="outCards"`, `@click="edit(c)"`,
		`@change="setEnabled(c, $event.target.checked)"`, `@change="route(c, s.id, $event.target.checked)"`, `id="matrix"`,
		`@click="remove(c)"`, `x-model="c.f.password"`, `<dt class="adv"`,
	} {
		if !strings.Contains(panel, want) {
			t.Errorf("the Outputs panel lacks %s", want)
		}
	}
	if strings.Contains(panel, `data-i18n="soon"`) {
		t.Error("the Outputs panel still says it arrives in the next update")
	}
	// the type picker is exactly the five output types, in the design's order
	var types []string
	for _, p := range strings.Split(panel[strings.Index(panel, `id="newOut"`):strings.Index(panel, "</select>")], `<option value="`)[1:] {
		types = append(types, p[:strings.Index(p, `"`)])
	}
	if strings.Join(types, ",") != "file,icecast,soundcard,udp,pipe" {
		t.Errorf("type picker = %v", types)
	}
	if !strings.Contains(html, `<script src="js/outputs.js" defer>`) {
		t.Error("index.html does not load js/outputs.js")
	}
	for _, lang := range locales {
		m := loadLocale(t, lang)
		for _, k := range []string{"out.hint", "out.new", "out.add", "out.t_file", "out.t_icecast", "out.t_sound", "out.t_udp", "out.t_pipe", "out.matrix_title", "out.matrix_hint",
			"out.on", "out.edit", "out.save", "out.remove", "out.st_on", "out.st_off", "out.st_backoff", "out.err_save", "out.rec_label"} {
			if strings.TrimSpace(m[k]) == "" {
				t.Errorf("%s.json lacks %s", lang, k)
			}
		}
	}
}
