//go:build !linux

package transcribe

// SystemCPU is nil where the machine's CPU is not measured: the budget then pauses on dropped blocks only.
func SystemCPU() func() (float64, bool) { return nil }
