// Package freq parses and formats radio frequencies typed by people:
// "118.1", "118,100 MHz", "118100k", "118100000" and 8.33 kHz channel
// designators such as "118.005". Grammar: docs/en/configuration.md.
package freq

import (
	"errors"
	"strings"
)

// Spacing is the channel spacing a frequency was entered or displayed with.
type Spacing string

const (
	// Spacing25k is the 25 kHz channel grid (default).
	Spacing25k Spacing = "25k"
	// Spacing833k is the 8.33 kHz channel grid (frequency entered as a designator).
	Spacing833k Spacing = "8.33k"
)

// Airband limits in Hz.
const (
	AirbandMinHz int64 = 108000000
	AirbandMaxHz int64 = 137000000
)

// maxHz bounds accepted input (6 GHz) so typos like "118100000000" fail.
const maxHz int64 = 6000000000

var (
	// ErrSyntax means the text is not a frequency.
	ErrSyntax = errors.New("freq: invalid frequency syntax")
	// ErrRange means the value is zero, too large or has too many decimals.
	ErrRange = errors.New("freq: frequency out of range")
)

// Info describes how the text was interpreted.
type Info struct {
	// Designator833 is true when the text was an 8.33 kHz channel designator
	// and Hz is the real channel frequency.
	Designator833 bool
	Spacing       Spacing
}

// Parse converts frequency text to Hz. It accepts "," or "." as the decimal
// mark, optional spaces and the units Hz, k, kHz, M, MHz, G, GHz in any case.
// Without a unit, a value below 1000 is MHz, below 1 000 000 is kHz, otherwise Hz.
// A bare MHz value with exactly three decimals inside 118-137 MHz whose kHz
// part is an 8.33 designator (xx5, xx10 or xx15 within a 25 kHz block) maps to
// the real 8.33 channel frequency.
func Parse(text string) (hz int64, info Info, err error) {
	s := strings.ToLower(strings.Join(strings.Fields(text), ""))
	if s == "" {
		return 0, Info{}, ErrSyntax
	}
	// Split number and unit.
	i := 0
	for i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] == '.' || s[i] == ',') {
		i++
	}
	num, unit := s[:i], s[i:]
	intPart, fracPart, err := splitDecimal(num)
	if err != nil {
		return 0, Info{}, err
	}

	var mult int64
	unitIsMHz := false
	switch unit {
	case "hz":
		mult = 1
	case "k", "khz":
		mult = 1000
	case "m", "mhz":
		mult, unitIsMHz = 1000000, true
	case "g", "ghz":
		mult = 1000000000
	case "":
		// Magnitude decides: <1000 MHz, <1e6 kHz, else Hz.
		trimmed := strings.TrimLeft(intPart, "0")
		switch {
		case len(trimmed) <= 3:
			mult, unitIsMHz = 1000000, true
		case len(trimmed) <= 6:
			mult = 1000
		default:
			mult = 1
		}
	default:
		return 0, Info{}, ErrSyntax
	}

	hz, err = scale(intPart, fracPart, mult)
	if err != nil {
		return 0, Info{}, err
	}
	if hz <= 0 || hz > maxHz {
		return 0, Info{}, ErrRange
	}

	info = Info{Spacing: Spacing25k}
	if unitIsMHz && len(fracPart) == 3 {
		kHz := hz / 1000
		if real, ok := designatorToHz(kHz); ok {
			return real, Info{Designator833: true, Spacing: Spacing833k}, nil
		}
	}
	return hz, info, nil
}

// splitDecimal separates the integer and fractional digits of "118,1".
func splitDecimal(num string) (intPart, fracPart string, err error) {
	if num == "" {
		return "", "", ErrSyntax
	}
	seps := strings.Count(num, ".") + strings.Count(num, ",")
	if seps > 1 {
		return "", "", ErrSyntax
	}
	if seps == 0 {
		return num, "", nil
	}
	n := strings.IndexAny(num, ".,")
	intPart, fracPart = num[:n], num[n+1:]
	if intPart == "" && fracPart == "" {
		return "", "", ErrSyntax
	}
	if intPart == "" {
		intPart = "0"
	}
	return intPart, fracPart, nil
}

// scale returns (intPart.fracPart * mult) rounded to the nearest Hz using
// integer arithmetic only (no float error on 118.1 MHz).
func scale(intPart, fracPart string, mult int64) (int64, error) {
	if len(intPart) > 12 || len(fracPart) > 9 {
		return 0, ErrRange
	}
	var ip, fp int64
	for _, c := range intPart {
		ip = ip*10 + int64(c-'0')
	}
	var den int64 = 1
	for _, c := range fracPart {
		fp = fp*10 + int64(c-'0')
		den *= 10
	}
	if ip > maxHz { // also protects ip*mult from overflow for mult <= 1e9
		return 0, ErrRange
	}
	return ip*mult + (fp*mult+den/2)/den, nil
}

// InAirband reports whether hz lies inside the 108-137 MHz aeronautical band.
func InAirband(hz int64) bool { return hz >= AirbandMinHz && hz <= AirbandMaxHz }

func (s Spacing) String() string { return string(s) }
