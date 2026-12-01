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

## Versão e número de build

A versão é `MAJOR.MINOR.PATCH.BUILD` (por exemplo `0.1.0.42`). `version/VERSION` guarda os três
primeiros números e é editado à mão. `version/build.num` guarda o número do build. **Os dois são
versionados no git**, assim todas as máquinas continuam a mesma sequência, e os dois são embutidos em
todo binário.

Todo build de desenvolvimento e toda execução de testes contam. Use o executor do módulo, que funciona
igual no Windows, Linux, macOS e Raspberry Pi e avança o número uma vez por chamada:

```bash
go run ./internal/dev test
go run ./internal/dev race
go run ./internal/dev build            # esta máquina
go run ./internal/dev build all
```

Os alvos do `make` chamam o mesmo executor. Um `go build` ou `go test` direto mostra o número atual,
mas não o avança.

Faça commit de `version/build.num` junto com a sua alteração. Se dois branches ou máquinas o
avançaram, resolva o conflito ficando com o número **maior**.
