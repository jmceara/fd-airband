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

## Primeiro uso

1. Abra `http://localhost:8090` e crie a senha de administrador.
2. O assistente lista os receptores encontrados; aceite-os.
3. Adicione canais na aba **Canais**. Se preferir, importe um `rtl_airband.conf`.

### Quais dongles são usados

O receptor só abre os dongles que estão na configuração dele **e ligados**. Ele nunca escolhe um
sozinho: escolha cada um na aba **Dispositivos**. A importação de um `rtl_airband.conf` adiciona o
dongle citado no arquivo **desligado**.

Cada dongle configurado tem a chave **Usar na escuta**. Desligar libera aquele dongle na hora, e ligar
abre de novo. Os outros dongles continuam funcionando e nada é reiniciado.


## As abas

- **Ouvir:** espectro, waterfall e cartões dos canais. Toque no alto-falante para ouvir um canal no
  navegador; *Solo* deixa só ele. Um canal prioritário (★) abaixa os outros enquanto fala. Clique no
  espectro para ver detalhes; clique com o botão direito para criar um canal ali.
- **Canais:** criar, editar e remover. O **modo avançado** mostra as opções de squelch e de voz; por
  padrão tudo é automático.
- **Atividade:** transmissões anteriores, com reprodução e download.
- **Dispositivos:** ganho, correção de frequência, correção de IQ e, quando houver suporte, a alimentação
  da antena (bias-tee). **Leia o aviso de responsabilidade antes de ligá-la.** Receptores `rtl_tcp` são
  adicionados aqui.
- **Saídas:** crie gravações, transmissões Icecast, placa de som, UDP ou comando, e marque os canais que
  cada uma recebe.
- **Ajustes:** retenção, qualidade do áudio no navegador, opções do waterfall, canal de emergência e mixers.

Se os canais ocuparem uma faixa maior do que os receptores enxergam de uma vez, o receptor faz varredura
entre grupos.
