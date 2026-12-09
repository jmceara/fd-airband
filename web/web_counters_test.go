package web

import (
	"strings"
	"testing"
)

// countersScript loads the kit's period.js and counters.js in a bare page and checks the address of a period, the
// steps of the chart, the shape of an answer on the card, and that a reset is never sent without the typed word.
const countersScript = `
const fs = require("fs"), path = require("path"), vm = require("vm");
const root = process.argv[2];
const posts = [];
const win = { AB: { t: (k, p) => (p ? k + JSON.stringify(p) : k), i18n: { lang: () => "en" }, lsGet: () => null, lsSet() {},
  api: { get: () => Promise.resolve({}), post: (p, b) => { posts.push([p, b]); return Promise.resolve({}); } } },
  document: { addEventListener() {}, getElementById: () => null }, Promise, Date, JSON, Math, encodeURIComponent };
win.window = win;
vm.createContext(win);
for (const f of ["period.js", "counters.js"]) vm.runInContext(fs.readFileSync(path.join(root, "js", f), "utf8"), win, { filename: f });
const C = win.AB.counters, P = win.AB.period, out = {};
const now = new Date(2026, 11, 9, 14, 32);
const r = { from: new Date(Date.UTC(2026, 11, 9, 3)), to: new Date(Date.UTC(2026, 11, 10, 3)) };
out.path = C.path(r, "hour");

const day = P.range(Object.assign(P.defaults(now), { mode: "today" }), now);
const month = P.range(Object.assign(P.defaults(now), { mode: "month", month: "2026-02" }), now);
const year = P.range(Object.assign(P.defaults(now), { mode: "year", year: "2026" }), now);
const hours = P.range(Object.assign(P.defaults(now), { mode: "hours", hday: "2026-12-08", hFrom: 6, hTo: 9 }), now);
out.buckets = [C.buckets(day).length, C.buckets(month).length, C.buckets(year).length, C.buckets(hours).map(b => b.label)];

// the server's steps land in the bucket that starts at or before them
const s = [{ time: new Date(2026, 11, 9, 0).toISOString(), transmissions: 3 }, { time: new Date(2026, 11, 9, 14).toISOString(), transmissions: 5 }];
const bars = C.bars(s, day);
out.bars = [bars.length, bars[0].n, bars[14].n, bars[13].n];

const body = C.body({
  totals: { transmissions: 4, clips: 3, audio_ms: 12600, emergency: 1, transcribed: 2, keyword_hits: 0, channels_heard: 2 },
  channels: [{ id: "twr", transmissions: 3, clips: 2, audio_ms: 9000 }, { id: "app", transmissions: 1, clips: 1, audio_ms: 3600 }],
  noise: { warnings: 2, max_rise_db: 7.25, above_ms: 125000, floors: [{ device: "rtl0", avg_db: -96.4, samples: 10 }] }
}, (id) => (id === "twr" ? { name: "Tower", mhz: "118.100" } : null));
out.totals = body.totals.map(x => x.k + "=" + x.v + (x.cls ? "/" + x.cls : ""));
out.rows = body.rows.map(x => [x.name, x.mhz, x.tx, x.audio, x.share]);
out.total = body.total;
out.noise = body.noise.map(x => x.k + "=" + x.v + (x.dev ? "@" + x.dev : ""));
out.durs = [C.dur(4100), C.dur(720000), C.dur(3 * 3600000 + 5 * 60000), C.dur(52 * 3600000)];

out.typed = [C.canReset("RESET"), C.canReset(" RESET "), C.canReset("reset"), C.canReset(""), C.canReset(null)];
C.reset("channels", "reset").then(() => { out.sentWithoutWord = true; }, () => { out.postsBefore = posts.length; })
  .then(() => C.reset("noise", "RESET")).then(() => { out.posts = posts; console.log(JSON.stringify(out)); });
`

func TestCountersCardLogicWithoutABrowser(t *testing.T) {
	got := runNode(t, countersScript)
	if _, sent := got["sentWithoutWord"]; sent {
		t.Fatal("a reset without the typed word was sent")
	}
	expect(t, got, map[string]any{
		"path":    "counters?from=2026-12-09T03%3A00%3A00Z&to=2026-12-10T03%3A00%3A00Z&series=hour",
		"buckets": []any{24, 28, 12, []string{"06", "07", "08", "09"}},
		"bars":    []any{24, 3, 5, 0},
		"totals": []string{"transmissions=4/acc", "clips=3", "audio=12.6 s", "average=3.2 s", "channels_heard=2", "emergency=1/bad",
			"transcribed=2", "keyword_hits=0"},
		"rows":        []any{[]any{"Tower", "118.100", "3", "9.0 s", 100}, []any{"app", "", "1", "3.6 s", 33}},
		"total":       map[string]string{"tx": "4", "clips": "3", "audio": "12.6 s"},
		"noise":       []string{"warnings=2", "max_rise=+7.3 dB", "above=2 min", "floor=-96.4 dB@rtl0"},
		"durs":        []string{"4.1 s", "12 min", "3 h 05 min", "2 d 4 h"},
		"typed":       []bool{true, true, false, false, false},
		"postsBefore": 0,
		"posts":       []any{[]any{"counters/reset", map[string]string{"family": "noise", "confirm": "RESET"}}},
	})
}

// The Activity tab holds the counters card and the reset dialog, and the page loads the kit's period filter.
func TestActivityHasTheCountersCard(t *testing.T) {
	html := readAll(t)["index.html"]
	for _, want := range []string{`id="cntCard"`, `id="cntPeriod"`, `id="cntBody"`, `id="cntDlg"`, `id="cntDlgType"`, `data-reset="all"`,
		`src="js/period.js"`, `src="js/counters.js"`} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html lacks %s", want)
		}
	}
	if strings.Index(html, `src="js/counters.js"`) < strings.Index(html, `src="js/period.js"`) {
		t.Error("counters.js must load after the kit's period.js")
	}
}
