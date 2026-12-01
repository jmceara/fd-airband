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

## First run

1. Open `http://localhost:8090` and create the admin password.
2. The assistant lists the receivers found; accept them.
3. Add channels on the **Channels** tab. You can import an `rtl_airband.conf` instead.

### Which dongles are used

The receiver opens only the dongles that are in its configuration **and switched on**. It never picks
one by itself: choose each one in the **Devices** tab. Importing an `rtl_airband.conf` adds the
dongle the file names **switched off**.

Every configured dongle has a **Use for listening** switch. Switching it off releases that dongle at
once, and switching it on opens it again. The other dongles keep working and nothing is restarted.


## The tabs

- **Listen:** spectrum, waterfall and channel cards. Tap the speaker to hear a channel in the browser;
  *Solo* keeps only that one. A priority channel (★) lowers the others while it talks. Click the spectrum
  for details; right-click to add a channel there.
- **Channels:** add, edit and remove. **Advanced mode** shows squelch and voice options; everything is
  automatic by default.
- **Activity:** past transmissions, with playback and download.
- **Devices:** gain, frequency correction, IQ correction and, where supported, the antenna feed
  (bias-tee). **Read the disclaimer before enabling it.** `rtl_tcp` receivers are added here.
- **Outputs:** create recordings, Icecast streams, sound card, UDP or command outputs, and tick which
  channels each one receives.
- **Settings:** retention, browser audio quality, waterfall options, emergency channel and mixers.

If the channels spread wider than the receivers can see at once, the receiver scans between groups.
