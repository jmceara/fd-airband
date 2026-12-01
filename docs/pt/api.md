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
| `GET status` | estado do motor, canais, saídas e ouvintes (consultada periodicamente) |
| `GET plan` | plano de recepção: janelas e canais por dispositivo |
| `GET config` · `PUT config` | ler ou substituir a configuração inteira |
| `POST import/rtl-airband` | converter e mesclar um `rtl_airband.conf` (simulação por padrão; `apply` para gravar) |
| `GET devices` | dispositivos configurados e detectados |
| `POST devices/rescan` | nova busca por receptores |
| `POST devices/serial` | gravar um serial próprio num RTL-SDR livre (usa `rtl_eeprom`, com backup antes) |
| `GET/POST channels` · `PUT/DELETE channels/{id}` | canais (apagar remove também as referências) |
| `GET/POST outputs` · `PUT/DELETE outputs/{id}` | saídas e o estado de cada uma |
| `GET activity` | registro paginado: `channel`, `from`, `to`, `min_ms`, `with_file`, `sort`, `order`, `limit`, `offset` |
| `GET activity/summary` | contadores e mapa por hora (`tz` em minutos) |
| `GET/DELETE recordings/{id}` | ouvir ou apagar uma gravação (só dentro das pastas configuradas) |
| `GET auth` · `POST auth/setup` · `POST auth/login` · `POST auth/logout` · `PUT auth/password` | login do programa independente (senha de 8 a 72 bytes; 5 erros em 5 minutos bloqueiam novas tentativas por um tempo) |
| `POST calibrate/ppm` · `GET suggest` | reservadas: respondem `501` |

## WebSockets

| Rota | Conteúdo |
|---|---|
| `ws/events` | JSON: níveis, abertura e fechamento do squelch, plano e estado dos dispositivos |
| `ws/spectrum?device=&width=&fps=` | quadros binários de espectro de um dispositivo |
| `ws/audio` | escuta ao vivo: envie `{"sub":["canal"]}` (até 16) e receba quadros binários em ADPCM ou PCM16 |
