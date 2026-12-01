# Compilação e testes

[← README](../../README.pt.md) · *[English](../en/building.md)*

Requisitos: Go 1.25 ou mais novo e o repositório [fd-sdr](https://git.jonis.com.br/jmaurin/fd-sdr) clonado ao lado deste
(`../fd-sdr`). Não há etapa de build para a interface web.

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

Os testes da interface que executam JavaScript usam o Node.js e são pulados sem ele. Os testes de
comportamento do `run.sh` rodam somente no Linux.
