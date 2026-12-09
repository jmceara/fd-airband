# Integração em outra aplicação

[← README](../../README.pt.md) · *[English](../en/embedding.md)*

O pacote `app` monta o receptor inteiro; o binário independente é uma camada fina sobre ele.

```go
rec, err := app.New(app.Options{
	ConfigPath: "/path/airband.json",
	DataDir:    "/path/data",
	Standalone: false, // the host application authenticates every request
	Logf:       log.Printf,
})
if err != nil {
	return err
}
defer rec.Close()
mux.Handle("/airband/", http.StripPrefix("/airband", rec.Handler()))
```

Os dois módulos precisam estar no seu `go.mod` (use `replace` para clones locais até haver versões
publicadas). Somente plataformas de 64 bits: proteja a importação com tags de build se a sua aplicação
também compilar para 32 bits.

## Aeronaves e alertas vindos do hospedeiro

Duas opções de `app.Options` ligam o receptor ao que a aplicação hospedeira sabe:

- `Aircraft watch.AircraftSource`: `Aircraft() []watch.Aircraft` devolve as aeronaves que o hospedeiro rastreia agora
  (`Hex`, `Callsign`, `Lat`, `Lon`, `AltFt`, `Seen`). É chamada na goroutine do registro de atividade a cada abertura e
  deve responder da memória. Se o mesmo valor implementar `watch.StationSource` (`Station() (lat, lon, ok)`), canais sem
  `area` usam a posição da estação, que também é o centro da sugestão de aeroportos próximos quando a configuração não
  tem `station`. Com ela, cada transmissão guarda as aeronaves próximas do canal; sem ela o recurso
  fica ausente e a interface o esconde.
- `Alerts watch.AlertSink`: recebe um `watch.Alert` a cada abertura e fechamento de um canal de vigia de emergência
  (`Channel`, `Label`, `FreqHz`, `Open`, `At`, `Duration`, `LevelDB`, `SNRDB`…) para o hospedeiro repassar (MQTT,
  webhook). Roda na própria goroutine; um panic é recuperado e contado.

Nenhuma das duas faz o receptor depender do hospedeiro: ambas são interfaces deste módulo.

## Contrato com a aplicação hospedeira

- **Autenticação:** com `Standalone: false` o login próprio fica desligado. **A hospedeira precisa
  proteger `/airband/api/**`**, inclusive os WebSockets.
- **Caminho:** a interface precisa ser carregada de uma URL terminada em `/` (redirecione `/airband` para
  `/airband/`).
- **Modo embutido:** carregue como `/airband/?embed=1` (opcionalmente `&theme=dark|light` e
  `&lang=en|pt|es`). Nesse modo, com a página na mesma origem:
  - ela lê o token da hospedeira em `sessionStorage["jwt_token"]` e o envia como `Authorization: Bearer`
    e como `?token=` nos WebSockets;
  - num `401`, leva a janela inteira para `/login.html`;
  - veste a aparência da página hospedeira, acompanhada ao vivo: os tokens de cor dela (`--bg`, `--surface`,
    `--text`, `--accent` e os demais), o `data-layout` (com `sidebar` as abas viram um menu ao lado do conteúdo em
    telas largas) e o `data-density`; as configurações de Aparência ficam ocultas, porque são da hospedeira;
  - o documento do frame é o único que rola: nenhum painel da página tem barra de rolagem vertical própria, então a
    hospedeira deve dar ao frame a altura da sua área e deixar o frame rolar.
- **Receptores usados por outros programas:** a hospedeira pode reservá-los (`device.ExternalClaim`), e o
  receptor nunca os abre.
- **Encerramento:** chame `Close`; ele encerra os WebSockets, libera os receptores e descarrega as gravações.

Veja `app.Options` para todos os campos.
