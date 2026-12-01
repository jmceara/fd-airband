//go:build darwin && arm64

package opus

// Apple arm64 passes variadic arguments on the stack: opus_encoder_ctl is
// not called there (libopus keeps its default bitrate).
const ctlSafe = false
