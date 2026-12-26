# FD Airband

*[Português](README.pt.md)*

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="branding/svg/logo-on-dark.svg">
    <img src="branding/svg/logo-on-light.svg" alt="fd-airband" width="420">
  </picture>
</p>

**A multichannel aviation radio receiver (VHF airband, AM/NFM) with a web interface**, written in Go.
It listens to many channels at once with inexpensive SDR receivers, records and streams the audio, and
runs on anything from a desktop to a 64-bit Raspberry Pi.

FD Airband is **inspired by [RTLSDR-Airband](https://github.com/rtl-airband/RTLSDR-Airband)**
(`rtl_airband`), but it is **not a copy or a fork of it**: it is an independent implementation, written
from scratch in Go, with no code taken from that project. It can import an existing `rtl_airband.conf` to
make moving over easier.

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

**Receive**

- **Share the dongle**: optional, off by default: an rtl_tcp and a SpyServer server publish the dongle in use to SDR++, GQRX or another program, read-only, with an allow list (Settings → Share the dongle).
- Many **AM, synchronous AM and NFM** channels at once, with 25 kHz and 8.33 kHz spacing.
- **Several receivers at the same time**, planned together: RTL-SDR, Airspy, SoapySDR, IQ files and receivers on
  other machines (`rtl_tcp`, SpyServer, SoapyRemote, SDR++ server), added by pasting their address; a **Test the connection** button
  shows the model, the span and whether your network carries the stream, and a remote receiver narrower than your
  dongles only gets the windows that fit it. Each dongle is used only when you choose it, and can be switched on and off without a restart; importing
  settings never switches one on. Until you choose one the status says **No dongle configured**. **Rename this dongle…** gives
  a dongle its own serial (and, if you want, manufacturer and product texts) with the external `rtl_eeprom`: it checks that the dongle is free,
  says the risks, saves a copy of its memory, asks you to type the new serial and reads it back; the button is off, with install
  instructions, when `rtl_eeprom` is missing.
- **Automatic scanning** when the channels do not fit in what a receiver sees at once.
- **Diversity**: a spare receiver follows the same channel on its own antenna and you hear the better one.

**Clean audio**

- Automatic squelch, **noise reduction** (three levels), impulse noise blanker, automatic whistle notch,
  voice enhancement and volume limiter.
- **Voice detection (VAD)**: openings with only noise, an empty carrier or a tone are neither recorded
  nor listed.

**Set-up that does itself**

- **Smart gain**, **frequency calibration** on a known carrier with drift tracking, and IQ correction.
- **Discovery** of active frequencies you have not configured, and **suggestions of nearby airports** with
  their frequencies.
- A built-in `setup` command that checks the computer and offers to install what is missing.
- Channel list and settings **export and import** (JSON and CSV), also between machines.

**Listen, record, share**

- **Listening in the browser** with live spectrum and waterfall, per-channel volume, exclusive solo,
  priority with ducking, a phone layout (cards or a compact list with a bottom sheet), Settings with Apply / Save / Cancel, and sound that keeps playing with the phone's screen off or the browser in the
  background (the receiver mixes the channels and the phone plays them like a radio station).
- **Several outputs** with channel routing and mixers: recordings (WAV, Opus, MP3), Icecast with channel
  tags and listener count, sound card, UDP and an external command.
- **Activity log** with playback of every transmission and, when an ADS-B source is configured, the
  aircraft that were around at that moment.
- **Activity counters kept forever** (transmissions, clips, received audio, per channel, noise floor) with
  a period filter, a chart and a reset per family that asks you to type RESET.
- **Voice transcription** (optional, with whisper.cpp on the same machine or on another one), an editable
  aviation vocabulary, text search and keyword alerts.
- **Emergency watch** on 121.5 and 243.0 MHz with alerts and forced recording; RF health and noise-floor
  alerts.

**Practical**

- Interface in English, Portuguese and Spanish, with an admin password, ten colour themes, five layouts (Standard,
  Sidebar menu, Accordion, Wizard flow, Central hub) and two densities, chosen in Settings > Appearance and kept in the
  browser. Embedded in a host application, the page wears the host's colours, layout and density, live, and hides
  those settings; it scrolls as one document in every layout.
- A single binary, no cgo; HTTP and WebSocket API; it can be [embedded in another Go application](docs/en/embedding.md).
- Imports existing `rtl_airband.conf` files.


## What is different

| | FD Airband | The usual command-line airband receiver |
|---|---|---|
| Configuration | web interface, applied while running | text file and restart |
| Monitoring | live spectrum, waterfall, listening in the browser | external players |
| Several dongles | planned automatically, scan and diversity | configured by hand |
| Empty openings | removed by voice detection | recorded |
| Audio clean-up | noise reduction, blanker, notch, voice enhancement | basic filters |
| Gain and frequency error | adjusted and calibrated automatically | set by hand |
| After the fact | searchable activity log, playback, transcription | audio files |
| CPU on a Raspberry Pi 3B+ | 20–47 % less with one channel or scanning; about the same with 8 channels | reference |
| Memory | about 50 MB | about 14 MB |

## Quick start

**Ready-made programs** for Windows x64, Linux x64 and Linux ARM64 are on the
[releases page](https://github.com/jmceara/fd-airband/releases) (see [Running a ready-made binary](#running-a-ready-made-binary)).

To build from source: clone both repositories **side by side** and build (Go 1.25 or newer, 64-bit):

```bash
git clone https://github.com/jmceara/fd-sdr.git
git clone https://github.com/jmceara/fd-airband.git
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

You downloaded a program such as `fd-airband-windows-amd64.exe` and do not want to compile anything.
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

## Troubleshooting: diagnostic commands

None of these starts the receiver or changes anything unless it says so.

| Command | What it does |
|---|---|
| `fd-airband doctor` (or `-check`) | Explains why no dongle is found and **only reads**: 64-bit program, library present, right architecture and loads, USB driver (Windows: **WinUSB** on interface 0, installed with [Zadig](https://zadig.akeo.ie/); Linux: no DVB-T television driver holding the dongle, access rule), and what each driver then lists, with the steps to fix each problem. Exit code 1 when something stops a wanted dongle. |
| `fd-airband doctor -v` | Also lists every place searched for a library, and the environment. |
| `fd-airband doctor -json` | The same report as JSON, for a bug report (it shows dongle serial numbers: check before pasting it in public). |
| `fd-airband doctor -lib <file or folder>` | Check a library that is not in the usual places. |
| `fd-airband setup -check` | Reports what is missing; `-dry-run` shows every step and changes nothing; `-with rtlsdr,airspy,soapy,opus,ffmpeg` also checks those. |
| `fd-airband -no-setup-check` | Start without the check of the libraries and drivers. |
| `fd-airband -h` | Every command and option. |

The tool [`sdrprobe`](https://github.com/jmceara/fd-sdr) does the same from the driver library: `sdrprobe -list` lists the
receivers and `sdrprobe -doctor` explains why none is found.

## Letting another receiver use a dongle

A host application can hand `Receiver.Provider()` to a second receiver (for example a datalink decoder) so it uses a
dongle this receiver holds, when its channels fit in the window the dongle is tuned to and the dongle does not scan.
It is not recommended, and the interface shows a notice while a share is in use. A receiver whose channels do not fit
may take turns (3 seconds of every 10, never while a squelch is open); several frequency bands are visited one per
slice, and the notice says how little time each one gets. See the `share` package of fd-sdr.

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

First public release. Verified: the automated tests, use with RTL-SDR and with simulated signals,
installation through the scripts on a clean Debian (x86-64 and ARM64) and on a Raspberry Pi 4.
**Not yet verified:** the Windows package on a freshly installed computer, and macOS on hardware.

## Performance

CPU use against a widely used airband receiver written in C, measured on a Raspberry Pi 3B+ with version 0.1.0.102 (December
2026). Both programs used the same dongle (RTL-SDR), channels and gain, one at a time: 3 repetitions
of 60 s after 30 s of warm-up. CPU is % of one core, all threads; the difference is ours compared with
it.

| Clock | Scenario | FD Airband | C receiver | Difference |
|---|---|---|---|---|
| fixed at 1.2 GHz | 1 channel | 6.1 % | 11.5 % | **−47 %** |
| | 8 channels (2.048 MS/s) | 14.7 % | 14.3 % | +3 % |
| | scan of 6 channels | 7.2 % | 11.8 % | **−39 %** |
| default governor (`ondemand`) | 1 channel | 10.7 % | 13.8 % | **−22 %** |
| | 8 channels | 20.4 % | 19.3 % | +6 % |
| | scan of 6 channels | 11.5 % | 14.4 % | **−20 %** |

- No samples were dropped in any run, by either program.
- Memory: FD Airband 49–56 MB, the C receiver 14 MB (about 3.5–4 times).
- The antenna was live, so the two programs did not hear the same transmissions; with 8 channels this
  moves our number by about ±0.5 point between repetitions.
- With 8 channels the remaining difference includes discovery and RF health (0.7 point), which
  the C receiver does not have; each of our channels also goes through a 70 dB channel filter, while
  the C receiver uses one bin of its FFT.
- A one-hour run was not repeated with this version (the last one was on a Raspberry Pi 4 with
  0.1.0.22: no drops, flat memory).
- With the default governor the previous version (0.1.0.22) used 1.7–2.4 times this CPU on the same board.

## Licence

[Apache License 2.0](LICENSE) · [third-party notices](THIRD_PARTY_NOTICES.md) · [disclaimer](DISCLAIMER.md)
