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
