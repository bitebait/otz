# OTZ

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/otz-logo-dark.svg">
  <img src="docs/assets/otz-logo-light.svg" alt="OTZ Engine · Go" width="212">
</picture>

[English](README.md) · [Español](README.es.md) · **Português**

[Site e docs](https://otzengine.dev/pt-br/) · [Releases](https://github.com/bitebait/otz/releases/latest) · [Changelog](https://otzengine.dev/pt-br/changelog/) · [Atualização](docs/pt-BR/UPGRADING.md) · [config.lua](docs/pt-BR/CONFIG.md) · [Compatibilidade](docs/pt-BR/COMPATIBILITY.md) · [Benchmarks](https://otzengine.dev/pt-br/compare/) · [Servidor de testes (Brasil)](https://test.otzengine.dev) · [Discussions](https://github.com/bitebait/otz/discussions)

O OTZ é uma engine open-source para servidores OpenTibia 8.60 escrita em Go, baseada no TFS 0.4. Rode seu datapack, banco SQL e site AAC em um único executável independente (Windows com ícone do OTZ, Linux, macOS, Docker) ou compile direto do código-fonte com `go build ./cmd/otz` (sem CMake, Boost ou autotools).

Implementa o protocolo 8.60, a API Lua do TFS 0.4, combate, magias, monstros, NPCs, casas e leilões, guildas e guerras, trocas, depot, correio, raids e Cast, junto com integrações testadas com MyAAC, Gesior2012 e Znote AAC.

## Início rápido

Você precisa de um cliente 8.60. Para compilar a partir do código-fonte, instale o Git e a versão do Go indicada em [go.mod](go.mod).

### 1. Teste local limpo (SQLite)

1. Baixe e extraia o pacote para Windows, Linux ou macOS em [GitHub Releases](https://github.com/bitebait/otz/releases/latest) (ou compile na raiz do repositório com `go build ./cmd/otz`, `.\build.bat` ou `./build.sh`; veja [Instalação](docs/pt-BR/INSTALL.md)).
2. Dentro da pasta do pacote extraído, rode `.\otz.exe` (ou dê duplo clique em `otz.exe`) no Windows, ou `./otz` no Linux/macOS, com um usuário comum. O OTZ cria `config.lua` a partir de `config.lua.dist` e inicializa `theforgottenserver.s3db` a partir de `schemas/sqlite.sql` com o mundo inicial em [`data/`](data/README.md). Mantenha as portas TCP `7171`/`7172` privadas no firewall durante testes locais, ou inicie com `TFS_FORCE_LOOPBACK=1` ([Iniciar com SQLite](docs/pt-BR/INSTALL.md#iniciar-com-sqlite)).
3. Conecte seu cliente 8.60 em `127.0.0.1:7171`, entre com conta `1` e senha `1` e use o **Account Manager** para criar sua conta e seu personagem.

### 2. Testar num servidor TFS 0.4 já existente

1. Copie `data/`, `mods/`, `config.lua` e seu banco de dados para uma pasta de teste (não rode `--init-sqlite` nem importe `schemas/*.sql` sobre um banco existente).
2. Aponte o `config.lua` para esse banco e rode `.\otz.exe --check` (PowerShell) ou `./otz --check` (Linux/macOS) para conferir chaves de configuração, caminhos, tabelas SQL usadas pelos scripts, sintaxe Lua e codificação 8.60 sem abrir portas nem alterar arquivos. No Linux, `./otz --check --fix-case` mostra ajustes de maiúsculas nos nomes dos arquivos e pede confirmação antes de renomear cada um.
3. Corrija os erros apontados e inicie com `.\otz.exe` ou `./otz` para conferir login, salvamento e reinício.

Para subir OTZ e MariaDB localmente com Docker Compose no Linux, macOS ou Windows, copie `.env.example` para `.env` (`chmod 600 .env` no Linux/macOS), defina `OTZ_DB_PASSWORD` e rode `docker compose -f docker-compose.local.yml up -d --build` na raiz do repositório ([teste local](docs/pt-BR/OPERATIONS.md#teste-local-com-docker-compose) · [guia para VPS](docs/pt-BR/OPERATIONS.md#docker-compose-vps)). Imagens multiarquitetura (`linux/amd64`, `linux/arm64`) são publicadas em `ghcr.io/bitebait/otz` ([escolher a imagem](docs/pt-BR/OPERATIONS.md#escolher-a-imagem-do-otz)). Com MySQL ou MariaDB e site externo de contas, [Instalação](docs/pt-BR/INSTALL.md#usar-com-um-site-de-contas-externo-aac) detalha MyAAC + Gesior Shop System, além de fluxos conferidos para Gesior2012 e Znote AAC.

Rodou o `--check` no seu datapack TFS 0.4? Poste um resumo de 3 linhas (revisão do datapack, sistema/banco e resultado do `--check`) na [Discussion #1](https://github.com/bitebait/otz/discussions/1). Se você rodar um servidor em OTZ, também pode listá-lo grátis em [otzengine.dev/pt-br/servers/submit/](https://otzengine.dev/pt-br/servers/submit/) apenas para ajudar no desenvolvimento com testes reais e relatos.

<img src="docs/assets/otz-cli.png" alt="Prévia da inicialização do OTZ com SQLite" width="520">

## Compatibilidade com datapacks

O OTZ usa o TFS 0.4 `r3777` como referência de comportamento e API. Os testes de ponta a ponta cobriram `r3749`, `r3777`, `r3884` e `r3973` em SQLite, `r3777` e `r3884` em MariaDB, e `r3884` em MySQL (modo estrito), além de fluxos reais com MyAAC, Gesior2012 e Znote AAC. No `r3749`, remova primeiro a vírgula sobrando do arquivo original `data/lib/000-constant.lua` (`--check` aponta a linha exata).

Datapacks OTX2 completos ainda não foram validados; teste scripts, banco e site juntos numa cópia antes de migrar um servidor ativo. Opções selecionadas de TFS 0.3.7 e OTX2 (como AutoLoot e regras de fields para monstros) ficam opcionais no `config.lua`. Veja [Compatibilidade](docs/pt-BR/COMPATIBILITY.md) ou o [guia de compatibilidade online](https://otzengine.dev/pt-br/docs/compatibility/) para detalhes e limites.

## Principais correções sobre o TFS 0.4

Além de manter as regras de jogo do TFS 0.4, o OTZ corrige defeitos clássicos herdados do servidor de referência:

1. **Segurança:** bloqueia injeção de código Lua, falhas de escape SQL, estouros de buffer e leituras de pacotes ou mapas malformados.
2. **Itens e economia:** trocas, casas, banco, correio offline e guerras gravam de forma atômica; remoção de dinheiro e compras em NPC validam o pagamento antes da entrega; itens em contêineres removidos do mapa são resgatados para a casa ou depot ao iniciar.
3. **Estabilidade:** recarregar vocações, `config.lua`, mods ou eventos não derruba o servidor, com proteções contra loops de NPC ou teleporte e divisões por zero.
4. **Banimentos, casas e GMs:** banimentos conferem o personagem gravado no banco, listas e camas de casas revalidam permissões ao editar ou usar, alvos invisíveis e GMs em modo fantasma seguem ocultos, e o Admin exige criptografia e acesso local.
5. **Banco, comandos e acentos 8.60:** grava lotes completos no MySQL, corrige janelas de 24 horas de frags, `/attr`, `/reload mods`/`all`, cria `logs/talkactions/` automaticamente e exibe acentos limpos nos clientes 8.60 oficiais (`clientEncoding = "latin1"`).

Veja a tabela completa de [correções herdadas do TFS 0.4](docs/pt-BR/COMPATIBILITY.md#correções-herdadas-do-tfs-04).

## Por que Go

- **Binário único, compilação simples:** compila em um executável estático com `go build ./cmd/otz` (sem CMake, Boost ou autotools). Os pacotes publicados vêm com checksums `SHA256SUMS.txt` e atestações de build no GitHub.
- **Segurança de memória e concorrência previsível:** uma fila ordenada de escritor único com recuperação de falhas isola o estado do jogo e do Lua da rede, evitando quedas por corrupção de memória e mantendo pacotes modulares.
- **Diagnóstico e operação prontos:** `--check` somente leitura, encerramento limpo com salvamento completo do mundo, `/healthz` e `/metrics` (Prometheus) opcionais em loopback, logs de scripts e ticks lentos, Admin e Manager restritos ao acesso local, senhas opcionais com `bcrypt`, PROXY protocol v1/v2, limites por IP, Docker Compose, unidade `systemd` protegida e script de backup online.
- **Pronto para testar num clone limpo:** valide alterações localmente com `go test ./...`, `-race`, `-tags=tfsassert` e `81` alvos de fuzzing nativos em Go cobrindo protocolo, mapa, itens, Lua e persistência.

<details>
<summary>Detalhes do CLI, tempo de execução e compatibilidade</summary>

- **Caminho SQLite customizado e opções do CLI:** copie `config.lua.dist` para `config.lua`, ajuste `sqlFile` e rode `./otz --init-sqlite local.s3db` (`.\otz.exe --init-sqlite local.s3db`). Opções com valor aceitam `--opção VALOR` e `--opção=VALOR` (use a forma separada se o valor contiver `=`). Veja `./otz --help` e [Operação](docs/pt-BR/OPERATIONS.md#opções-de-linha-de-comando).
- **Eficiência e GC automático:** salvamento seletivo de casas, preparação de XML de monstros fora da fila durante o save global diário, decaimento de itens em lotes limitados e ajuste automático único de GC em heaps grandes quando `GOGC` e `GOMEMLIMIT` ficam sem definir.
- **Campos extras do `r3884`, Cast e `/metrics`:** `items.xml` lê `pickupable`, `text` e `date`; `config.lua.dist` ativa Cast (`enableCast = true`) e `displayPlayersLogging = true`; `/metrics` opcional expõe duração de saves, fila de escrita, recusas de admissão e métricas do runtime (veja [Operação](docs/pt-BR/OPERATIONS.md)).

</details>

## Documentação

- [Instalação](docs/pt-BR/INSTALL.md): pacotes prontos, `go build ./cmd/otz`, MySQL/MariaDB e exemplo de site de contas (AAC).
- [Migração](docs/pt-BR/MIGRATION.md): testes numa cópia TFS 0.4 ou OTX2, chaves de texto no storage, recursos opcionais e sites AAC.
- [Operação](docs/pt-BR/OPERATIONS.md): Docker Compose, systemd, limites de conexão, `antiPushDelay`, logs, backup, monitoramento e o [save global diário](docs/pt-BR/OPERATIONS.md#save-global-diário).
- [Compatibilidade](docs/pt-BR/COMPATIBILITY.md): revisões testadas, correções herdadas do TFS 0.4, AACs, codificação de texto e limites atuais.
- [Atualização](docs/pt-BR/UPGRADING.md) e [referência do `config.lua` (318 chaves)](docs/pt-BR/CONFIG.md): passos de atualização entre versões, rollback e todas as chaves de configuração.
- [Contribuir](CONTRIBUTING.md): arquitetura, testes, medições locais e pull requests. Falhas de segurança: [SECURITY.md](SECURITY.md).

[Todos os guias e idiomas](docs/README.md)

## Desenvolvendo com agentes de IA

Agentes de código podem ler [AGENTS.md](AGENTS.md) (também importado por [CLAUDE.md](CLAUDE.md)) junto com [CONTRIBUTING.md](CONTRIBUTING.md) para consultar a estrutura do repositório, os comandos de compilação e teste num clone limpo, as regras de arquitetura e os critérios de compatibilidade. Revise todo o código gerado e execute as verificações localmente antes de abrir um pull request.

## Estado do projeto

O OTZ está em desenvolvimento ativo com apoio de IA, validado por testes automatizados (incluindo `-race`) e uso real com datapacks TFS 0.4 e sites AAC. Estou constantemente revisando o código e o comportamento do servidor, caçando bugs e preparando correções para as próximas versões; por ser um projeto de uma pessoa só, pode haver atrasos de vez em quando, mas estou dando o meu melhor para manter e evoluir a engine.

## Créditos e licença

O OTZ é baseado em OpenTibia, TFS 0.4 r3777 (Fir3element) e nas comunidades OTX/TFS. Veja [NOTICE](NOTICE) para dependências e atribuições completas.

Distribuído sob a licença [GPL-3.0-or-later](LICENSE).

O OTZ é um projeto open-source independente, sem vínculo nem endosso da CipSoft GmbH. *Tibia* é marca registrada da CipSoft GmbH. Este repositório não distribui o cliente oficial, sprites, gráficos nem mapas.
