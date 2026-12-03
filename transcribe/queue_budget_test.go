package transcribe

import (
	"strings"
	"testing"
	"time"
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
