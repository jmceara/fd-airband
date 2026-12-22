# Configuration (`airband.json`)

[← README](../../README.md) · *[Português](../pt/configuracao.md)*

Schema `version` 1, package `config`. The [HTTP API](api.md) reads and writes the same document.

## File, location and lifecycle

The standalone binary uses `-config <path>` (env `AIRBAND_CONFIG`, default `airband.json` in the working
directory). `-data <dir>` (env `AIRBAND_DATA`, default: the folder of the config) holds `activity.db` and
resolves relative recording folders. `-listen` overrides `web.listen`. A host application passes the same
paths through `app.Options` ([embedding](embedding.md)).

- A missing file is created with the defaults on first start (empty but valid: no devices, no channels,
  web on `0.0.0.0:8090` (every IPv4 address), login on).
- **Decoding is strict**: an unknown key is an error (a typo does not vanish silently), as is trailing data
  after the JSON document. Unset fields with a default are filled in; every list is written as `[]`, never
  `null`. `advanced` keys are never written when automatic.
- **Atomic save**: temp file in the same directory (mode `0600`: the file holds the Icecast password and the
  admin hash), fsync, rename over the target. A reader never sees a truncated file.
- **Hot reload**: the receiver watches the file's directory (not the file, so an atomic save does not blind
  it), waits 200 ms after the last event and applies the new content to the engine, outputs, mixers and live
  hub without restarting. A file that fails to load or validate is logged and the previous configuration
  stays in force. Changes made through the API are saved the same way and are not applied twice.
- **Migration**: a document without `version` is read as version 1; an older version is migrated step by
  step (none exists yet); a file written by a **newer** build is refused (`ErrFutureVersion`).
- **Validation** lists every problem at once, each with its JSON path (`outputs[1].sources[0]`). Ids
  (devices, channels, mixers, outputs) match `^[a-z0-9][a-z0-9_-]{0,31}$` and are unique within their list.

## Top level

| Field | Type | Default | Description |
|---|---|---|---|
| `version` | int | `1` | Schema version; must be `1`. |
| `audio` | object | see below | Global audio settings. |
| `devices` | array | `[]` | Receivers (local dongles and remote sources). |
| `channels` | array | `[]` | Frequencies to listen on. |
| `scan` | object | see below | Timing of the automatic scan. |
| `mixers` | array | `[]` | Server-side mixers of several channels. |
| `outputs` | array | `[]` | Where audio goes (recordings, Icecast, soundcard, UDP, pipe). |
| `transcription` | object | off | Speech-to-text with Whisper (whisper.cpp), on this machine or on a server (see below). |
| `watch` | object | see below | The automatic watches: emergency alerts, aircraft nearby, IQ snippets. |
| `display` | object | absent = automatic | How the web interface draws the spectrum and the waterfall (see below). |
| `station` | object | absent | Where the antenna is, `{"lat","lon","radius_km"?}` in decimal degrees (`lat` `-90..90`, `lon` `-180..180`, `radius_km` `0..300`, 0 or absent = 50 km): the centre of the nearby-airport suggestions. Absent = the host application's station position, when it gives one. Written by "Use this position" in the suggestions panel. |
| `listen_page` | object | absent = automatic | Layout of the Listen page, read only by the web interface: `columns` (`0` = 3, 2 or 1 by the page width; `2` or `3` fixes the number on wide screens) and `phone` (`"cards"`, the default, or `"list"`: a compact list with a bottom sheet). Written by Settings > Listen page. |
| `serve` | object | off | Publishes a dongle's IQ over rtl_tcp/SpyServer, read-only; see below. |
| `web` | object | see below | Standalone web server and login (ignored when embedded). |

## `audio`

| Field | Type | Default | Validation | Description |
|---|---|---|---|---|
| `rate_hz` | int | `8000` | `8000` or `16000` | Sample rate of the demodulated audio. |
| `stream_codec` | string | `"adpcm"` | `adpcm` or `pcm16` | Codec of the live-listening WebSocket frames (IMA-ADPCM is about 4:1). |

## `devices[]`

| Field | Type | Default | Validation | Description |
|---|---|---|---|---|
| `id` | string | - | id pattern, unique | Name used in the UI and in `ws/spectrum?device=`. |
| `driver` | string | - | `rtlsdr`, `airspy`, `soapy`, `rtltcp`, `spyserver`, `sdrpp`, `iqfile` | Source driver (see the drivers page of fd-sdr). `sdrpp` is an SDR++ server (`sdrpp --server`): its sample rate and gain are chosen on the server, so `sample_rate` and a fixed `gain` do not apply. |
| `serial` | string | `""` | - | Selects one unit among several of the same driver. |
| `url` | string | `""` | **required** for `rtltcp`, `spyserver`, `sdrpp`, `iqfile`; a remote address must parse and its scheme must match `driver` | Remote receiver: `rtl_tcp://host[:1234]`, `spyserver://host[:5555]`, `sdrpp://host[:5259]`, or for `soapy` a SoapyRemote server `soapy://remote=host[:55132][,remote:driver=…]` (a local SoapySDR unit keeps its `soapy:driver=…` id here instead). The scheme may be left out (`host:port`). A `user:password@` or a `password=` argument is accepted and never shown in logs or errors. The IQ file path for `iqfile`. A SpyServer streams the lightest decimation stage that covers `sample_rate` (2.048 MS/s when `0`). |
| `enabled` | bool | `false` | - | A disabled device is configured but never opened. |
| `sample_rate` | int | `0` | `>= 0` | Hz; `0` lets the planner choose. |
| `gain` | string | `"auto"` | `auto` or a number of dB as text (`"38.6"`) | Tuner gain. |
| `ppm` | int | `0` | `-1000..1000` | Frequency correction. "Calibrate on a known carrier" (`POST calibrate/ppm` with `apply`) writes it. |
| `bias_tee` | bool | `false` | - | Antenna feed, honoured only by drivers whose capabilities allow it (the Devices screen follows `caps`). |
| `iq_correction` | bool | absent = `true` | `true` is rejected for `airspy` | "Correct IQ": removes the DC offset (the line at the centre of the spectrum) and the I/Q gain/phase mismatch before the channelizer and the spectrum. Only `false` is written; hot (no reopen). Airspy corrects in its own driver, so the key never applies to it (the Devices screen hides the switch); for an IQ file it is the operator's choice. |
| `smart_gain` | bool | absent = `true` | - | "Smart gain" (Advanced): with `gain` `auto`, the receiver steps the tuner's gain table itself instead of the tuner's AGC — one step down when more than 0.1 % of the 8-bit samples clip, one step up when the quietest block's power is under the converter's quantisation noise + 10 dB (about -40 dBFS) and nothing clips; a step up that raises that floor by 80 % of the step or more is undone (the noise is the antenna's, more gain only costs headroom) and no step up is tried for 15 minutes. At most one step per 10 s of stream, and no step up for 2 minutes after a step down. Every step is handed to the squelches, which move their noise floor with it, so a step never opens a channel. A step up waits for the squelches to close, at most 30 s; a step down for clipping does not wait. Starts at the gain this dongle last held for 2 minutes since the receiver started (after the switch, the `gain` or a reconnect), with no step up for 2 minutes, else at the table entry nearest 25 dB (from below: a step up is judged by the ceiling, a gain too high clips until the first step down). Any other configuration change keeps the controller and what it learned. The start and every step are logged (`device rtl-0 gain 28.0 -> 25.4 dB (clip, clip 0.120 %, floor -38.2 dBFS)`). Applies to 8-bit receivers with a gain table (RTL-SDR, rtl_tcp); a fixed `gain` is never touched. Only `false` is written; hot. |
| `ppm_tracking` | bool | absent = `true` | - | "Follow frequency drift" (Advanced): every strong transmission (SNR ≥ 15 dB, at least 1 s of carrier) gives a measurement of the carrier's offset from its channel; the measurements are filtered with a 2 h time constant and the estimate follows them at most 2 ppm a day. When it reaches ±1 ppm the correction in force moves by whole ppm (at most ±20 ppm away from `ppm`). The file is never written: `ppm` stays what the operator or a calibration set, and a new `ppm` starts the tracking over. Drivers without a frequency correction ignore it. Only `false` is written; hot. |

## `channels[]`

| Field | Type | Default | Validation | Description |
|---|---|---|---|---|
| `id` | string | - | id pattern, unique | Channel id; the name used in `outputs[].sources`, `mixers[].inputs[].ch`, `ws/audio`. |
| `label` | string | `""` | - | Display name. |
| `freq_hz` | int | - | `1..6000000000` | Frequency in Hz. |
| `spacing` | string | `""` (= `25k`) | `""`, `25k`, `12.5k`, `8.33k`, `50k` | Channel spacing. |
| `mode` | string | `"am"` | `am` or `nfm` | Demodulator. |
| `atis` | string | absent | four upper-case letters/digits (ICAO) | Marks the channel as this airport's ATIS broadcast: its transcripts are parsed (information letter, time, runway, wind, visibility, QNH, temperature, dew point) and the latest five of one bulletin vote field by field. Read with `GET atis`. Needs the transcription on. |
| `skip_repeats` | bool | `false` | not with an emergency watch channel | Drops the recording of an automatic bulletin (ATIS, VOLMET) that repeats an earlier one word for word, recognised by an audio fingerprint (voice bands per 125 ms frame; the latest 8 bulletins of the channel, 6 s or longer). The repeat stays in the Activity log with `repeat_of` pointing at the original and counts in the file output's `repeats`. A bulletin with a changed word (a new information letter) is kept. |
| `priority` | bool | `false` | - | Visited first by the scan and heard over the others in a mixer (ducking). |
| `enabled` | bool | `false` | - | A disabled channel is kept but not received. |
| `squelch.mode` | string | `"auto"` | `auto`, `snr`, `level`, `off` | Squelch strategy. |
| `squelch.level_db` | number | absent | - | Threshold of the `level` and `snr` modes. |
| `advanced` | object | absent | - | Overrides of the automatic voice chain. Absent = everything automatic; every key is optional. |
| `watch` | bool | absent = by frequency | - | Emergency watch channel: with `watch.emergency` on, an opening raises a high-priority event (and the host application's alert) and is always recorded. Absent = `true` on 121.500 and 243.000 MHz, `false` elsewhere; written only when it differs. |
| `area` | object | absent | `lat` `-90..90`, `lon` `-180..180`, `radius_km` `0..500` | Where the channel's traffic is (the airport of a tower or approach), `{"lat","lon","radius_km"?}` in decimal degrees: the aircraft within `radius_km` (0 or absent = `watch.radius_km`) are stored with each transmission. Absent = the host's station position, when it gives one. |
| `vad` | bool | absent = `watch.vad` | - | Voice-activity detection for this channel: `true` keeps only openings that carried a voice, `false` keeps every opening (see `watch.vad`). Ignored on an emergency watch channel. |
| `vad_min_voice_ms` | int | absent = `watch.vad_min_voice_ms` | `0..60000` | Least audio, in milliseconds, an opening of this channel must have to count as a voice while its VAD is on (0 = no minimum). |
| `vad_short_open_ms` | int | absent = `1500` | `0..60000` | Audio length under which an opening is "short" and, with `vad` on, must show a stronger syllable rhythm to count as a voice (at least 20 % of its frames jumping, against 8 % for a longer one). Real short calls ("confirm", "stand by") run 0.3-1.2 s and jump in 35-70 % of their frames; the noise that ends an exchange in 7-26 %. 0 = no stronger rule. Per channel override: `vad_short_open_ms`. Hot. Only a value other than 1500 is written. |
| `diversity` | bool | absent = `false` | - | Diversity reception: when a dongle is left over after every window has one, it receives this channel's window too (another antenna) for the diversity channels only; every 20 ms the branch with the best SNR is heard (2 dB hysteresis, 5 ms crossfade). The branches are aligned by capture time and a short envelope correlation. One audio stream, one IQ stream and one event sequence per channel. Without a spare dongle it has no effect. Only `true` is written; hot (re-plans). |

`advanced` keys: `bandwidth_hz` (int, `0..100000`, `0` = automatic), `sync_am` (bool), `notch` (`auto`, `off`,
`on`), `nr` (`off`, `light`, `medium`, `strong`), `nb` (bool, noise blanker), `limiter` (bool), `eq`
(bool, presence EQ). Left out, each stage is chosen automatically.

## `scan`

How a dongle that cannot cover every channel at once hops between windows.

| Field | Type | Default | Validation | Description |
|---|---|---|---|---|
| `dwell_ms` | int | `120` | `20..10000` | Time spent on a window per visit. |
| `probe_ms` | int | `0` | `0` or `10..10000` | Probe phase: with a value, a window whose channels are measuring and show no carrier (squelch closed, SNR under 6 dB) is left after this long instead of the whole `dwell_ms`. A window with a carrier or an open squelch keeps the whole dwell and the hold. `0` = off. The dongle's retune alone costs about 95-100 ms (R820T), so values under that only help once the window is measured. |
| `activity_order` | bool | `false` | - | Visits the busier windows more often: the next non-priority window is the one with the largest (1 + recent holds, decaying with a 10 min time constant, capped at 8) x time since its last visit. A quiet plan behaves as round-robin; `priority_revisit_ms`, the hold and `max_hold_s` are unchanged. `GET plan` reports `revisit` (`activity` or `round-robin`). |
| `max_hold_s` | int | `30` | `0..600` | Longest hold on a non-priority window while a transmission is open; when the scan moves on, the transmission is closed and flagged `cut`, and counted like any other close (a transmission, or no voice when voice detection heard none); the log names the channel and the verdict. |
| `priority_revisit_ms` | int | `1000` | `100..60000` | Priority windows are visited at least this often. |

## `mixers[]`

A mixer sums channels into one stereo source, routable to outputs as `mix:<id>` and heard live as its mono
downmix.

| Field | Type | Default | Validation | Description |
|---|---|---|---|---|
| `id` | string | - | id pattern, unique | Mixer id. |
| `label` | string | `""` | - | Display name. |
| `duck_db` | number | absent (= `12`) | `0..60` | How far the other inputs are lowered while a priority channel among the inputs is heard; `0` = no ducking. |
| `inputs[].ch` | string | - | an existing channel id | Input channel. |
| `inputs[].gain_db` | number | `0` | `-60..30` | Gain. |
| `inputs[].pan` | number | `0` | `-1..1` | Stereo position (-1 left, 1 right). |
| `inputs` | array | - | at least one | A mixer without inputs is invalid. |

## `outputs[]`

| Field | Type | Default | Validation | Description |
|---|---|---|---|---|
| `id` | string | - | id pattern, unique | Output id. |
| `label` | string | `""` | at most 80 characters | Title shown on the output's card in the UI; empty = the id. |
| `type` | string | - | `file`, `icecast`, `soundcard`, `udp`, `pipe` | Selects which sub-object below is used (exactly that one). |
| `enabled` | bool | `false` | - | A disabled output shows `disabled` and receives nothing. |
| `sources` | array of string | `[]` | each an existing channel id or `mix:<existing mixer id>` | What the output receives; an output routes only what it lists. |
| `file` / `icecast` / `soundcard` / `udp` / `pipe` | object | absent | the one matching `type` is required | Type-specific settings. |

**What a continuous output plays.** `icecast`, `soundcard`, `udp` and `pipe` send **one channel at a
time**: the first one that opens keeps the air until its transmission ends; nothing is queued, so a
channel still talking then takes over from that moment. A channel with `priority` interrupts one
without it. To hear channels together, route a mixer (`mix:<id>`), which is always summed in. `file`
outputs record every channel separately.

**`file`**: records audio.

| Field | Type | Default | Validation | Description |
|---|---|---|---|---|
| `dir` | string | - | required | Recordings directory; relative = inside the data directory. Files are grouped in one subdirectory per day (`<dir>/<yyyy-mm-dd>/`) and named after the source and the UTC start time. |
| `per_transmission` | bool | `false` | - | `true` = one WAV per transmission; `false` = continuous hourly files. |
| `format` | string | `""` (= `wav`) | `wav`, `opus`, `mp3` | `wav` = PCM16; `opus` = Ogg Opus (`.ogg`) encoded in process by libopus loaded at run time (without libopus the output fails to start with "libopus not found"); `mp3` = an external `ffmpeg` per file (fails to start without it). Opus needs an audio rate of 8 or 16 kHz (`audio.rate_hz`). Stereo (mixer) sources are recorded as their mono downmix. |
| `max_age_days` | int | `0` | `>= 0` | Retention by age; `0` = unlimited. |
| `max_gb` | number | `0` | `>= 0` | Retention by size; `0` = unlimited. Age is applied first (by modification time), then the oldest files go until the rest fit. A file still being written is never deleted, also when several outputs share a directory (each applies its own limits to all of it). |
| `min_free_gb` | number | `0` (= `1`) | `>= 0` | Disk guard: while the disk holding `dir` has less free space than this, new recordings are skipped (`disk_low` and `skipped` in the status, one log line on each change); recording resumes by itself. Free space is read at most every 5 s. |

**`icecast`**: streams to an Icecast mount with the built-in source client (HTTP `PUT` with Basic auth; the password never appears in a command line). Reconnects with the router's back-off.

| Field | Type | Default | Validation | Description |
|---|---|---|---|---|
| `url` | string | - | required; `http(s)://host:port/mount` (a host and a mount) | Mount point. |
| `user` | string | `""` (= `source`) | - | Source user. |
| `password` | string (**secret**) | `""` | - | Source password. Stored in the file, write-only in the API (`secrets_set`), masked in logs. |
| `bitrate_kbps` | int | `0` | - | Bitrate. Opus: `0` = libopus's own choice for voice; MP3: `0` = 32. |
| `format` | string | `""` (= `opus`) | `opus`, `mp3` | `opus` = Ogg Opus encoded in process (libopus, `audio/ogg`); `mp3` = MP3 by an external `ffmpeg` whose output goes through the same connection (`audio/mpeg`). |

`send_tags` (bool, default `false`) sends the label of the channel that starts transmitting as the stream title: for MP3 through the server's `/admin/metadata` URL; for Opus by chaining a new Ogg stream, which some browser players do not follow.

**`soundcard`**: `device` (string, default empty = the system default; `default` is the same). Plays through
`aplay` on Linux, `ffplay` on macOS and the Windows wave-out API.

**`udp`**: `addr` (string, required, `host:port`). Sends raw PCM16 datagrams, only while a source is heard.

**`pipe`**: `command` (string, required). Run through the shell; PCM16 is written to its stdin, with the
environment `AIRBAND_RATE`, `AIRBAND_CHANNELS` and `AIRBAND_FORMAT=s16le`.

## `watch`

Every switch has a default and the empty block is that default. The UI shows them in Settings → Alerts in
Advanced mode.

| Field | Type | Default | Validation | Description |
|---|---|---|---|---|
| `emergency` | bool | absent = `true` | - | Emergency watch: an opening on a watch channel (`channels[].watch`) gets the Emergency badge, a `{"t":"emg"}` event and the host application's alert (MQTT, webhook…), and is **recorded even when no output records the channel**: one WAV per transmission in `<data>/emergency/<date>/`, kept 30 days and at most 1 GB, with the free-space floor of a file output (1 GB). A watch channel already recorded by an enabled `file` output is not recorded twice. Only `false` is written; hot. |
| `aircraft` | bool | absent = `true` | - | "Aircraft nearby": when the host application supplies aircraft positions (ADS-B), each transmission stores the aircraft within the channel's radius at the moment it opened (positions at most 60 s old), lowest first then nearest, at most 10, and the Activity tab shows and filters by them. **An indication of who may have spoken, never a claim.** Without an aircraft source (the standalone receiver) it does nothing. Only `false` is written; hot. |
| `radius_km` | number | absent = `50` | `0..500` | Default radius around a channel's `area` (or the station). |
| `iq_snippet` | bool | absent = `false` | - | Keeps the channel's IQ from 2 s before to 2 s after every opening in `<data>/iq-snippets/<date>/` (`.cs16` + sidecar, see the API), for debugging. Memory: about 128 KB per channel (a 2 s ring at 16 kS/s, at most 64 channels) and at most 4 snippets in flight; an opening while all four are busy is skipped and counted. Disk: the oldest go first above `iq_snippet_max_mb` or after 7 days; nothing is written while the disk has less than 1 GB free. Only `true` is written; hot. |
| `iq_snippet_max_mb` | int | absent = `512` | `0..100000` | Disk budget of the IQ snippets. |
| `discovery` | bool | absent = `true` | - | Active-frequency discovery: inside the windows the dongles already receive, carriers that come and go on frequencies no channel has are counted per day and suggested in the Channels tab and by `GET discovery` ("118.875 MHz heard 12× today"). What is heard is snapped to the nearest 25 kHz channel of the aeronautical band (118.000–136.975 MHz), so the neighbouring bins of one strong carrier merge into one entry and nothing outside the band (or off the grid, like 119.5333) is ever suggested. It reads the channelizer's FFT, which exists anyway, at most 10 times a second per dongle (about 8 µs per look on a desktop core at 2.048 MS/s): no extra FFT and no spectrum lease. Not suggested: frequencies within 10 kHz of a channel, carriers heard fewer than `discovery_min_hits` times today, continuous signals (runs of 2 minutes or more on average: a birdie, a broadcast), and the ±10 kHz around the centre of the window. A carrier seen by two dongles (diversity) counts once. Kept in memory only (a restart starts over). Only `false` is written; hot. |
| `discovery_min_hits` | int | absent = `3` | `0..10000` | Transmissions a day that make a suggestion. |
| `vad` | bool | absent = `false` | - | Voice-activity detection, the default of every channel (`channels[].vad` overrides it): an opening without a voice — an empty carrier, a burst of noise, a steady tone — is neither recorded nor written to the activity log (its close is sent as short, with `novoice`). The decision is taken at the end of the transmission from the audio leaving the voice chain: speech makes the level of 20 ms frames jump away from its recent mean (syllables, gaps between words) and is audible; noise and an empty carrier keep a steady level. Transmissions too short to judge are kept. On a diversity channel it judges the single combined stream. **Emergency watch channels are never filtered** (a distress beacon on 121.5 MHz is a swept tone, not a voice). Live listening, outputs other than files and the IQ snippets still get the opening. Off by default; only `true` is written; hot (the channel's chain restarts). |
| `vad_min_voice_ms` | int | absent = `240` | `0..60000` | Least audio, in milliseconds, that makes an opening a voice while `vad` is on: one with less audio is dropped as "no voice" (the audio counted is what the gate let through, the squelch hang included). With `vad` on, discovery also counts a carrier only once it has been on that long (never under 300 ms). 0 = no minimum. Hot. An opening shorter than `vad_short_open_ms` must also show a stronger syllable rhythm. Only a value other than 240 is written. |
| `rf_health` | bool | absent = `true` | - | RF health: follows the noise floor of every dongle (per tuned window, from the same FFT as discovery) and of every channel on a fixed window (the squelch's noise estimate), in 10 s averages, and raises a `{"t":"rf"}` event and the status warning when it rises by `rf_health_rise_db` within `rf_health_minutes` (new interference, a broken antenna, a dead preamplifier). A gain step (smart gain or a new setting), a new frequency correction or a moved window starts the history over: readings are ignored for a minute and a new baseline is built, so a designed step never alarms. Only `false` is written; hot. |
| `rf_health_rise_db` | number | absent = `6` | `0..40` | The rise that raises the RF-health warning. |
| `rf_health_minutes` | int | absent = `10` | `0..1440` | The window the rise is measured over. |

## `transcription`

Each recorded transmission (a WAV file per transmission, see `outputs[]`) of the chosen channels is turned into text
by whisper.cpp's HTTP server, `whisper-server`, which runs as a separate program. With `local` the receiver starts it
itself at the lowest CPU and disk priority, listening on 127.0.0.1 only, with the threads the receiver leaves free;
the queue holds at most 64 clips, one at a time, and pauses for a minute whenever reception loses a block or the
whole CPU passes 85 %. The prompt of each clip carries the channel's name, radiotelephony vocabulary and the callsigns
of the aircraft that were near (when the host application supplies them). With voice detection on (`watch.vad`), only
transmissions that carried a voice are recorded, so only those are transcribed. Opus recordings and transmissions
shorter than 0.4 s are skipped. Changes apply at once (the local server restarts).

Installing whisper.cpp: build `whisper-server` from https://github.com/ggml-org/whisper.cpp (MIT; `cmake -B build &&
cmake --build build --target whisper-server`) and put it, with a quantized model such as `ggml-tiny-q5_1.bin` from
https://huggingface.co/ggerganov/whisper.cpp (MIT), in `<data>/whisper/` (models may go in `<data>/whisper/models/`).

| Field | Type | Default | Validation | Description |
|---|---|---|---|---|
| `mode` | string | `"off"` | `off`, `local`, `remote`, `auto` | Where speech-to-text runs. `remote` sends each clip to `url` (retried twice when the server is busy or unreachable). `auto` runs it here when this board is fast enough (not a Raspberry Pi 3, a 32-bit board or fewer than 4 cores) and `whisper-server` and the model are installed, else on `url` when one is set. |
| `model` | string | `"auto"` | a model name or a `.bin` file | `ggml-<name>-q5_1.bin` (or `ggml-<name>.bin`, `-q8_0`, `.en`) is looked for in `<data>/whisper/models`, `<data>/whisper` and the usual directories; `auto` picks one for the board (Raspberry Pi 4: `tiny`; Pi 5 and other 64-bit ARM: `base`; x86-64: `small`). |
| `language` | string | `"auto"` | `auto` or a 2–3 letter code | The language spoken on the radio (`pt`, `en`, …). `auto` detects it on every clip (slower). |
| `channels` | array of string | `[]` | each an existing channel id | Channels to transcribe; empty = all. |
| `url` | string | `""` | **required** for `remote`, optional for `auto` | Whisper server, `http://host:port` (the form is posted to `/inference`) or a full endpoint URL. Any whisper.cpp `whisper-server` works, for example `whisper-server -m ggml-small-q5_1.bin --host 0.0.0.0 --port 8080` on a faster computer. |
| `binary` | string | absent | - | Path of `whisper-server`; absent = `<data>/whisper`, the usual directories and the PATH. |
| `threads` | int | absent = automatic | `0..64` | Whisper threads; automatic = the cores the receiver leaves free, minus one (at least one). |
| `max_age_h` | int | absent = `6` | `0..168` | Clips that waited longer than this in the queue are dropped (counted). |
| `keywords` | array of string | absent | at most 50, each 1–40 characters | Words and phrases (a callsign too) that raise an alert when a transcript contains them: a `{"t":"kw"}` event on `ws/events` (the interface shows a banner) and the host application's alert, when it has one. Whole words only; case, accents and punctuation do not matter (`"PAN-PAN"` finds "pan pan"); a callsign matches written together or apart (`"TAM3054"` finds "TAM 3054"). |
| `keywords_builtin` | bool | absent = `true` | - | Also alert on the distress and urgency calls, MAYDAY and PAN PAN. |
| `vocabulary` | string list | absent = the built-in groups of `language` | at most 20 groups of 300 characters | What the recogniser is told to expect, as groups, most useful first. Each group is one sentence of the prompt: commas separate its words, a group without commas (the phonetic alphabet, the numbers) is a run of words. Aircraft near the channel come before it and the end of a long list is cut so the prompt stays under about 600 characters. Settings shows the built-in groups, one per line, until the operator writes his own; a list equal to the built-in one is not stored. |
| `correct` | bool | absent = `true` | - | Tidy the transcript: radio numbers written as digits ("four six nine five" becomes 4695, "one three three decimal seven five" 133.75), a run of three or more phonetic-alphabet words as its letters, and an airline name plus number or a registration that is one character away from exactly one aircraft heard near the channel takes that aircraft's callsign. Words are never rewritten; each change is logged with the original text. |

## `display`

Read only by the web interface, so that every browser shows the same picture; the receiver ignores it. Written by
Settings > Waterfall ("Manual levels") and by the sliders beside the spectrum and the waterfall. Absent = automatic.

| Field | Type | Default | Validation | Description |
|---|---|---|---|---|
| `levels` | string | `"auto"` | `auto`, `manual` | `auto`: the spectrum scale (top = floor + 80 dB, 100 dB tall) and the waterfall colours (floor - 6 to floor + 36 dB) follow the smoothed noise floor of the band shown, moving only by 3 dB steps. `manual`: the four values below. |
| `spectrum_top_db` | int | `-15` | `-60..20` | Top of the spectrum, dBFS. |
| `spectrum_range_db` | int | `90` | `20..140` | Height of the spectrum, dB. |
| `waterfall_min_db` | int | `-95` | `-160..0` | Level painted darkest, dBFS. |
| `waterfall_max_db` | int | `-45` | `-160..0`, at least 10 above `waterfall_min_db` | Level painted brightest, dBFS. |
| `waterfall_height_px` | int | absent | `80..1400` | Height of the waterfall, set by dragging its bottom-right corner; absent = the page default (280 px). |

## `web`

Used only by the standalone binary; a host application authenticates by itself and ignores this block.

| Field | Type | Default | Validation | Description |
|---|---|---|---|---|
| `listen` | string |`"0.0.0.0:8090"` | not empty | Address the standalone server listens on (`-listen` overrides it). |
| `auth.enabled` | bool | `true` | - | Enforces the built-in admin login. With `false` the API is open: the binary logs a warning when it then listens outside the loopback. |
| `auth.password_hash` | string (**secret**) | `""` | - | bcrypt hash of the admin password. Written only by `POST auth/setup` and `PUT auth/password`, never by hand or `PUT config`, never sent out. Until it is set, every API route answers `401 setup_required`. |

## `serve`

Publishes the IQ of one dongle the receiver already holds to other programs (SDR++, GQRX, another receiver), as a
read-only rtl_tcp and/or SpyServer server. **Off unless an address is set**, read when the receiver starts (a change needs
a restart), and nobody may connect until `allow` lists who.

| Field | Type | Default | Range | Meaning |
|---|---|---|---|---|
| `rtl_tcp` | string | `""` | `host:port` | Listen address of the rtl_tcp server; empty = off. |
| `spyserver` | string | `""` | `host:port` | Listen address of the SpyServer server; empty = off. |
| `device` | string | — | a configured device id | The dongle to publish. **Required when a server is on**: nothing is picked for you. |
| `allow` | string[] | `[]` | addresses or CIDR ranges | Who may connect. Required when a server is on. |
| `max_clients` | int | `2` | `0..16` | Simultaneous clients per server (about 38 Mbit/s each at 2.4 MS/s). |

Clients cannot retune or change the gain: the commands are ignored.

## Secrets

`outputs[].icecast.password` and `web.auth.password_hash` are the only secrets. In the file they are plain
strings (the file is mode `0600`); in Go they print as `***`; the API blanks them (`Config.Public`) and
reports which are set in `secrets_set`; a `PUT` that leaves one empty keeps the stored value.

## Example

```json
{
  "version": 1,
  "audio": {"rate_hz": 8000, "stream_codec": "adpcm"},
  "devices": [
    {"id": "rtl-00000001", "driver": "rtlsdr", "serial": "00000001", "enabled": true,
     "sample_rate": 2048000, "gain": "auto", "ppm": 0, "bias_tee": false}
  ],
  "channels": [
    {"id": "twr", "label": "Tower", "freq_hz": 118050000, "spacing": "25k", "mode": "am",
     "priority": true, "enabled": true, "squelch": {"mode": "auto"}},
    {"id": "app", "label": "Approach", "freq_hz": 119500000, "mode": "am", "enabled": true,
     "squelch": {"mode": "snr", "level_db": 8}, "advanced": {"nr": "light", "limiter": true}}
  ],
  "scan": {"dwell_ms": 120, "probe_ms": 0, "activity_order": false, "max_hold_s": 30, "priority_revisit_ms": 1000},
  "mixers": [
    {"id": "both", "label": "TWR + APP", "duck_db": 12,
     "inputs": [{"ch": "twr", "gain_db": 0, "pan": -0.3}, {"ch": "app", "gain_db": -3, "pan": 0.3}]}
  ],
  "outputs": [
    {"id": "rec", "label": "Local recording", "type": "file", "enabled": true, "sources": ["twr", "app"],
     "file": {"dir": "recordings", "per_transmission": true, "format": "wav", "max_age_days": 7, "max_gb": 2}},
    {"id": "ice", "type": "icecast", "enabled": true, "sources": ["mix:both"],
     "icecast": {"url": "http://icecast.example:8000/both", "user": "source", "password": "...", "bitrate_kbps": 32}}
  ],
  "transcription": {"mode": "off", "model": "auto", "language": "auto", "channels": []},
  "web": {"listen": "0.0.0.0:8090", "auth": {"enabled": true}}
}
```
