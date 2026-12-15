# OTZ

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/otz-logo-dark.svg">
  <img src="docs/assets/otz-logo-light.svg" alt="OTZ Engine · Go" width="212">
</picture>

[English](README.md) · [Español](README.es.md) · **Português**

[Site e docs](https://otzengine.dev/pt-br/) · [Releases](https://github.com/bitebait/otz/releases/latest) · [Changelog](https://otzengine.dev/pt-br/changelog/) · [Compatibilidade](docs/pt-BR/COMPATIBILITY.md) · [Servidor público de testes](https://test.otzengine.dev) · [Discussions](https://github.com/bitebait/otz/discussions) · [Benchmarks](https://otzengine.dev/pt-br/compare/)

**Rode seu servidor TFS 0.4 em uma engine moderna em Go.** O OTZ é um novo servidor OpenTibia 8.60 escrito em Go, baseado no TFS 0.4. Traga seu datapack, banco SQL e site AAC em um executável único para Windows (com ícone do OTZ), Linux e macOS, sem compilador C++, Boost ou autotools.

Implementa o protocolo 8.60, a API Lua do TFS 0.4, combate, magias, monstros, NPCs, casas e leilões, guildas e guerras, trocas, depot, correio, raids e Cast, junto com integrações testadas com MyAAC, Gesior2012 e Znote AAC.

## Início rápido

Você precisa de um cliente 8.60. Para compilar a partir do código-fonte, instale o Git e a versão do Go indicada em [go.mod](go.mod).

### 1. Teste local limpo (SQLite)

1. Baixe e extraia o pacote para Windows, Linux ou macOS em [GitHub Releases](https://github.com/bitebait/otz/releases/latest) (ou compile na raiz do repositório com `.\build.bat` no Windows ou `./build.sh` no Linux/macOS; veja [Instalação](docs/pt-BR/INSTALL.md)).
2. Mantenha as portas TCP `7171`/`7172` privadas no firewall ou inicie com `TFS_FORCE_LOOPBACK=1` ([Iniciar com SQLite](docs/pt-BR/INSTALL.md#iniciar-com-sqlite)). Rode `.\otz.exe` (ou dê duplo clique em `otz.exe`) no Windows, ou `./otz` no Linux/macOS, com um usuário comum. Em uma pasta limpa, o OTZ cria `config.lua` a partir de `config.lua.dist` e inicializa `theforgottenserver.s3db` usando o mundo mínimo inicial em [`data/`](data/README.md) (uma cidade, área de spawn e Account Manager para testes locais).
3. Conecte seu cliente 8.60 em `127.0.0.1:7171`, entre com conta `1` e senha `1` e use o **Account Manager** para criar sua conta e seu personagem.

### 2. Testar num servidor TFS 0.4 já existente

1. Copie `data/`, `mods/`, `config.lua` e seu banco de dados para uma pasta de teste (não rode `--init-sqlite` nem importe `schemas/*.sql` sobre um banco existente).
2. Aponte o `config.lua` para esse banco e rode `.\otz.exe --check` (Windows PowerShell) ou `./otz --check` (Linux/macOS) para conferir chaves de configuração, caminhos, tabelas SQL usadas pelos scripts, sintaxe Lua e codificação 8.60 sem abrir portas nem alterar arquivos. No Linux, `./otz --check --fix-case` mostra ajustes de maiúsculas nos nomes dos arquivos e pede confirmação antes de renomear cada um.
3. Corrija os erros apontados e inicie com `.\otz.exe` ou `./otz` para conferir login, salvamento e reinício.

Para subir OTZ e MariaDB localmente com Docker Compose, rode `bash deploy/docker-local.sh` na raiz do repositório ([teste local](docs/pt-BR/OPERATIONS.md#teste-local-com-docker-compose) · [guia para VPS](docs/pt-BR/OPERATIONS.md#docker-compose-vps)). Imagens multiarquitetura (`linux/amd64`, `linux/arm64`) são publicadas em `ghcr.io/bitebait/otz` ([escolher a imagem](docs/pt-BR/OPERATIONS.md#escolher-a-imagem-do-otz)). Com MySQL ou MariaDB e site externo de contas, [Instalação](docs/pt-BR/INSTALL.md#usar-com-um-site-de-contas-externo-aac) traz a configuração testada do MyAAC + Gesior Shop System, além de fluxos conferidos para Gesior2012 e Znote AAC.

Rodou o `--check` no seu datapack TFS 0.4? Poste um resumo de 3 linhas (revisão do datapack, sistema/banco e resultado do `--check`) na [Discussion #1](https://github.com/bitebait/otz/discussions/1). Use **Watch -> Releases only** ou **Star** para acompanhar novas versões.

<img src="docs/assets/otz-cli.png" alt="Prévia da inicialização do OTZ com SQLite" width="520">

## Compatibilidade com datapacks

O OTZ usa o TFS 0.4 `r3777` como referência de comportamento e API, com `1.499` de `1.500` itens mapeados implementados (`77` opcodes 8.60 de entrada e `139` de saída, `399` funções da API Lua, `234` chaves do `config.lua` e `31` tabelas SQL; apenas o `ProtocolHTTP` legado e sem uso fica de fora). Os testes cobriram `r3749`, `r3777`, `r3884` e `r3973` em SQLite, `r3777` e `r3884` em MariaDB 11, e `r3884` em MySQL 8 (modo estrito). No `r3749`, remova primeiro a vírgula sobrando do arquivo original `data/lib/000-constant.lua`.

Datapacks OTX2 completos ainda não foram validados; teste scripts, banco e site juntos antes de migrar um servidor ativo. Opções selecionadas de TFS 0.3.7 e OTX2 (como AutoLoot e regras de fields para monstros) ficam opcionais no `config.lua`. Veja [Compatibilidade](docs/pt-BR/COMPATIBILITY.md) para detalhes por revisão e limites atuais.

## Principais correções sobre o TFS 0.4

Além de manter as regras de jogo do TFS 0.4, o OTZ corrige defeitos clássicos herdados do servidor de referência:

1. **Segurança:** bloqueia injeção de código Lua, falhas de escape SQL, estouros de buffer e leituras de pacotes ou mapas malformados.
2. **Itens e economia:** trocas, casas, banco, correio offline e guerras gravam de forma atômica; remoção de dinheiro e compras em NPC validam o pagamento antes da entrega; itens em contêineres removidos do mapa são resgatados para a casa ou depot ao iniciar.
3. **Estabilidade:** recarregar vocações, `config.lua`, mods ou eventos não derruba o servidor, com proteções contra loops de NPC ou teleporte e divisões por zero.
4. **Bans, casas e GMs:** banimentos conferem o personagem salvo no banco, listas de casa e camas revalidam permissão ao editar ou deitar, criaturas invisíveis e GMs em *ghost mode* ficam ocultos, e o Admin exige criptografia e acesso local.
5. **Banco, comandos e acentos 8.60:** grava lotes completos no MySQL, corrige a janela de frags de 24 h, `/attr`, `/reload mods`/`all`, cria `logs/talkactions/` automaticamente e exibe acentos corretos no cliente 8.60 (`clientEncoding = "latin1"`).

Veja a tabela completa de [correções herdadas do TFS 0.4](docs/pt-BR/COMPATIBILITY.md#correções-herdadas-do-tfs-04).

## Por que Go

- **Binário único e compilação direta:** escrito em Go puro, gera um executável estático só com o Go instalado, sem Boost, autotools ou bibliotecas externas. Os pacotes prontos vêm com arquivo `SHA256SUMS.txt` e atestação de compilação do GitHub.
- **Segurança de memória e concorrência previsível:** uma fila ordenada de escritor único com recuperação de falhas isola o estado do jogo e do Lua da rede, evitando quedas por corrupção de memória e mantendo pacotes modulares fáceis de ler e evoluir.
- **Diagnóstico e operação prontos:** `--check` somente leitura, encerramento limpo com salvamento completo do mundo, `/healthz` e `/metrics` (Prometheus) opcionais em loopback, logs de scripts e ticks lentos, Admin e Manager restritos ao acesso local, senhas opcionais com `bcrypt`, PROXY protocol v1/v2, limites de conexão e pacotes por IP, Docker Compose, unidade `systemd` protegida e script de backup online.
- **Pronto para testar num clone limpo:** valide alterações localmente com `go test ./...`, verificação de concorrência do Go (`-race`), `-tags=tfsassert` e `81` alvos de fuzzing nativos em Go cobrindo protocolo, mapa, itens, Lua e persistência.

<details>
<summary>Detalhes do CLI, tempo de execução e compatibilidade</summary>

- **Caminho SQLite customizado e opções do CLI:** copie `config.lua.dist` para `config.lua`, ajuste `sqlFile` e rode `./otz --init-sqlite local.s3db` (`.\otz.exe --init-sqlite local.s3db`). Rode `./otz --help` para ver todas as opções: opções com valor aceitam `--opção VALOR` e `--opção=VALOR` (se o valor contiver `=`, use a forma separada como `--config profiles/a=b.lua`). Os scripts de compilação aceitam `VERSION` para gravar uma versão de lançamento; cores, arquivo de PID e idioma das dicas de `--check` ficam em [Operação](docs/pt-BR/OPERATIONS.md#opções-de-linha-de-comando).
- **Eficiência e ajuste automático de GC:** o OTZ reduz o trabalho no movimento entre tiles, na leitura de área visível por blocos, na busca indexada de magias instantâneas, na alocação de tabelas Lua e nos prazos de leitura durante rajadas de rede. Quando `GOGC` e `GOMEMLIMIT` ficam sem definir, o OTZ ajusta o coletor de lixo uma vez após a inicialização em heaps grandes.
- **Campos extras do `r3884` e opções de console:** `items.xml` lê `pickupable`, `text` e `date` (itens sem texto ou data próprios herdam do tipo, e apagar o texto de um item editável mantém o campo vazio após salvar e recarregar). O modo espectador Cast vem ativado em `config.lua.dist` (`enableCast = true`), e `displayPlayersLogging = true` imprime linhas de login e logout dos jogadores no console.
- **Logs de admissão e visibilidade no `/metrics`:** uma falha de RSA fecha a conexão na hora e limita avisos repetidos do mesmo endereço a no máximo uma vez por minuto. Com `/metrics` ativo, o servidor expõe contagem e duração dos salvamentos do mundo por tipo e resultado, além dos totais e da idade da fila de escrita (veja [Operação](docs/pt-BR/OPERATIONS.md)).

</details>

## Documentação

- [Instalação](docs/pt-BR/INSTALL.md): pacotes prontos, compilação a partir do código-fonte, MySQL/MariaDB e exemplo de site de contas (AAC).
- [Migração](docs/pt-BR/MIGRATION.md): testes de um servidor TFS 0.4 ou OTX2, chaves de texto no storage, recursos opcionais e sites de contas (AAC).
- [Operação](docs/pt-BR/OPERATIONS.md): Docker Compose, systemd, limites de conexão, intervalo opcional para mover itens (`antiPushDelay`), logs, backup, monitoramento e o [save global diário](docs/pt-BR/OPERATIONS.md#save-global-diário).
- [Compatibilidade](docs/pt-BR/COMPATIBILITY.md): revisões testadas, tabela de correções herdadas do TFS 0.4, AACs, codificação de texto e limites atuais.
- [Contribuir](CONTRIBUTING.md): arquitetura, testes, medições locais e pull requests. Relate falhas de segurança em privado via [SECURITY.md](SECURITY.md).

[Todos os guias e idiomas](docs/README.md)

## Desenvolvendo com agentes de IA

Agentes de código podem ler [AGENTS.md](AGENTS.md) (também importado por [CLAUDE.md](CLAUDE.md)) junto com [CONTRIBUTING.md](CONTRIBUTING.md) para consultar a estrutura do repositório, os comandos de compilação e teste num clone limpo, as regras de arquitetura e os critérios de compatibilidade. Revise todo o código gerado e execute as verificações localmente antes de abrir um pull request.

## Créditos e licença

O OTZ se baseia no trabalho de OpenTibia, The Forgotten Server 0.4 (`r3777`), Fir3element e das comunidades OTX e TFS. Veja [NOTICE](NOTICE) para dependências e atribuições completas.

Distribuído sob a licença [GPL-3.0-or-later](LICENSE).

O OTZ é um projeto open-source independente, sem vínculo nem endosso da CipSoft GmbH. *Tibia* é marca registrada da CipSoft GmbH. Este repositório não distribui o cliente oficial, sprites, gráficos nem mapas.
