# Configuração (`airband.json`)

[← README](../../README.pt.md) · *[English](../en/configuration.md)* (a referência completa, com todas as validações)

## O arquivo

- Caminho: `-config` (variável `AIRBAND_CONFIG`, padrão `airband.json`). Se não existir, é criado com os
  padrões: sem dispositivos nem canais, web em `0.0.0.0:8090` (todos os endereços IPv4) e login ligado.
- A leitura é **estrita**: chave desconhecida é erro. A gravação é atômica e o arquivo tem permissão `0600`.
- Mudanças no arquivo são aplicadas sem reiniciar; um arquivo inválido é recusado e o anterior continua valendo.
- Os identificadores seguem `^[a-z0-9][a-z0-9_-]{0,31}$` e não se repetem na mesma lista.

## Blocos

| Bloco | Campos | Padrões |
|---|---|---|
| `version` | sempre `1` | `1` |
| `audio` | `rate_hz` (8000 ou 16000), `stream_codec` (`adpcm` ou `pcm16`) | `8000`, `adpcm` |
| `scan` | `dwell_ms` (20–10000), `activity_order` (visita mais as janelas ativas), `probe_ms` (0 = desligado, ou 10–10000: janela medida e sem portadora é deixada após esse tempo), `max_hold_s` (0–600), `priority_revisit_ms` (100–60000) | `120`, `30`, `1000` |
| `serve` | publica o IQ de um dongle por rtl_tcp/SpyServer, somente leitura: `rtl_tcp`, `spyserver` (`host:porta`), `device` (obrigatório: nenhum é escolhido por você), `allow` (obrigatório), `max_clients` (0–16); lido ao iniciar | desligado |
| `web` | `listen`, `auth.enabled`, `auth.password_hash` (gravado só pela API) | `0.0.0.0:8090`, ligado |
| `station` | posição da antena `{"lat","lon","radius_km"?}` em graus decimais (`lat` -90–90, `lon` -180–180, `radius_km` 0–300): centro da sugestão de aeroportos próximos; gravada por "Usar esta posição" no painel de sugestões. Ausente = posição da estação do hospedeiro, quando ele a fornece | ausente (raio 50 km) |
| `transcription` | `mode` (`off`, `local`, `remote`, `auto` = aqui se a placa der conta e o programa e o modelo estiverem instalados, senão em `url`; o remoto tenta de novo duas vezes quando o servidor está ocupado ou fora), `model` (`auto`, um nome como `tiny`/`base`/`small` ou um arquivo `.bin`), `language` (`auto` ou código de 2–3 letras), `channels` (vazio = todos), `url` (obrigatória em `remote`), `binary` (caminho do `whisper-server`), `threads` (0–64; 0 = automático), `max_age_h` (0–168), `keywords` (até 50 palavras ou frases de 1 a 40 caracteres, um indicativo também: quando uma transcrição contém uma delas sai o evento `{"t":"kw"}` em `ws/events`, e a interface mostra um aviso; só palavras inteiras, sem diferença de maiúsculas, acentos e pontuação; `TAM3054` acha "TAM 3054"), `keywords_builtin` (ausente = `true`: também avisa MAYDAY e PAN PAN), `correct` (ausente = `true`: escreve os números do rádio em dígitos, junta três ou mais palavras do alfabeto fonético em letras e troca o indicativo que difere em um caractere de exatamente uma aeronave ouvida perto do canal; as palavras nunca são reescritas e cada mudança vai ao log com o texto original), `vocabulary` (o que o reconhecimento deve esperar, em grupos, o mais útil primeiro, no máximo 20 de 300 caracteres; cada grupo é uma frase do prompt: vírgulas separam as palavras e um grupo sem vírgulas, como o alfabeto fonético, é uma sequência de palavras; ausente = os grupos padrão do idioma; o fim de uma lista longa é cortado para o prompt ficar em cerca de 600 caracteres, e as aeronaves próximas ao canal vêm antes). Cada transmissão gravada em WAV vira texto pelo `whisper-server` do whisper.cpp, programa separado: em `local` o receptor o inicia com a menor prioridade de CPU e disco, só em 127.0.0.1, e pausa por um minuto quando a recepção perde um bloco ou a CPU passa de 85 %. Modelo e programa ficam em `<dados>/whisper/` | `off`, `auto`, `auto`, `[]`, —, —, automático, `6` |
| `listen_page` | layout da página Ouvir, lido só pela interface web: `columns` (`0` = 3, 2 ou 1 pela largura da página; `2` ou `3` fixa o número em telas largas) e `phone` (`"cards"`, o padrão, ou `"list"`: lista compacta com folha de baixo). Gravado por Configurações > Página Ouvir | ausente |
| `display` | `levels` (`auto` ou `manual`), `spectrum_top_db` (-60–20), `spectrum_range_db` (20–140), `waterfall_min_db` e `waterfall_max_db` (-160–0, ao menos 10 dB de diferença), `waterfall_height_px` (80–1400, arrastando o canto inferior direito; ausente = 280 px). Só a interface web lê: em `auto` a escala do espectro e as cores do waterfall seguem o piso de ruído da banda mostrada; em `manual` valem os sliders ao lado dos gráficos. Fica igual em qualquer navegador | `auto`, `-15`, `90`, `-95`, `-45` |
| `watch` | `emergency` (ausente = ligado), `aircraft` (ausente = ligado), `radius_km` (0–500), `iq_snippet` (ausente = desligado), `iq_snippet_max_mb` (0–100000), `discovery` (ausente = ligado), `discovery_min_hits` (0–10000), `vad` (ausente = desligado), `rf_health` (ausente = ligado), `rf_health_rise_db` (0–40), `rf_health_minutes` (0–1440) | ligado, ligado, `50`, desligado, `512`, ligado, `3`, desligado, ligado, `6`, `10` |

### `watch`

- `emergency`: abertura num canal de vigia gera o selo Emergência, o evento `emg` e o alerta do aplicativo hospedeiro, e
  é **gravada mesmo sem saída que grave o canal**: um WAV por transmissão em `<dados>/emergency/<data>/`, guardado 30 dias
  e até 1 GB, com o mesmo piso de espaço livre de uma saída de arquivo (1 GB). Canal já gravado por uma saída `file`
  ligada não é gravado duas vezes.
- `aircraft`: com posições de aeronaves fornecidas pelo hospedeiro (ADS-B), cada transmissão guarda as aeronaves dentro
  do raio do canal no instante da abertura (posições de até 60 s), a mais baixa primeiro e depois a mais próxima, até 10.
  **Indicação de quem pode ter falado, nunca afirmação.** Sem fonte de aeronaves (programa independente) não faz nada.
- `iq_snippet`: guarda o IQ do canal de 2 s antes a 2 s depois de cada abertura em `<dados>/iq-snippets/<data>/`, para
  depuração. Memória: cerca de 128 KB por canal (até 64 canais) e no máximo 4 capturas em andamento (as demais são
  contadas como puladas). Disco: os mais antigos saem acima de `iq_snippet_max_mb` ou após 7 dias; nada é gravado com
  menos de 1 GB livre.
- `discovery`: descoberta de frequências ativas. Dentro das janelas que os dongles já recebem, portadoras no raster do
  airband que aparecem e somem em frequências sem canal são contadas por dia e sugeridas na aba
  Canais e por `GET discovery` ("118,875 MHz ouvida 12× hoje"). O que é ouvido é ajustado ao canal de 25 kHz mais próximo da banda aeronáutica (118,000–136,975 MHz): os bins vizinhos de uma portadora forte viram uma só entrada e nada fora da banda ou fora da grade (como 119,5333) é sugerido. Lê a FFT do channelizer, que já existe, no máximo 10
  vezes por segundo por dongle (cerca de 8 µs por leitura num núcleo de desktop a 2,048 MS/s): nenhuma FFT a mais e
  nenhuma concessão de espectro. Não são sugeridas: frequências a menos de 10 kHz de um canal, portadoras ouvidas menos
  de `discovery_min_hits` vezes hoje, sinais contínuos (trechos de 2 minutos ou mais em média: um birdie, uma
  radiodifusão) e os ±10 kHz em volta do centro da janela. Uma portadora vista por dois dongles (diversidade) conta uma
  vez. Só em memória (reiniciar começa de novo).
- `vad`: detecção de voz, o padrão de todos os canais (`channels[].vad` vale mais). Uma abertura sem voz — portadora
- `vad_min_voice_ms`: áudio mínimo, em ms, para uma abertura contar como voz com o `vad` ligado (ausente = 240; 0 = sem mínimo; 0–60000). Uma abertura com menos áudio que isso é descartada como "sem voz" (conta-se o áudio que a porta deixou passar, com a cauda do squelch), e a descoberta só conta uma portadora depois de ela ficar ligada esse tempo (nunca menos de 300 ms). Uma abertura mais curta que `vad_short_open_ms` precisa ainda de um ritmo silábico mais forte. Só se grava valor diferente de 240.
  vazia, rajada de ruído, tom contínuo — não é gravada nem vai para o registro de atividade (o fechamento sai como
  curto, com `novoice`). A decisão é tomada no fim da transmissão a partir do áudio que sai da cadeia de voz: a fala
  faz o nível de quadros de 20 ms saltar para longe da média recente (sílabas, pausas entre palavras) e é audível;
  ruído e portadora vazia mantêm o nível. Transmissões curtas demais para julgar são mantidas. Num canal com
  diversidade julga o fluxo combinado, uma vez. **Canais de vigia de emergência nunca são filtrados** (um radiofarol
  de socorro em 121,5 MHz é um tom varrido, não voz). Escuta ao vivo, saídas que não são arquivo e os snippets de IQ
  continuam recebendo a abertura. Ao mudar, a cadeia do canal recomeça.
- `vad_short_open_ms`: comprimento de áudio, em ms, abaixo do qual uma abertura é "curta" e, com o `vad` ligado, precisa de um ritmo silábico mais forte para contar como voz (pelo menos 20 % dos quadros com salto, contra 8 % numa mais longa). Chamadas curtas reais ("confirme", "aguarde") duram 0,3–1,2 s e saltam em 35–70 % dos quadros; o ruído de fim de câmbio, em 7–26 %. Ausente = 1500; 0 = sem a regra mais forte; 0–60000; vale também por canal. Só se grava valor diferente de 1500.
- `rf_health`: saúde de RF. Acompanha o piso de ruído de cada dongle (por janela sintonizada, da mesma FFT da
  descoberta) e de cada canal de janela fixa (a estimativa de ruído do squelch), em médias de 10 s, e gera o evento
  `{"t":"rf"}` e o aviso no status quando ele sobe `rf_health_rise_db` dentro de `rf_health_minutes` (interferência
  nova, antena com defeito, pré-amplificador queimado). Um passo de ganho (ganho inteligente ou ajuste novo), uma
  correção de frequência nova ou uma janela que mudou recomeçam o histórico: as leituras são ignoradas por um minuto e
  uma nova referência é montada, então um degrau proposital nunca alarma.

## `devices[]`

| Campo | Significado |
|---|---|
| `id` | nome usado na interface |
| `driver` | `rtlsdr`, `airspy`, `soapy`, `rtltcp`, `spyserver`, `sdrpp`, `iqfile` (`sdrpp` é um servidor SDR++, `sdrpp --server`: a taxa e o ganho são escolhidos no servidor, então `sample_rate` e um `gain` fixo não se aplicam) |
| `serial` | escolhe a unidade entre várias iguais |
| `url` | obrigatório em receptores remotos e em `iqfile` (caminho do arquivo); o endereço precisa ser válido e o esquema bater com o `driver`: `rtl_tcp://host[:1234]`, `spyserver://host[:5555]`, `sdrpp://host[:5259]` ou, em `soapy`, um servidor SoapyRemote `soapy://remote=host[:55132][,remote:driver=…]` (uma unidade SoapySDR local guarda aqui o id `soapy:driver=…`). O esquema pode ficar de fora (`host:porta`). Um `usuário:senha@` ou argumento `password=` é aceito e nunca aparece em log ou erro. Um SpyServer transmite o estágio de decimação mais leve que cobre `sample_rate` (2,048 MS/s com `0`) |
| `enabled` | dispositivo desligado não é aberto |
| `sample_rate` | em Hz; `0` deixa o planejador escolher |
| `gain` | `auto` ou um valor em dB como texto |
| `ppm` | correção de frequência (−1000 a 1000); "Calibrar numa portadora conhecida" grava este valor |
| `bias_tee` | alimentação da antena; **pode danificar equipamentos** |
| `iq_correction` | ausente = ligada; não se aplica ao Airspy |
| `smart_gain` | "Ganho inteligente" (Avançado), ausente = ligado: com `gain` `auto`, o receptor desce um passo da tabela de ganho quando mais de 0,1 % das amostras de 8 bits saturam e sobe um quando o piso fica abaixo do ruído do conversor + 10 dB; um passo para cima que eleva o piso em 80 % do passo ou mais é desfeito (o ruído já é da antena) e não sobe de novo por 15 minutos. No máximo um passo a cada 10 s; cada passo é repassado aos squelches, que movem o piso junto, então um passo nunca abre um canal. Subir espera os squelches fecharem por até 30 s; descer por saturação não espera. Parte do ganho em que este dongle ficou 2 minutos desde que o receptor iniciou (depois da chave, do `gain` ou de uma reconexão), sem subir por 2 minutos; senão, da entrada da tabela mais próxima de 25 dB (por baixo: subir é julgado pelo teto, ganho alto demais satura até o primeiro passo para baixo). Outra mudança de configuração mantém o controlador e o que ele aprendeu. A partida e cada passo vão para o log (`device rtl-0 gain 28.0 -> 25.4 dB (clip, clip 0.120 %, floor -38.2 dBFS)`). Só RTL-SDR e rtl_tcp; ganho fixo nunca é mexido |
| `ppm_tracking` | "Acompanhar a deriva de frequência" (Avançado), ausente = ligado: mede as portadoras fortes recebidas e ajusta a correção em uso (no máximo 2 ppm por dia, até ±20 ppm além de `ppm`) sem gravar o arquivo |

## `channels[]`

| Campo | Significado |
|---|---|
| `id`, `label` | identificador e nome exibido |
| `freq_hz` | frequência em Hz |
| `spacing` | `25k` (padrão), `12.5k`, `8.33k`, `50k` |
| `mode` | `am` (padrão) ou `nfm` |
| `priority` | visitado primeiro na varredura; abaixa os outros no mixer |
| `enabled` | canal desligado é mantido, mas não recebido |
| `squelch.mode` / `squelch.level_db` | `auto` (padrão), `snr`, `level`, `off` e o limiar |
| `advanced` | ausente = tudo automático: `bandwidth_hz`, `sync_am`, `notch`, `nr`, `nb`, `limiter`, `eq` |
| `watch` | canal de vigia de emergência; ausente = pela frequência (ligado em 121,500 e 243,000 MHz) |
| `area` | `{"lat","lon","radius_km"}` em graus decimais: onde está o tráfego do canal, para as aeronaves próximas; ausente = posição da estação dada pelo hospedeiro |
| `vad` | detecção de voz neste canal (ausente = `watch.vad`): `true` mantém só as aberturas com voz, `false` mantém todas; ignorado num canal de vigia de emergência |
| `vad_min_voice_ms` | tempo mínimo de áudio, em ms, para uma abertura deste canal contar como voz com o VAD ligado (ausente = `watch.vad_min_voice_ms`; 0 = sem mínimo; 0–60000) |
| `diversity` | recepção em diversidade (ausente = `false`): se sobrar um dongle depois de cada janela ter o seu, ele também recebe a janela do canal (outra antena), só para os canais com diversidade; a cada 20 ms ouve-se o ramo de melhor SNR (histerese de 2 dB, crossfade de 5 ms). Um fluxo de áudio, um de IQ e uma sequência de eventos por canal. Sem dongle sobrando, não tem efeito |

## `mixers[]`

`id`, `label`, `duck_db` (0–60, padrão 12; quanto os outros baixam quando um canal prioritário fala) e
`inputs[]` com `ch`, `gain_db` (−60 a 30) e `pan` (−1 a 1). Nas saídas, o mixer é `mix:<id>`.

## `outputs[]`

Campos comuns: `id`, `label`, `type`, `enabled`, `sources` (canais ou `mix:<id>`) e o bloco do tipo.

**O que uma saída contínua toca.** `icecast`, `soundcard`, `udp` e `pipe` enviam **um canal por vez**: o
primeiro que abrir fica no ar até a transmissão terminar; nada é guardado em fila, então um canal que
ainda esteja falando assume a partir daquele momento. Um canal com `priority` interrompe um sem
prioridade. Para ouvir canais juntos, envie um mixer (`mix:<id>`), que é sempre somado. As saídas
`file` gravam cada canal separadamente.

| `type` | Bloco |
|---|---|
| `file` | `dir`, `per_transmission`, `format` (`wav`, `opus`, `mp3`), `max_age_days`, `max_gb` (a retenção nunca apaga um arquivo ainda em gravação, mesmo com várias saídas na mesma pasta; cada uma aplica os próprios limites à pasta toda), `min_free_gb` (pausa a gravação com pouco espaço; padrão 1 GB) |
| `icecast` | `url` (`http(s)://host:porta/ponto`), `user`, `password`, `bitrate_kbps`, `format` (`opus` ou `mp3`), `send_tags` (envia o nome do canal que começa a falar como título) |
| `soundcard` | `device` (vazio = padrão do sistema) |
| `udp` | `addr` (`host:porta`), PCM de 16 bits |
| `pipe` | `command`: recebe PCM16 na entrada, com `AIRBAND_RATE`, `AIRBAND_CHANNELS` e `AIRBAND_FORMAT` |

Opus exige a libopus; MP3 exige o ffmpeg.

## Segredos

A senha do Icecast e o hash do administrador ficam no arquivo. A API nunca os devolve; um valor vazio num
`PUT` mantém o atual.

Há um exemplo completo no fim da [versão em inglês](../en/configuration.md#example).
