package transcribe

import (
	"strings"
	"testing"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/config"
)

var t0 = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

// A full queue drops its oldest automatic clip (counted), never a manual one; a clip that waited longer than the
// maximum age is dropped when it comes up (counted), a manual one never; a row is queued once.
func TestQueueBoundsAndAge(t *testing.T) {
	q := NewQueue(3, time.Hour)
	q.Push(Job{ID: 1, Queued: t0})
	q.Push(Job{ID: 2, Queued: t0, Manual: true})
	q.Push(Job{ID: 3, Queued: t0})
	if pos := q.Push(Job{ID: 3, Queued: t0}); pos != 3 || q.Len() != 3 {
		t.Fatalf("duplicate: pos %d len %d", pos, q.Len())
	}
	q.Push(Job{ID: 4, Queued: t0.Add(2 * time.Hour)}) // full: 1 (oldest automatic) goes
	if full, _ := q.Dropped(); full != 1 {
		t.Fatalf("dropped full %d", full)
	}
	var got []int64
	now := t0.Add(90 * time.Minute) // 3 is older than an hour, 2 is manual, 4 is new
	for {
		j, ok := q.Pop(now)
		if !ok {
			break
		}
		got = append(got, j.ID)
	}
	if len(got) != 2 || got[0] != 2 || got[1] != 4 {
		t.Fatalf("popped %v", got)
	}
	if _, age := q.Dropped(); age != 1 {
		t.Errorf("dropped age %d", age)
	}
	// a full queue of manual jobs refuses an automatic one and makes room for a manual one
	m := NewQueue(1, 0)
	m.Push(Job{ID: 1, Manual: true})
	if m.Push(Job{ID: 2}) != 0 || m.Len() != 1 {
		t.Error("automatic job pushed out a manual one")
	}
	if m.Push(Job{ID: 3, Manual: true}) != 1 {
		t.Error("manual job not queued")
	}
	m.Requeue(Job{ID: 9, Queued: t0})
	if j, _ := m.Pop(t0); j.ID != 9 {
		t.Errorf("requeued job not at the head: %d", j.ID)
	}
}

// The budget pauses when the receiver loses a block and holds the pause; it pauses above 85 % CPU; the first
// sample only primes the drop counter. Threads = free cores − 1, at least one.
func TestBudgetPausesForReception(t *testing.T) {
	drops, load := uint64(5), 0.6
	busy := 0.2
	b := &Budget{Cores: 4, Hold: time.Minute,
		Drops: func() (uint64, float64) { return drops, load },
		CPU:   func() (float64, bool) { return busy, true }}
	if ok, _ := b.Check(t0); !ok {
		t.Fatal("first check paused (it only primes the counter)")
	}
	drops = 6
	if ok, why := b.Check(t0.Add(time.Second)); ok || why != ReasonDrops {
		t.Fatalf("drop: %v %q", ok, why)
	}
	if ok, why := b.Check(t0.Add(30 * time.Second)); ok || why != ReasonDrops {
		t.Fatalf("hold: %v %q", ok, why)
	}
	if ok, _ := b.Check(t0.Add(62 * time.Second)); !ok {
		t.Fatal("still paused after the hold")
	}
	busy = 0.9
	if ok, why := b.Check(t0.Add(63 * time.Second)); ok || why != ReasonCPU {
		t.Fatalf("cpu: %v %q", ok, why)
	}
	if n := b.Threads(); n != 2 { // 4 cores − 0.6 → 3 free → 2
		t.Errorf("threads %d", n)
	}
	load = 3.5
	if n := b.Threads(); n != 1 {
		t.Errorf("busy receiver: threads %d", n)
	}
	if n := (&Budget{Cores: 8}).Threads(); n != 7 {
		t.Errorf("no receiver load: %d", n)
	}
	b.CPU = func() (float64, bool) { return 0, false } // not measurable: only drops count
	if ok, _ := (&Budget{CPU: b.CPU}).Check(t0); !ok {
		t.Error("unmeasurable CPU paused")
	}
}

func TestPromptHasVocabularyAndCallsigns(t *testing.T) {
	p := Prompt("SBGR TWR", "pt", []string{"tam3054", "GLO1234", "tam3054", "", "AZU4567"})
	for _, want := range []string{"SBGR TWR. ", "Aircraft: TAM3054, GLO1234, AZU4567.", "Torre", "Alfa Bravo"} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lacks %q: %s", want, p)
		}
	}
	if strings.Count(p, "TAM3054") != 1 {
		t.Error("callsign repeated")
	}
	if en := Prompt("", "auto", nil); !strings.HasPrefix(en, "Air traffic control") || len(en) > maxPromptChars {
		t.Errorf("auto prompt: %q", en)
	}
	var many []string
	for i := 0; i < 200; i++ {
		many = append(many, "ABC"+strings.Repeat("1", 3)+string(rune('A'+i%26))+string(rune('A'+i/26)))
	}
	if p := Prompt("A very long channel label", "en", many); len(p) > maxPromptChars {
		t.Errorf("prompt %d chars", len(p))
	}
	if p := Prompt("Torre <script>", "xx", nil); strings.ContainsAny(p, "<>") {
		t.Errorf("label not cleaned: %q", p)
	}
}

func TestParseProcStatAndSampler(t *testing.T) {
	b, tot, ok := parseProcStat("cpu  100 0 50 800 50 0 0 0 0 0\ncpu0 1 2 3 4 5 6 7 8\n")
	if !ok || b != 150 || tot != 1000 {
		t.Fatalf("%d %d %v", b, tot, ok)
	}
	if _, _, ok := parseProcStat("intr 1 2 3"); ok {
		t.Error("bad line accepted")
	}
	vals := [][2]uint64{{100, 1000}, {190, 1100}, {190, 1100}}
	i := 0
	s := &cpuSampler{read: func() (uint64, uint64, bool) { v := vals[i]; i++; return v[0], v[1], true }}
	if _, ok := s.sample(); ok {
		t.Error("first sample measured")
	}
	if v, ok := s.sample(); !ok || v < 0.89 || v > 0.91 {
		t.Errorf("busy %v %v", v, ok)
	}
	if _, ok := s.sample(); ok {
		t.Error("no elapsed time measured")
	}
}

func TestSuggestForBoards(t *testing.T) {
	for _, c := range []struct {
		board, arch string
		cores       int
		mode, model string
	}{
		{"Raspberry Pi 3 Model B Rev 1.2", "arm64", 4, "remote", "tiny"},
		{"Raspberry Pi 4 Model B Rev 1.5", "arm64", 4, "local", "tiny"},
		{"Raspberry Pi 5 Model B Rev 1.0", "arm64", 4, "local", "base"},
		{"", "amd64", 8, "local", "small"},
		{"", "amd64", 2, "remote", "tiny"},
		{"", "arm", 4, "remote", "tiny"},
	} {
		if m, mo := suggestFor(c.board, c.cores, c.arch); m != c.mode || mo != c.model {
			t.Errorf("%q %s %d: %s %s", c.board, c.arch, c.cores, m, mo)
		}
	}
}

// The board profile: mode, automatic model and the cap of the automatic thread count.
func TestProfileForBoards(t *testing.T) {
	for _, c := range []struct {
		board, arch string
		cores       int
		want        Profile
	}{
		{"Raspberry Pi 3 Model B Plus Rev 1.3", "arm64", 4, Profile{"remote", "tiny", 1}},
		{"Raspberry Pi Zero 2 W Rev 1.0", "arm64", 4, Profile{"remote", "tiny", 1}},
		{"Raspberry Pi 4 Model B Rev 1.5", "arm64", 4, Profile{"local", "tiny", 0}},
		{"Raspberry Pi 400 Rev 1.0", "arm64", 4, Profile{"local", "tiny", 0}},
		{"Raspberry Pi 5 Model B Rev 1.0", "arm64", 4, Profile{"local", "base", 0}},
		{"", "amd64", 8, Profile{"local", "small", 0}},
		{"", "amd64", 2, Profile{"remote", "tiny", 1}},
		{"", "arm", 4, Profile{"remote", "tiny", 1}},
	} {
		if got := profileFor(c.board, c.cores, c.arch); got != c.want {
			t.Errorf("%q %s %d: %+v, want %+v", c.board, c.arch, c.cores, got, c.want)
		}
	}
}

// Detect reports the board's thread cap; the service applies it to the automatic thread count only: a configured
// count is the operator's choice.
func TestServiceCapsAutomaticThreads(t *testing.T) {
	r := newRig(t)
	r.svc.o.Detect = func(string, string, string) Found {
		return Found{Binary: "b", Model: "m", Name: "tiny", Suggest: "remote", MaxThreads: 1}
	}
	r.cfg.Transcription = config.Transcription{Mode: "local", Model: "tiny", Language: "pt"} // another language: a rebuild
	r.svc.Apply(r.cfg)
	if st := r.svc.Status(); st.Threads != 1 { // the budget alone would give 2
		t.Errorf("automatic threads on a capped board: %d", st.Threads)
	}
	r.cfg.Transcription.Threads = 3
	r.svc.Apply(r.cfg)
	if st := r.svc.Status(); st.Threads != 3 {
		t.Errorf("configured threads: %d", st.Threads)
	}
	r.svc.o.Detect = func(string, string, string) Found {
		return Found{Binary: "b", Model: "m", Name: "tiny", Suggest: "local"}
	}
	r.cfg.Transcription.Threads, r.cfg.Transcription.Language = 0, "en"
	r.svc.Apply(r.cfg)
	if st := r.svc.Status(); st.Threads != 2 {
		t.Errorf("uncapped board: %d", st.Threads)
	}
}

func TestPromptWithVocabulary(t *testing.T) {
	// the operator's groups replace the built-in ones; callsigns still come first; every group is a sentence
	p := PromptWith("SBBR TWR", "pt", []string{"GLO1234"}, []string{" Brasília,  arremetida ", "Alfa Bravo", "<b>", ""})
	if i, j := strings.Index(p, "Aircraft: GLO1234."), strings.Index(p, "Rádio do controle"); i < 0 || j < i {
		t.Errorf("callsigns not before the header: %s", p)
	}
	for _, want := range []string{"Rádio do controle de tráfego aéreo. Brasília, arremetida. Alfa Bravo. b."} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lacks %q: %s", want, p)
		}
	}
	if strings.Contains(p, "Torre") || strings.ContainsAny(p, "<>") {
		t.Errorf("built-in list used or a term not cleaned: %s", p)
	}
	// no groups of his own: the built-in ones, in the form measured on real clips (sentences, alphabet then numbers)
	want := "Rádio do controle de tráfego aéreo. Torre, solo, controle, aproximação, centro. Pista, táxi, livre pouso, livre decolagem, mantenha, nível de voo, proa, suba, desça, transponder, ciente, afirmo, negativo, prossiga, chame. Alfa Bravo Charlie Delta Echo Foxtrot Golf Hotel India Juliett Kilo Lima Mike November Oscar Papa Quebec Romeu Sierra Tango Uniform Victor Whiskey X-ray Yankee Zulu. Uno dois três quatro cinco meia sete oito nove zero."
	if d := PromptWith("", "pt", nil, nil); d != want {
		t.Errorf("built-in prompt changed: %s", d)
	}
	// a long group is cut at a word and the prompt never passes the bound
	long := []string{strings.Repeat("termo, ", 100), "Outro grupo"}
	q := PromptWith(strings.Repeat("L", 200), "pt", []string{"TAM3054"}, long)
	if len(q) > maxPromptChars || !strings.HasSuffix(q, "termo.") || strings.Contains(q, "Outro") {
		t.Errorf("%d chars: %s", len(q), q)
	}
}

func TestDefaultVocabularyIsACopyPerLanguage(t *testing.T) {
	pt, en := DefaultVocabulary("pt"), DefaultVocabulary("auto")
	if len(pt) != 4 || len(en) != 4 || !strings.HasPrefix(pt[0], "Torre") || !strings.HasPrefix(en[0], "Tower") {
		t.Fatalf("pt %v en %v", pt, en)
	}
	pt[0] = "x"
	if !strings.HasPrefix(DefaultVocabulary("pt")[0], "Torre") {
		t.Error("the built-in list can be changed from outside")
	}
	if got := len(PromptWith("", "pt", nil, nil)); got > maxPromptChars {
		t.Errorf("built-in prompt is %d chars", got)
	}
}
