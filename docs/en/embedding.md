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

## Contract with the host

- **Authentication:** with `Standalone: false` the built-in login is off. **The host must protect
  `/airband/api/**`**, WebSockets included.
- **Mount path:** the interface must be loaded from a URL ending in `/` (redirect `/airband` to `/airband/`).
- **Embedded view:** load it as `/airband/?embed=1` (optionally `&theme=dark|light` and
  `&lang=en|pt|es`). In this mode, when the page is on the same origin:
  - it reads the host's token from `sessionStorage["jwt_token"]` and sends it as
    `Authorization: Bearer` and as `?token=` on WebSockets;
  - on a `401` it sends the whole window to `/login.html`;
  - it follows the host page's theme.
- **Receivers used by other programs:** the host can reserve them (`device.ExternalClaim`), so the
  receiver never opens them.
- **Shutdown:** call `Close`; it ends WebSockets, releases the receivers and flushes recordings.

See `app.Options` for every field.
