// Package airband is the root of the FD Airband receiver: a native Go
// multichannel voice-radio receiver built on github.com/jmceara/fd-sdr. It is embedded in
// the host and also ships as a standalone binary. CGO_ENABLED=0 always.
//
// Sub-packages: freq (frequency parsing/formatting), config (airband.json),
// demod (demodulators and the per-channel voice chain), enhance (audio
// filters and voice enhancements), squelch (squelch and noise floor), planner (windows, dongles, scan),
// engine (the running receiver; frequency-error measurement is fd-sdr/calib),
// audio (IMA-ADPCM, WAV), output (routing to the configured outputs, file recordings, retention, IQ snippets),
// activity (SQLite transmission log), counters (Activity counters kept forever), watch (emergency watch and the aircraft-nearby correlation),
// discover (active-frequency discovery), vad (voice-activity detection), rfhealth (noise-floor trend).
package airband
