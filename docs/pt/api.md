# API HTTP e WebSocket

[← README](../../README.pt.md) · *[English](../en/api.md)* (a referência completa, com corpos, erros e quadros binários)

Todas as rotas ficam sob `/api/v1/airband/`. No programa independente há login de administrador (cookie
`airband_session`); embutido em outra aplicação, a autenticação é da hospedeira.

## Convenções

JSON com `Content-Type: application/json` e leitura estrita (corpo até 1 MiB). Erros:
`{"error":"código","message":"texto","fields":[...]}`. Validação que falha responde `422` com o caminho
JSON de cada problema. Segredos só podem ser escritos.

## Rotas

| Método e rota | Função |
|---|---|
| `GET status` | estado do motor, canais, saídas e ouvintes (consultada periodicamente); `watch` = estado das vigias (`emergency`, `aircraft`, `aircraft_source`, `radius_km`, `iq_snippets`, `discovery`, `vad`, `rf_health`, `rf_health_rise_db`, `rf_health_minutes`); num canal com diversidade, `branch` (dongle ouvido agora) e `branches[]`; `devices[].rf` e `channels[].rf` = saúde de RF (`floor_db`, `baseline_db`, `rise_db`, `alarm`, `ready`; ausente com `rf_health` desligado, antes da primeira média de 10 s e nos canais de um dongle em varredura); `channels[].vad` e `no_voice` (aberturas descartadas pela detecção de voz, fora de `transmissions`) |
| `GET plan` | plano de recepção: janelas e canais por dispositivo; um dongle sobrando dado a canais com diversidade tem `diversity: true` e esses canais listam os dongles em `branches` (o principal primeiro) |
| `GET config` · `PUT config` | ler ou substituir a configuração inteira; `unsaved` em `GET` diz se há uma alteração aplicada e não salva. `PUT config?persist=0` põe o documento em uso sem gravar o arquivo (o **Aplicar** da página de configurações): vale até reiniciar, até `POST config/revert`, até uma edição do arquivo ou até o próximo `PUT` comum (**Salvar**, que grava tudo o que está em uso) |
| `POST config/revert` | volta ao documento salvo (o **Cancelar** depois de Aplicar); responde como `GET config` |
| `POST import/rtl-airband` | converter e mesclar um `rtl_airband.conf` (simulação por padrão; `apply` para gravar) |
| `GET export` | baixa os canais e as configurações em um arquivo JSON (`airband-config`, versão 1): `?sections=` aceita `channels`, `devices` (os dongles, casados pelo serial), `settings` e `outputs` (mixers e saídas); padrão: tudo menos `devices`. Canais em ordem de frequência. **Nunca vão no arquivo:** a senha do Icecast, o hash da senha de admin, o endereço de escuta, saídas `pipe` (rodam um comando) e o caminho do whisper; o cabeçalho `X-Export-Notes` lista o que ficou de fora |
| `POST import/config` | lê esse arquivo (corpo JSON, até 4 MB) e mescla na configuração. `apply=true` grava (padrão: simulação), `mode=merge` (padrão) ou `replace` (cada lista escolhida vira a do arquivo), `sections=`. Na mescla, canal com a mesma frequência e modo é atualizado e mantém o id; os outros entram (id usado por outra frequência ganha sufixo `-2`); dongle é casado por serial, mantém o id e o endereço locais e recebe os ajustes, e o que não está plugado entra desligado; saídas importadas **sempre entram desligadas**, `pipe` nunca é importada. Responde `{"applied","report":{added,updated,unchanged,skipped,notes,changed},"config"}`; `400 bad_document`, `409 nothing_to_import`, `422 invalid` |
| `POST import/channels-csv` | o mesmo import para a lista de canais guardada numa planilha: o corpo é CSV (UTF-8, separado por `,` ou `;`, linha de cabeçalho obrigatória com `freq_mhz` e, se quiser, `name`, `mode`, `spacing`, `priority`, `squelch`); `GET export?format=csv` grava as mesmas colunas. Mesma query e resposta do `import/config`; linha ruim é pulada e citada em `report.notes`; `400 bad_csv` |
| `GET devices` | dispositivos configurados e detectados; `managed` é `false` sem gerenciador de dispositivos (a interface só marca um dongle local configurado como "Desconectado" quando `managed` é `true`) |
| `POST devices/rescan` | nova busca por receptores |
| `POST devices/serial` | gravar um serial próprio num RTL-SDR livre (usa `rtl_eeprom`, com backup antes) |
| `GET/POST channels` · `PUT/DELETE channels/{id}` | canais (apagar remove também as referências); `GET` vem ordenado por `freq_hz`, depois por nome (`label`, senão `id`, sem diferenciar maiúsculas) e por `id` (o arquivo guarda a ordem de criação) e marca `emergency: true` nos canais de vigia com a vigia ligada |
| `GET/POST outputs` · `PUT/DELETE outputs/{id}` | saídas e o estado de cada uma |
| `GET activity` | registro paginado: `channel`, `from`, `to`, `min_ms`, `with_file`, `has_text` (só as que têm texto transcrito), `q` (texto da transcrição), `aircraft` (endereço ICAO inteiro ou início do indicativo), `sort`, `order`, `limit`, `offset`; cada item traz `aircraft` (até 10 aeronaves próximas na abertura, a mais baixa primeiro: indicação, nunca afirmação) quando o hospedeiro fornece posições |
| `GET activity/summary` | contadores e mapa por hora (`tz` em minutos) |
| `GET counters` | os contadores da Atividade, **guardados para sempre** em tabelas próprias (`activity.db`): a retenção do registro e a exclusão de gravações nunca os tocam. `from`, `to` (RFC 3339; as horas e os dias locais que **começam** no período, a hora de `from` incluída; horas com mais de 62 dias ficam como dias locais inteiros) e `series` = `hour`, `day` ou `month` (transmissões por passo). Responde `start`, `since` (por família: totals, channels, noise), `hourly_since`, `totals` (`transmissions`, `clips`, `audio_ms`, `emergency`, `transcribed`, `keyword_hits`, `channels_heard`), `channels` (`id`, `transmissions`, `clips`, `audio_ms`), `noise` (`warnings`, `max_rise_db`, `above_ms`, `floors` com o piso médio de cada dongle) e `series`. Sem consulta periódica; cache de 30 s. `400 bad_period`, `400 bad_series`, `503 no_counters` |
| `POST counters/reset` | zera uma família a partir de agora: `{"family":"totals\|channels\|noise\|all","confirm":"RESET"}` (a palavra digitada pelo operador; sem ela `400 confirm` e nada muda); responde `{"family","since"}`; `400 bad_family`. Gravações, transcrições e o registro não são tocados |
| `GET/DELETE recordings/{id}` | ouvir ou apagar uma gravação (só dentro das pastas configuradas ou da pasta da vigia de emergência, `<dados>/emergency`) |
| `GET discovery` | descoberta de frequências ativas, da memória: `{"on","min_hits","items":[...]}`; cada item `freq_hz`, `hits_today`, `hits`, `first`, `last`, `peak_snr_db`, `devices`, `on_now`; só as ouvidas ao menos `min_hits` vezes hoje, a mais de 10 kHz de um canal, não contínuas e não dispensadas, as mais ouvidas primeiro; `?all=1` acrescenta `heard` com tudo o que foi ouvido |
| `DELETE discovery/{freq_hz}` | esconde uma sugestão até o receptor reiniciar (continua contando): `204`, `400 bad_freq`, `404 not_found` |
| `GET iq-snippets` · `GET iq-snippets/file?path=` | lista e baixa os snippets de IQ (`.cs16` + sidecar `.json` do formato de arquivo IQ do fd-sdr; `503` sem capturador) |
| `GET auth` · `POST auth/setup` · `POST auth/login` · `POST auth/logout` · `PUT auth/password` | login do programa independente (senha de 8 a 72 bytes; 5 erros em 5 minutos bloqueiam novas tentativas por um tempo) |
| `POST calibrate/ppm` | mede o erro de frequência de um dispositivo numa portadora conhecida (`nominal_hz`; opcionais `device`, `near_hz` = onde ela aparece, até 50 kHz de distância, `span_hz` até 20000, `apply`); responde o erro em ppm e a correção que o anula, e com `apply` grava o `ppm` do dispositivo |
| `GET activity?has_text=1` | só as transmissões com transcrição não vazia; combina com `q`; `400 bad_query` se não for `1` ou `0` |
| `POST transcribe/{id}` | põe a transmissão na fila de transcrição agora, de qualquer canal: `202 {"queued": true, "position": n}`; `400 bad_id`, `404 not_found`, `409 transcription_off`, `409 no_recording`, `422 unsupported` (não é WAV), `503 no_transcription`. `GET activity?q=` busca no texto transcrito (até 100 caracteres) e cada item traz `transcript`; `GET status` traz o bloco `transcription` (`engine` = o que roda, `local` ou `remote`, a escolha do `auto`; `state` off/idle/working/paused/unavailable, `reason`, fila, contadores, `rtf`, `suggest`) |
| `GET transcription/presets` | as listas prontas que a tela de Ajustes oferece: `{"presets": [{"language": "pt", "vocabulary": [...grupos], "keywords": [...palavras de alerta]}, …]}` para pt, en, es, fr, de, it (estáticas, da memória). |
| `GET suggest` | aeroportos perto da estação com as frequências de banda aérea (cópia embutida do OurAirports, domínio público): `?km` (1–300; padrão `station.radius_km` ou 50), `?max` (1–50; padrão 15), `?lat&lon` opcionais. Centro: `lat`/`lon` da consulta, senão `station` da configuração, senão a posição da estação do hospedeiro; sem nenhuma, `located: false` e lista vazia. Cada aeroporto traz `ident`, `name`, `type`, `country`, `lat`, `lon`, `dist_km` e `freqs` (`kind`, `group`, `label`, `mhz` como publicado, `freq_hz` real, `spacing`, `channel` = canal já configurado a menos de 1 kHz). Erros `400 bad_position`, `bad_km`, `bad_max` |

## WebSockets

| Rota | Conteúdo |
|---|---|
| `ws/events` | JSON: níveis, abertura e fechamento do squelch, plano, estado dos dispositivos, passos do ganho inteligente (`gain`), ajustes da correção pela deriva (`ppm`) e, com alta prioridade, abertura e fechamento de um canal de vigia de emergência (`emg`, com `freq`) e, num canal com diversidade, a troca do dongle ouvido (`div`, com `dev`, `lvl`, `snr`); saúde de RF (`rf`, com `dev`, `ch` quando é de um canal, `state` = `rise`/`ok`/`reset`, `db` = subida, `lvl` = piso em dBFS); com detecção de voz, o fechamento de uma abertura sem voz traz `short: true` e `novoice: true`; quando uma transcrição contém uma palavra de alerta, `kw` (`ch`, `id` = a linha da atividade, `ts` = início da transmissão, `label`, `words`, `text`, `conf` 0–1), enviado assim que a transcrição é gravada: quem não estiver conectado nesse momento não o recebe (a linha se acha com `GET activity?q=`) |
| `ws/spectrum?device=&width=&fps=` | quadros binários de espectro de um dispositivo |
| `ws/audio` | escuta ao vivo: envie `{"sub":["canal"]}` (até 16) e receba quadros binários em ADPCM ou PCM16 |
| `GET live/stream`, `POST live/stream/{sid}` | escuta em segundo plano: áudio sem fim (WAV ou Ogg Opus) com os canais misturados no receptor; o POST troca canais e volumes |
