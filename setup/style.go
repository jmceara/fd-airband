package setup

import (
	"io"
	"os"
)

// Style paints console text. Colours are used only when w is a terminal, the
// terminal understands them and NO_COLOR is unset; otherwise every method
// returns its text unchanged, so logs and pipes stay clean.
type Style struct{ on bool }

// NewStyle returns the style for w.
func NewStyle(w io.Writer) Style {
	f, ok := w.(*os.File)
	if !ok || os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" || !IsTerminal(f) {
		return Style{}
	}
	return Style{on: enableColors(f)}
}

func (s Style) paint(code, text string) string {
	if !s.on {
		return text
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

// Bold is bright text for headings.
func (s Style) Bold(t string) string { return s.paint("1", t) }

// Dim is for secondary text.
func (s Style) Dim(t string) string { return s.paint("2", t) }

// Green marks success.
func (s Style) Green(t string) string { return s.paint("32", t) }

// Yellow marks a warning.
func (s Style) Yellow(t string) string { return s.paint("33", t) }

// Red marks a problem.
func (s Style) Red(t string) string { return s.paint("1;31", t) }

// Cyan marks something to type or open.
func (s Style) Cyan(t string) string { return s.paint("1;36", t) }
