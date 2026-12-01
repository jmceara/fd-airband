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
  - acompanha o tema da página hospedeira.
- **Receptores usados por outros programas:** a hospedeira pode reservá-los (`device.ExternalClaim`), e o
  receptor nunca os abre.
- **Encerramento:** chame `Close`; ele encerra os WebSockets, libera os receptores e descarrega as gravações.

Veja `app.Options` para todos os campos.
