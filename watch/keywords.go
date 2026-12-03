package watch

import (
	"strings"
	"sync"
	"time"
	"unicode"

	"git.jonis.com.br/jmaurin/fd-airband/activity"
	"git.jonis.com.br/jmaurin/fd-airband/config"
)

// BuiltinKeywords are the emergency phrases of ICAO radiotelephony (Annex 10, Vol. II, 5.3.2): the distress
// and the urgency signals, which a transcript may carry once or three times.
var BuiltinKeywords = []string{"mayday", "pan pan"}

// KeywordAlert is a transcript that contains one or more of the operator's words.
type KeywordAlert struct {
	ID         int64     `json:"id"` // the activity row
	Channel    string    `json:"channel"`
	Label      string    `json:"label"`
	Words      []string  `json:"words"` // the words as the operator wrote them (the built-ins in lower case)
	Text       string    `json:"text"`
	Confidence float64   `json:"confidence"`
	Start      time.Time `json:"start"` // when the transmission began
	At         time.Time `json:"at"`    // when the transcript was made
}

// KeywordSink receives the alerts (MQTT, webhook, … in the host). It runs on the transcription goroutine and
// should return quickly; a panic is recovered.
type KeywordSink func(KeywordAlert)

// Keywords matches every new transcript against the configured words and publishes the hits: to the sink and to
// the subscribers (the events socket of the UI). The configuration is read at each transcript, so an edit of
// the words takes effect on the next one.
type Keywords struct {
	cfg   func() *config.Config
	label func(channel string) string
	sink  KeywordSink
	logf  func(format string, args ...any)

	mu       sync.Mutex
	subs     map[int]chan KeywordAlert
	next     int
	compiled compiled
	sent     uint64
	dropped  uint64
}

// NewKeywords returns a matcher reading its words from cfg; label names a channel (nil = its id); sink may be nil.
func NewKeywords(cfg func() *config.Config, label func(string) string, sink KeywordSink, logf func(string, ...any)) *Keywords {
	if label == nil {
		label = func(id string) string { return id }
	}
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &Keywords{cfg: cfg, label: label, sink: sink, logf: logf, subs: map[int]chan KeywordAlert{}}
}

// Subscribe returns a channel of alerts with room for n of them and a function that ends the subscription. A
// subscriber that falls behind loses alerts (counted), it never slows the transcription.
func (k *Keywords) Subscribe(n int) (<-chan KeywordAlert, func()) {
	ch := make(chan KeywordAlert, max(n, 1))
	k.mu.Lock()
	id := k.next
	k.next++
	k.subs[id] = ch
	k.mu.Unlock()
	return ch, func() {
		k.mu.Lock()
		delete(k.subs, id)
		k.mu.Unlock()
	}
}

// Stats are the alerts raised and the copies a slow subscriber lost.
func (k *Keywords) Stats() (sent, dropped uint64) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.sent, k.dropped
}

// Observe is the transcription service's hook: it matches the transcript of row e and publishes the hit, if any.
func (k *Keywords) Observe(e activity.Entry, t activity.Transcript) {
	var c *config.Config
	if k.cfg != nil {
		c = k.cfg()
	}
	if c == nil {
		return
	}
	words := k.matcher(c.Transcription).Match(t.Text)
	if len(words) == 0 {
		return
	}
	a := KeywordAlert{ID: e.ID, Channel: e.Channel, Label: k.label(e.Channel), Words: words, Text: t.Text,
		Confidence: t.Confidence, Start: e.Start, At: t.At}
	k.mu.Lock()
	k.sent++
	for _, ch := range k.subs {
		select {
		case ch <- a:
		default:
			k.dropped++
		}
	}
	k.mu.Unlock()
	k.deliver(a)
}

func (k *Keywords) deliver(a KeywordAlert) {
	if k.sink == nil {
		return
	}
	defer func() {
		if p := recover(); p != nil {
			k.logf("airband: keyword alert for %d: %v", a.ID, p)
		}
	}()
	k.sink(a)
}

// matcher returns the compiled words of t, rebuilt only when they changed.
func (k *Keywords) matcher(t config.Transcription) compiled {
	words := t.Keywords
	if t.BuiltinKeywordsOn() {
		words = append(append([]string(nil), BuiltinKeywords...), words...)
	}
	key := strings.Join(words, "\x00")
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.compiled.key != key || k.compiled.terms == nil {
		k.compiled = compileKeywords(words, key)
	}
	return k.compiled
}

type term struct {
	word    string // as written
	pattern string // normalised, spaces around: " pan pan "
	alt     string // letters and digits split apart ("tam3054" -> " tam 3054 "), "" when the same
}

type compiled struct {
	key   string
	terms []term
}

func compileKeywords(words []string, key string) compiled {
	c := compiled{key: key, terms: []term{}}
	seen := map[string]bool{}
	for _, w := range words {
		n := Normalize(w)
		if n == "" || seen[n] {
			continue
		}
		seen[n] = true
		t := term{word: strings.TrimSpace(w), pattern: " " + n + " "}
		if s := splitDigits(n); s != n {
			t.alt = " " + s + " "
		}
		c.terms = append(c.terms, t)
	}
	return c
}

// Match returns the words found in text, in the order they were configured. A word matches whole words only
// ("pan" does not match "panel"); punctuation, case and accents do not matter ("PAN-PAN" matches "pan pan");
// a callsign matches written together or apart ("TAM3054", "TAM 3054").
func (c compiled) Match(text string) []string {
	n := Normalize(text)
	if n == "" {
		return nil
	}
	hay := " " + n + " "
	split := " " + splitDigits(n) + " "
	var out []string
	for _, t := range c.terms {
		if strings.Contains(hay, t.pattern) || strings.Contains(split, t.pattern) ||
			(t.alt != "" && (strings.Contains(hay, t.alt) || strings.Contains(split, t.alt))) {
			out = append(out, t.word)
		}
	}
	return out
}

// Normalize lower-cases s, removes the accents of Latin letters, turns every other character that is not a
// letter or a digit into a space and collapses the spaces.
func Normalize(s string) string {
	var b strings.Builder
	space := true
	for _, r := range strings.ToLower(s) {
		if f, ok := fold[r]; ok {
			r = f
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			space = false
		} else if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	return strings.TrimSpace(b.String())
}

// splitDigits puts a space between a letter and a digit that touch ("tam3054" -> "tam 3054").
func splitDigits(s string) string {
	var b strings.Builder
	var prev rune
	for _, r := range s {
		if prev != 0 && prev != ' ' && r != ' ' && unicode.IsDigit(prev) != unicode.IsDigit(r) {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
		prev = r
	}
	return b.String()
}

var fold = func() map[rune]rune {
	m := map[rune]rune{}
	for to, from := range map[rune]string{'a': "àáâãäå", 'e': "èéêë", 'i': "ìíîï", 'o': "òóôõö", 'u': "ùúûü", 'c': "ç", 'n': "ñ"} {
		for _, r := range from {
			m[r] = to
		}
	}
	return m
}()
