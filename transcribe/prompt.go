package transcribe

import (
	"strings"
	"unicode"
)

// maxPromptChars keeps the prompt under ~200 Whisper tokens (English text runs about 4 characters a token; ICAO
// words and callsigns are shorter, so the bound is conservative).
const maxPromptChars = 600

// phonetic is the radiotelephony alphabet (ICAO Annex 10 Vol II; Portuguese manuals spell the R word "Romeu").
const phonetic = "Alfa, Bravo, Charlie, Delta, Echo, Foxtrot, Golf, Hotel, India, Juliett, Kilo, Lima, Mike, November, Oscar, Papa, Quebec, Romeu, Sierra, Tango, Uniform, Victor, Whiskey, X-ray, Yankee, Zulu"

// header opens the prompt per language; it is not editable.
var header = map[string]string{
	"en": "Air traffic control radio.",
	"pt": "Rádio do controle de tráfego aéreo.",
}

// defaultTerms is the radiotelephony a prompt carries when the operator did not write a list of his own, per
// language, most useful first (the end is what a long prompt loses): the words Whisper should prefer when the
// audio is unclear. Brazilian Portuguese follows the official phraseology manual: 1 is "uno" and 6 is "meia".
var defaultTerms = map[string][]string{
	"en": splitTerms("Tower, ground, approach, departure, center, runway, taxi, hold short, line up and wait, cleared to land, cleared for takeoff, climb, descend, maintain, flight level, heading, squawk, roger, wilco, affirm, negative, one, two, tree, four, fife, six, seven, eight, niner, zero, " + phonetic),
	"pt": splitTerms("Torre, solo, controle, aproximação, centro, Gol, Azul, TAM, pista, táxi, livre pouso, livre decolagem, mantenha, nível de voo, proa, suba, desça, transponder, ciente, afirmo, negativo, prossiga, chame, uno, dois, três, quatro, cinco, meia, sete, oito, nove, zero, " + phonetic),
}

// splitTerms splits a comma list into trimmed terms.
func splitTerms(s string) []string {
	var out []string
	for _, w := range strings.Split(s, ",") {
		if w = strings.TrimSpace(w); w != "" {
			out = append(out, w)
		}
	}
	return out
}

func langKey(language string) string {
	l := strings.ToLower(language)
	if _, ok := defaultTerms[l]; ok {
		return l
	}
	return "en" // "auto" and unknown languages use English, the ICAO language
}

// DefaultVocabulary returns the built-in terms a prompt carries for the language (a copy).
func DefaultVocabulary(language string) []string {
	return append([]string(nil), defaultTerms[langKey(language)]...)
}

// Prompt builds the initial prompt of a clip with the built-in vocabulary of the language.
func Prompt(label, language string, callsigns []string) string {
	return PromptWith(label, language, callsigns, nil)
}

// PromptWith builds the initial prompt of a clip: the channel's name, the callsigns of the aircraft that were
// near (most likely first), the language's header and the vocabulary (the operator's terms, or the built-in
// ones when there are none), cut to stay under ~200 tokens. Callsigns go first after the label because the end
// of a long vocabulary would cut them otherwise; the vocabulary is cut at a whole term.
func PromptWith(label, language string, callsigns, terms []string) string {
	key := langKey(language)
	var vocab []string
	for _, w := range terms {
		if w = clean(w); w != "" {
			vocab = append(vocab, w)
		}
	}
	if len(vocab) == 0 {
		vocab = defaultTerms[key]
	}
	var b strings.Builder
	if l := clean(label); l != "" {
		if len(l) > 60 {
			l = strings.TrimSpace(l[:60])
		}
		b.WriteString(l)
		b.WriteString(". ")
	}
	seen := map[string]bool{}
	var calls []string
	for _, c := range callsigns {
		c = strings.ToUpper(clean(c))
		if c == "" || seen[c] || len(c) > 10 {
			continue
		}
		seen[c] = true
		calls = append(calls, c)
	}
	if len(calls) > 0 {
		b.WriteString("Aircraft: ")
		for i, c := range calls {
			if b.Len()+len(c)+2 > maxPromptChars/2 {
				break
			}
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(c)
		}
		b.WriteString(". ")
	}
	b.WriteString(header[key])
	for i, w := range vocab {
		sep := ", "
		if i == 0 {
			sep = " "
		}
		if b.Len()+len(sep)+len(w) > maxPromptChars-1 {
			break
		}
		b.WriteString(sep)
		b.WriteString(w)
	}
	b.WriteString(".")
	return strings.TrimSpace(b.String())
}

// clean keeps letters, digits, spaces and a few separators of a label or callsign.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsLetter(r), unicode.IsDigit(r), r == ' ', r == '-', r == '/':
			return r
		case unicode.IsSpace(r):
			return ' '
		}
		return -1
	}, s)
	return strings.Join(strings.Fields(s), " ")
}
