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

## Setup embutido (binário pronto)

O programa confere e prepara o computador sozinho; não é preciso copiar este repositório. Nos comandos
abaixo, use o nome do arquivo que você baixou (no Windows, comece com `.\`).

```
fd-airband setup -check     só relata; código de saída 1 se faltar algo obrigatório
fd-airband doctor           nenhum dongle? explica por quê (só lê; -v dá o detalhe, -json gera arquivo)
fd-airband setup            relata e oferece resolver cada item
fd-airband setup -dry-run   mostra cada passo e não muda nada
```

`doctor` confere, na ordem, se o programa é de 64 bits, se a biblioteca está lá, é da arquitetura certa e carrega, se o dongle tem o
driver USB certo (Windows: **WinUSB** na interface 0, instalado com o [Zadig](https://zadig.akeo.ie/); Linux: sem o driver de TV
DVB-T segurando e com regra de acesso) e o que cada driver lista. Cada problema traz os passos para corrigir. Nunca instala nem
altera nada. O relatório mostra números de série: confira antes de colar em público.

Opções: `-config <airband.json>` e `-with rtlsdr,airspy,soapy,opus,ffmpeg`.

- **Windows:** baixa as bibliotecas do RTL-SDR e do Airspy (SHA-256 conferido, sem administrador),
  oferece o `winget` para o ffmpeg e explica os passos manuais (Zadig, runtime do Visual C++). O
  `opus.dll` não é baixado.
- **Linux e Raspberry Pi OS:** executa os scripts abaixo, que estão embutidos no binário. Rode como seu
  usuário normal: o `sudo` só é chamado nos passos que precisam. Para uma conta de serviço, defina
  `FD_SDR_USER=fd`. A biblioteca RTL-SDR Blog é compilada na sua máquina.
- **macOS:** não coberto; use o `deploy/run.sh` de um clone.

Quando o receptor inicia em um terminal e falta algo obrigatório, ele oferece o setup (Enter é não) e
inicia em qualquer caso. Sem terminal, por exemplo como serviço, ele só registra uma linha.
`-no-setup-check` desliga essa checagem.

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
| renomear um dongle (serial e, se quiser, textos; o botão fica desligado sem ele) | `rtl_eeprom` (Linux: `sudo apt install rtl-sdr`; Windows: o zip do Osmocom ou do RTL-SDR Blog, no PATH ou ao lado do programa) |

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
