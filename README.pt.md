# FD Airband

*[English](README.md)*

**Receptor multicanal de rádio de aviação (banda aérea VHF, AM/NFM) com interface web**, escrito em Go.
Ouve vários canais ao mesmo tempo com receptores SDR baratos, grava e transmite o áudio, e roda de um
computador comum a um Raspberry Pi de 64 bits.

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

- Vários canais **AM e NFM** ao mesmo tempo, em um ou mais receptores: RTL-SDR, Airspy, SoapySDR,
  `rtl_tcp` e arquivos IQ.
- **Varredura automática** quando os canais não cabem na faixa que o receptor enxerga de uma vez.
- Espectro e waterfall ao vivo; squelch automático e melhorias de voz.
- **Escuta no navegador**, com volume por canal, solo e prioridade; funciona no celular.
- **Saídas** com escolha de canais: gravação (WAV, Opus, MP3), Icecast, placa de som, UDP e comando externo.
- **Registro de atividade** com reprodução de cada transmissão.
- **Calibração de frequência** numa portadora conhecida (um ATIS, um VOLMET), acompanhamento da deriva e
  ganho automático do sintonizador.
- **Vigia de emergência** em 121,5 e 243,0 MHz com alerta e gravação obrigatória; **diversidade** (um
  receptor sobrando no mesmo canal, ouve-se o melhor sinal); sugestão de frequências ativas que ninguém
  configurou; detector de voz opcional; alerta de piso de ruído.
- Importação de configurações `rtl_airband.conf`.
- Interface em inglês, português e espanhol, com senha de administrador.
- Um único binário, sem cgo; também pode ser [embutido em outra aplicação Go](docs/pt/integracao.md).

Ainda **não** há: transcrição de voz, sugestão de frequências por aeroporto e os receptores remotos
SpyServer e SDR++.

## Começo rápido

Clone os dois repositórios **lado a lado** e compile (Go 1.25 ou mais novo, 64 bits):

```bash
git clone https://git.jonis.com.br/jmaurin/fd-sdr.git
git clone https://git.jonis.com.br/jmaurin/fd-airband.git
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

Você recebeu um programa como `fd-airband-windows-amd64.exe` e não quer compilar nada. Prepare o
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

Em desenvolvimento inicial. Já verificado: testes automáticos, uso com RTL-SDR e com sinais simulados.
**Ainda não verificado:** instalação pelos scripts em um Debian limpo, o pacote em um sistema real e o
macOS em hardware.

## Desempenho

Uso de CPU comparado ao rtl_airband 7.0.1, medido num Raspberry Pi 3B+ com a versão 0.1.0.102
(dezembro de 2026). Os dois programas usaram o mesmo dongle (RTL-SDR), canais e ganho, um de cada vez:
3 repetições de 60 s depois de 30 s de aquecimento. CPU em % de um núcleo, todas as threads; a
diferença é a do nosso em relação ao rtl_airband.

| Clock | Cenário | FD Airband | rtl_airband | Diferença |
|---|---|---|---|---|
| fixo em 1,2 GHz | 1 canal | 6,1 % | 11,5 % | **−47 %** |
| | 8 canais (2,048 MS/s) | 14,7 % | 14,3 % | +3 % |
| | varredura de 6 canais | 7,2 % | 11,8 % | **−39 %** |
| governador padrão (`ondemand`) | 1 canal | 10,7 % | 13,8 % | **−22 %** |
| | 8 canais | 20,4 % | 19,3 % | +6 % |
| | varredura de 6 canais | 11,5 % | 14,4 % | **−20 %** |

- Nenhuma amostra foi perdida em nenhuma execução, nos dois programas.
- Memória: FD Airband 49–56 MB, rtl_airband 14 MB (cerca de 3,5 a 4 vezes).
- A antena era real, então os dois programas não ouviram as mesmas transmissões; com 8 canais isso
  move o nosso número cerca de ±0,5 ponto entre repetições.
- Com 8 canais, a diferença que sobra inclui a descoberta e a saúde de RF (0,7 ponto), que o
  rtl_airband não tem; além disso, cada canal nosso passa por um filtro de canal de 70 dB, enquanto o
  rtl_airband usa um bin da sua FFT.
- Uma execução de uma hora não foi repetida com esta versão (a última foi num Raspberry Pi 4 com a
  0.1.0.22: nenhuma perda, memória estável).
- Com o governador padrão, a versão anterior (0.1.0.22) usava de 1,7 a 2,4 vezes essa CPU na mesma placa.

## Sobre o nome

O **fd** (mãe-da-lua, *Nyctibius griseus*) é uma ave noturna encontrada no Brasil e em boa parte das
Américas Central e do Sul. De dia ele fica imóvel na ponta de um tronco, parecendo um galho quebrado, e
pequenas fendas nas pálpebras permitem perceber movimentos mesmo de olhos fechados. Um observador quieto
a quem pouca coisa escapa: essa é a ideia por trás destes programas receptores.

Este é um projeto independente de código aberto, sem vínculo, patrocínio ou endosso de qualquer empresa
ou produto que use o nome FD.

## Licença

[Apache License 2.0](LICENSE) · [avisos de terceiros](THIRD_PARTY_NOTICES.md) · [aviso de responsabilidade](DISCLAIMER.pt.md)
