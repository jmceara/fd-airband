# Como usar

[← README](../../README.pt.md) · *[English](../en/usage.md)*

## Linha de comando

```
fd-airband -config airband.json -data ./dados -listen :8090
```

| Opção | Significado |
|---|---|
| `-config` | arquivo de configuração (padrão `airband.json`, criado se não existir; variável `AIRBAND_CONFIG`) |
| `-data` | banco de atividade e pastas relativas de gravação (padrão: a pasta da configuração; variável `AIRBAND_DATA`) |
| `-listen` | endereço de escuta, no lugar de `web.listen` |
| `-cpuprofile` | grava um perfil de CPU da execução neste arquivo (`go tool pprof`), concluído ao encerrar |
| `-version` | mostra a versão |

### Perfil da placa e uso de CPU

Ao iniciar, o receptor lê o modelo da placa (`/proc/device-tree/model`) e escolhe um perfil:

| Placa | Processadores Go (`GOMAXPROCS`) | Resolução do espectro | Limite de quadros do espectro |
|---|---|---|---|
| Raspberry Pi 3 / Zero 2 | começa em 1 | 250 Hz | 10 por segundo |
| Raspberry Pi 4 / 400 / CM4 | começa em 1 | 125 Hz | 20 por segundo |
| Raspberry Pi 5 / CM5 | começa em 1 | 125 Hz | 30 por segundo |
| qualquer outra | padrão do Go (um por CPU) | 125 Hz | 30 por segundo |

No Raspberry Pi o receptor roda com um processador Go e acrescenta outro enquanto o processamento de
sinal usa mais de 60 % deles (e devolve abaixo de 30 %): com processadores ociosos, o agendador do Go
gasta mais CPU acordando-os do que muitos canais custam. Definir `GOMAXPROCS` no ambiente desliga isso
e usa o seu valor. Um programa que embute o receptor mantém a configuração dele.

Outras coisas que mantêm a CPU baixa e que você vê em **Dispositivos**: um canal com o squelch fechado
há um segundo pula o realce de voz até abrir de novo (o áudio que sai é o mesmo), e o espectro só é
calculado enquanto alguém está olhando.

## Primeiro uso

1. Abra `http://localhost:8090` e crie a senha de administrador.
2. O assistente lista os receptores encontrados; aceite-os.
3. "Sugerir aeroportos próximos" lista os aeroportos em volta da estação com as frequências de torre, solo, ATIS e
   aproximação; o mais próximo já vem marcado, e "Adicionar" o configura de uma vez. Sem posição conhecida, digite-a
   (latitude, longitude) uma vez: ela fica gravada como `station`. Também dá para criar canais à mão na aba **Canais**
   ou importar um `rtl_airband.conf`.

### Quais dongles são usados

O receptor só abre os dongles que estão na configuração dele **e ligados**. Ele nunca escolhe um
sozinho: escolha cada um na aba **Dispositivos**. A importação de um `rtl_airband.conf` adiciona o
dongle citado no arquivo **desligado**. Enquanto você não escolher um, o estado diz **Nenhum dongle configurado** e nada é aberto.

Cada cartão de dongle tem o botão **Renomear este dongle…**. Ele muda a identidade que o dongle anuncia no USB (o **serial** e,
se quiser, os textos de fabricante e produto) gravando a memória (EEPROM) do próprio dongle com o programa externo `rtl_eeprom`:
útil quando dongles iguais têm o serial `00000001`. O botão fica desligado, com instruções para o seu sistema, quando o
`rtl_eeprom` não está instalado. Depois de apertá-lo o receptor primeiro confere que o dongle está **livre** (não é usado por
este nem por outro receptor, não há programa como o dump1090 rodando e ele abre) e diz quem o segura quando não está; um dongle que
este próprio receptor usa pode ser liberado para a mudança (a chave dele fica desligada depois). Só então os riscos são mostrados:
**grava no próprio dongle, pode deixá-lo com identidade errada, o serial novo só aparece depois de desconectar e conectar de
novo, outros programas configurados com o serial antigo deixam de achá-lo e não há desfazer, a não ser gravar os valores antigos**
(uma cópia da memória inteira é salva antes, em `<dados>/eeprom-backup`). Você digita o serial que o dongle terá para confirmar.
Depois de reconectar, **Conferir agora** procura o serial novo e aponta as configurações salvas para ele.

Cada dongle configurado tem a chave **Usar na escuta**. Desligar libera aquele dongle na hora, e ligar
abre de novo. Os outros dongles continuam funcionando e nada é reiniciado.

Um dongle configurado que não está mais conectado (você o trocou por outro) continua na aba
**Dispositivos** com o estado **Desconectado**. A lista **Mostrar**, acima dos cartões, escolhe entre
*Todos os dongles configurados* e *Só os dongles conectados agora* (a escolha fica no navegador; os
dongles escondidos mantêm as configurações salvas). Para apagar as configurações de um dongle
desconectado, use **Remover configuração** (duas vezes para confirmar); se você o conectar de novo, ele
aparece como um dongle novo.

Nada é digitado nesta aba. O cartão **Encontrados neste computador**, no topo, conta os dispositivos e tem
**Atualizar**, que procura de novo um dongle que acabou de ser conectado. Um dongle que está com outro
programa (ou com o outro receptor da aplicação hospedeira) nunca é tomado: o botão **Usar no Airband…**
abre um diálogo que recomenda um dongle livre pelo nome, com um botão **Usar este**. Um receptor remoto é
adicionado escolhendo primeiro o tipo (rtl_tcp, SpyServer, SoapyRemote, servidor SDR++); só então o
endereço é pedido, só host e porta, e o esquema é escrito para você. **Testar conexão** conecta por alguns
segundos e mostra o modelo do receptor, a faixa de sintonia, o fluxo que ele mandaria, a faixa que mostra e se a sua
rede aguenta (2,048 MS/s em amostras de 8 bits precisam de uns 33 Mbit/s); um receptor já em uso aqui não é testado
de novo (o servidor rtl_tcp aceita um cliente só). O cartão de um receptor remoto mostra o endereço (senhas
escondidas), a faixa máxima e, quando recebe, a rede: **Rede lenta** quer dizer que chega menos de 90 % do fluxo ou
que blocos se perdem no caminho. Um receptor remoto mais estreito que os seus dongles só recebe as janelas que cabem
nele. Um servidor SDR++ transmite a taxa e o ganho escolhidos naquele computador e aceita um cliente por vez.


### Adicionar canais e Solo

O formulário de canal fica oculto até ser pedido: **+ Adicionar canal**, **Editar** em um canal ou o
botão direito no espectro. Ele fecha quando o canal é salvo e aparece uma confirmação curta.

Todo canal (cartão, bloco no celular, linha da tabela) tem um lápis (editar) e uma lixeira (excluir). A lixeira sempre pergunta antes, citando o canal; nada é excluído até você responder Excluir.

**Solo** (em cada cartão de canal e, no celular, abaixo de cada canal) deixa tocando no navegador só
aquele canal: todas as outras escolhas de escuta são desligadas. Toque de novo para soltar o solo, ou
escolha outro canal para ouvi-lo também.

## As abas

- **No celular:** o ▶ liga todos os canais habilitados (no máximo 16) e o pause desliga todos; toque em um canal para
  ouvir só ele. O som continua com a tela apagada, alguns segundos atrás do ar (Configurações, "Continuar tocando com a
  tela apagada"). Configurações > Página Ouvir > "Layout no celular" escolhe **Cartões** (padrão: os mesmos cartões da
  tela larga, um por linha) ou **Lista compacta** (uma linha por canal; ao tocar, abre uma folha de baixo com Ouvir,
  Solo, o volume, a última atividade, Editar e Excluir).
- **Colunas de canais:** abaixo da cascata os cartões dos canais ocupam 3 colunas numa tela larga, 2 numa média e 1 no
  celular, pela largura da própria página. Configurações > Página Ouvir > "Colunas de canais em telas largas" pode fixar
  2 ou 3.
- **Ouvir:** espectro, waterfall e cartões dos canais. Toque no alto-falante para ouvir um canal no
  navegador; *Solo* deixa só ele. Um canal prioritário (★) abaixa os outros enquanto fala. Clique no
  espectro para ver detalhes; clique com o botão direito para criar um canal ali. Uma banda aparece por
  vez, ocupando a altura da tela; as outras bandas de um dongle em scan ficam em abas acima (um ponto
  enquanto o dongle está nela, "falando" enquanto um canal dela está aberto). *Seguir conversas* vai para
  a banda onde alguém fala, fica enquanto um canal dela estiver aberto e troca no máximo a cada 10 s;
  escolher uma aba desliga. A escala e as cores seguem o piso de ruído sozinhas; com **Níveis manuais**
  (Ajustes) os sliders ao lado do espectro e do waterfall definem os níveis, salvos na configuração.
- **Canais:** criar, editar e remover. Toda lista de canais (cartões, tabela, seletores) fica ordenada por frequência e,
  em seguida, por nome; as bandas e as janelas de um dongle aparecem da menor frequência para a maior. Dois canais
  podem ter a mesma frequência (AM e NFM, por exemplo); o formulário avisa e a tabela marca os dois como *Repetida*,
  mas nada é bloqueado, e cada um é recebido e registrado por conta própria. O **modo avançado** mostra as opções de squelch e de voz; por
  padrão tudo é automático. "Diversidade (duas antenas)", desligada por padrão, pede um segundo receptor
  para o canal: se sobrar um dongle depois de cada grupo de canais ter o seu, ele também recebe o canal, pela
  própria antena, e a cada 20 ms você ouve o que tiver o melhor sinal (a troca de antena se faz em 5 ms e
  exige um sinal 2 dB melhor, então não se ouve). O canal continua um canal só: uma gravação, um alerta, uma
  linha na Atividade. O cartão mostra o dongle ouvido agora ("Antena: dongle 2").
- **Contadores de atividade** (no alto da **Atividade**): transmissões, clipes de áudio, tempo de áudio
  recebido, duração média, canais com tráfego, aberturas de emergência, transcrições e palavras de alerta,
  um gráfico das transmissões por hora, dia ou mês, uma tabela por canal e o piso de ruído (subidas, a
  maior, tempo com o ruído elevado, piso médio de cada dongle). Escolha o período acima deles: hoje, um dia
  (com um calendário colorido pelo tráfego), um mês, um ano, uma faixa de horas ou dois momentos quaisquer.
  Os contadores ficam guardados para sempre, à parte do registro: a retenção dele não os toca. Cada família
  (totais, por canal, piso de ruído) tem o seu botão **Zerar…** e **Zerar todos os contadores…** zera
  tudo; os dois pedem que se digite RESET antes e mostram desde quando cada família conta.
- **Atividade:** transmissões anteriores, com reprodução e download. Quando o receptor roda dentro de um
  aplicativo que rastreia aeronaves (ADS-B), cada transmissão mostra também as aeronaves que estavam perto do
  canal quando ela começou, e a lista pode ser filtrada por indicativo ou endereço ICAO. É uma indicação de
  quem pode ter falado, nunca uma confirmação. A posição do canal (latitude, longitude, raio) fica nas
  configurações avançadas dele; sem ela, vale a posição da estação.
- **Dispositivos:** ganho, correção de frequência, correção de IQ e, quando houver suporte, a alimentação
  da antena (bias-tee). **Leia o aviso de responsabilidade antes de ligá-la.** Receptores remotos são
  adicionados aqui (primeiro o tipo, depois o endereço). "Calibrar numa portadora conhecida" mede o erro de frequência do dongle: clique com o
  botão direito (no espectro) na portadora de uma estação cuja frequência você conhece, como um ATIS ou
  um VOLMET, escolha "Calibrar nesta portadora", confira a frequência e aperte Medir enquanto ela está no
  ar; "Usar" grava a correção. No modo avançado dois recursos automáticos podem ser desligados, ambos
  ligados por padrão: "Ganho inteligente" (com o Ganho em Automático, o receptor baixa o ganho de um
  RTL-SDR enquanto ele satura e sobe enquanto os sinais fracos se perdem no ruído do conversor) e
  "Acompanhar a deriva de frequência" (a correção segue a deriva lenta medida nas transmissões fortes, no
  máximo 2 PPM por dia).
- **Saídas:** crie gravações, transmissões Icecast, placa de som, UDP ou comando, e marque os canais que
  cada uma recebe.
- **Ajustes:** um painel por área, escolhido à esquerda (uma fileira de botões em tela estreita), com uma busca que
  acha a configuração pelo nome ou pelo texto de ajuda. Uma barra embaixo diz se há alterações: *Nenhuma alteração
  pendente*, *Alterado, ainda não aplicado* ou *Aplicado, não salvo*. **Aplicar** usa as alterações agora sem guardá-las
  (ao reiniciar volta às configurações salvas), **Salvar** aplica e guarda, **Cancelar** desfaz tudo desde o último
  salvar. Mixers, opções do waterfall, a cópia para outra máquina e o zerar dos contadores agem na hora, como antes.
  *Dados e zona de perigo* zera os contadores da Atividade (totais, por canal, piso de ruído ou todos; cada um pede que
  você digite RESET).
  As áreas: retenção, qualidade do áudio no navegador, opções do waterfall, canal de emergência, mixers e
  transcrição de voz (onde roda, idioma, canais, palavras de alerta; uma linha diz se está pronta, transcrevendo ou em
  pausa porque a recepção precisa do processador). O texto aparece embaixo do nome do canal na **Atividade**, onde
  dá para buscar no texto e mostrar só as transmissões que têm texto. Quando uma transcrição contém uma palavra de
  alerta (MAYDAY e PAN PAN sempre, a menos que você desligue, mais as suas palavras e indicativos), um aviso vermelho
  aparece em **Ouvir** e em **Atividade** e a linha fica marcada.
  121,500 e 243,000 MHz são canais de vigia de emergência por si só (qualquer canal pode ser marcado nas
  configurações avançadas dele): o cartão ganha o selo Emergência, que fica vermelho enquanto há fala, cada
  abertura gera um alerta (repassado pelo aplicativo hospedeiro, por exemplo por MQTT ou webhook) e é gravada
  mesmo que nenhuma saída grave o canal. No modo Avançado, Ajustes → Alertas liga e desliga as vigias
  automáticas: alertas e gravação de emergência (ligado por padrão), aeronaves próximas (ligado, 50 km) e
  "Guardar o IQ de cada abertura" (desligado; 2 s antes a 2 s depois de cada abertura, para depuração,
  listados por `GET iq-snippets`). Outros três recursos automáticos têm a chave ali:
  - "Sugerir frequências ativas" (ligado): frequências dentro da faixa que os dongles já recebem, sem canal,
    ouvidas de novo e de novo, aparecem embaixo da tabela de canais na aba Canais ("118,875 MHz ouvida 12×
    hoje"), com Adicionar (abre o formulário do canal com a frequência) e Dispensar.
  - "Só aberturas com voz" (desligado): uma abertura sem voz — portadora vazia, ruído, tom contínuo — não é
    gravada nem aparece na Atividade. Cada canal pode dizer o contrário nas configurações avançadas dele
    ("Detecção de voz"); canais de emergência nunca são filtrados. Com ele ligado, "Áudio mínimo para contar como voz"
    (1,5 s por padrão) descarta a abertura com menos áudio que isso, e uma frequência ouvida por menos tempo não é sugerida.
  - "Vigiar o piso de ruído (saúde de RF)" (ligado, 6 dB em 10 minutos): quando o ruído de um dongle ou de um
    canal sobe de repente — interferência nova, antena com defeito, amplificador queimado — a linha de status
    avisa e o cartão do dongle mostra a subida ao lado do piso de ruído. Passos de ganho e correções novas não
    são confundidos com defeito.

  **Copiar para outra máquina** (Ajustes): *Baixar arquivo* salva os canais (em ordem de frequência), as configurações, os mixers e
  saídas e, se marcado, os dongles (casados pelo número de série) em um arquivo JSON; *Escolher um arquivo* carrega um, mostra o
  que ele adicionaria, atualizaria e pularia, e só *Aplicar* grava (*Somar* atualiza o canal que tem a mesma frequência e modo;
  *Substituir* troca as listas e pede confirmação). Senhas, saídas pipe e o login da web nunca vão no arquivo, e as saídas
  importadas entram desligadas. Só os canais também podem ir para uma planilha (*Canais em planilha (CSV)*: frequência, nome,
  modo, espaçamento, prioridade, squelch), e um arquivo CSV escolhido em *Escolher um arquivo* é carregado do mesmo jeito,
  linha a linha; a linha ruim é pulada e citada.

Se os canais ocuparem uma faixa maior do que os receptores enxergam de uma vez, o receptor faz varredura
entre grupos.
