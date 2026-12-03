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
out.parse = C.parseVocabulary(" Brasília, arremetida ;Brasília\nTAM,, " + "x".repeat(60));
out.parseMany = C.parseVocabulary(Array.from({ length: 200 }, (_, i) => "w" + i).join(",")).length;
out.parseEmpty = [C.parseVocabulary(""), C.parseVocabulary(undefined), C.parseVocabulary(" , ; ")];
const def = ["Torre", "solo", "Gol"];
const cfg = { transcription: { mode: "local", model: "tiny", channels: [] } };
out.stateDefault = C.transcription(cfg).vocab;
const base = { mode: "local", model: "tiny", scope: "all", channels: [] };
C.applyTranscription(cfg, Object.assign({}, base, { vocab: "Brasília, arremetida, Torre", vocabDefault: def }));
out.stored = cfg.transcription.vocabulary;
out.state = C.transcription(cfg).vocab;
C.applyTranscription(cfg, Object.assign({}, base, { vocab: "torre, SOLO, gol", vocabDefault: def })); // the built-in list again, any case
out.sameAsDefault = cfg.transcription.vocabulary === undefined;
C.applyTranscription(cfg, Object.assign({}, base, { vocab: "A, B", vocabDefault: def }));
C.applyTranscription(cfg, Object.assign({}, base, { vocab: " ", vocabDefault: def }));
out.emptied = cfg.transcription.vocabulary === undefined;
C.applyTranscription(cfg, Object.assign({}, base, { vocab: "A, B", vocabDefault: def }));
C.applyTranscription(cfg, base); // a caller that knows nothing of the vocabulary keeps it
out.untouched = cfg.transcription.vocabulary;
console.log(JSON.stringify(out));
`

func TestVocabularyUIRuntime(t *testing.T) {
	got := runNode(t, vocabularyScript)
	expect(t, got, map[string]any{
		"parse":         []any{"Brasília", "arremetida", "TAM", strings.Repeat("x", 40)},
		"parseMany":     float64(120),
		"parseEmpty":    []any{[]any{}, []any{}, []any{}},
		"stateDefault":  "",
		"stored":        []any{"Brasília", "arremetida", "Torre"},
		"state":         "Brasília, arremetida, Torre",
		"sameAsDefault": true,
		"emptied":       true,
		"untouched":     []any{"A", "B"},
	})
}

func TestVocabularyUIMarkup(t *testing.T) {
	all := readAll(t)
	html := all["index.html"]
	for _, want := range []string{`x-model="tr.vocab"`, `data-i18n="set.tr_vocab"`, `data-i18n="set.tr_vocab_hint"`, `@click="resetVocab()"`} {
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
