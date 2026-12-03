package watch

import (
	"reflect"
	"sync"
	"testing"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/activity"
	"git.jonis.com.br/jmaurin/fd-airband/config"
)

func compileFor(words ...string) compiled { return compileKeywords(words, "k") }

// Whole words only, no matter the case, the accents or the punctuation; a callsign matches written together or
// spoken apart.
func TestKeywordsMatch(t *testing.T) {
	cases := []struct {
		words []string
		text  string
		want  []string
	}{
		{[]string{"mayday"}, "MAYDAY, MAYDAY, mayday! TAM3054 engine fire", []string{"mayday"}},
		{[]string{"pan pan"}, "Pan-pan, pan-pan, pan-pan", []string{"pan pan"}},
		{[]string{"pan pan"}, "the pan is panel", nil},
		{[]string{"pan"}, "the panel is hot", nil},
		{[]string{"emergência"}, "declaro EMERGENCIA no setor", []string{"emergência"}},
		{[]string{"TAM3054"}, "TAM 3054 cleared to land", []string{"TAM3054"}},
		{[]string{"TAM 3054"}, "tam3054, bom dia", []string{"TAM 3054"}},
		{[]string{"tam3054"}, "tam30541 ready", nil},
		{[]string{"gol", "azul"}, "azul 4321 and gol 1234", []string{"gol", "azul"}},
		{[]string{"  ", "!!!"}, "anything", nil},
		{[]string{"fire"}, "", nil},
	}
	for _, c := range cases {
		if got := compileFor(c.words...).Match(c.text); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q in %q: %v, want %v", c.words, c.text, got, c.want)
		}
	}
}

func kwConfig(words []string, builtin *bool) *config.Config {
	c := config.Default()
	c.Transcription.Keywords = words
	c.Transcription.KeywordsBuiltin = builtin
	return c
}

func entry(id int64) activity.Entry {
	return activity.Entry{ID: id, Channel: "twr", Start: time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)}
}

// A hit reaches the sink and every subscriber, built-in phrases included; the words are read again at each transcript;
// the built-ins can be turned off; a slow subscriber loses alerts and never blocks; a panicking sink is contained.
func TestKeywordsObserve(t *testing.T) {
	var mu sync.Mutex
	cfg := kwConfig([]string{"TAM3054"}, nil)
	var got []KeywordAlert
	k := NewKeywords(func() *config.Config { mu.Lock(); defer mu.Unlock(); return cfg },
		func(id string) string { return "Tower " + id }, func(a KeywordAlert) { got = append(got, a) }, nil)
	sub, unsub := k.Subscribe(1)
	tr := func(s string) activity.Transcript {
		return activity.Transcript{Text: s, Confidence: 0.8, At: time.Now()}
	}

	k.Observe(entry(1), tr("Mayday mayday, TAM 3054 lost an engine"))
	k.Observe(entry(2), tr("cleared to land"))
	if len(got) != 1 || got[0].ID != 1 || got[0].Label != "Tower twr" || !reflect.DeepEqual(got[0].Words, []string{"mayday", "TAM3054"}) {
		t.Fatalf("sink %+v", got)
	}
	if a := <-sub; a.ID != 1 {
		t.Errorf("subscriber %+v", a)
	}

	k.Observe(entry(3), tr("mayday")) // fills the subscriber's buffer
	k.Observe(entry(4), tr("mayday")) // lost for the subscriber, still sent to the sink
	if sent, dropped := k.Stats(); sent != 3 || dropped != 1 || len(got) != 3 {
		t.Errorf("stats %d/%d, sink %d", sent, dropped, len(got))
	}
	unsub()

	mu.Lock()
	off := false
	cfg = kwConfig([]string{"azul"}, &off)
	mu.Unlock()
	k.Observe(entry(5), tr("mayday azul 1234"))
	if len(got) != 4 || !reflect.DeepEqual(got[3].Words, []string{"azul"}) {
		t.Errorf("after an edit %+v", got[len(got)-1])
	}

	k = NewKeywords(func() *config.Config { return cfg }, nil, func(KeywordAlert) { panic("sink") }, nil)
	k.Observe(entry(6), tr("azul")) // must not panic
	NewKeywords(nil, nil, nil, nil).Observe(entry(7), tr("mayday"))
}

func TestNormalize(t *testing.T) {
	for in, want := range map[string]string{"  Pan-PAN!  ": "pan pan", "Atenção, ÇÃO": "atencao cao", "TAM3054": "tam3054", "": "", "—": ""} {
		if got := Normalize(in); got != want {
			t.Errorf("Normalize(%q) = %q, want %q", in, got, want)
		}
	}
}
