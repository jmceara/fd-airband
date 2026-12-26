# HTTP and WebSocket API

[← README](../../README.md) · *[Português](../pt/api.md)*

Served by the package `api`, built on the standard `http.ServeMux`.

## Base URL and authentication

Every route is under `/api/v1/airband/`; the web interface is served at `/`.

| Mode | Base | Authentication |
|---|---|---|
| Standalone | `http://host:8090/` | built-in admin login, session cookie `airband_session`, enforced while `web.auth.enabled` is `true` |
| Embedded | wherever the host mounts the handler | the host's own; the built-in login is off ([embedding](embedding.md)) |

## Conventions

- Bodies are JSON (`Content-Type: application/json` is required on every request with a body, otherwise
  `415 unsupported_media_type`; a cross-site HTML form cannot send it). Decoding is **strict**: an
  unknown key is `400 bad_json`. A body is limited to 1 MiB.
- Every JSON answer carries `Cache-Control: no-store`.
- Errors are `{"error":"<code>","message":"<text>","fields":[...]}`; `message` and `fields` are omitted
  when empty. A failed validation is `422 {"error":"invalid","message":"validation failed","fields":[{"path":"outputs[1].sources[0]","msg":"unknown channel \"x\""}]}`
  (every problem is listed, with the JSON path in `airband.json`).
- **Polled endpoints** (`status`, `config`, `devices`, `channels`, `outputs`, `plan`) are answered from
  memory (engine/router snapshots and the config store's atomic pointer), never from disk. `activity`, `activity/summary` and
  `recordings` read the database or the disk and are **not** polled: the UI loads them on entry and on
  an operator action, and follows live activity through `ws/events`.
- Every change (`PUT config`, channel/output CRUD, import with `apply`, password change) goes through one
  serialised path: copy, mutate, `ApplyDefaults`, `Validate`, atomic save of `airband.json`, publish,
  apply to the running engine, router, mixers and live hub. If the **apply** step fails after the file
  was saved the request still succeeds (the file is the source of truth) and the failure is logged.
- **Nothing of the interface is sent without a session** (standalone, login on): a visitor without one gets only a small sign-in page (or the choose-a-password page on first use) at `/`; every other file of the UI answers `401` with no body. The decision is the server's, so there is nothing for a program to read either.
- **Secrets are write-only.** The Icecast password and the admin password hash never leave the server;
  `GET config` lists which are set in `secrets_set`, and an empty secret in a `PUT` keeps the stored one.
- Ids (`devices[].id`, `channels[].id`, `mixers[].id`, `outputs[].id`) match `^[a-z0-9][a-z0-9_-]{0,31}$`
  and are not renamed: `PUT /channels/{id}` with another `id` in the body is `400 id_mismatch`.

## Status and plan

| Method | Path | Description |
|---|---|---|
| GET | `status` | Polled. `{"engine":{...},"outputs":[...],"live":{...}}`. `engine` = `uptime_s`, `workers`, `plan_mode`, `devices[]` (per dongle: `id`, `state`, `err`, `opens`, `sample_rate`, `centre_hz`, `mode` (`fixed`/`scan`/`idle`), `window`, `blocks`, `dropped`, `gaps`, `discarded`, `retunes`, `retune` (once a retune was measured: the cost of a window change over the latest 512, each `{p50,p95,max}` in ms: `set_center_ms` the driver call, `first_valid_ms` from its end to the first kept block, `squelch_ms` from that block to the channels measuring, `stale_ms` and `stale_blocks` the previous-tuning data discarded), `queue_depth`, `queue_cap`, `stream_s`, `load{convert,channelize,chains,total}` (share of one core; above 1 the dongle cannot keep up), `latency_ms`, `latency_max_ms`, `spectrum_frames`, `caps`), `channels[]` (`id`, `state` (`live`/`scan`/`uncovered`), `device`, `live`, `covered`, `open`, `level_db`, `snr_db`, `noise_db`, `threshold_db`, `transmissions`, `audio_samples`, and on a diversity channel `branch` (the dongle heard now) and `branches[]` (`device`, `active`, `open`, `snr_db`); its level and squelch fields are the branch heard) and `events_dropped`. `outputs` = the router status of every output (see `outputs`). `live` = `{"codec","listeners","channels":[ids being encoded],"frames"}`, absent without a live hub. |
| GET | `plan` | Polled. The engine's current plan: `{"mode":"none/fixed/scan/mixed/idle","windows":[{"centre_hz","lo_hz","hi_hz","channels":[ids],"priority"}],"devices":[{"device","sample_rate","mode","windows":[indices],"cycle_ms","diversity","span_hz"?,"reason"}],"channels":[{"id","state","device","window","revisit_ms","branches"}],"summary","revisit"?:"..."}`. `window` is `-1` for an uncovered channel. A spare dongle given to diversity channels has `diversity: true`; such a channel lists its dongles in `branches` (primary first). Windows are sized for the local dongles; a remote receiver whose stream shows less (`span_hz`) only receives the windows that fit it (with remote receivers only, the narrowest one sizes them). Also pushed through `ws/events`. |
| GET | `atis` | Polled, from memory. `{"items":[{"airport","channel","reports","updated","complete","fields":{"letter"\|"time_z"\|"runway"\|"wind_dir"\|"wind_speed"\|"visibility"\|"qnh"\|"temperature"\|"dew_point":{"value","confidence","votes","of"}}}]}`: the spoken ATIS of the channels marked `atis`, voted over the latest 5 transcripts of the same information letter (a new letter starts a new bulletin). `confidence` = transcripts with the value / transcripts that found the field: an indication, not a statement. Empty list without such a channel. |

`devices[].caps` (present while the dongle is open) is what the open driver reported: `{"bias_tee",
"bias_tee_locked","bias_tee_read","bias_tee_on"?,"auto_gain","gains_db"?,"ppm","sample_rates"?,"remote"?,"max_span_hz"?}`.
`remote` marks a receiver on another machine and `max_span_hz` is the band its stream shows (the plan gives it only
the windows that fit; `GET plan` `devices[].span_hz` says so when it is narrower than the windows).

`devices[].link` (remote receivers only) judges the network over 10 s windows: `{"ready","need_mbps","got_mbps",
"share","lost","slow"}` — `need_mbps` is what the stream needs (2.048 MS/s in cu8 ≈ 32.8 Mbit/s), `got_mbps` what
arrived, `lost` the blocks the driver reported lost on the way. `slow` is set below 90 % or with any block lost, and
cleared again at 97 % with no loss; the Devices screen then shows "Slow network" and the log says it once.
`bias_tee_on` is the state read back from the hardware when the dongle opens and after every settings write and is absent when
the driver cannot read it (librtlsdr).

`devices[].iq` (absent for Airspy and before the first block) is what the IQ corrector measured:
`{"on","dc_dbfs","gain_ratio","phase_deg"}` — `on` = `iq_correction` in effect, `dc_dbfs` the DC offset (the
centre line's level), `gain_ratio` the Q/I amplitude ratio, `phase_deg` the I/Q phase error. It keeps measuring
while the correction is off.

`devices[].gain` (present once the dongle is open) says who controls the gain: `{"mode","db"?,"clip_pct"?,"floor_dbfs"?,"steps"?}`.
`mode` is `smart` (the receiver steps the tuner's gain table: `smart_gain` on, `gain` `auto`, an 8-bit dongle with a gain
table), `tuner` (the tuner's own AGC) or `fixed` (the configured dB, in `db`). For `smart`, `db` is the gain set now,
`clip_pct` and `floor_dbfs` what the last 10 s window measured (share of converter samples at full scale, quietest block's
power) and `steps` the steps taken so far.

`watch` is the state of the automatic watches: `{"emergency","aircraft","aircraft_source","radius_km","iq_snippets"?,"discovery","vad","rf_health","rf_health_rise_db","rf_health_minutes"}` —
`emergency` the emergency watch is on, `aircraft_source` the host application supplies aircraft positions (always `false`
in the standalone receiver), `aircraft` the "aircraft nearby" correlation runs (source present and switch on), `radius_km`
the default radius, `iq_snippets` = `{"enabled","files","bytes","skipped","disk_low"?}` (snippets written and skipped since
start), then the switches of discovery, voice-activity detection (`vad` = `watch.vad`, the channels' default) and RF health
with its threshold.

`devices[].rf` and `channels[].rf` (absent with `rf_health` off, before the first 10 s average, and for channels of a
scanning dongle) are the noise-floor watch: `{"floor_db","baseline_db","rise_db","alarm","ready"}` — the last 10 s
average (dBFS: per FFT bin for a dongle, the squelch's noise estimate for a channel), the quietest average of the window
(the floor before the rise while alarmed), their difference, whether the warning is on, and whether there is enough
history to judge. `channels[].vad` says voice-activity detection judges the channel; `no_voice` counts the openings it
dropped (they are not in `transmissions`).

`devices[].ppm` (absent when the driver takes no frequency correction) is the correction:
`{"applied","tracking","drift_ppm","measured_ppm","offset","observations"}` — `applied` the ppm in force (configured
`ppm` + `offset`, what drift tracking added), `tracking` whether drift tracking runs (`ppm_tracking`), `measured_ppm`
the residual error measured on the strong carriers heard (filtered over hours), `drift_ppm` the estimate that follows it
at most 2 ppm a day and moves the correction by one ppm when it reaches ±1, `observations` the transmissions used.

## Configuration

| Method | Path | Description |
|---|---|---|
| GET | `config` | Polled. `{"config":{...},"secrets_set":["outputs.ice.icecast.password","web.auth.password"],"unsaved":false}`: the whole document with every secret blanked; `unsaved` is `true` while a change applied with `?persist=0` is in force and not saved. Schema: [configuration](configuration.md). |
| PUT | `config` | Replaces the whole document (decoded like the file: migration, strict keys, defaults, validation). Empty secrets keep the stored value; `web.auth.password_hash` always keeps the stored hash (change it with `PUT auth/password`). Answers `200` with the new `GET config` body, `422 invalid`, `400 bad_json`, `415`. With `?persist=0` the document is put in force without writing the file (the settings page's **Apply**): it lasts until a restart, `POST config/revert`, an edit of the file or the next plain `PUT` (**Save**, which writes everything in force). |
| POST | `config/revert` | Goes back to the saved document (the settings page's **Cancel** after Apply). Answers `200` with the `GET config` body; without an applied change it changes nothing. |
| POST | `import/rtl-airband` | Converts an `rtl_airband.conf` (dongles, channels, squelch, mixers, outputs) and **merges** it into the current configuration, never replacing anything: a frequency already configured is reused, outputs with one destination become one output with N sources. Body: JSON `{"conf":"<text>","apply":false}` or the raw `.conf` as `text/plain` with `?apply=true`. Dry run by default (`apply` false). Answers `200 {"applied":bool,"report":{"devices":[],"channels":[],"mixers":[],"outputs":[],"notes":[{"path","msg"}]},"config":{...}}` (`config` with secrets blanked). `400 empty` / `400 bad_conf` for an empty or unparsable file, `409 nothing_to_import` when `apply` finds everything already configured, `422 invalid` when the merged result would not validate. |
| GET | `export` | Downloads the channels and settings as one JSON file (`Content-Disposition: attachment`): `{"format":"airband-config","version":1,"exported_at","sections":[…],"channels":[…],"devices":[…],"settings":{audio,scan,watch,display,transcription,station},"mixers":[…],"outputs":[…]}`. `?sections=` takes `channels`, `devices` (the dongles, matched by serial on import), `settings` and `outputs` (mixers and outputs); default: all but `devices`. Channels come in frequency order. **Never in the file:** the Icecast password, the admin password hash, the web listener, `pipe` outputs (they run a command) and the whisper program path; the header `X-Export-Notes` (JSON) lists what was left out of a download. `400 bad_sections`. |
| POST | `import/config` | Reads such a file (the body, JSON, up to 4 MB) and merges it into the configuration. Query: `apply=true` saves (default: a dry run), `mode=merge` (default) or `replace` (each chosen list becomes the file's), `sections=` (default: the sections the file holds). Merge: a channel with the same frequency and mode here is updated and keeps its id, others are added (an id used by another frequency gets a `-2` suffix, and the file's outputs, mixers and transcription list follow the new id); a dongle is matched by `serial` (and driver), keeps its local id and address and takes the tuning, and one not plugged in arrives switched off; outputs and mixers with an id already here are left as they are; **imported outputs always arrive switched off**, a `pipe` output is never imported and the Icecast password is never in a file. Answers `200 {"applied":bool,"report":{"added":[],"updated":[],"unchanged":[],"skipped":[],"notes":[{"path","msg"}],"changed":bool},"config":{…}}` (`config` with secrets blanked). `400 bad_document` (not JSON, other format, a version newer than this program reads), `400 bad_sections`/`bad_mode`, `409 nothing_to_import` when `apply` would change nothing, `413 too_large`, `422 invalid` when the result would not validate (for example a `replace` that removes a channel an output still uses: replace `outputs` too). |
| POST | `import/channels-csv` | The same import for a channel list kept in a spreadsheet: the body is CSV (`text/csv` or `text/plain`, UTF-8, `,` or `;` separated, header row required: `freq_mhz` (also `freq`, `frequency`), and optionally `name`, `mode` (am, nfm), `spacing`, `priority` (yes/no/sim/não/1/0), `squelch`). `GET export?format=csv` writes the same columns (`airband-channels-DATE.csv`, `.` decimal). Same query and answer as `import/config` (`apply`, `mode`); only the channel list is touched, a bad row is left out and named in `report.notes` (`line N`), `400 bad_csv` when there is no frequency column or no usable row. |

## Devices

| Method | Path | Description |
|---|---|---|
| GET | `devices` | Polled. `{"configured":[<devices[] of the config>],"metrics":[<engine devices[] as in status>],"detected":[{"key","driver","id","serial","name","tuner","index","state","owner","external","duplicate","err","reconnects"}],"managed":<bool>}`. `detected` is every unit the device manager knows (claimed, free, or held by an external program the host declared: `external: true`); it is empty without a device manager, and `managed` is `false` then (the UI only marks a configured local dongle "Unplugged" when `managed` is `true`). |
| GET/POST | `devices/identity/{status,check,apply,verify}` | Renames a dongle: its serial in the EEPROM and, optionally, its manufacturer and product texts. The handler is package `eeprom` of the SDR library (its page has the whole contract). `GET status` → `{available, path?, os, hint?, pending}`: `available` is false when `rtl_eeprom` is not found (PATH, next to the program, usual folders), and then nothing can be run. `POST check` `{"index","serial","release"?}` (`index` and `serial` from `GET devices` `detected[]`) proves the dongle is free (no claim of this or a sibling receiver, no known program such as dump1090 running, and it opens) and answers `{free, token?, unit, busy?, can_release?, current?, taken?}`; `release: true` lets the receiver stop its own use of it (the configured device is switched off). `POST apply` `{"token","serial"?,"manufacturer"?,"product"?,"confirm"}` writes: `confirm` must equal the serial the dongle will have; the check is repeated, the whole EEPROM is saved to `<data>/eeprom-backup/eeprom-<time>-<serial>-dev<index>.bin`, only the changed fields are written (serial 1–8 letters or digits, texts 1–24 characters) and the EEPROM is read back; `200 {old, new, old_serial, serial, manufacturer, product, backup, restore, replug:true}`. `POST verify` `{"serial"}` rescans after the replug and, when the new serial shows, points the configured devices at it (`{found, index, old_present, updated?}`). Errors `{"error","message"}`: `503 no_tool` (with `hint`) / `no_identity`, `404 not_found`, `409 mismatch` / `busy` (with `busy[]`) / `bad_token` / `serial_used`, `422 bad_serial` / `bad_text` / `confirm` / `no_change` / `not_rtlsdr` / `no_eeprom`, `500 failed` (the backup is kept; the message says how to restore it). |
| POST | `devices/remote/test` | "Test the connection" of a remote receiver: body `{"url":"spyserver://host:5555"}` (also `rtl_tcp://`, `soapy://remote=`, `sdrpp://`). Connects, reads the receiver and streams for 2 s (12 s at most in all), then closes. `200 {"url","driver","name","tuner"?,"freq_min_hz","freq_max_hz","sample_rates"?,"rate","format","span_hz","need_mbps","measured","measured_mbps","sustains","read_only"?}` — `sustains` when at least 90 % of `need_mbps` arrived. Every address in the answer, the errors and the log is masked (`user:***@`, `password=***`). `422 bad_url` / `unavailable` (SoapySDR or its SoapyRemote module missing), `409 in_use` (an enabled configured device already uses that address: an rtl_tcp server takes one client) / `busy`, `502 unreachable`, `503 no_remote`. |
| POST | `devices/rescan` | Asks the device manager for a discovery pass (asynchronous). `202 {"rescanning":true}`; `503 no_device_manager` where discovery is not available. |

## Channels

`GET channels` is polled. Channel objects have the schema of `channels[]` in
[configuration](configuration.md#channels).

| Method | Path | Description |
|---|---|---|
| GET | `channels` | Ordered by `freq_hz`, then name (`label`, else `id`, case ignored), then `id` (the file keeps the order of creation). `{"items":[<channel>+{"live":<engine channel metrics, as in status>,"emergency":true?}]}`. `live` is present when the plan covers the channel; `emergency` when it is an emergency watch channel and the watch is on. |
| POST | `channels` | Adds a channel. `201` with the stored channel; `409 exists` for a duplicate id; `422 invalid`. |
| PUT | `channels/{id}` | Replaces the channel. `200` with the stored channel; `404 not_found`; `400 id_mismatch`; `422 invalid`. |
| DELETE | `channels/{id}` | Removes the channel **and every reference to it**: output `sources`, mixer inputs (a mixer left without inputs is removed with the routes to `mix:<id>`), `transcription.channels`. `204`; `404 not_found`. |

## Outputs

| Method | Path | Description |
|---|---|---|
| GET | `outputs` | Polled. `{"items":[<output>+{"password_set":bool,"status":{...}}]}`: the configuration with the Icecast password blanked and the router's live status. `status` = `{"id","type","enabled","sources","state","since","frames","dropped","errors","restarts","last_err","detail"}` with `state` one of `running`, `starting`, `backoff` (failed, waiting to restart), `disabled`, `unsupported` (type not built into this version), `stopped`; `detail` = `{"bytes","listeners"?,"files"?,"active"?,"skipped"?,"removed"?,"disk_low"?,"note"?}`. The optional output `label` (at most 80 characters) is part of the configuration. |
| POST | `outputs` | Adds an output. `201` with the stored output (`status` absent); `409 exists`; `422 invalid`. |
| PUT | `outputs/{id}` | Replaces the output. An empty `icecast.password` keeps the stored one. `200`; `404`; `400 id_mismatch`; `422`. |
| DELETE | `outputs/{id}` | Removes the output. `204`; `404`. |

An output's `sources` name a channel id or `mix:<mixer id>`; the outputs matrix of the UI writes them.

## Activity and recordings

| Method | Path | Description |
|---|---|---|
| GET | `activity` | Transmission log, paged, sorted and filtered **server-side**. Query: Rows carry `side` and, for a repeated bulletin, `repeat_of` (the row of the original; its recording was not kept). `side` (`ground`, `aircraft` or `uncertain`: who spoke, judged from the signal), `channel` (id, comma list or repeated), `from`, `to` (RFC 3339 or Unix ms; a transmission matches when its start is in `[from,to)`), `min_ms`, `with_file=1` (only those with a recording), `has_text=1` (only those with a transcript), `q` (text in the transcript, see Transcription), `aircraft` (an ICAO address, whole, or the start of a callsign, any case, at most 16 characters: only the transmissions with that aircraft nearby), `sort` = `start` (default), `duration`, `channel`, `level`, `snr`, `order` = `desc` (default) or `asc`, `limit` (default 50, at most 500), `offset`. Answers `{"total","items":[{"id","start","duration_ms","channel","device","level_db","snr_db","cut","file","aircraft"?}],"limit","offset"}`. `aircraft` (present when the host supplies aircraft positions and some were near) lists, lowest first then nearest, at most 10 `{"hex","callsign"?,"alt_ft"?,"dist_km"}` that were within the channel's radius when the transmission opened: **an indication of who may have spoken, never a claim**. `400 bad_query` for a malformed parameter; `503 no_activity_log` without a database. |
| GET | `activity/summary` | The Activity screen's counters and busy-hours map. Query: `channel`, `from`, `to` (as above) and `tz` = minutes east of UTC of the viewer (default 0, -840..840) so the hours are the operator's. Answers `{"total","duration_ms","hours":{"<channel>":[24 counts]}}`. |
| GET | `counters` | The Activity counters, **kept forever** in tables of their own (`activity.db`): the retention of the log and the deletion of recordings never touch them. Query: `from`, `to` (RFC 3339, `from` before `to`, at most 20 years apart; the hours and the local days that **start** in the period, the hour of `from` included; hours older than 62 days are kept as whole local days) and `series` = `hour`, `day` or `month` (adds the transmissions per step). Answers `{"from","to","start","since":{"totals","channels","noise"},"hourly_since","totals":{"transmissions","clips","audio_ms","emergency","transcribed","keyword_hits","channels_heard"},"channels":[{"id","transmissions","clips","audio_ms"}],"noise":{"warnings","max_rise_db","above_ms","floors":[{"device","avg_db","samples"}]},"series"?:[{"time","transmissions"}]}`. `start` is when counting began, `since` when each family was last reset (or `start`); `clips` are the recordings written, `emergency` the transmissions on an emergency watch channel, `keyword_hits` the transcripts with an alert word, `noise` the noise-floor rises (count, largest, time spent risen) and the average floor of each dongle, read once a minute. Not polled; answered from a 30 s cache. `400 bad_period`, `400 bad_series`, `503 no_counters`. |
| POST | `counters/reset` | Sets one family of counters back to zero from now: `{"family":"totals\|channels\|noise\|all","confirm":"RESET"}` (the word typed by the operator: without it `400 confirm` and nothing changes). Answers `{"family","since"}`. `400 bad_family`, `503 no_counters`. Recordings, transcripts and the log are not touched. |
| GET | `recordings/{id}` | Streams the recording of activity row `{id}` (`audio/wav`, `audio/ogg` or `audio/mpeg` by file extension; `Range` requests supported, for seeking). `{id}` is the activity row id, never a path. |
| DELETE | `recordings/{id}` | Deletes the file and unlinks it from the log (the transmission row stays). `204`. |

Recordings are served or deleted **only** when the file lies inside the directory of a configured `file`
output or the emergency watch's own directory (`<data>/emergency`): `403 outside_recordings` otherwise. Other errors: `400 bad_id`, `404 not_found` (no such row),
`404 no_recording` (row without a file, or file already gone: the link is cleared), `503 no_activity_log`.

## Frequency calibration

| Method | Path | Description |
|---|---|---|
| POST | `calibrate/ppm` | Measures a dongle's frequency error on a carrier whose frequency is known (an ATIS, a VOLMET). Body `{"device"?,"nominal_hz","near_hz"?,"span_hz"?,"apply"?}`: `device` may be left out when exactly one device is receiving; `nominal_hz` is the carrier's true frequency; `near_hz` (default `nominal_hz`, within 50 kHz of it) is where the carrier shows on the spectrum (the right-clicked point); `span_hz` (default 10000, at most 20000) the search around `near_hz`. About one second of the dongle's stream around `near_hz` is brought to baseband and decimated, and the strongest line within the span is located with a ~1 Hz FFT refined by interpolation. Answers `{"device","nominal_hz","measured_hz","offset_hz","error_ppm","snr_db","ppm_before","ppm","can_apply","applied"}`: `error_ppm` = (measured − nominal) / nominal × 10⁶, `ppm_before` the correction in force while measuring, `ppm` the one that cancels the error (`ppm_before − error_ppm`, rounded), `can_apply` whether the driver takes a correction. With `apply: true` the device's `ppm` is written to the configuration (drift tracking starts over from it). Errors: `400 bad_frequency`, `400 bad_span`, `400 device_required`, `409 not_running`, `409 not_tuned` (the frequency is not inside the band the dongle receives now; a scanning dongle that moves on during the capture also gives it), `409 busy`, `409 ppm_unsupported` (`apply` on a driver without correction), `422 no_carrier` (nothing 16 dB over the median of the span), `504 timeout`. |

## IQ snippets

| Method | Path | Description |
|---|---|---|
| GET | `discovery` | Polled (from memory). Active-frequency discovery: `{"on","min_hits","items":[...],"heard"?:[...]}`. `items` are the suggestions — heard at least `min_hits` times today, not within 10 kHz of a configured channel, not continuous, not dismissed — most heard first: `{"freq_hz","hits_today","hits","first","last","peak_snr_db","devices":[ids],"on_now"}`. With `?all=1`, `heard` lists every frequency discovery knows (configured or not). Kept in memory only. |
| DELETE | `discovery/{freq_hz}` | Hides a suggestion until the receiver restarts (it is still counted): `204`, `400 bad_freq`, `404 not_found` (never heard). |
| GET | `iq-snippets` | Not polled. The snippets on disk, newest first, and the counters: `{"items":[{"path","channel","start","bytes"}],"stats":{...as in status}}`. `path` is relative to the snippets directory (`2026-12-02/twr_20261202T101500.000Z.cs16`). |
| GET | `iq-snippets/file?path=<path>` | Downloads a snippet (`application/octet-stream`) or, with `.json` instead of `.cs16`, its sidecar. Only files inside the snippets directory: `400 bad_path` otherwise, `404 not_found`. |

Both answer `503 no_snippets` where the receiver has no snippet capturer. A snippet is the channel's baseband
(after the channelizer, about 16 kS/s) from 2 s before to 2 s after a squelch opening, as interleaved little-endian
16-bit I/Q (`.cs16`) with an IQ-file sidecar (`center_hz` = the channel's frequency, `rate`, `captured_at`, `samples`,
`source`): it replays through the fd-sdr `iqfile` driver.

## Transcription

- `GET activity?q=<text>` (at most 100 characters) keeps the transmissions whose transcript contains the text (ASCII
  letters case-insensitive; `%` and `_` are literal). Every row has `transcript`
  `{"text","confidence","language","proc_ms","engine","model","at"}` once it was transcribed (`confidence` 0..1).
- `GET activity?has_text=1` keeps only the transmissions that have a transcript with some text; it combines with `q`.
  `400 bad_query` when it is not `1` or `0`.
- `POST transcribe/{id}` queues that transmission now, whatever its channel: `202 {"queued": true, "position": n}`;
  `400 bad_id`, `404 not_found`, `409 transcription_off`, `409 no_recording`, `422 unsupported` (not a WAV recording),
  `503 no_transcription` (the host runs no engine).
- `GET transcription/presets` the ready-made lists the Settings pickers offer: `{"presets": [{"language": "pt", "vocabulary": [...groups], "keywords": [...alert words]}, …]}` for pt, en, es, fr, de, it (static, from memory).
- `GET status` has `transcription`: `{"mode","engine","state","reason","queue","done","failed","skipped","dropped_full",
  "dropped_age","threads","rtf","model","binary_found","model_found","board","suggest","last_error"}`. `state` is `off`,
  `idle`, `working`, `paused` (`reason` `drops` or `cpu`: reception comes first) or `unavailable`; `rtf` is the mean
  processing time over audio length; `suggest` is `remote` on boards too slow for Whisper; `engine` is what runs (`local` or
  `remote`, the choice of `auto`).

## Nearby airports

`GET suggest?km&max&lat&lon` lists the airports near the station with their airband frequencies, from an embedded
copy of the OurAirports data (public domain; date in `date`). The centre is `lat`/`lon` when given, else the
configuration's `station`, else the host application's station position; without any, `located` is `false` and
`airports` is empty. `km` (1–300) defaults to `station.radius_km` or 50; `max` (1–50) to 15. Heliports come only when
nothing else is in range.

```json
{"located": true, "from": "station", "lat": -23.43, "lon": -46.47, "km": 50,
 "source": "OurAirports", "date": "2026-12-02",
 "groups": ["twr","gnd","del","atis","app","ctr","info","wx","trf","other"],
 "default_groups": ["twr","gnd","del","atis","app","info"],
 "airports": [{"ident": "SBGR", "name": "…", "type": "large_airport", "country": "BR", "lat": -23.43127,
   "lon": -46.46995, "dist_km": 0.4,
   "freqs": [{"kind": "TWR", "group": "twr", "label": "GUARULHOS TWR", "mhz": "132.750",
     "freq_hz": 132750000, "spacing": "25k", "channel": "gru"}]}]}
```

`from` is `query`, `station` or `host`; `kind` is the source's type and `group` sorts it; `mhz` is the published value
(an 8.33 kHz channel by its designator, `spacing` `8.33k`) and `freq_hz` the real frequency; `channel` is the id of a
configured channel within 1 kHz. Errors: `400 bad_position`, `bad_km`, `bad_max`. The data is parsed once and kept in
memory; nothing is fetched from the network.

## Standalone login

Used by the standalone binary only; always reachable without a session. When embedded (`Standalone`
false) or with `web.auth.enabled` false the login routes degrade: `GET auth` and `POST auth/login` answer
`{"enabled":false,"setup_required":false,"logged_in":true}` / `200`, `POST auth/setup` and
`PUT auth/password` answer `404`.

| Method | Path | Description |
|---|---|---|
| GET | `auth` | `{"enabled":bool,"setup_required":bool,"logged_in":bool}`. |
| POST | `auth/setup` | Body `{"password":"..."}` (8 to 72 bytes, else `422 weak_password`). Sets the first admin password (stored as a bcrypt hash in `web.auth.password_hash`) and logs the caller in. `409 already_set` once it exists. |
| POST | `auth/login` | Body `{"password":"..."}`. `200` + session cookie; `401 bad_password`, `401 setup_required`; `429 too_many_attempts` after 5 failures from one address within 5 minutes. |
| POST | `auth/logout` | Ends the session and clears the cookie. `204`. |
| PUT | `auth/password` | Needs a session. Body `{"current":"...","password":"..."}`. Every other session ends; the caller gets a fresh one. `204`; `401 bad_password` / `401 unauthorized`; `422 weak_password`; `429`. |

Until the password is set every other route answers `401 setup_required`; without a valid session,
`401 unauthorized`. The session cookie (`airband_session`) is `HttpOnly`, `SameSite=Strict`, `Secure` over
TLS, lives 7 days and is renewed on use; sessions are in memory, so a restart logs everyone out.

## WebSockets

All three upgrade a plain `GET`. A cross-site browser connection is refused (the default origin check).
The server pings every 25 s and drops a client that does not answer within 60 s; a client message is
limited to 4096 bytes. During shutdown a new connection is `503 closing`. When embedded, add the host's token (`?token=...`) if the host requires it.

### `ws/events` (JSON text frames, at most 10 Hz)

Sent on connect: `{"t":"plan","plan":{...}}`. Then, as they happen (`ts` = Unix ms):

| Frame | Meaning |
|---|---|
| `{"t":"lvl","dev":"rtl0","ts":..,"ch":{"twr":[-62.5,14.2,1]}}` | Per dongle: `[level dBFS, SNR dB, open 0/1]` per channel. |
| `{"t":"sq","ch":"twr","dev":"rtl0","open":true,"ts":..,"lvl":..,"snr":..}` | Squelch opened. |
| `{"t":"sq","ch":"twr","dev":"rtl0","open":false,"ts":..,"dur_ms":..,"short":false,"cut":false}` | Squelch closed (`short` = below the minimum length, `cut` = the scan moved away). With voice-activity detection, an opening without a voice closes with `short:true` and `novoice:true`: not recorded, not logged. |
| `{"t":"stuck","ch":"twr","dev":"rtl0","ts":..,"thr":..}` | Stuck carrier detected. |
| `{"t":"plan","plan":{...}}` | The plan changed. |
| `{"t":"dev","dev":"rtl0","state":"failed","err":"...","ts":..}` | Dongle state change. |
| `{"t":"gain","dev":"rtl0","ts":..,"db":28.0,"why":"clip"}` | Smart gain took a step: `clip` = down (the converter clipped more than 0.1 % of the samples), `floor` = up (the noise sat under the converter's own noise), `ceiling` = back down (the last step up raised the noise floor by 80 % of the step or more: it bought no sensitivity; no step up for 15 minutes). |
| `{"t":"ppm","dev":"rtl0","ts":..,"ppm":3,"drift":0.01}` | Drift tracking moved the correction in force to `ppm`; `drift` is the residual error it estimates afterwards. |
| `{"t":"emg","ch":"emg","dev":"rtl0","freq":121500000,"open":true,"ts":..,"lvl":..,"snr":..}` | High priority: an emergency watch channel opened (sent after its `sq` frame). The close has `open:false`, `dur_ms`, `short`, `cut` like `sq`. |
| `{"t":"kw","ch":"twr","id":123,"ts":..,"label":"Tower","words":["mayday"],"text":"..","conf":0.81}` | A transcript contains one of the alert words (`transcription.keywords`, and MAYDAY / PAN PAN unless `keywords_builtin` is `false`). `id` is the activity row, `ts` when the transmission began, `words` the words found as the operator wrote them (the built-in ones in lower case), `text` the transcript, `conf` its confidence 0..1. Sent as soon as the transcript is stored, which is minutes after the transmission on a slow board. A client that is not connected at that moment does not get it (the row is found with `GET activity?q=`). |
| `{"t":"rf","dev":"rtl0","ch"?:"twr","ts":..,"state":"rise","db":8.1,"lvl":-62.0}` | RF health of dongle `dev`'s tuned window (no `ch`) or of channel `ch`: `rise` = the noise floor rose `db` dB within the configured window (now `lvl` dBFS), `ok` = it fell back, `reset` = its history started over by design (a gain step, a new correction) while the warning was on. |
| `{"t":"div","ch":"twr","dev":"rtl1","ts":..,"lvl":..,"snr":..}` | A diversity channel is now heard through dongle `dev` (its level and SNR). Its `sq`/`emg` frames are the channel's, one per opening, whatever the number of dongles. |

The level lease is held only while the socket is open. A client that falls behind loses events (counted in
`events_dropped`); it never slows the receiver. Client messages are ignored.

### `ws/spectrum?device=<id>&width=<n>&fps=<n>` (binary)

Streams one dongle's spectrum. `device` may be omitted when exactly one device is configured (unknown:
`404 unknown_device`). `width` 64..8192 (default 1024; bins are max-pooled down, never interpolated up),
`fps` 1..30 (default 10). The engine computes the spectrum only while a client watches. The client may
send `{"fps":n,"width":n}` at any time. When sending a frame takes more than half the frame interval the
client is sent every 2nd, 4th ... 8th frame, and the stride halves again after about 2 s of fast sends.

Frame, little-endian: `[0]u8 ver=1` · `[1]u8 kind=1` · `[2]u16 deviceIdx` (index in `devices`) ·
`[4]u32 seq` · `[8]f64 centreHz` · `[16]f64 spanHz` · `[24]u32 bins` · `[28]f32 floorDb (-120)` ·
`[32]f32 stepDb (0.5)` · `[36]f32 noiseDb` · `[40]u8[bins]`. Bin `i` is at
`centre + (i - bins/2) * span / bins`; its level is `floorDb + value * stepDb` dBFS.
While a dongle scans, every frame carries the centre and span of the window it was taken in: that pair (rounded to 1 kHz) is the
identity of a scan band, and the web UI keeps one waterfall history per band from it, so the frame needs no window index.

### `live/stream` (listening in the background)

`GET live/stream?sid=<8-64 letters, digits, - or _>&s=<JSON>[&fmt=ogg]` answers with endless audio: the followed
channels mixed by the receiver to 16 kHz stereo, silence included, so a plain `<audio>` element plays it with the
phone's screen off. `s` is `{"sub":[{"id":"twr","gain":0.35,"pan":0,"prio":false}],"duck":12}` (`gain` 0..1, `pan`
-1..1, `duck` in dB). With `fmt=ogg` and libopus present the answer is Ogg Opus, else WAV. At most 16 streams
(`503 busy`). `POST live/stream/{sid}` with the same JSON changes a running stream (`204`, or `404 no_stream`).

### `ws/audio` (live listening)

Binary audio frames plus JSON control. `503 no_live_audio` without a live hub. The client subscribes with
`{"sub":["twr","app"]}` (at most 16 sources; a channel id or `mix:<mixer id>`, a mixer being heard as its
mono downmix; `[]` stops the audio and keeps the socket). The server answers
`{"t":"sub","ch":{"twr":0,"app":1},"unknown":["..."],"codec":"adpcm","max":16}`, mapping each id to the
`chIdx` its frames carry; `unknown` lists ids that are not configured.

Frame: `[0]u8 ver=1` · `[1]u8 codec` (1 = IMA-ADPCM, 2 = PCM16) · `[2]u16 chIdx` · `[4]u32 seq` ·
`[8]u16 rate/100` · `[10]u8 flags` (bit 0 squelch open, bit 1 first block of a transmission) ·
`[11]u8 reserved` · `[12]i16 ADPCM predictor` · `[14]u8 ADPCM index` · `[15]u8 pad` · `[16]` payload.
The header state is the encoder state before the frame, so every frame decodes on its own; ADPCM frames
carry an even sample count. A channel is encoded only while somebody follows it; only blocks with the
squelch open (and the closing block) are sent; a listener that falls behind loses the oldest frames
(latency over completeness).
