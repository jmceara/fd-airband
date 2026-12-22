# Installation

[← README](../../README.md) · *[Português](../pt/instalacao.md)*

64-bit systems only: Linux x86-64 and ARM64 (including Raspberry Pi OS 64-bit), Windows x86-64 and macOS.
Read the [disclaimer](../../DISCLAIMER.md) first: the scripts can change your system.

| File in `deploy/` | Role |
|---|---|
| `deps.json` | the only list of URLs, versions, SHA-256 sums and package names |
| `run.sh` + `lib.sh` | Linux and macOS: check, offer to install, start |
| `install-rtlsdr-blog.sh` | builds the RTL-SDR Blog library; `--access-only` sets up device access |
| `install-airspy.sh`, `install-soapy.sh` | distribution packages |
| `run.ps1` + `native.ps1` | Windows: check, offer to install, start |
| `fd-airband.service` | systemd unit |

Nothing is changed without an explicit yes (`y`, or `s` for "sim"); Enter means no.

## Built-in setup (ready-made binary)

The program checks and prepares the computer by itself; no copy of this repository is needed. In the
commands below, use the name of the file you downloaded (on Windows, start it with `.\`).

```
fd-airband setup -check     report only; exit code 1 if something required is missing
fd-airband setup            report and offer to fix each item
fd-airband setup -dry-run   show every step and change nothing
fd-airband doctor           no dongle found? explains why (reads only; add -v for detail, -json for a file)
```

`doctor` checks, in order, that the program is 64-bit, that the library is there, is the right architecture and loads, that
the dongle has the right USB driver (Windows: **WinUSB** on interface 0, installed with [Zadig](https://zadig.akeo.ie/);
Linux: no DVB-T television driver holding it, and an access rule) and what each driver then lists. Each problem comes
with the steps to fix it. It never installs or changes anything. The report shows dongle serial numbers: check them
before pasting it in public.

Options: `-config <airband.json>` and `-with rtlsdr,airspy,soapy,opus,ffmpeg`.

- **Windows:** downloads the RTL-SDR and Airspy libraries (SHA-256 checked, no administrator rights),
  offers `winget` for ffmpeg and explains the manual steps (Zadig, Visual C++ runtime). `opus.dll` is
  not downloaded.
- **Linux and Raspberry Pi OS:** runs the scripts below, which are embedded in the binary. Run it as your
  normal user: `sudo` is called only for the steps that need it. For a service account, set
  `FD_SDR_USER=fd`. The RTL-SDR Blog library is compiled on your machine.
- **macOS:** not covered; use `deploy/run.sh` from a clone.

When the receiver starts in a terminal and something required is missing, it offers the setup (Enter
means no) and starts in either case. Without a terminal, for example as a service, it only logs one
line. `-no-setup-check` turns this off.

## Linux and macOS

```bash
./deploy/run.sh check                  # report only; exit code 1 if something required is missing
./deploy/run.sh setup                  # check and offer to install
./deploy/run.sh                        # check, offer, build if needed, start
./deploy/run.sh run -- -listen :8091   # arguments after -- go to the receiver
FD_DRY_RUN=1 ./deploy/run.sh setup     # show every command, change nothing
```

Options: `--config <airband.json>` and `--with rtlsdr|airspy|soapy|opus|ffmpeg|aplay`.

The RTL-SDR Blog installer replaces the distribution's librtlsdr. Removing it can also remove programs
that depend on it (other decoders): the script lists them and asks again before doing so.

macOS uses Homebrew and has not been tested on hardware.

## Windows

```powershell
.\deploy\run.ps1 check
.\deploy\run.ps1 setup
.\deploy\run.ps1
```

Libraries are downloaded from the addresses in `deps.json`, refused if the SHA-256 differs, and unpacked
into `%LOCALAPPDATA%\FD\native` (no administrator rights). If your dongle does not use the WinUSB
driver, the script explains how to set it with Zadig. `opus.dll`, needed only for Opus outputs, is not
installed automatically.

## Optional programs

| For | Needs |
|---|---|
| Opus recordings and Icecast streams | libopus |
| MP3 output | ffmpeg |
| sound card output | `aplay` (Linux) or `ffplay` (macOS) |
| renaming a dongle (its serial, optionally its texts; the button stays off without it) | `rtl_eeprom` (Linux: `sudo apt install rtl-sdr`; Windows: the Osmocom or RTL-SDR Blog zip, in PATH or next to the program) |

## Running as a Linux service

From a clone, after building (adjust the architecture):

```bash
sudo useradd --system --home /var/lib/fd --shell /usr/sbin/nologin fd
sudo install -D -m 755 bin/fd-airband-linux-arm64 /opt/fd/airband/fd-airband
sudo install -d -o fd -g fd -m 750 /etc/fd/airband /var/lib/fd/airband
sudo cp deploy/fd-airband.service /etc/systemd/system/
sudo FD_SDR_USER=fd ./deploy/run.sh setup --config /etc/fd/airband/airband.json
sudo systemctl daemon-reload && sudo systemctl enable --now fd-airband
```

The first visit to `http://<host>:8090` asks for the admin password.
