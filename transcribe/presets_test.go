package transcribe

import (
	"strings"
	"testing"
)

// Every preset language has a header, four vocabulary groups, the alphabet and alert words, and the lists are copies.
func TestPresets_EveryLanguageIsComplete(t *testing.T) {
	ps := Presets()
	if len(ps) != len(presetOrder) {
		t.Fatalf("%d presets", len(ps))
	}
	for _, p := range ps {
		if header[p.Language] == "" || len(p.Vocabulary) != 4 || len(p.Keywords) < 4 {
			t.Errorf("%s: header %q, %d groups, %d words", p.Language, header[p.Language], len(p.Vocabulary), len(p.Keywords))
		}
		if !strings.Contains(p.Vocabulary[2], "Whiskey") {
			t.Errorf("%s: no alphabet group", p.Language)
		}
		if DefaultVocabulary(p.Language)[0] != p.Vocabulary[0] {
			t.Errorf("%s: preset differs from the built-in list", p.Language)
		}
	}
	ps[0].Vocabulary[0] = "changed"
	if Presets()[0].Vocabulary[0] == "changed" {
		t.Error("Presets shares its slices")
	}
}
