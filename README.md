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
- **Frequency calibration** on a known carrier (an ATIS, a VOLMET), drift tracking and automatic
  tuner gain.
- **Emergency watch** on 121.5 and 243.0 MHz with alerts and forced recording; **diversity** (a spare
  receiver on the same channel, best signal heard); suggestions of active frequencies nobody
  configured; optional voice detection; noise-floor alerts.
- Import of `rtl_airband.conf` files.
- Interface in English, Portuguese and Spanish, with an admin password.
- A single binary, no cgo; it can also be [embedded in another Go application](docs/en/embedding.md).

**Not yet available:** voice transcription, airport frequency suggestions and the SpyServer and SDR++
remote receivers.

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

## Running a ready-made binary

You received a program such as `fd-airband-windows-amd64.exe` and do not want to compile anything.
Prepare the computer once, then just run it. Only 64-bit systems are supported.

### Windows

Put the `.exe` in a folder of its own. The receiver stores `airband.json`, the activity log and, by
default, the recordings in the folder you start it from.

**Shortcut:** `.\fd-airband-windows-amd64.exe setup` shows what is missing and offers to do step 1
and step 4 for you (the program also offers it when it starts). Zadig stays manual.

**1. RTL-SDR library** (required for RTL-SDR dongles)

1. Download `Release.zip` of **V1.4.0** from the
   [RTL-SDR Blog releases](https://github.com/rtlsdrblog/rtl-sdr-blog/releases/tag/V1.4.0).
2. Press `Win+R`, type `%LOCALAPPDATA%` and press Enter. Create the folders `FD\native` there.
3. Copy **all the files** of the `x64` folder of the zip into `FD\native` (`rtlsdr.dll` needs the
   other DLLs beside it).

For an Airspy, do the same with the `x64` folder of the
[airspy host tools 1.0.10](https://github.com/airspy/airspyone_host/releases/tag/v1.0.10) and install
the [Visual C++ runtime](https://aka.ms/vs/17/release/vc_redist.x64.exe).

**2. USB driver with Zadig** (required once per dongle)

> [!CAUTION]
> Zadig replaces Windows drivers. Choosing the wrong device can disable a keyboard, mouse or other
> equipment. Check the USB ID before you press the button.

1. Plug in the dongle and close every program that may be using it.
2. Download [Zadig](https://zadig.akeo.ie/) and run it as administrator.
3. Open **Options > List All Devices**.
4. Pick **Bulk-In, Interface (Interface 0)**. Some systems show the name `RTL2838UHIDIR` instead.
   The USB ID must be `0BDA 2838` or `0BDA 2832` for an RTL-SDR (`1D50 60A1` for an Airspy).
5. Choose **WinUSB** on the right and press **Replace Driver** (or **Install Driver**).
6. Unplug the dongle and plug it back in. A different USB port may need the same steps again.

**3. libopus** (optional: only for Opus recordings and Opus Icecast streams)

The program looks for `opus.dll` or `libopus-0.dll` next to the `.exe` or in
`%LOCALAPPDATA%\FD\native`. If the package you received includes the file, keep it next to the
`.exe`. Otherwise install [MSYS2](https://www.msys2.org/), run
`pacman -S mingw-w64-x86_64-opus` in its terminal and copy `C:\msys64\mingw64\bin\libopus-0.dll`.

**4. ffmpeg** (optional: only for MP3)

```powershell
winget install --id Gyan.FFmpeg --exact
```

Open a new terminal afterwards so that it is found.

**5. Start it**

Double-click the `.exe`, or run it in PowerShell to keep its messages visible:

```powershell
.\fd-airband-windows-amd64.exe
```

Then open `http://localhost:8090` and create the admin password. Press `Ctrl+C` to stop.

- The program is **not signed yet**, so SmartScreen may warn about it: **More info > Run anyway**.
  Do this only for a file from a source you trust, and compare its SHA-256 when one is published:
  `Get-FileHash .\fd-airband-windows-amd64.exe`.
- If Windows Firewall asks, allow **private networks** only if other devices must open the page. To use
  it on this computer alone, start it with `-listen 127.0.0.1:8090`.

### Linux and Raspberry Pi OS (64-bit)

Use the `linux-amd64` binary on a PC and `linux-arm64` on a Raspberry Pi. No clone is needed: the
program carries the installer scripts and asks before every change. Run it as your normal user:

```bash
chmod +x fd-airband-linux-arm64
./fd-airband-linux-arm64 setup
./fd-airband-linux-arm64
```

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

## Performance

CPU use against rtl_airband 7.0.1, measured on a Raspberry Pi 3B+ with version 0.1.0.102 (December
2026). Both programs used the same dongle (RTL-SDR), channels and gain, one at a time: 3 repetitions
of 60 s after 30 s of warm-up. CPU is % of one core, all threads; the difference is ours compared with
rtl_airband.

| Clock | Scenario | FD Airband | rtl_airband | Difference |
|---|---|---|---|---|
| fixed at 1.2 GHz | 1 channel | 6.1 % | 11.5 % | **−47 %** |
| | 8 channels (2.048 MS/s) | 14.7 % | 14.3 % | +3 % |
| | scan of 6 channels | 7.2 % | 11.8 % | **−39 %** |
| default governor (`ondemand`) | 1 channel | 10.7 % | 13.8 % | **−22 %** |
| | 8 channels | 20.4 % | 19.3 % | +6 % |
| | scan of 6 channels | 11.5 % | 14.4 % | **−20 %** |

- No samples were dropped in any run, by either program.
- Memory: FD Airband 49–56 MB, rtl_airband 14 MB (about 3.5–4 times).
- The antenna was live, so the two programs did not hear the same transmissions; with 8 channels this
  moves our number by about ±0.5 point between repetitions.
- With 8 channels the remaining difference includes discovery and RF health (0.7 point), which
  rtl_airband does not have; each of our channels also goes through a 70 dB channel filter, while
  rtl_airband uses one bin of its FFT.
- A one-hour run was not repeated with this version (the last one was on a Raspberry Pi 4 with
  0.1.0.22: no drops, flat memory).
- With the default governor the previous version (0.1.0.22) used 1.7–2.4 times this CPU on the same board.

## About the name

The **fd** (common potoo, *Nyctibius griseus*) is a nocturnal bird found in Brazil and across much of
Central and South America. By day it sits motionless on a branch stub, looking like a piece of broken wood,
and small slits in its eyelids let it notice movement with its eyes closed. A quiet watcher that misses
little: that is the idea behind this receiver software.

This is an independent open-source project. It is not affiliated with, sponsored by or endorsed by any
company or product that uses the name FD.

## Licence

[Apache License 2.0](LICENSE) · [third-party notices](THIRD_PARTY_NOTICES.md) · [disclaimer](DISCLAIMER.md)
