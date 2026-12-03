package web

import (
	"strings"
	"testing"
)

// The recognition vocabulary in Settings: the field shows the built-in list until the operator writes his own, a list
// equal to the built-in one (or an empty one) is not stored, and the configuration keeps the terms in the order written.

const vocabularyScript = b5Stub + `
AB.app.show = () => {};
load("freq.js", "config.js");
const C = AB.config;
out.parse = C.parseVocabulary(" Torre, solo "+"\n"+"alfa bravo\n\n"+"TORRE, SOLO\n" + "x".repeat(400));
out.parseMany = C.parseVocabulary(Array.from({ length: 50 }, (_, i) => "w" + i).join("\n")).length;
out.parseEmpty = [C.parseVocabulary(""), C.parseVocabulary(undefined), C.parseVocabulary(" \n  \n")];
const def = ["Torre, solo", "Alfa Bravo"];
const cfg = { transcription: { mode: "local", model: "tiny", channels: [] } };
out.stateDefault = C.transcription(cfg).vocab;
const base = { mode: "local", model: "tiny", scope: "all", channels: [] };
C.applyTranscription(cfg, Object.assign({}, base, { vocab: "Brasília, arremetida\nTorre, solo", vocabDefault: def }));
out.stored = cfg.transcription.vocabulary;
out.state = C.transcription(cfg).vocab;
C.applyTranscription(cfg, Object.assign({}, base, { vocab: "torre, SOLO\nalfa bravo", vocabDefault: def })); // the built-in list again, any case
out.sameAsDefault = cfg.transcription.vocabulary === undefined;
C.applyTranscription(cfg, Object.assign({}, base, { vocab: "A\nB", vocabDefault: def }));
C.applyTranscription(cfg, Object.assign({}, base, { vocab: " ", vocabDefault: def }));
out.emptied = cfg.transcription.vocabulary === undefined;
C.applyTranscription(cfg, Object.assign({}, base, { vocab: "A\nB", vocabDefault: def }));
C.applyTranscription(cfg, base); // a caller that knows nothing of the vocabulary keeps it
out.untouched = cfg.transcription.vocabulary;
C.applyTranscription(cfg, Object.assign({}, base, { correct: false }));
out.correctOff = [cfg.transcription.correct, C.transcription(cfg).correct];
C.applyTranscription(cfg, Object.assign({}, base, { correct: true }));
out.correctOn = [cfg.transcription.correct === undefined, C.transcription(cfg).correct, C.transcription({}).correct];
console.log(JSON.stringify(out));
`

func TestVocabularyUIRuntime(t *testing.T) {
	got := runNode(t, vocabularyScript)
	expect(t, got, map[string]any{
		"parse":         []any{"Torre, solo", "alfa bravo", strings.Repeat("x", 300)},
		"parseMany":     float64(20),
		"parseEmpty":    []any{[]any{}, []any{}, []any{}},
		"stateDefault":  "",
		"stored":        []any{"Brasília, arremetida", "Torre, solo"},
		"state":         "Brasília, arremetida" + "\n" + "Torre, solo",
		"sameAsDefault": true,
		"emptied":       true,
		"untouched":     []any{"A", "B"},
		"correctOff":    []any{false, false},
		"correctOn":     []any{true, true, true},
	})
}

func TestVocabularyUIMarkup(t *testing.T) {
	all := readAll(t)
	html := all["index.html"]
	for _, want := range []string{`x-model="tr.vocab"`, `data-i18n="set.tr_vocab"`, `data-i18n="set.tr_vocab_hint"`, `@click="resetVocab()"`, `x-model="tr.correct"`, `data-i18n="set.tr_correct"`} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html lacks %s", want)
		}
	}
	js := all["js/settings.js"]
	for _, want := range []string{"vocabulary_default", "resetVocab", "vocabDefault: self.vocabDefault"} {
		if !strings.Contains(js, want) {
			t.Errorf("settings.js lacks %s", want)
		}
	}
}

// Activity tells the reader that the transcript text may have been altered by the tidy-up, and explains what the
// software decides (nearby aircraft or not, the rules).
func TestTranscriptLegendMarkup(t *testing.T) {
	all := readAll(t)
	html := all["index.html"]
	for _, k := range []string{"act.tx_legend", "act.tx_title", "act.tx_rec", "act.tx_air", "act.tx_fix", "act.tx_fix_call", "act.tx_note", "set.tr_vocab_hint2", "set.tr_correct_hint2"} {
		if !strings.Contains(html, `data-i18n="`+k+`"`) {
			t.Errorf("index.html lacks %s", k)
		}
		for _, l := range []string{"en", "pt", "es"} {
			if !strings.Contains(all["locales/"+l+".json"], `"`+k+`"`) {
				t.Errorf("%s lacks %s", l, k)
			}
		}
	}
	// what depends on an aircraft source is hidden where the host has none (the stand-alone receiver)
	for _, k := range []string{"act.tx_air", "act.tx_fix_call", "act.tx_note", "set.tr_vocab_hint2", "set.tr_correct_hint2"} {
		if !strings.Contains(html, `x-show="acSource" style="display:none" data-i18n="`+k+`"`) {
			t.Errorf("%s is not shown only with an aircraft source", k)
		}
	}
	if !strings.Contains(html, "<details><summary") {
		t.Error("the explanation is not a details block")
	}
}
