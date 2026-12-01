# Instalação

[← README](../../README.pt.md) · *[English](../en/installation.md)*

Somente 64 bits: Linux x86-64 e ARM64 (inclusive Raspberry Pi OS de 64 bits), Windows x86-64 e macOS.
Leia antes o [aviso de responsabilidade](../../DISCLAIMER.pt.md): os scripts podem alterar o sistema.

| Arquivo em `deploy/` | Função |
|---|---|
| `deps.json` | a única lista de URLs, versões, somas SHA-256 e nomes de pacotes |
| `run.sh` + `lib.sh` | Linux e macOS: verificar, oferecer instalação, iniciar |
| `install-rtlsdr-blog.sh` | compila a biblioteca do RTL-SDR Blog; `--access-only` só configura o acesso |
| `install-airspy.sh`, `install-soapy.sh` | pacotes da distribuição |
| `run.ps1` + `native.ps1` | Windows: verificar, oferecer instalação, iniciar |
| `fd-airband.service` | unidade do systemd |

Nada é alterado sem um "sim" explícito (`s` ou `y`); Enter significa não. Os scripts escrevem em inglês.

## Linux e macOS

```bash
./deploy/run.sh check                  # só informa; código 1 se faltar algo obrigatório
./deploy/run.sh setup                  # verifica e oferece a instalação
./deploy/run.sh                        # verifica, oferece, compila se preciso e inicia
./deploy/run.sh run -- -listen :8091   # o que vem depois de -- vai para o receptor
FD_DRY_RUN=1 ./deploy/run.sh setup     # mostra todos os comandos sem alterar nada
```

Opções: `--config <airband.json>` e `--with rtlsdr|airspy|soapy|opus|ffmpeg|aplay`.

O instalador do RTL-SDR Blog substitui a librtlsdr da distribuição. Removê-la pode remover também
programas que dependem dela (outros decodificadores): o script os lista e pergunta de novo antes.

No macOS usa-se o Homebrew; não foi testado em hardware.

## Windows

```powershell
.\deploy\run.ps1 check
.\deploy\run.ps1 setup
.\deploy\run.ps1
```

As bibliotecas são baixadas dos endereços de `deps.json`, recusadas se o SHA-256 não conferir e
descompactadas em `%LOCALAPPDATA%\FD\native` (sem administrador). Se o dongle não usar o driver
WinUSB, o script explica como configurá-lo com o Zadig. A `opus.dll`, usada só nas saídas Opus, não é
instalada automaticamente.

## Programas opcionais

| Para | Precisa de |
|---|---|
| gravações e Icecast em Opus | libopus |
| saída MP3 | ffmpeg |
| saída para a placa de som | `aplay` (Linux) ou `ffplay` (macOS) |
| dar um serial próprio a dongles iguais | `rtl_eeprom` |

## Como serviço no Linux

A partir de um clone, depois de compilar (ajuste a arquitetura):

```bash
sudo useradd --system --home /var/lib/fd --shell /usr/sbin/nologin fd
sudo install -D -m 755 bin/fd-airband-linux-arm64 /opt/fd/airband/fd-airband
sudo install -d -o fd -g fd -m 750 /etc/fd/airband /var/lib/fd/airband
sudo cp deploy/fd-airband.service /etc/systemd/system/
sudo FD_SDR_USER=fd ./deploy/run.sh setup --config /etc/fd/airband/airband.json
sudo systemctl daemon-reload && sudo systemctl enable --now fd-airband
```

O primeiro acesso a `http://<máquina>:8090` pede a senha de administrador.
