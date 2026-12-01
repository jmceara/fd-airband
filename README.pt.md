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
- Importação de configurações `rtl_airband.conf`.
- Interface em inglês, português e espanhol, com senha de administrador.
- Um único binário, sem cgo; também pode ser [embutido em outra aplicação Go](docs/pt/integracao.md).

Ainda **não** há: transcrição de voz, sugestão de frequências por aeroporto, calibração automática de PPM
e os receptores remotos SpyServer e SDR++.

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

## Sobre o nome

O **fd** (mãe-da-lua, *Nyctibius griseus*) é uma ave noturna encontrada no Brasil e em boa parte das
Américas Central e do Sul. De dia ele fica imóvel na ponta de um tronco, parecendo um galho quebrado, e
pequenas fendas nas pálpebras permitem perceber movimentos mesmo de olhos fechados. Um observador quieto
a quem pouca coisa escapa: essa é a ideia por trás destes programas receptores.

Este é um projeto independente de código aberto, sem vínculo, patrocínio ou endosso de qualquer empresa
ou produto que use o nome FD.

## Licença

[Apache License 2.0](LICENSE) · [avisos de terceiros](THIRD_PARTY_NOTICES.md) · [aviso de responsabilidade](DISCLAIMER.pt.md)
