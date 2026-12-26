# FD Airband

*[English](README.md)*

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="branding/svg/logo-on-dark.svg">
    <img src="branding/svg/logo-on-light.svg" alt="fd-airband" width="420">
  </picture>
</p>

**Receptor multicanal de rádio de aviação (banda aérea VHF, AM/NFM) com interface web**, escrito em Go.
Ouve vários canais ao mesmo tempo com receptores SDR baratos, grava e transmite o áudio, e roda de um
computador comum a um Raspberry Pi de 64 bits.

O FD Airband é **inspirado no [RTLSDR-Airband](https://github.com/rtl-airband/RTLSDR-Airband)**
(`rtl_airband`), mas **não é uma cópia nem um fork dele**: é uma implementação independente, escrita do
zero em Go, sem nenhum código daquele projeto. Ele importa um `rtl_airband.conf` existente para facilitar
a mudança.

> [!WARNING]
> **Este software foi criado com ferramentas de inteligência artificial. Não há garantia alguma, e o uso é
> inteiramente por sua conta e risco.** Não pode ser usado para fins de aviação ou de segurança.
> Receber, gravar ou compartilhar comunicações de rádio pode ter restrições onde você mora: cumprir a lei
> é responsabilidade sua. Leia o [aviso completo](DISCLAIMER.pt.md).

![Tela Ouvir: espectro, waterfall e canais](docs/images/listen.png)
*Tela Ouvir. Os sinais e canais dos screenshots são simulados.*

| ![Registro de atividade](docs/images/activity.png) | ![Saídas de áudio](docs/images/outputs.png) |
|---|---|
| Registro das transmissões, com reprodução | Para onde vai o áudio de cada canal |

[Ver todos os screenshots](docs/pt/screenshots.md)

## O que faz

**Recepção**

- **Compartilhar o dongle**: opcional, desligado por padrão: servidores rtl_tcp e SpyServer publicam o dongle em uso para SDR++, GQRX ou outro programa, somente leitura, com lista de permitidos (Configurações → Compartilhar o dongle).
- Vários canais **AM, AM síncrono e NFM** ao mesmo tempo, com espaçamento de 25 kHz e 8,33 kHz.
- **Vários receptores ao mesmo tempo**, planejados em conjunto: RTL-SDR, Airspy, SoapySDR, arquivos IQ e receptores
  em outras máquinas (`rtl_tcp`, SpyServer, SoapyRemote, servidor SDR++), adicionados colando o endereço; o botão **Testar conexão**
  mostra o modelo, a faixa e se a sua rede aguenta o fluxo, e um receptor remoto mais estreito que os seus dongles só
  recebe as janelas que cabem nele. Cada dongle só é usado quando você o escolhe, e liga e desliga sem reiniciar; importar configurações nunca
  liga um dongle. Enquanto você não escolher um, o estado diz **Nenhum dongle configurado**. **Renomear este dongle…** dá a um dongle
  um serial próprio (e, se quiser, textos de fabricante e produto) com o `rtl_eeprom` externo: confere se o dongle está livre, diz os
  riscos, salva uma cópia da memória dele, pede que você digite o serial novo e o relê; o botão fica desligado, com instruções de
  instalação, quando falta o `rtl_eeprom`.
- **Varredura automática** quando os canais não cabem na faixa que o receptor enxerga de uma vez.
- **Diversidade**: um receptor sobrando acompanha o mesmo canal em outra antena e você ouve o melhor.

**Áudio limpo**

- Squelch automático, **redução de ruído** (três níveis), supressor de ruído impulsivo, filtro automático
  de assobios, realce de voz e limitador de volume.
- **Detector de voz (VAD)**: aberturas só com ruído, portadora vazia ou tom não são gravadas nem listadas.

**Ajustes que se fazem sozinhos**

- **Ganho inteligente**, **calibração de frequência** numa portadora conhecida com acompanhamento da
  deriva, e correção de IQ.
- **Descoberta** de frequências ativas que você não configurou e **sugestão de aeroportos próximos** com
  suas frequências.
- Comando `setup` embutido, que confere o computador e oferece instalar o que falta.
- **Exportação e importação** de canais e configurações (JSON e CSV), inclusive entre máquinas.

**Ouvir, gravar, compartilhar**

- **Escuta no navegador** com espectro e waterfall ao vivo, volume por canal, solo exclusivo, prioridade
  com atenuação dos demais, layout para celular (cartões ou lista compacta com folha de baixo), Configurações com Aplicar / Salvar / Cancelar e som que continua com a tela do celular apagada ou o navegador em segundo plano
  (o receptor mistura os canais e o celular toca como uma rádio).
- **Várias saídas** com escolha de canais e mixers: gravação (WAV, Opus, MP3), Icecast com etiquetas de
  canal e contagem de ouvintes, placa de som, UDP e comando externo.
- **Registro de atividade** com reprodução de cada transmissão e, com uma fonte ADS-B configurada, as
  aeronaves que estavam por perto naquele momento.
- **Contadores de atividade guardados para sempre** (transmissões, clipes, áudio recebido, por canal, piso
  de ruído) com filtro de período, gráfico e zerar por família que pede para digitar RESET.
- **Transcrição de voz** (opcional, com whisper.cpp na própria máquina ou em outra), vocabulário
  aeronáutico editável, busca no texto e alertas por palavra.
- **Vigia de emergência** em 121,5 e 243,0 MHz com alerta e gravação obrigatória; saúde de RF e alerta de
  piso de ruído.

**Na prática**

- Interface em inglês, português e espanhol, com senha de administrador, dez temas de cores, cinco layouts (Padrão,
  Menu lateral, Acordeão, Assistente, Central) e duas densidades, escolhidos em Configurações > Aparência e guardados
  no navegador. Embutida em uma aplicação hospedeira, a página veste as cores, o layout e a densidade do hospedeiro, ao
  vivo, e oculta essas configurações; ela rola como um documento só em todos os layouts.
- Um único binário, sem cgo; API HTTP e WebSocket; pode ser [embutido em outra aplicação Go](docs/pt/integracao.md).
- Importa configurações `rtl_airband.conf` existentes.


## O que é diferente

| | FD Airband | O receptor airband comum, de linha de comando |
|---|---|---|
| Configuração | interface web, aplicada em funcionamento | arquivo de texto e reinício |
| Acompanhamento | espectro, waterfall e escuta no navegador | programas externos |
| Vários dongles | planejados automaticamente, varredura e diversidade | configurados à mão |
| Aberturas vazias | eliminadas pelo detector de voz | gravadas |
| Limpeza do áudio | redução de ruído, supressor, notch, realce de voz | filtros básicos |
| Ganho e erro de frequência | ajustados e calibrados automaticamente | definidos à mão |
| Depois do fato | registro pesquisável, reprodução, transcrição | arquivos de áudio |
| CPU num Raspberry Pi 3B+ | 20 a 47 % menos com um canal ou em varredura; parecido com 8 canais | referência |
| Memória | cerca de 50 MB | cerca de 14 MB |

## Começo rápido

**Programas prontos** para Windows x64, Linux x64 e Linux ARM64 estão na
[página de releases](https://github.com/jmceara/fd-airband/releases) (veja [Usando um binário pronto](#usando-um-binário-pronto)).

Para compilar do código-fonte: clone os dois repositórios **lado a lado** e compile (Go 1.25 ou mais novo, 64 bits):

```bash
git clone https://github.com/jmceara/fd-sdr.git
git clone https://github.com/jmceara/fd-airband.git
cd fd-airband
```

Linux ou macOS (o script confere o que falta, pergunta antes de instalar, compila e inicia):

```bash
./deploy/run.sh
```

Windows (PowerShell):

```powershell
.\deploy\run.ps1 setup
go build -o bin\fd-airband-windows-amd64.exe .\cmd\airband
.\deploy\run.ps1
```

Abra `http://localhost:8090` e crie a senha de administrador.

## Usando um binário pronto

Você baixou um programa como `fd-airband-windows-amd64.exe` e não quer compilar nada. Prepare o
computador uma vez e depois é só executar. Só há suporte a sistemas de 64 bits.

### Windows

Coloque o `.exe` em uma pasta própria. O receptor grava o `airband.json`, o registro de atividade e, por
padrão, as gravações na pasta de onde é iniciado.

**Atalho:** `.\fd-airband-windows-amd64.exe setup` mostra o que falta e oferece fazer os passos 1 e
4 por você (o programa também oferece isso ao iniciar). O Zadig continua manual.

**1. Biblioteca do RTL-SDR** (obrigatória para dongles RTL-SDR)

1. Baixe o `Release.zip` da versão **V1.4.0** nas
   [releases do RTL-SDR Blog](https://github.com/rtlsdrblog/rtl-sdr-blog/releases/tag/V1.4.0).
2. Aperte `Win+R`, digite `%LOCALAPPDATA%` e dê Enter. Crie ali as pastas `FD\native`.
3. Copie **todos os arquivos** da pasta `x64` do zip para `FD\native` (o `rtlsdr.dll` precisa das
   outras DLLs ao lado dele).

Para um Airspy, faça o mesmo com a pasta `x64` das
[ferramentas do Airspy 1.0.10](https://github.com/airspy/airspyone_host/releases/tag/v1.0.10) e instale o
[runtime do Visual C++](https://aka.ms/vs/17/release/vc_redist.x64.exe).

**2. Driver USB com o Zadig** (obrigatório, uma vez por dongle)

> [!CAUTION]
> O Zadig substitui drivers do Windows. Escolher o dispositivo errado pode inutilizar teclado, mouse ou
> outro equipamento. Confira o ID USB antes de apertar o botão.

1. Conecte o dongle e feche todos os programas que possam estar usando-o.
2. Baixe o [Zadig](https://zadig.akeo.ie/) e execute como administrador.
3. Abra **Options > List All Devices**.
4. Escolha **Bulk-In, Interface (Interface 0)**. Em alguns computadores aparece o nome `RTL2838UHIDIR`.
   O ID USB precisa ser `0BDA 2838` ou `0BDA 2832` no RTL-SDR (`1D50 60A1` no Airspy).
5. Selecione **WinUSB** à direita e aperte **Replace Driver** (ou **Install Driver**).
6. Desconecte o dongle e conecte de novo. Em outra porta USB pode ser preciso repetir os passos.

**3. libopus** (opcional: só para gravações Opus e transmissões Icecast em Opus)

O programa procura `opus.dll` ou `libopus-0.dll` na pasta do `.exe` ou em
`%LOCALAPPDATA%\FD\native`. Se o pacote que você recebeu já traz o arquivo, mantenha-o ao lado do
`.exe`. Caso contrário, instale o [MSYS2](https://www.msys2.org/), rode
`pacman -S mingw-w64-x86_64-opus` no terminal dele e copie
`C:\msys64\mingw64\bin\libopus-0.dll`.

**4. ffmpeg** (opcional: só para MP3)

```powershell
winget install --id Gyan.FFmpeg --exact
```

Depois abra um terminal novo para que ele seja encontrado.

**5. Iniciar**

Dê dois cliques no `.exe` ou execute no PowerShell, para manter as mensagens visíveis:

```powershell
.\fd-airband-windows-amd64.exe
```

Abra `http://localhost:8090` e crie a senha de administrador. Para parar, aperte `Ctrl+C`.

- O programa **ainda não é assinado**, então o SmartScreen pode avisar: **Mais informações > Executar
  assim mesmo**. Faça isso apenas com um arquivo de origem confiável e compare o SHA-256 quando houver um
  publicado: `Get-FileHash .\fd-airband-windows-amd64.exe`.
- Se o Firewall do Windows perguntar, libere **redes privadas** somente se outros aparelhos precisarem
  abrir a página. Para usar só neste computador, inicie com `-listen 127.0.0.1:8090`.

### Linux e Raspberry Pi OS (64 bits)

Use o binário `linux-amd64` no PC e o `linux-arm64` no Raspberry Pi. Não é preciso clonar nada: o
programa traz os scripts de instalação e pergunta antes de cada mudança. Rode como seu usuário normal:

```bash
chmod +x fd-airband-linux-arm64
./fd-airband-linux-arm64 setup
./fd-airband-linux-arm64
```

## Diagnóstico: comandos para achar problemas

Nenhum destes inicia o receptor nem altera algo, salvo onde está dito.

| Comando | O que faz |
|---|---|
| `fd-airband doctor` (ou `-check`) | Explica por que nenhum dongle aparece e **só lê**: programa de 64 bits, biblioteca presente, arquitetura certa e carrega, driver USB (Windows: **WinUSB** na interface 0, instalado com o [Zadig](https://zadig.akeo.ie/); Linux: sem o driver de TV DVB-T segurando o dongle, regra de acesso) e o que cada driver lista, com os passos para corrigir cada problema. Código de saída 1 quando algo impede um dongle desejado. |
| `fd-airband doctor -v` | Mostra também todos os lugares procurados para a biblioteca e o ambiente. |
| `fd-airband doctor -json` | O mesmo relatório em JSON, para um relato de problema (traz números de série: confira antes de colar em público). |
| `fd-airband doctor -lib <arquivo ou pasta>` | Confere uma biblioteca que não está nos lugares usuais. |
| `fd-airband setup -check` | Mostra o que falta; `-dry-run` mostra cada passo e não altera nada; `-with rtlsdr,airspy,soapy,opus,ffmpeg` confere também esses itens. |
| `fd-airband -no-setup-check` | Inicia sem a verificação das bibliotecas e dos drivers. |
| `fd-airband -h` | Todos os comandos e opções. |

A ferramenta [`sdrprobe`](https://github.com/jmceara/fd-sdr) faz o mesmo a partir da biblioteca de drivers: `sdrprobe -list`
lista os receptores e `sdrprobe -doctor` explica por que nenhum aparece.

## Deixar outro receptor usar um dongle

Uma aplicação hospedeira pode entregar `Receiver.Provider()` a um segundo receptor (por exemplo um decodificador de
datalink) para que ele use um dongle que este receptor usa, quando os canais cabem na janela sintonizada e o dongle não
faz varredura. Não é recomendado, e a interface mostra um aviso enquanto houver divisão. Um receptor cujos canais não cabem pode
revezar (3 segundos a cada 10, nunca com um squelch aberto); várias faixas de frequência são visitadas uma por vez,
e o aviso informa quão pouco tempo cada uma recebe. Veja o pacote `share` do fd-sdr.

## Documentação

| Assunto | |
|---|---|
| [Instalação](docs/pt/instalacao.md) | dependências, scripts, serviço no Linux |
| [Compilação e testes](docs/pt/compilacao.md) | plataformas e comandos |
| [Como usar](docs/pt/uso.md) | primeiro uso e cada aba |
| [Configuração](docs/pt/configuracao.md) | o arquivo `airband.json` |
| [API HTTP e WebSocket](docs/pt/api.md) | automação e integrações |
| [Integração em outra aplicação](docs/pt/integracao.md) | uso como biblioteca |
| [Screenshots](docs/pt/screenshots.md) | a interface, tela por tela |
| [Como contribuir](CONTRIBUTING.pt.md) | padrões de código |

## Situação

Primeira versão pública. Verificado: testes automáticos, uso com RTL-SDR e com sinais simulados,
instalação pelos scripts em Debian limpo (x86-64 e ARM64) e num Raspberry Pi 4.
**Ainda não verificado:** o pacote do Windows num computador recém-instalado e o macOS em hardware.

## Desempenho

Uso de CPU comparado a um receptor airband muito usado, escrito em C, medido num Raspberry Pi 3B+ com a versão 0.1.0.102
(dezembro de 2026). Os dois programas usaram o mesmo dongle (RTL-SDR), canais e ganho, um de cada vez:
3 repetições de 60 s depois de 30 s de aquecimento. CPU em % de um núcleo, todas as threads; a
diferença é a do nosso em relação a ele.

| Clock | Cenário | FD Airband | Receptor em C | Diferença |
|---|---|---|---|---|
| fixo em 1,2 GHz | 1 canal | 6,1 % | 11,5 % | **−47 %** |
| | 8 canais (2,048 MS/s) | 14,7 % | 14,3 % | +3 % |
| | varredura de 6 canais | 7,2 % | 11,8 % | **−39 %** |
| governador padrão (`ondemand`) | 1 canal | 10,7 % | 13,8 % | **−22 %** |
| | 8 canais | 20,4 % | 19,3 % | +6 % |
| | varredura de 6 canais | 11,5 % | 14,4 % | **−20 %** |

- Nenhuma amostra foi perdida em nenhuma execução, nos dois programas.
- Memória: FD Airband 49–56 MB, receptor em C 14 MB (cerca de 3,5 a 4 vezes).
- A antena era real, então os dois programas não ouviram as mesmas transmissões; com 8 canais isso
  move o nosso número cerca de ±0,5 ponto entre repetições.
- Com 8 canais, a diferença que sobra inclui a descoberta e a saúde de RF (0,7 ponto), que o
  receptor em C não tem; além disso, cada canal nosso passa por um filtro de canal de 70 dB, enquanto o
  receptor em C usa um bin da sua FFT.
- Uma execução de uma hora não foi repetida com esta versão (a última foi num Raspberry Pi 4 com a
  0.1.0.22: nenhuma perda, memória estável).
- Com o governador padrão, a versão anterior (0.1.0.22) usava de 1,7 a 2,4 vezes essa CPU na mesma placa.

## Licença

[Apache License 2.0](LICENSE) · [avisos de terceiros](THIRD_PARTY_NOTICES.md) · [aviso de responsabilidade](DISCLAIMER.pt.md)
