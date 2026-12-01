package enhance

// Presence EQ ("clarity"): one peaking biquad.
const (
	PresenceHz     = 1800
	PresenceQ      = 0.9
	PresenceGainDB = 4
)

// NewPresenceEQ returns the voice presence boost at rate.
func NewPresenceEQ(rate float64) (*Biquad, error) {
	return NewPeaking(rate, PresenceHz, PresenceQ, PresenceGainDB)
}
