# Building and testing

[← README](../../README.md) · *[Português](../pt/compilacao.md)*

Requirements: Go 1.25 or newer and the [fd-sdr](https://git.jonis.com.br/jmaurin/fd-sdr) repository cloned next to this one
(`../fd-sdr`). The web interface needs no build step.

```bash
go build -o bin/fd-airband ./cmd/airband
make build                      # all platforms into bin/
make build-linux-arm64          # one platform: also linux-amd64, windows, darwin-amd64, darwin-arm64
```

```powershell
go build -o bin\fd-airband-windows-amd64.exe .\cmd\airband
```

```bash
go vet -copylocks=false ./...
go test ./...
CGO_ENABLED=1 go test -race ./...
```

Interface tests that execute JavaScript use Node.js and are skipped without it. The behaviour tests of
`run.sh` run on Linux only.

## Version and build number

The version is `MAJOR.MINOR.PATCH.BUILD` (for example `0.1.0.42`). `version/VERSION` holds the first
three numbers and is edited by hand. `version/build.num` holds the build number. **Both are
committed**, so every machine continues the same sequence, and both are embedded in every binary.

Every development build and every test run counts. Use the module's runner, which works the same on
Windows, Linux, macOS and Raspberry Pi, and advances the number once per invocation:

```bash
go run ./internal/dev test
go run ./internal/dev race
go run ./internal/dev build            # this machine
go run ./internal/dev build all
```

`make` targets call the same runner. A plain `go build` or `go test` reports the current number but
does not advance it.

Commit `version/build.num` together with your change. If two branches or machines advanced it, resolve
the conflict by keeping the **larger** number.
