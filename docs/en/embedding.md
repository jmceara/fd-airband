# Embedding in another application

[← README](../../README.md) · *[Português](../pt/integracao.md)*

The package `app` assembles the whole receiver; the standalone binary is a thin wrapper around it.

```go
rec, err := app.New(app.Options{
	ConfigPath: "/path/airband.json",
	DataDir:    "/path/data",
	Standalone: false, // the host application authenticates every request
	Logf:       log.Printf,
})
if err != nil {
	return err
}
defer rec.Close()
mux.Handle("/airband/", http.StripPrefix("/airband", rec.Handler()))
```

Both modules must be in your `go.mod` (use `replace` to local clones until versions are published).
Only 64-bit platforms are supported: guard the import with build tags if your host also builds for 32-bit.

## Aircraft and alerts from the host

Two optional `app.Options` connect the receiver to what the host application knows:

- `Aircraft watch.AircraftSource`: `Aircraft() []watch.Aircraft` returns the aircraft the host tracks now (`Hex`,
  `Callsign`, `Lat`, `Lon`, `AltFt`, `Seen`). It is called on the activity log's goroutine at every opening, so it must
  answer from memory. When the same value also implements `watch.StationSource` (`Station() (lat, lon, ok)`), channels
  without an `area` use the station position, which is also the centre of the nearby-airport suggestions when the
  configuration has no `station`. With it, every transmission stores the aircraft near its channel
  (`watch.aircraft`); without it the feature is absent and the UI hides it.
- `Alerts watch.AlertSink`: receives a `watch.Alert` for every opening and closing of an emergency watch channel
  (`Channel`, `Label`, `FreqHz`, `Open`, `At`, `Duration`, `LevelDB`, `SNRDB`…) so the host can forward it (MQTT,
  webhook). It runs on its own goroutine; a panic is recovered and counted.

Neither makes the receiver depend on the host: both are interfaces of this module.

## Contract with the host

- **Authentication:** with `Standalone: false` the built-in login is off. **The host must protect
  `/airband/api/**`**, WebSockets included.
- **Mount path:** the interface must be loaded from a URL ending in `/` (redirect `/airband` to `/airband/`).
- **Embedded view:** load it as `/airband/?embed=1` (optionally `&theme=dark|light` and
  `&lang=en|pt|es`). In this mode, when the page is on the same origin:
  - it reads the host's token from `sessionStorage["jwt_token"]` and sends it as
    `Authorization: Bearer` and as `?token=` on WebSockets;
  - on a `401` it sends the whole window to `/login.html`;
  - it wears the host page's look, followed live: its colour tokens (`--bg`, `--surface`, `--text`, `--accent`
    and the rest), its `data-layout` (with `sidebar` the tabs become a menu beside the content on wide screens) and
    its `data-density`; the Appearance settings are hidden, since the host owns them;
  - the frame's document is the only scroller: no panel of the page has a vertical scroll bar of its own, so the host
    should give the frame the height of its area and let the frame scroll.
- **Receivers used by other programs:** the host can reserve them (`device.ExternalClaim`), so the
  receiver never opens them.
- **Shutdown:** call `Close`; it ends WebSockets, releases the receivers and flushes recordings.

See `app.Options` for every field.
