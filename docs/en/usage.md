# Using it

[← README](../../README.md) · *[Português](../pt/uso.md)*

## Command line

```
fd-airband -config airband.json -data ./data -listen :8090
```

| Flag | Meaning |
|---|---|
| `-config` | configuration file (default `airband.json`, created when missing; env `AIRBAND_CONFIG`) |
| `-data` | activity database and relative recording folders (default: the folder of the config; env `AIRBAND_DATA`) |
| `-listen` | listening address, overrides `web.listen` |
| `-cpuprofile` | write a CPU profile of the run to this file (`go tool pprof`), completed at shutdown |
| `-version` | print the version |

### Board profile and CPU use

At start the receiver reads the board model (`/proc/device-tree/model`) and picks a profile:

| Board | Go processors (`GOMAXPROCS`) | Spectrum bin | Spectrum frame cap |
|---|---|---|---|
| Raspberry Pi 3 / Zero 2 | starts at 1 | 250 Hz | 10 per second |
| Raspberry Pi 4 / 400 / CM4 | starts at 1 | 125 Hz | 20 per second |
| Raspberry Pi 5 / CM5 | starts at 1 | 125 Hz | 30 per second |
| anything else | Go default (one per CPU) | 125 Hz | 30 per second |

On a Raspberry Pi the receiver runs with one Go processor and adds one while its signal processing
uses more than 60 % of them (and gives it back below 30 %): with idle processors the Go scheduler
spends more CPU waking them than many channels cost. Setting `GOMAXPROCS` in the environment turns
this off and uses your value. A host application that embeds the receiver keeps its own setting.

Other things that keep the CPU low and that you can see in **Devices**: a channel whose squelch has
been shut for a second skips its voice enhancement until it opens again (the audio that comes out is
the same), and the spectrum is computed only while someone watches it.

## First run

1. Open `http://localhost:8090` and create the admin password.
2. The assistant lists the receivers found; accept them.
3. "Suggest nearby airports" lists the airports around the station with their tower, ground, ATIS and approach
   frequencies; the nearest one comes checked, so "Add" configures it at once. Without a known position, type it
   (latitude, longitude) once: it is saved as `station`. You can also add channels by hand on the **Channels** tab or
   import an `rtl_airband.conf`.

### Which dongles are used

The receiver opens only the dongles that are in its configuration **and switched on**. It never picks
one by itself: choose each one in the **Devices** tab. Importing an `rtl_airband.conf` adds the
dongle the file names **switched off**. Until you have chosen one, the status says **No dongle configured**
and nothing is opened.

Every dongle card has a **Rename this dongle…** button. It changes the identity the dongle announces on USB (its
**serial** and, if you want, its manufacturer and product texts) by writing the dongle's own memory (EEPROM) with the
external `rtl_eeprom` program: useful when identical dongles share the serial `00000001`. The button is off, with
instructions for your system, when `rtl_eeprom` is not installed. After you press it the receiver first checks that the
dongle is **free** (not held by this or another receiver, no program such as dump1090 running, and it opens) and says who
holds it when it is not; a dongle this receiver itself uses can be released for the change (its switch stays off
afterwards). Only then are the risks shown: **it writes the dongle itself, it can leave it with a wrong identity, the
new serial shows only after you unplug and plug it in again, other software configured with the old serial stops finding
it, and there is no undo except writing the old values** (a copy of the whole memory is saved first, in
`<data>/eeprom-backup`). You type the serial the dongle will have to confirm. After the replug, **Check now** looks for the new
serial and points the saved settings at it.

Every configured dongle has a **Use for listening** switch. Switching it off releases that dongle at
once, and switching it on opens it again. The other dongles keep working and nothing is restarted.

A configured dongle that is no longer plugged in (you swapped it for another) stays on the **Devices**
tab with the status **Unplugged**. The **Show** list above the cards chooses between *All configured
dongles* and *Only dongles plugged in now* (the choice is kept in the browser; hidden dongles keep their
saved settings). To delete the saved settings of an unplugged dongle, press **Remove configuration**
(twice to confirm); if you plug it in again it is offered as a new dongle.

Nothing is typed on this tab. The **Found on this computer** card at the top counts the devices and has
**Refresh**, which looks again for a dongle just plugged in. A dongle held by another program (or by the
other receiver of the host application) is never taken: its **Use for Airband…** button opens a dialog that
recommends a free dongle by name, with a **Use it instead** button. A remote receiver is added by choosing
its type first (rtl_tcp, SpyServer, SoapyRemote, SDR++ server); only then is the address asked for, host and
port only, and the scheme is written for you. **Test the connection** connects for a few seconds and shows the
receiver's model, its tuning range, the stream it would send, the span it shows and whether your network carries it
(2.048 MS/s in 8-bit samples needs about 33 Mbit/s); a receiver already in use here is not tested again (an
rtl_tcp server takes one client). A remote receiver's card shows its address (passwords hidden), its maximum span
and, once it streams, the network: **Slow network** means less than 90 % of the stream arrives or blocks are lost
on the way. A remote receiver narrower than your dongles only gets the windows that fit it. An SDR++ server streams
the rate and gain chosen on that computer, and takes one client at a time.


### Adding channels and Solo

The channel form stays hidden until you ask for it: **+ Add channel**, **Edit** on a channel, or a
right-click on the spectrum. It closes when the channel is saved and a short confirmation is shown.

Every channel (card, phone tile, table row) has a pencil (edit) and a bin (delete). The bin always asks first, naming the channel; nothing is deleted until you answer Delete.

**Solo** (on each channel card, and under each channel on a phone) leaves only that channel playing in
the browser: every other listening choice is switched off. Press it again to release the solo, or
choose another channel to hear it too.

## The tabs

- **On a phone:** play (▶) starts every enabled channel (at most 16) and pause stops them all; tap one channel to hear
  only it. The sound keeps playing with the screen off, a few seconds behind the air (Settings, "Keep playing with the
  screen off"). Settings > Listen page > "Layout on a phone" picks **Cards** (default: the same cards as on a wide
  screen, one per row) or **Compact list** (one line per channel; tapping it opens a sheet from the bottom with Listen,
  Solo, the volume, the last activity, Edit and Delete).
- **Channel columns:** below the waterfall the channel cards take 3 columns on a wide screen, 2 on a medium one and 1 on
  a phone, by the width of the page itself. Settings > Listen page > "Channel columns on wide screens" can fix 2 or 3.
- **Listen:** spectrum, waterfall and channel cards. Tap the speaker to hear a channel in the browser;
  *Solo* keeps only that one. A priority channel (★) lowers the others while it talks. Click the spectrum
  for details; right-click to add a channel there. One band is shown at a time, as tall as the screen
  allows; the other bands of a scanning dongle wait in tabs above it (a dot while the dongle is there,
  "talking" while one of their channels is open). *Follow talk* moves to a band where somebody talks,
  stays while a channel there is open and changes at most once every 10 s; choosing a tab turns it off.
  The scale and colours follow the noise floor by themselves; with **Manual levels** (Settings) sliders
  beside the spectrum and the waterfall set them, saved in the configuration.
- **Channels:** add, edit and remove. Every list of channels (cards, table, pickers) is ordered by frequency, then
  by name; the bands and the windows of a dongle are listed from the lowest frequency up. Two channels may share a
  frequency (AM and NFM, say); the form warns about it and the table marks both as *Repeated*, but nothing blocks it,
  and each one is received and logged on its own. **Advanced mode** shows squelch and voice options; everything is
  automatic by default. "Diversity (two antennas)", off by default, asks for a second receiver on the
  channel: when a dongle is left over after every group of channels has one, it receives the channel too,
  on its own antenna, and every 20 ms you hear the one with the better signal (a change of antenna fades
  over 5 ms and needs a 2 dB better signal, so it is not heard). The channel stays one channel: one
  recording, one alert, one row in Activity. Its card shows the dongle heard now ("Antenna: dongle 2").
- **Activity counters** (top of **Activity**): transmissions, audio clips, received audio time, average
  length, channels with traffic, emergency openings, transcripts and alert-word hits, a chart of the
  transmissions per hour, day or month, a table per channel and the noise floor (rises, the largest, time
  risen, average floor of each dongle). Pick the period above them: today, a day (with a calendar coloured
  by traffic), a month, a year, a range of hours or any two moments. The counters are kept forever, apart
  from the log: its retention does not touch them. Each family (totals, per channel, noise floor) has its
  own **Reset…** button and **Reset all counters…** clears them all; both ask you to type RESET first and
  show from when each family counts.
- **Activity:** past transmissions, with playback and download. When the receiver runs inside an application
  that tracks aircraft (ADS-B), each transmission also shows the aircraft that were near the channel when it
  began, and the list can be filtered by a callsign or an ICAO address. It is an indication of who may have
  spoken, never a confirmation. The channel's position (latitude, longitude, radius) is set in its advanced
  settings; without one, the station's position is used.
- **Devices:** gain, frequency correction, IQ correction and, where supported, the antenna feed
  (bias-tee). **Read the disclaimer before enabling it.** Remote receivers are added here (type first,
  then the address).
  "Calibrate on a known carrier" measures the dongle's frequency error: right-click (on the spectrum) the
  carrier of a station whose frequency you know, such as an ATIS or a VOLMET, choose "Calibrate on this
  carrier", check the frequency and press Measure while it is on the air; "Use" writes the correction.
  In Advanced mode two automatic features can be switched off, both on by default: "Smart gain" (with
  Gain on Automatic, the receiver lowers the gain of an RTL-SDR while it overloads and raises it while
  weak signals drown in the converter's noise) and "Follow frequency drift" (the correction follows the
  slow drift measured on the strong transmissions, at most 2 PPM a day).
- **Outputs:** create recordings, Icecast streams, sound card, UDP or command outputs, and tick which
  channels each one receives.
- **Settings:** one panel per area, picked on the left (a row of buttons on a narrow screen), with a search box that
  finds a setting by its name or its help text. A bar at the bottom says whether there are changes: *No pending
  changes*, *Changed, not applied yet* or *Applied, not saved*. **Apply** uses the changes now without saving them (a
  restart goes back to the saved settings), **Save** applies and keeps them, **Cancel** undoes everything since the last
  save. Mixers, the waterfall options, the copy to another machine and the counter resets act at once, as before.
  *Data and danger zone* resets the Activity counters (totals, per channel, noise floor, or all of them; each asks you to
  type RESET).
  The areas: retention, browser audio quality, waterfall options, emergency channel, mixers and voice transcription
  (where it runs, language, channels, alert words; a line shows whether it is ready, transcribing or paused because
  reception needs the processor). Transcripts appear under the channel name in **Activity**, where you can search the
  text and show only the transmissions that have text. When a transcript contains an alert word (MAYDAY and PAN PAN
  always, unless you turn them off, plus your own words and callsigns), a red banner appears on **Listen** and
  **Activity** and the row is marked.
  121.500 and 243.000 MHz are emergency watch channels by themselves (any channel can be marked in its
  advanced settings): their card carries an Emergency badge that turns red while they talk, each opening
  raises an alert (forwarded by the host application, for example by MQTT or a webhook) and is recorded
  even when no output records the channel. In Advanced mode, Settings → Alerts switches the automatic
  watches: emergency alerts and recording (on by default), aircraft nearby (on, 50 km) and "Keep the IQ of
  each opening" (off; 2 s before to 2 s after every opening, for debugging, listed by `GET iq-snippets`).
  Three more automatic features have their switch there:
  - "Suggest active frequencies" (on): frequencies inside the band the dongles already receive that no
    channel has, and that are heard again and again, show up under the channel table in the Channels tab
    ("118.875 MHz heard 12× today"), with Add (opens the channel form with the frequency) and Dismiss.
  - "Keep only openings with a voice" (off): an opening without a voice — an empty carrier, noise, a steady
    tone — is neither recorded nor listed in Activity. Each channel can say otherwise in its advanced
    settings ("Voice detection"); emergency channels are never filtered. With it on, "Least audio to count as a voice"
    (1.5 s by default) drops an opening with less audio than that, and a frequency heard for less time is not suggested.
  - "Watch the noise floor (RF health)" (on, 6 dB within 10 minutes): when the noise of a dongle or a
    channel rises suddenly — new interference, a broken antenna, a dead amplifier — the status line says
    so and the dongle's card shows the rise next to its noise floor. Gain steps and new corrections are
    not mistaken for a fault.

  **Copy to another machine** (Settings): *Download file* saves the channels (in frequency order), the settings, the mixers and
  outputs and, if ticked, the dongles (matched by serial number) as one JSON file; *Choose a file* loads one, shows what it would
  add, update and skip, and only *Apply* saves it (*Add* updates a channel that has the same frequency and mode; *Replace* swaps
  the lists and asks first). Passwords, pipe outputs and the web login are never in the file, and imported outputs arrive
  switched off. The channels alone can also be saved as a spreadsheet (*Channels as a spreadsheet (CSV)*: frequency, name, mode,
  spacing, priority, squelch), and a CSV file chosen with *Choose a file* is loaded the same way, row by row; a bad row is
  left out and named.

If the channels spread wider than the receivers can see at once, the receiver scans between groups.
