# fd-airband: logotipo e ícones

*[English](README.md)*

Toda imagem que identifica este programa sai desta pasta. Antes de pôr ou trocar um logotipo, ícone ou favicon em qualquer lugar, ache o lugar nas tabelas abaixo e copie o arquivo indicado.

A marca é um fone de piloto em turquesa claro sobre um disco quase preto, com um avião entre as conchas e um ponto laranja no microfone; no nome, um avião laranja faz o pingo do "i".

## Uso atual

| Lugar | Desta pasta | Para |
|---|---|---|
| Ícone do executável do Windows | `app/app.ico` | `cmd/airband/winres/icon.ico` |
| Aba do navegador e atalho no celular | `web/favicon.ico`, `png/icon-32.png`, `web/apple-touch-icon.png` | `web/icon.ico`, `icon-32.png`, `icon-180.png` e os mesmos três em `web/login/` |
| Cabeçalho da página | `svg/icon-small.svg` | `web/icon.svg` |
| Página de entrada | `web/apple-touch-icon.png` | `web/login/icon-180.png` |
| Alto do README | `svg/logo-on-light.svg`, `svg/logo-on-dark.svg` | `README.md`, `README.pt.md` |

Um lugar que passa a usar ou deixa de usar uma imagem muda esta tabela na mesma mudança.

## Que arquivo usar em cada lugar, agora e no futuro

| Lugar | Arquivo |
|---|---|
| Página, documento ou tela clara | `svg/logo-on-light.svg` |
| Fundo escuro | `svg/logo-on-dark.svg` |
| Faixa estreita, como uma barra ou o alto de uma página | `svg/logo-on-light.svg`, `svg/logo-on-dark.svg` |
| Uma cor só: carimbo, gravação, camiseta | `svg/lockup-black.svg`, `svg/lockup-white.svg`, `svg/symbol-black.svg`, `svg/symbol-white.svg` |
| Executável, instalador e janela do Windows | `app/app.ico` |
| Aplicativo do macOS | `app/app.icns` |
| Atalho e pacote do Linux | `svg/icon.svg`, `png/icon-256.png` |
| Área de notificação do Windows | `app/tray-light-taskbar.ico` (barra clara), `app/tray-dark-taskbar.ico` (barra escura) |
| Página web ou aplicativo web instalável | tudo de `web/` |
| Tudo que aparece com 40 px ou menos | `svg/icon-small.svg`, `png/icon-16.png` a `icon-32.png`: redesenhados, porque o desenho completo vira borrão |
| Prévia de link, imagem social do repositório | `social/social-card-1280x640.png` |
| Foto de perfil | `social/avatar-512.png` |

## Regras

- Cor do programa: `#0c6470`. O laranja `#ff9433` é o destaque.
- Não redesenhe, estique, recolora ou corte os arquivos. Deixe em volta do logotipo um espaço livre de pelo menos meia altura da letra "d".
- Use o logotipo de fundo claro só sobre claro e o de fundo escuro só sobre escuro.
- Nos textos da interface o programa mantém o nome escrito; o logotipo não substitui o título da página.
- Os arquivos são gerados e trocados em conjunto. Um tamanho ou formato que faltar é exportado do SVG, nunca ampliado de um PNG, e entra aqui e na tabela.
- As letras são da Instrument Sans (SIL Open Font License), já convertidas em desenho: nenhum arquivo de fonte é necessário.
