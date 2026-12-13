# OTZ

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/otz-logo-dark.svg">
  <img src="docs/assets/otz-logo-light.svg" alt="OTZ Engine · Go" width="212">
</picture>

[English](README.md) · [Español](README.es.md) · **Português**

O OTZ é uma engine OpenTibia 8.60 escrita em Go para datapacks de TFS 0.4. Implementa protocolo 8.60, API Lua do TFS 0.4, combate, magias, monstros, NPCs, casas e leilões, guildas e guerras, trocas, depot, correio, raids e Cast em um único executável, sem exigir um ambiente C++.
O OTZ está em desenvolvimento ativo. Já roda datapacks testados de TFS 0.4 e tem integração validada com sites externos de contas (AAC). Servidores customizados e casos específicos ainda podem apresentar problemas. A comunidade pode ajudar testando, relatando bugs e contribuindo com melhorias.

## Início rápido

Você precisa de um cliente 8.60. Para compilar a partir do código-fonte, instale o Git e a versão do Go indicada em [go.mod](go.mod).

### 1. Teste limpo (do zero, com SQLite)

1. Baixe e extraia o pacote para Windows, Linux ou macOS em [GitHub Releases](https://github.com/bitebait/otz/releases/latest) (confira nas notas da versão os avisos de configuração), ou compile na raiz do repositório com `./build.sh` (Linux/macOS) ou `.\build.bat` (Windows). Os dois scripts mostram o progresso da compilação. O executável do Windows já vem com o ícone do OTZ. Defina `VERSION` para incluir uma versão de lançamento (veja [Instalação](docs/pt-BR/INSTALL.md)).
2. Bloqueie o acesso externo às portas de login e jogo antes de iniciar o OTZ pela primeira vez. Rode `./otz` (Linux/macOS) ou `.\otz.exe` / duplo clique em `otz.exe` (Windows) com um usuário comum para criar `config.lua` a partir de `config.lua.dist` e o banco SQLite (`theforgottenserver.s3db`) se ainda não existirem.
3. Conecte seu cliente 8.60 em `127.0.0.1:7171`, entre com conta `1` e senha `1` e use o **Account Manager** para criar sua conta e seu personagem.

Para usar outro nome de banco SQLite, copie `config.lua.dist` para `config.lua`, ajuste `sqlFile` e inicialize com `./otz --init-sqlite local.s3db` (`.\otz.exe --init-sqlite local.s3db`).

Rode `./otz --help` para ver todas as opções. As opções com valor aceitam `--opção VALOR` e `--opção=VALOR`. Se o valor contiver `=`, use a forma separada (`--config profiles/a=b.lua`). As cores, o arquivo de PID e o idioma das dicas de `--check` estão em [Operação](docs/pt-BR/OPERATIONS.md#opções-de-linha-de-comando).

### 2. Testar num servidor TFS 0.4 já existente

1. Trabalhe sempre numa cópia separada de `data/`, `mods/`, `config.lua` e do banco de dados. Não importe `schemas/*.sql` por cima de um banco com dados nem rode `--init-sqlite` nessa cópia.
2. Aponte o `config.lua` da cópia para o banco copiado e rode `./otz --check` (`.\otz.exe --check`). Essa verificação somente leitura confere chaves de configuração, caminhos, tabelas SQL usadas pelos scripts, sintaxe Lua e codificação de texto antes de abrir portas ou alterar o banco.
3. Corrija eventuais erros apontados e suba a cópia com `./otz` (`.\otz.exe`) para validar login, salvamento e reinício antes de migrar um servidor em uso.

Para testar o Docker Compose localmente, rode `bash deploy/docker-local.sh` na raiz do repositório. Veja a [configuração local](docs/pt-BR/OPERATIONS.md#teste-local-com-docker-compose) ou o [guia para VPS](docs/pt-BR/OPERATIONS.md#docker-compose-vps). As imagens de cada versão para `linux/amd64` e `linux/arm64` são publicadas em `ghcr.io/bitebait/otz` ([escolher a imagem](docs/pt-BR/OPERATIONS.md#escolher-a-imagem-do-otz)). Para usar um site de contas com MySQL ou MariaDB, o [guia de instalação](docs/pt-BR/INSTALL.md#usar-com-um-site-de-contas-externo-aac) mostra a configuração do MyAAC, testado de ponta a ponta com Gesior Shop System. Para Gesior2012 e Znote AAC, foram conferidos alguns fluxos e os esquemas de banco de dados.

## Compatibilidade com datapacks

O OTZ usa o TFS 0.4 `r3777` como referência de comportamento e API, com `1.499` de `1.500` itens mapeados implementados (incluindo `77` opcodes 8.60 de entrada e `139` de saída, `399` funções da API Lua, `234` chaves do `config.lua` e `31` tabelas SQL; apenas o `ProtocolHTTP` legado e desativado fica de fora). Os testes cobriram os datapacks `r3749`, `r3777`, `r3884` e `r3973` em SQLite, `r3777` e `r3884` em MariaDB 11, e `r3884` em MySQL 8 (modo estrito). No `r3749`, remova a vírgula final do arquivo original `data/lib/000-constant.lua` em uma cópia do datapack.

O OTZ lê `pickupable`, `text` e `date` das definições de itens do `r3884`. Se o item não tiver texto ou data próprios, usa os do tipo. Se você apagar o texto de um item editável, ele continua vazio depois de salvar e recarregar.

O modo espectador Cast vem ativado em `config.lua.dist` (`enableCast = true`). Com `displayPlayersLogging = true`, o console do servidor escreve as linhas de login e logout dos jogadores. Recursos extras de TFS 0.3.7 e OTX2 (como AutoLoot e opções de fields para monstros) ficam opcionais no `config.lua`. Veja detalhes por revisão, notas para scripts customizados e alcance atual em [Compatibilidade](docs/pt-BR/COMPATIBILITY.md).

## Principais correções herdadas do TFS 0.4

Além de manter as regras de jogo do TFS 0.4, o OTZ corrige defeitos antigos herdados do servidor de referência:

1. **Segurança:** bloqueia injeção de código Lua, falhas de escape SQL, estouros de buffer e leituras de pacotes ou mapas malformados.
2. **Itens e economia:** trocas, casas, banco, correio offline e guerras gravam de forma atômica; remoção de dinheiro e compras em NPC validam o pagamento antes da entrega; itens em contêineres removidos do mapa são resgatados para a casa ou depot ao iniciar.
3. **Estabilidade:** recarregar vocações, `config.lua`, mods ou eventos não derruba o servidor, com proteções contra loops de NPC ou teleporte e divisões por zero.
4. **Bans, casas e GMs:** banimentos conferem o personagem salvo no banco, listas de casa e camas revalidam permissão ao editar ou deitar, criaturas invisíveis e GMs em *ghost mode* ficam ocultos, e o Admin exige criptografia e acesso local.
5. **Banco, comandos e acentos 8.60:** grava lotes completos no MySQL, corrige a janela de frags de 24 h, `/attr`, `/reload mods`/`all`, cria `logs/talkactions/` automaticamente e exibe acentos corretos no cliente 8.60 (`clientEncoding = "latin1"`).

Veja a tabela completa de [correções herdadas do TFS 0.4](docs/pt-BR/COMPATIBILITY.md#correções-herdadas-do-tfs-04).

## Por que Go

- **Binário único e compilação direta.** Escrito em Go puro (`CGO_ENABLED=0`), o OTZ gera um executável estático só com o Go instalado, sem Boost, autotools ou bibliotecas externas. Os pacotes prontos vêm com somas SHA-256 e atestado de compilação.
- **Segurança de memória e concorrência previsível:** uma fila ordenada de escritor único com recuperação de falhas isola o estado do jogo e do Lua da rede, evitando quedas por corrupção de memória e mantendo pacotes modulares fáceis de ler e alterar.
- **Eficiência em tempo de execução:** O OTZ usa a versão estável do Go e reduz o trabalho ao mover criaturas entre tiles, ler a área visível por blocos, buscar magias instantâneas com um índice e alocar tabelas Lua, além de atualizar os prazos de leitura com menos frequência durante rajadas de pacotes. Quando `GOGC` e `GOMEMLIMIT` ficam sem definir, o OTZ ajusta o coletor de lixo uma vez após a inicialização quando o heap é grande.
- **Feito para testar e fazer fuzzing localmente:** valide alterações num clone limpo com `go test ./...`, detecção de corrida de dados (`-race`), `-tags=tfsassert` e `81` alvos de fuzzing nativos em Go cobrindo protocolo, mapa, itens, Lua e persistência.
- **Checagens na inicialização e diagnóstico completo:** ao iniciar, o OTZ confere a configuração e os caminhos, abre o banco e pode criar o banco SQLite padrão. Use `--check` para o diagnóstico completo em modo somente leitura, que inclui sintaxe Lua, tabelas SQL usadas pelos scripts e codificação de texto do protocolo 8.60. Mostra os problemas do datapack com o arquivo e, quando disponível, a linha ou a posição em bytes.
  No terminal interativo do Linux, `--check --fix-case` mostra os ajustes de maiúsculas e minúsculas nos nomes dos arquivos do datapack e pede confirmação para cada um.
- **Segurança e admissão:** Admin e Manager restritos ao acesso local, além de senhas opcionais com `bcrypt` e atualização automática no login, suporte a PROXY protocol v1/v2 para proxies confiáveis e limites de conexão e pacotes por IP/sessão. Uma falha de RSA fecha a conexão, e avisos repetidos do mesmo endereço entram no log no máximo uma vez por minuto (veja [Operação](docs/pt-BR/OPERATIONS.md)).
- **Operação no dia a dia:** encerramento limpo com salvamento completo do mundo, `/healthz` e `/metrics` (Prometheus), opcionais e restritos a loopback por padrão no perfil de produção, logs de scripts e ticks lentos, além de Docker Compose, unidade `systemd` isolada e script de backup online. O `/metrics` informa a contagem e a duração dos salvamentos do mundo por tipo e resultado, além da fila de escrita (quadros e bytes somados entre conexões, idade do quadro mais antigo e zeros quando vazia).

<img src="docs/assets/otz-cli.png" alt="Prévia da inicialização do OTZ com SQLite" width="520">

## Documentação

- [Instalação](docs/pt-BR/INSTALL.md): pacotes prontos, compilação a partir do código-fonte, MySQL/MariaDB e exemplo de site de contas (AAC).
- [Migração](docs/pt-BR/MIGRATION.md): como testar um servidor TFS 0.4 ou OTX2 numa cópia, chaves de texto no storage, recursos opcionais e sites de contas (AAC).
- [Operação](docs/pt-BR/OPERATIONS.md): Docker Compose, systemd, limites de conexão, intervalo opcional para mover itens (`antiPushDelay`), logs, backups, monitoramento, conferências de fila em loopback e o [save global diário](docs/pt-BR/OPERATIONS.md#save-global-diário).
- [Compatibilidade](docs/pt-BR/COMPATIBILITY.md): revisões testadas, tabela de correções herdadas do TFS 0.4, AACs, codificação de texto e limites atuais.
- [Contribuir](CONTRIBUTING.md): arquitetura, testes, medições locais e pull requests. Relate falhas de segurança em privado via [SECURITY.md](SECURITY.md).

[Todos os guias e idiomas](docs/README.md)

## Desenvolvendo com agentes de IA

Agentes de código podem ler [AGENTS.md](AGENTS.md) (também importado por [CLAUDE.md](CLAUDE.md)) junto com [CONTRIBUTING.md](CONTRIBUTING.md) para consultar a estrutura do repositório, os comandos de compilação e teste num clone limpo, as regras de arquitetura e os critérios de compatibilidade.

Revise todo o código gerado pelo agente e execute as verificações localmente antes de abrir um pull request.

## Créditos e licença

O OTZ se baseia no trabalho de OpenTibia, The Forgotten Server 0.4 (`r3777`), Fir3element e das comunidades OTX e TFS. Veja [NOTICE](NOTICE) para dependências e atribuições completas.

Distribuído sob a licença [GPL-3.0-or-later](LICENSE).

O OTZ é um projeto open-source independente, sem vínculo nem endosso da CipSoft GmbH. *Tibia* é marca registrada da CipSoft GmbH. Este repositório não distribui o cliente oficial, sprites, gráficos nem mapas.
