# FD Airband

*[Português](README.pt.md)*

**A multichannel aviation radio receiver (VHF airband, AM/NFM) with a web interface**, written in Go.
It listens to many channels at once with inexpensive SDR receivers, records and streams the audio, and
runs on anything from a desktop to a 64-bit Raspberry Pi.

> [!WARNING]
> **This software was created with artificial intelligence tools. It comes with no warranty, and you use
> it entirely at your own risk.** It must not be used for aviation or safety purposes. Receiving,
> recording or sharing radio communications may be restricted where you live: complying with the law is
> your responsibility. Read the full [disclaimer](DISCLAIMER.md).

![Listen screen: spectrum, waterfall and channels](docs/images/listen.png)
*The Listen screen. Signals and channels in the screenshots are simulated.*

| ![Activity log](docs/images/activity.png) | ![Audio outputs](docs/images/outputs.png) |
|---|---|
| Transmission log with playback | Where each channel's audio goes |

[See all screenshots](docs/en/screenshots.md)

## What it does

- Many **AM and NFM** channels at once, on one or several receivers: RTL-SDR, Airspy, SoapySDR,
  `rtl_tcp` and IQ files.
- **Automatic scanning** when the channels do not fit in what a receiver sees at once.
- Live spectrum and waterfall; automatic squelch and voice enhancement.
- **Listening in the browser** with per-channel volume, solo and priority; works on phones.
- **Outputs** with channel routing: recordings (WAV, Opus, MP3), Icecast, sound card, UDP and an
  external command.
- **Activity log** with playback of every transmission.
- Import of `rtl_airband.conf` files.
- Interface in English, Portuguese and Spanish, with an admin password.
- A single binary, no cgo; it can also be [embedded in another Go application](docs/en/embedding.md).

**Not yet available:** voice transcription, airport frequency suggestions, automatic PPM calibration and
the SpyServer and SDR++ remote receivers.

## Quick start

Clone both repositories **side by side** and build (Go 1.25 or newer, 64-bit):

```bash
git clone https://git.jonis.com.br/jmaurin/fd-sdr.git
git clone https://git.jonis.com.br/jmaurin/fd-airband.git
cd fd-airband
```

Linux or macOS (the script checks what is missing, asks before installing, builds and starts):

```bash
./deploy/run.sh
```

Windows (PowerShell):

```powershell
.\deploy\run.ps1 setup
go build -o bin\fd-airband-windows-amd64.exe .\cmd\airband
.\deploy\run.ps1
```

Open `http://localhost:8090` and create the admin password.

## Documentation

| Topic | |
|---|---|
| [Installation](docs/en/installation.md) | dependencies, scripts, Linux service |
| [Building and testing](docs/en/building.md) | platforms and commands |
| [Using it](docs/en/usage.md) | first run and each tab |
| [Configuration](docs/en/configuration.md) | the `airband.json` file |
| [HTTP and WebSocket API](docs/en/api.md) | automation and integrations |
| [Embedding](docs/en/embedding.md) | using it as a library |
| [Screenshots](docs/en/screenshots.md) | the interface, screen by screen |
| [Contributing](CONTRIBUTING.md) | coding standards |

## Status

Early development. Verified so far: the automated tests, use with RTL-SDR and with simulated signals.
**Not yet verified:** installation through the scripts on a clean Debian, the package on a real system,
and macOS on hardware.

## About the name

The **fd** (common potoo, *Nyctibius griseus*) is a nocturnal bird found in Brazil and across much of
Central and South America. By day it sits motionless on a branch stub, looking like a piece of broken wood,
and small slits in its eyelids let it notice movement with its eyes closed. A quiet watcher that misses
little: that is the idea behind this receiver software.

This is an independent open-source project. It is not affiliated with, sponsored by or endorsed by any
company or product that uses the name FD.

## Licence

[Apache License 2.0](LICENSE) · [third-party notices](THIRD_PARTY_NOTICES.md) · [disclaimer](DISCLAIMER.md)
