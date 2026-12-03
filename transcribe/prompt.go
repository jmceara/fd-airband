package transcribe

import (
	"strings"
	"unicode"
)

// maxPromptChars keeps the prompt under ~200 Whisper tokens (English text runs about 4 characters a token; ICAO
// words and callsigns are shorter, so the bound is conservative).
const maxPromptChars = 600

// vocabulary is the radiotelephony a prompt starts with, per language (ICAO Annex 10 Vol II, Doc 4444 and the
// phonetic alphabet): words Whisper should prefer when the audio is unclear.
var vocabulary = map[string]string{
	"en": "Air traffic control radio. Tower, ground, approach, departure, center. Runway, taxi, hold short, line up and wait, cleared to land, cleared for takeoff, climb, descend, maintain, flight level, heading, squawk, roger, wilco, affirm, negative. Alfa Bravo Charlie Delta Echo Foxtrot Golf Hotel India Juliett Kilo Lima Mike November Oscar Papa Quebec Romeo Sierra Tango Uniform Victor Whiskey X-ray Yankee Zulu. One two tree four fife six seven eight niner zero.",
	"pt": "Rádio do controle de tráfego aéreo. Torre, solo, controle, aproximação, centro. Pista, táxi, livre pouso, livre decolagem, mantenha, nível de voo, proa, suba, desça, transponder, ciente, afirmo, negativo, prossiga, chame. Alfa Bravo Charlie Delta Echo Foxtrot Golf Hotel India Juliett Kilo Lima Mike November Oscar Papa Quebec Romeo Sierra Tango Uniform Victor Whiskey X-ray Yankee Zulu. Uno dois três quatro cinco meia sete oito nove zero.",
}

// Prompt builds the initial prompt of a clip: the channel's name, the
// radiotelephony vocabulary of the language ("auto" and unknown languages use
// English, the ICAO language) and the callsigns of the aircraft that were near
// (most likely first), cut to stay under ~200 tokens. Callsigns go first after
// the label because the end of a long vocabulary would cut them otherwise.
func Prompt(label, language string, callsigns []string) string {
	voc, ok := vocabulary[strings.ToLower(language)]
	if !ok {
		voc = vocabulary["en"]
	}
	var b strings.Builder
	if l := clean(label); l != "" {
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
	rest := maxPromptChars - b.Len()
	if rest > 0 {
		if len(voc) > rest {
			voc = voc[:rest]
			if i := strings.LastIndexAny(voc, " ."); i > 0 {
				voc = voc[:i]
			}
		}
		b.WriteString(voc)
	}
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
