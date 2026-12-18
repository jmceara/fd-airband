// Package atis turns the transcript of an automatic terminal information broadcast (ATIS) into data: the
// information letter, the observation time, the runway in use, the wind, the visibility, the QNH, the temperature
// and the dew point. A broadcast repeats all day, so the transcripts of one bulletin vote field by field and each
// field carries the share of the transcripts that agree with it: an indication, never a statement.
//
// The phrases follow ICAO Annex 10 Vol. II and Doc 4444 (English) and the Brazilian phraseology (Portuguese, with
// the spoken digits of the radiotelephony alphabet: "tree", "fife", "niner" are understood).
package atis
