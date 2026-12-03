//go:build linux

package transcribe

import "os"

// SystemCPU returns a sampler of the whole machine's busy fraction since its previous call (from /proc/stat).
func SystemCPU() func() (float64, bool) {
	c := &cpuSampler{read: func() (uint64, uint64, bool) {
		b, err := os.ReadFile("/proc/stat")
		if err != nil {
			return 0, 0, false
		}
		return parseProcStat(string(b))
	}}
	return c.sample
}
