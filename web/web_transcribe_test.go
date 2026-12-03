package web

import (
	"strings"
	"testing"
)

// Transcription in the UI: the Settings line follows GET status (off = no line, the reasons of a pause or of an
// engine that cannot run, counters and RTF, the "use a server" advice on slow boards), the language goes into the
// configuration, and an Activity row carries its transcript.

const transcribeScript = b5Stub + `
load("freq.js", "config.js", "channels.js", "settings.js", "activity.js");
const S = AB.settings;
out.off = [S.trState(undefined), S.trState({ mode: "off" })];
out.idle = S.trState({ mode: "local", state: "idle", model: "tiny", done: 3, queue: 1, rtf: 0.42, binary_found: true, model_found: true, suggest: "local" });
out.paused = [S.trState({ mode: "local", state: "paused", reason: "drops" }).text, S.trState({ mode: "local", state: "paused", reason: "cpu" }).text];
out.missing = [S.trState({ mode: "local", state: "unavailable", binary_found: false }).text,
  S.trState({ mode: "local", state: "unavailable", binary_found: true, model_found: false, model: "base" }).text,
  S.trState({ mode: "remote", state: "unavailable", last_error: "x" }).text];
out.slow = S.trState({ mode: "local", state: "idle", suggest: "remote" }).suggest;
out.auto = [S.trState({ mode: "auto", engine: "remote", state: "idle" }).text, S.trState({ mode: "auto", engine: "remote", state: "idle" }).auto,
  S.trState({ mode: "auto", engine: "local", state: "unavailable", binary_found: false }).text, S.trState({ mode: "local", state: "idle" }).auto];
const c = { transcription: { mode: "off", model: "auto", channels: [] } };
AB.config.applyTranscription(c, { mode: "local", model: "tiny", language: "pt", scope: "all", channels: [] });
out.lang = [c.transcription.language, AB.config.transcription(c).language];
const r = AB.activity.rows([{ id: 1, start: new Date().toISOString(), duration_ms: 1000, channel: "x", file: "a.wav",
  transcript: { text: "TAM3054 cleared to land", confidence: 0.734, engine: "local" } }, { id: 2, start: new Date().toISOString(), channel: "x" }], false, 0);
out.rows = r.map(x => [x.text, x.textTitle]);
console.log(JSON.stringify(out));
`

func TestTranscriptionUIRuntime(t *testing.T) {
	got := runNode(t, transcribeScript)
	expect(t, got, map[string]any{
		"off":     []any{nil, nil},
		"idle":    map[string]any{"auto": "", "cls": "ok", "text": `set.tr_idle{"model":"tiny","error":""}`, "counts": `set.tr_counts{"done":3,"queue":1} · set.tr_rtf{"rtf":"0,42"}`, "suggest": false},
		"paused":  []any{`set.tr_paused_drops{"model":"","error":""}`, `set.tr_paused_cpu{"model":"","error":""}`},
		"missing": []any{`set.tr_no_binary{"model":"","error":""}`, `set.tr_no_model{"model":"base","error":""}`, `set.tr_unavailable{"model":"","error":"x"}`},
		"slow":    true,
		"auto":    []any{`set.tr_idle_remote{"model":"","error":""}`, "set.tr_auto_remote", `set.tr_no_binary{"model":"","error":""}`, ""},
		"lang":    []any{"pt", "pt"},
		"rows":    []any{[]any{"TAM3054 cleared to land", `act.text_title{"conf":73,"engine":"local"}`}, []any{"", ""}},
	})
}

func TestTranscriptionUIMarkup(t *testing.T) {
	html := readAll(t)["index.html"]
	for _, want := range []string{`x-model="tr.language"`, `<option value="auto" data-i18n="set.tr_auto_where">`, `x-text="trSt && trSt.text"`, `data-i18n="set.tr_suggest_remote"`,
		`class="small muted act-text" x-show="r.text"`} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html lacks %s", want)
		}
	}
	if strings.Contains(html, "set.tr_soon") {
		t.Error("the 'not active yet' notice is still there")
	}
}
