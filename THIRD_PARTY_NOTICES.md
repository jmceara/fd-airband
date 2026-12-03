# Third-party notices

## Go modules

| Module | Licence |
|---|---|
| `github.com/fsnotify/fsnotify` | BSD-3-Clause |
| `github.com/gorilla/websocket` | BSD-2-Clause |
| `golang.org/x/crypto`, `golang.org/x/sys` | BSD-3-Clause |
| `modernc.org/sqlite`, `modernc.org/libc`, `modernc.org/mathutil`, `modernc.org/memory` | BSD-3-Clause |
| `github.com/ebitengine/purego` | Apache-2.0 |
| `github.com/dustin/go-humanize`, `github.com/mattn/go-isatty`, `github.com/ncruces/go-strftime` | MIT |
| `github.com/google/uuid`, `github.com/remyoudompheng/bigfft` | BSD-3-Clause |
| `git.jonis.com.br/jmaurin/fd-sdr` | Apache-2.0 (sister project) |

## Embedded in the web interface

| Component | Licence | Notice |
|---|---|---|
| Alpine.js 3.15.12 (`web/third_party/alpine.min.js`) | MIT, © 2019-2025 Caleb Porzio and contributors | banner in the file; https://github.com/alpinejs/alpine/blob/main/LICENSE.md |
| Inter font (`web/fonts/Inter-*.woff2`) | SIL Open Font License 1.1 | `web/fonts/Inter-OFL.txt` |
| JetBrains Mono font (`web/fonts/JetBrainsMono-*.woff2`) | SIL Open Font License 1.1 | `web/fonts/JetBrainsMono-OFL.txt` |

## Embedded data

| Data | Licence | Notice |
|---|---|---|
| OurAirports airports and frequencies, downloaded 2026-12-02 (`suggest/data/airports.tsv.gz`, a subset: airports with a 118–137 MHz frequency) | Public domain | https://ourairports.com/data/ — details in `suggest/data/SOURCE.md` |

## Used at run time, not included and not linked

| Software | Licence | Used for |
|---|---|---|
| librtlsdr | GPL-2.0-or-later | RTL-SDR receivers (loaded library) |
| libairspy, SoapySDR | BSD-3-Clause, BSL-1.0 | Airspy and SoapySDR receivers (loaded libraries) |
| libopus | BSD-3-Clause | Opus recordings and Icecast streams (loaded library) |
| ffmpeg | LGPL/GPL | optional MP3 output (separate process) |
| aplay (alsa-utils), ffplay | GPL / LGPL | sound card output (separate process) |
| rtl_eeprom | GPL-2.0-or-later | giving a dongle its own serial (separate process) |
| whisper.cpp (`whisper-server`) | MIT | voice transcription (separate process, installed by the operator) |
| Whisper GGML models (`ggml-*.bin`) | MIT (OpenAI Whisper weights, converted by the whisper.cpp project) | voice transcription (data file read by whisper-server, installed by the operator) |
