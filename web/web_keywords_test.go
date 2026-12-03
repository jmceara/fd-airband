package web

import (
	"strings"
	"testing"
)

// Text search, the "with text" filter and the keyword alerts in the UI: the words typed in Settings become the list the
// configuration keeps (and back), a "kw" frame from ws/events becomes a banner line and marks the row of that
// transmission, and the Activity query carries q and has_text.

const keywordsScript = b5Stub + `
let hooks = [];
AB.events = { on: fn => hooks.push(fn) };
AB.app.show = () => {};
load("freq.js", "config.js", "activity.js");
const C = AB.config;
out.parse = C.parseKeywords(" TAM3054, fuel ;medical\nfuel,, Medical , " + "x".repeat(60));
out.parseMany = C.parseKeywords(Array.from({ length: 80 }, (_, i) => "w" + i).join(",")).length;
out.parseEmpty = [C.parseKeywords(""), C.parseKeywords(undefined), C.parseKeywords(" , ; ")];
const cfg = { transcription: { mode: "local", model: "tiny", channels: [], keywords: ["mayday2", "TAM3054"], keywords_builtin: false } };
out.state = C.transcription(cfg);
out.stateDefault = [C.transcription({}).kw, C.transcription({}).builtin];
C.applyTranscription(cfg, { mode: "local", model: "tiny", scope: "all", channels: [], kw: "gol, azul", builtin: true });
out.applied = [cfg.transcription.keywords, cfg.transcription.keywords_builtin === undefined];
C.applyTranscription(cfg, { mode: "local", model: "tiny", scope: "all", channels: [], kw: "", builtin: false });
out.cleared = [cfg.transcription.keywords === undefined, cfg.transcription.keywords_builtin];
C.applyTranscription(cfg, { mode: "off", model: "auto", scope: "all", channels: [] }); // a caller that knows nothing of words keeps them
out.untouched = cfg.transcription.keywords_builtin;

const A = AB.activity;
let ticks = 0;
A.onAlerts(() => ticks++);
const l = A.alertOf({ t: "kw", id: 7, ch: "twr", label: "SBGR TWR", ts: Date.UTC(2026, 11, 3, 15, 4, 5), words: ["mayday", "TAM3054"], text: "mayday tam 3054" });
out.line = [l.id, l.name, l.words, l.text, l.time.length];
hooks.forEach(h => h({ t: "kw", id: 7, ch: "twr", label: "SBGR TWR", ts: 1, words: ["mayday"], text: "mayday" }));
hooks.forEach(h => h({ t: "sq", ch: "twr", open: true }));
hooks.forEach(h => h({ t: "kw", id: 8, ch: "gnd", ts: 2, words: ["fuel"], text: "low fuel" }));
hooks.forEach(h => h({ t: "kw", id: 7, ch: "twr", ts: 3, words: ["mayday"], text: "mayday again" })); // the same row: replaced, not repeated
out.alerts = A.alerts().map(a => [a.id, a.words, a.text]);
out.ticks = ticks;
const rows = A.rows([{ id: 7, start: "2026-12-03T10:00:00Z", channel: "twr" }, { id: 9, start: "2026-12-03T10:00:00Z", channel: "twr" }], false, 0);
out.hit = rows.map(r => r.hit);
A.dismissAlert(7);
out.afterDismiss = A.alerts().map(a => a.id);
out.hitAfterDismiss = A.alerted(7);
for (let i = 0; i < 30; i++) hooks.forEach(h => h({ t: "kw", id: 100 + i, ch: "x", ts: i, words: ["w"], text: "t" }));
out.capped = A.alerts().length;
A.dismissAlert(null);
out.none = A.alerts().length;
console.log(JSON.stringify(out));
`

func TestKeywordsUIRuntime(t *testing.T) {
	got := runNode(t, keywordsScript)
	expect(t, got, map[string]any{
		"parse":      []any{"TAM3054", "fuel", "medical", strings.Repeat("x", 40)},
		"parseMany":  float64(50),
		"parseEmpty": []any{[]any{}, []any{}, []any{}},
		"state": map[string]any{"mode": "local", "model": "tiny", "language": "auto", "url": "", "scope": "all", "channels": []any{},
			"kw": "mayday2, TAM3054", "builtin": false, "vocab": "", "correct": true},
		"stateDefault":    []any{"", true},
		"applied":         []any{[]any{"gol", "azul"}, true},
		"cleared":         []any{true, false},
		"untouched":       false,
		"line":            []any{float64(7), "SBGR TWR", "mayday, TAM3054", "mayday tam 3054", float64(8)},
		"alerts":          []any{[]any{float64(7), "mayday", "mayday again"}, []any{float64(8), "fuel", "low fuel"}},
		"ticks":           float64(3),
		"hit":             []any{true, false},
		"afterDismiss":    []any{float64(8)},
		"hitAfterDismiss": true,
		"capped":          float64(20),
		"none":            float64(0),
	})
}

func TestKeywordsUIMarkup(t *testing.T) {
	html := readAll(t)["index.html"]
	for _, want := range []string{`x-model="q"`, `x-model="hasText"`, `data-i18n="act.search"`, `data-i18n="act.has_text"`,
		`x-data="abKeywordAlerts"`, `x-model="tr.kw"`, `x-model="tr.builtin"`, `data-i18n="set.tr_kw"`, `x-show="r.hit"`} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html lacks %s", want)
		}
	}
	if n := strings.Count(html, `x-data="abKeywordAlerts"`); n != 2 {
		t.Errorf("the alert banner is in %d places, want Listen and Activity", n)
	}
	js := readAll(t)["js/activity.js"]
	for _, want := range []string{`"&q="`, `"&has_text=1"`, `f.t === "kw"`} {
		if !strings.Contains(js, want) {
			t.Errorf("activity.js lacks %s", want)
		}
	}
}
