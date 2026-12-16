# Operar o OTZ

[English](../en/OPERATIONS.md) · [Español](../es/OPERATIONS.md) · **Português**

Veja como rodar o OTZ numa VPS com Docker Compose ou systemd. Os arquivos do Compose e da pasta `deploy/` ficam no repositório. Para testar na sua máquina, siga o guia de [instalação](INSTALL.md).

## Perfil de produção

Os ajustes de `deploy/config.production.lua` não alteram seu mapa, banco nem o IP anunciado. O Docker Compose os aplica depois do `config.lua`; fora do Docker, copie para o final do `config.lua` o que precisar. Veja a [referência completa do `config.lua` (318 chaves)](CONFIG.md) para todas as opções e padrões.

| Área | Opções | Para que serve |
|---|---|---|
| Rede e login | `maxPacketsPerSecond`, `maxConnectionsPerIP`, `maxConnections`, `firstPacketTimeoutMs`, `readTimeoutMs`, `writeTimeoutMs`, `loginBlockSameProtocol` | Limita pacotes por sessão, conexões por IP e total, e define os prazos de conexão. Aumente `maxConnectionsPerIP` se jogadores compartilham um IP público. |
| Account Manager | `accountManager`, `accountManagerMaxAccountsPerIP`, `accountManagerWindowSeconds` | O perfil mantém o Account Manager do jogo ligado (`accountManager = true`), com limite padrão de 5 novas contas por IP a cada hora. |
| Nomes e aparência | `reservedNamePatterns`, `forbiddenNames`, `deletePlayersWithMonsterName`, `enforceOutfitColorMax`, `inviteExhaustMs` | Protege nomes reservados, recusa nomes de monstros, rejeita cores de outfit inválidas e limita a frequência de convites de party. |
| Itens por tile | `tileLimit`, `protectionTileLimit`, `houseTileLimit` | Limita os itens por tile, inclusive em zona de proteção e em casas. |
| Movimento de itens | `antiPushDelay = 0` | Um inteiro positivo em milissegundos limita a frequência com que cada jogador pode mover itens entre tiles distintos ou entre um slot do inventário e o tile em que está. Ao recarregar o `config.lua`, o novo intervalo vale a partir da próxima transferência efetiva. Zero desativa o limite na hora. Se você reativar o limite, qualquer intervalo ainda em curso mantém o prazo original. Sair do jogo e entrar de novo zera o intervalo do jogador. |
| Senhas | `encryptionType = "bcrypt"`, `bcryptUpgradeOnLogin`, `bcryptLegacyType` | Grava senhas novas com `bcrypt` e atualiza as antigas quando o jogador entra. |
| Observabilidade | `metricsListen`, `enablePprof`, `slowScriptThresholdMs`, `slowTickThresholdMs` | O perfil de produção ativa as métricas em loopback por padrão. Você também pode registrar chamadas Lua e ciclos do jogo que demorarem demais. |
| PROXY protocol | `proxyProtocol`, `proxyTrustedCIDRs` | Bloco comentado: ative só atrás de um proxy confiável. |

O modo espectador do Cast vem ligado por padrão. Com `displayPlayersLogging = true`, o console do servidor escreve as linhas de login e logout dos jogadores. As opções extras do Cast, o AutoLoot, o filtro de anúncios e outras opções de jogo ficam comentados no `config.lua.dist`.

### Senhas

Antes de ativar `bcrypt` numa base existente, confirme que o seu AAC aceita o formato e que a coluna `accounts.password` comporta 60 caracteres. Faça backup. Voltar para um servidor antigo depois de gravar senhas `bcrypt` exige restaurar as senhas anteriores ou redefinir as convertidas. O servidor lê o modo de hash anterior em `server_config.encryption`. Se ele estiver ausente, informe o modo anterior em `bcryptLegacyType` antes de ativar `bcryptUpgradeOnLogin`.

- Ao iniciar, o OTZ confere a configuração, os caminhos e o banco. Para revisar mudanças antes de reiniciar, rode `./otz --check --config config.lua` na pasta do servidor. A checagem completa é opcional e roda sem abrir portas nem alterar o banco. Mostra os problemas do datapack com o arquivo e, quando disponível, a linha ou a posição em bytes. Se o catálogo de itens estiver indisponível, a checagem ainda valida a estrutura do mapa. Veja as dicas sobre maiúsculas e minúsculas em `paths` no Linux ou em `datapack` no Windows.
- Os avisos de API Lua indisponível mostram a API, a posição no script e o callback quando identificável. Cada VM Lua resume os avisos repetidos no diagnóstico seguinte ao fim da janela de 60 segundos ou no encerramento.

### Opções de linha de comando

- As opções com valor aceitam `--opção VALOR` e `--opção=VALOR`, e `./otz --help` as agrupa por finalidade. Se o valor contiver `=`, use a forma separada (`--config profiles/a=b.lua`), porque `--config=profiles/a=b.lua` descarta o texto a partir do segundo `=`. As cores só aparecem em terminais interativos. `--no-color`, um `NO_COLOR` ou `CI` não vazio e `TERM=dumb` as desativam, e os arquivos de log nunca contêm códigos de cor. A primeira variável preenchida em `LC_ALL`, `LC_MESSAGES`, `LANG` define o idioma das dicas de `--check` (EN, ES ou PT-BR, com inglês como padrão).
- `--runfile ARQUIVO` ou `runFile` grava o ID do processo em `ARQUIVO` enquanto o OTZ roda e deixa o arquivo vazio em um desligamento normal. Nomes curtos como `r` funcionam. Em `runFile`, os valores exatos `""`, `0`, `false` e `no` desativam o arquivo de PID. Na linha de comando use `--runfile=0`, porque um `--runfile=` vazio mantém a configuração `runFile`. Se o OTZ não puder gravar o PID, a inicialização avisa com o caminho e a causa e continua.

## Limites de conexão e admissão

Configure estes controles opcionais no `config.lua` ou no perfil de produção. Teste as mudanças numa cópia antes de abrir as portas. Esses limites valem depois que o tráfego chega ao servidor. Se precisar proteger a rede do servidor, use a filtragem do provedor.

- `maxPacketsPerSecond` limita os pacotes completos do cliente por sessão. O servidor fecha a sessão que ultrapassa o limite.
- `maxConnectionsPerIP` e `maxConnections` limitam as conexões simultâneas de login, jogo e status em todas as portas. O OTZ reserva uma vaga antes do handshake, libera a vaga quando a conexão fecha e encerra na hora as conexões acima do limite. Considere IPs públicos compartilhados. Experimente `maxConnections = 640`, `maxConnectionsPerIP = 4` e `maxPacketsPerSecond = 40` como ponto de partida e ajuste com um teste de carga. O endpoint opcional `/metrics` expõe `tfs_admission_refused_total`, com os motivos `per_ip` e `max_conns`. As duas séries aparecem mesmo em zero e excluem recusas durante o encerramento.
- Defina `managerPort = 0` em `config.lua` para desligar o protocolo Manager. O log de inicialização mostra então `> Manager protocol disabled (managerPort = 0).` Qualquer outro valor mantém o Manager só no loopback.
- A tabela de taxa de conexões rastreia no máximo 65.536 endereços ao mesmo tempo. Quando continua cheia após a varredura, novos endereços não rastreados são recusados sem remover o histórico nem os bloqueios ativos, e o aviso entra no log no máximo uma vez por minuto.
- `firstPacketTimeoutMs` cobre o primeiro pacote completo, incluindo o cabeçalho PROXY quando usado. `readTimeoutMs` e `writeTimeoutMs` definem os prazos de leitura e escrita seguintes.
- Com `proxyProtocol` ativo, `proxyTrustedCIDRs` define quais proxies podem informar o IP do cliente usado nos limites de conexão e banimentos. Teste o login pelo proxy antes de abrir o servidor.
- Limite tentativas de login e aplique a cota do Account Manager se permitir criação de contas dentro do jogo. Veja as opções em `deploy/config.production.lua` e as instruções sobre senhas. A cota rastreia no máximo 65.536 endereços ao mesmo tempo; enquanto essa tabela estiver cheia, endereços novos não criam contas até que as entradas antigas saiam da janela.
- Se a descriptografia RSA falhar, essa conexão é fechada. O primeiro aviso de um endereço sai na hora. O mesmo erro nesse endereço entra no log no máximo uma vez por minuto, e um erro diferente ainda sai na hora.
- Somente no Linux, `--admission-control-socket=/caminho/absoluto` abre um socket Unix de controle para as ferramentas de deploy. O diretório do socket precisa ter modo `0700` e só o próprio usuário do servidor pode se conectar. As duas admissões começam fechadas antes de o servidor aceitar tráfego, e a opção vem desativada por padrão. Windows e macOS recusam a opção na inicialização, e o `--check` também.

## Logs e console

- `outputLog` em `config.lua`, ou `--log=FILE` na linha de comando (que prevalece), copia a saída do servidor para um arquivo. Um nome relativo é criado dentro de `logsDirectory`; um caminho que começa com `/` ou com uma letra de unidade como `C:` é usado como está. Nomes curtos como `a` ou `ab` são válidos, e `otz --check` aplica a mesma regra.
- Em `outputLog`, um valor vazio, `0`, `false` e `no` desligam o arquivo de saída. Na linha de comando use `--log=0`, porque um `--log=` vazio mantém a configuração `outputLog`. Se você usava um arquivo chamado literalmente `false`, `no` ou `0`, renomeie-o ou escreva a configuração como `./false`, `./no` ou `./0`.
- As linhas do console começam com `[HH:MM:SS]`. Os arquivos de log (o de saída e `admin.log`) e os logs de canais de chat começam com `[DD/MM/YYYY HH:MM:SS]`, em horário local do servidor de 24 horas e com zeros à esquerda. Scripts que leem logs precisam interpretar esse formato, por exemplo `%d/%m/%Y %H:%M:%S`. As datas de autoria de itens dentro do jogo mantêm o formato original `D/M/YYYY H:M:S`.
- As listas de endereços e portas na inicialização usam vírgula e espaço. A mensagem de servidor pronto é `>> All systems ready, starting server...`, e o desligamento mostra `Preparing to shut down the server...` e depois `... done.` ou `... failed.` Atualize qualquer monitor que procure o texto antigo do console.

## Teste local com Docker Compose

Copie `.env.example` para `.env` (`chmod 600 .env` no Linux/macOS), defina `OTZ_DB_PASSWORD` e rode na raiz do repositório no Linux, macOS ou Windows (conecte seu cliente 8.60 a `127.0.0.1:7171`):

```bash
docker compose -f docker-compose.local.yml up -d --build
docker compose -f docker-compose.local.yml logs --tail=100
docker compose -f docker-compose.local.yml stop
docker compose -f docker-compose.local.yml down
```

Para usar uma imagem publicada sem compilar, defina `OTZ_IMAGE=ghcr.io/bitebait/otz:vX.Y.Z` no `.env`, rode `docker compose -f docker-compose.local.yml pull otz` e depois `docker compose -f docker-compose.local.yml up -d --no-build`. Se o `.env` já definir `OTZ_IMAGE`, comente essa linha antes de rodar `up -d --build` para evitar sobrescrever localmente a tag da imagem publicada. Em hosts Unix, `bash deploy/docker-local.sh` segue disponível como atalho opcional (mantém `.env.otz-local` com os volumes locais).

## Docker Compose (VPS)

### Passo a passo

Use o Docker Compose e uma cópia do arquivo Compose com as portas em loopback para conferir a configuração da VPS antes de abrir o acesso público. Mantenha as duas portas TCP (login e jogo) em loopback (`127.0.0.1`) ou bloqueadas no firewall de rede até trocar a senha da [conta inicial](#conta-inicial-e-contas-de-jogadores), bloqueá-la ou removê-la.

Copie `.env.example` para `.env` (restrinja as permissões no Linux/macOS com `chmod 600 .env`) e defina `OTZ_PUBLIC_IP=127.0.0.1` e `OTZ_DB_PASSWORD` para o teste local. Conecte o cliente a `127.0.0.1`. Copie `docker-compose.yml` para `docker-compose.loopback.yml` e adicione `127.0.0.1:` na frente das duas portas de `otz`:

```yaml
    ports:
      - "127.0.0.1:${OTZ_LOGIN_PORT:-7171}:${OTZ_LOGIN_PORT:-7171}/tcp"
      - "127.0.0.1:${OTZ_GAME_PORT:-7172}:${OTZ_GAME_PORT:-7172}/tcp"
```

Confira com `docker compose -f docker-compose.loopback.yml config --no-interpolate` que ambas as portas mantêm o prefixo literal `127.0.0.1:` (sem interpolar os segredos do `.env`) antes de subir:

```bash
docker compose -f docker-compose.loopback.yml config --no-interpolate
docker compose -f docker-compose.loopback.yml up -d --build
docker compose -f docker-compose.loopback.yml ps
docker compose -f docker-compose.loopback.yml logs --tail=100
```

Depois de proteger a conta inicial, coloque seu IP público em `OTZ_PUBLIC_IP` no `.env`, aplique as regras de firewall para `OTZ_LOGIN_PORT` e `OTZ_GAME_PORT` e rode `docker compose up -d` para aplicar a configuração de produção com `docker-compose.yml`.

No `.env`:

| Variável | Para que serve |
|---|---|
| `OTZ_PUBLIC_IP` | Endereço anunciado aos clientes (obrigatório). Use `127.0.0.1` no teste local. |
| `OTZ_DB_PASSWORD` | Senha do usuário do banco (obrigatória). Entre aspas simples se tiver caracteres especiais. |
| `OTZ_LOGIN_PORT`, `OTZ_GAME_PORT` | Portas publicadas e anunciadas ao cliente (padrão `7171` e `7172`). |
| `OTZ_CONFIG_FILE` | Arquivo de configuração base. Padrão: `./config.lua.dist`. Para personalizar, copie-o para `config.lua` e defina `OTZ_CONFIG_FILE=./config.lua`. |
| `OTZ_IMAGE` | Tag ou digest opcional de uma imagem publicada (veja [Escolher a imagem do OTZ](#escolher-a-imagem-do-otz)). Padrão: constrói `otz:local`. |
| `OTZ_PRODUCTION_CONFIG` | Caminho opcional para um perfil de produção personalizado. Faça uma cópia de `./deploy/config.production.lua` e indique o caminho da cópia nessa variável do `.env`. |
| `OTZ_GOMEMLIMIT`, `MARIADB_BUFFER_POOL`, `MARIADB_MAX_CONNECTIONS` | Memória do Go e do MariaDB (veja a tabela abaixo). |

Os arquivos de configuração e o datapack personalizados precisam ser legíveis pelo UID `65532` do container.

### Escolher a imagem do OTZ

Cada versão publica uma imagem atestada para `linux/amd64` e `linux/arm64` em `ghcr.io/bitebait/otz`, com tags `vX.Y.Z` e `X.Y.Z` (`latest` avança automaticamente em releases estáveis e as tags de versão nunca são regravadas).

- **Build local (padrão):** `docker compose up -d --build` constrói `otz:local` a partir deste repositório. Não rode `--build` ao usar uma imagem publicada em `OTZ_IMAGE`, ou o Docker compilará localmente por cima dessa tag.
- **Imagem publicada no GHCR:** defina `OTZ_IMAGE=ghcr.io/bitebait/otz:vX.Y.Z` (ou um digest `ghcr.io/bitebait/otz@sha256:...`) no `.env` rode `docker compose pull otz` e em seguida `docker compose up -d --no-build`. Em produção, fixe uma versão ou um digest em vez de `latest`.

### O que o Compose configura

- **OTZ** carrega a configuração base e depois o perfil indicado por `${OTZ_PRODUCTION_CONFIG:-./deploy/config.production.lua}`. Define o IP público, as portas e o banco (`mariadb:3306`) em `/etc/otz/config.lua`, monta `./data` e `./mods` só para leitura e grava o estado do servidor no volume `otz_state`.
- **OTZ** roda numa imagem mínima com o UID `65532` e limite de `65535` arquivos abertos. Reinicia sozinho, salvo parada manual (`restart: unless-stopped`), e tem até 5 minutos para encerrar (`stop_grace_period: 5m`).
- **OTZ** faz rotação dos logs (`max-size: 20m`, `max-file: 5`) e publica só as portas de login e jogo. As métricas ficam no loopback do contêiner.
- **MariaDB** usa uma rede interna isolada e mantém a porta `3306` fechada ao público. Importa `schemas/mysql.sql` ao inicializar um volume `mariadb_data` vazio. O OTZ espera que o banco passe no `healthcheck`.
- **MariaDB** grava as transações confirmadas no disco imediatamente com `innodb_flush_log_at_trx_commit=1`. O OTZ salva as mudanças do mundo que ainda estão em memória no seu próprio ciclo. Ajuste a memória e o limite de conexões do banco no `.env`.

### Checagem opcional antes de abrir as portas

O Compose roda as checagens essenciais ao iniciar o OTZ. Para checar a configuração à parte, rode `docker compose run --rm otz --check --config=/etc/otz/config.lua`. Mantenha esse caminho interno porque `docker compose run` substitui o comando do serviço.

### Conta inicial e contas de jogadores

Quando o Docker Compose inicializa um volume vazio do MariaDB, o schema cria a conta **Account Manager**. Para um teste local, entre num cliente 8.60 com o número de conta `1` e a senha `1` e selecione **Account Manager** para criar sua conta e seu personagem. Desativar `accountManager` não remove a conta `1`.

### Usar um site de contas externo (AAC)

Veja a tabela de [sites de contas testados](MIGRATION.md#sites-de-contas-aac) e o [exemplo completo com MyAAC](INSTALL.md#usar-com-um-site-de-contas-externo-aac).

- Use o banco do OTZ com `schemas/mysql.sql` e dê ao AAC um usuário próprio em `mariadb:3306`. No arquivo Compose do AAC, declare a rede do OTZ com `external: true` e `name: <projeto>_backend` (use o nome real do projeto Compose do OTZ) e conecte o serviço do AAC a essa rede. Mantenha a porta `3306` fechada ao público e sirva o site em HTTPS.
- Copie `deploy/config.production.lua` (por exemplo, para `deploy/config.site.lua`), aponte `OTZ_PRODUCTION_CONFIG` no `.env` e aplique os mesmos ajustes do exemplo de [Instalação](INSTALL.md#usar-com-um-site-de-contas-externo-aac): `accountManager = false` e `encryptionType` alinhado ao site (mantendo `bcrypt` quando suportado). Troque a senha ou remova a conta `1`/`1`.
- Consulte o status em `otz` pela porta `OTZ_LOGIN_PORT` (padrão `7171`). Use um intervalo de consulta igual ou maior que o `statusTimeout` do OTZ (5 segundos por padrão). O OTZ aplica esse limite por IP, então o padrão funciona com listas públicas que consultam o status a cada minuto. Monte `./data` só para leitura para o site ler itens, vocações e stages, e alinhe os `town_id` ao seu mapa.

### Memória por tamanho de VPS

Pontos de partida para um datapack pequeno, os mesmos do `.env.example`. Deixe folga para o sistema e para o mapa.

| RAM da VPS | `OTZ_GOMEMLIMIT` | `MARIADB_BUFFER_POOL` | `MARIADB_MAX_CONNECTIONS` |
|---|---|---|---|
| 2 GB | `768MiB` | `192M` | `40` |
| 4 GB | `2048MiB` | `384M` | `60` |
| 8 GB | `4096MiB` | `768M` | `100` |

### Ajustar o limite de memória do Go

`GOGC` controla quanto o heap cresce entre coletas. Um valor menor economiza memória e usa mais CPU. `GOMEMLIMIT` é um limite flexível para a memória gerenciada pelo Go. Reserve memória à parte para o banco, o sistema operacional e o que o Go não gerencia. O Compose repassa `GOGC` quando definida e usa `OTZ_GOMEMLIMIT` como valor alternativo de `GOMEMLIMIT`. O nome nativo tem prioridade mesmo com valor vazio. Qualquer uma das duas variáveis nativas, se definida, desativa o ajuste automático, inclusive com valor vazio ou `off`. A cópia de `.env.example` ativa `OTZ_GOMEMLIMIT=768MiB`. Comente essa linha e deixe as duas variáveis nativas sem definir para usar o ajuste automático. O Compose não impõe um limite padrão de memória.

Sem as duas variáveis nativas, o OTZ ajusta `GOGC` uma vez após o boot se o heap vivo passar de 768 MiB. O valor arredondado fica entre `60` e o padrão do Go, `100` (com 769 MiB, ainda dá `100`). O ajuste não fixa limite de memória e o valor segue o mesmo após `/reload`.

1. Comece com um limite que caiba na memória disponível. No Compose, defina `OTZ_GOMEMLIMIT` no `.env` e aplique com `docker compose up -d otz`. No systemd, rode `sudo systemctl edit otz`, adicione `Environment=GOMEMLIMIT=768MiB` em `[Service]` e reinicie o serviço. Para testar em primeiro plano, rode `GOMEMLIMIT=768MiB ./otz --config config.lua`. Os exemplos usam os `768MiB` da primeira linha. Use o valor que couber na sua máquina. Para ajustar o coletor manualmente, use `Environment=GOGC=80` no systemd ou rode `GOGC=80 ./otz --config config.lua`. Este arquivo Compose lê `GOGC`.
2. Meça na máquina de destino com uma cópia do datapack e a carga de jogadores prevista. Inclua a carga do mapa, os salvamentos e a cobrança de aluguel. Anote os picos de memória do processo ou contêiner do OTZ e do banco. Veja em [Monitoramento](#monitoramento) como comparar a memória do Go, a frequência de coleta e as faixas de duração das pausas. Os [benchmarks locais](../../CONTRIBUTING.md#local-benchmarks) mostram como repetir a mesma carga.
3. Se o heap vivo chegar perto do limite e o coletor trabalhar com mais frequência ou as pausas piorarem, suba o limite só se houver memória sobrando. Se faltar memória na máquina, baixe o limite aos poucos enquanto houver folga acima do heap vivo. Repita o mesmo teste a cada ajuste. Se ainda faltar margem, reduza o consumo dos outros processos ou aumente a memória disponível. Mude um ajuste por vez. Compare a frequência de coleta, as pausas e a CPU em [Monitoramento](#monitoramento) e mantenha `GOMEMLIMIT` como limite de segurança ao ajustar manualmente.

### Operação

| Tarefa | Comando |
|---|---|
| Ver o estado | `docker compose ps` |
| Ver os logs | `docker compose logs --tail=100` |
| Validar configuração | `docker compose run --rm otz --check --config=/etc/otz/config.lua` |
| Parar com salvamento completo | Rode `docker compose stop`, aguarde a conclusão (até 5 minutos) e confirme o salvamento no log antes de copiar o estado ou trocar o contêiner. |
| Atualizar | Verifique um backup antes (veja [Atualizar o OTZ](UPGRADING.md)) e preserve o volume do banco. Rode `docker compose up -d --build` para um build local, ou rode `docker compose pull otz` seguido de `docker compose up -d --no-build` para uma imagem publicada em `OTZ_IMAGE`. |

## Linux sem Docker (systemd)

Se instalar o OTZ sem Docker, use uma conta comum dedicada ao servidor (sem root nem `sudo` para iniciar o OTZ).

1. Crie um usuário e um grupo para o serviço (por exemplo, `otz`) e uma pasta de trabalho em que ele possa gravar (`/var/lib/otz` no exemplo). Coloque `data/`, `mods/` e o banco SQLite, se já existir, nessa pasta. Copie a configuração para `/etc/otz/config.lua` e dê permissão de leitura ao usuário do serviço.
2. Instale o executável em `/usr/local/bin/` para usar a unidade de exemplo.
3. Para criar um banco SQLite, copie `schemas/sqlite.sql` para a pasta de trabalho, mantendo a pasta `schemas/`. A partir dela, rode `/usr/local/bin/otz --config=/etc/otz/config.lua --init-sqlite` com o usuário do serviço.
4. Copie `deploy/otz.service` para `/etc/systemd/system/otz.service`, ajuste o usuário e os caminhos se precisar e rode `systemctl daemon-reload` como administrador. O exemplo define `LimitNOFILE=65535`, `TimeoutStopSec=300s`, `Restart=on-failure`, `NoNewPrivileges`, `ProtectSystem=strict`, `ProtectHome` e `PrivateTmp`.
5. Se quiser conferir a configuração, rode `otz --check --config=/etc/otz/config.lua` como usuário do serviço, na pasta de trabalho. Como administrador, ative e inicie o serviço com `systemctl enable --now otz`.

O `TimeoutStopSec=300s` dá tempo ao salvamento. Nunca encerre o servidor com `kill -9`.

## Rede e firewall

- Libere para a internet apenas as portas de jogo (`7171`, `7172`) e o acesso administrativo (SSH por chave).
- **Nunca** exponha `3306` (banco) nem a porta de métricas.
- Mantenha `TFS_FORCE_LOOPBACK` desligado em produção. Ele serve só para testes locais.
- Atrás de um proxy ou de uma proteção anti-DDoS que use PROXY protocol v1/v2, ative `proxyProtocol = true` e liste os endereços do proxy em `proxyTrustedCIDRs`. Sem lista de confiança, o servidor se recusa a iniciar com `proxyProtocol` ligado. Conexões encaminhadas não acessam serviços restritos a loopback.

## Backup

Em hosts Linux e macOS com Bash, `deploy/backup-safe.sh` precisa de GNU coreutils e uma pasta de destino com permissão de escrita, além de `sqlite3` para SQLite (`deploy/backup-safe.sh sqlite SOURCE.sqlite DEST.sqlite`) ou `mariadb` e `mariadb-dump` para MariaDB InnoDB (`deploy/backup-safe.sh mariadb CLIENT.cnf DATABASE DEST.sql`, usando `BACKUP STAGE` e exigindo `RELOAD` e acesso de dump). Para **MySQL**, use `mysqldump --single-transaction --routines --triggers`. Repetir os exemplos de Bash abaixo no mesmo dia sobrescreve o arquivo daquele dia.

```bash
deploy/backup-safe.sh sqlite  /var/lib/otz/theforgottenserver.s3db   /backups/otz-$(date +%F).s3db
deploy/backup-safe.sh mariadb /etc/otz/backup.cnf forgottenserver /backups/otz-$(date +%F).sql
```

No Docker Compose no Linux, macOS ou Windows, pare a pilha (`docker compose stop`) para backup offline do volume, ou exporte um dump UTF-8 com o `mariadb` ativo (um comando por linha, sem `>`):

```bash
docker compose exec mariadb mariadb-dump --single-transaction --routines --triggers --result-file=/tmp/otz.sql -u otz -p forgottenserver
docker compose cp mariadb:/tmp/otz.sql ./otz.sql
docker compose exec mariadb rm -f /tmp/otz.sql
```

No Linux/macOS, rode `chmod 600 ./otz.sql` logo após a cópia para que o dump (incluindo a tabela `accounts`) não fique legível por outros usuários (`0644`).

Passe o arquivo de opções do cliente (`.cnf`) logo após `mariadb` para manter a senha fora da linha de comando. Agende a rotina (cron ou timer do systemd), guarde cópias fora da VPS e teste a restauração de tempos em tempos. Faça backup também da configuração, do mapa, do datapack e dos mods. Após cada teste de restauração, confira o login, o inventário, o depot e o estado das casas.

## Monitoramento

Defina `metricsListen = "127.0.0.1:9090"` para ligar o servidor HTTP interno:

- `GET /healthz` informa se o servidor está respondendo. Use para monitorar na própria máquina.
- `GET /metrics`: métricas no formato Prometheus.
- `pprof` (diagnóstico de CPU e memória) só existe com `enablePprof = true`, em endereço de loopback. Deixe desligado, salvo em investigações pontuais.
- `tfs_world_save_total` conta os salvamentos do mundo concluídos por `type` (`full`, `shallow`) e `outcome` (`committed`, `rolled_back`, `indeterminate`).
- `tfs_world_save_phase_runs_total` conta as execuções e `tfs_world_save_phase_seconds_total` soma os segundos, com os mesmos rótulos `type` e `outcome`, mais `phase`.

Com `metricsListen` definido, três gauges descrevem os quadros de saída que aguardam uma escrita no socket. O quadro que está sendo escrito não conta. As três séries aparecem juntas depois que os serviços de rede sobem. Com todas as filas vazias, uma leitura válida informa três zeros. Se alguma conexão não puder ser lida naquele instante, a leitura omite as três.

- `tfs_conn_write_queue_frames` Quadros que ainda ocupam uma vaga na fila, somados entre todas as conexões.
- `tfs_conn_write_queue_bytes` Tamanho deles no fio, em bytes, somado entre todas as conexões.
- `tfs_conn_write_queue_oldest_age_seconds` Idade em segundos do quadro mais antigo na fila de qualquer conexão (o máximo, não uma soma).

- Numa instalação nativa, consulte as métricas na própria máquina com `curl -fsS http://127.0.0.1:9090/metrics`. Compare `tfs_go_memory_managed_bytes` e `tfs_go_gc_heap_live_bytes` com o limite efetivo `tfs_go_gc_memory_limit_bytes`. Use a taxa de `tfs_go_gc_cycles_total` para comparar a frequência de coleta. `tfs_go_gc_pause_seconds` publica contagens acumuladas por faixa e o total para estimar percentis. O Go não fornece a soma das pausas desse histograma. No Compose, o coletor de métricas precisa compartilhar o espaço de rede do contêiner do OTZ para acessar a porta em loopback.
- A taxa de `tfs_go_cpu_gc_seconds_total` estima o tempo de CPU gasto na coleta de lixo. Divida a taxa de `tfs_go_cpu_gc_mark_assist_seconds_total` pela primeira para estimar a parcela gasta pelas goroutines que ajudam na fase de marcação.
- `tfs_go_gc_scan_bytes` é o total de memória sujeita à varredura do coletor. Cada consulta coleta estas quatro métricas em bytes. Zero é válido e métricas indisponíveis são omitidas.
- `tfs_go_gc_scan_heap_bytes` mede a memória do heap sujeita à varredura.
- `tfs_go_gc_scan_stack_bytes` mede a memória das pilhas varrida no ciclo anterior.
- `tfs_go_gc_scan_globals_bytes` mede a memória das variáveis globais sujeita à varredura.
- `tfs_go_sched_latencies_seconds` mede quanto tempo as goroutines prontas para rodar esperam até serem executadas. O Go fornece contagens acumuladas por faixa e o total para estimar percentis.
- `tfs_dispatch_task_duration_seconds` mede a duração das tarefas da fila do jogo, incluindo o trabalho de fim de tarefa. O tempo de espera na fila fica de fora. As faixas cumulativas começam em 0,1 ms e permitem estimar percentis abaixo de 1 ms. O histograma fica ativo quando `metricsListen` está configurado, mesmo com `slowTickThresholdMs = 0`.

`deploy/grafana-dashboard.json` traz um painel de exemplo para o Grafana. `slowScriptThresholdMs` e `slowTickThresholdMs` registram no log scripts Lua e ciclos do jogo que passem do limite em milissegundos.

No Docker Compose, a porta de métricas não é publicada. Numa instalação nativa, consulte as métricas de fora da VPS por um túnel SSH (`ssh -L 9090:127.0.0.1:9090 usuario@vps`) em vez de abrir a porta.

## Desligamento

Com `SIGTERM` ou `Ctrl+C`, o OTZ conclui as tarefas aceitas e salva jogadores, casas e o mundo antes de sair com código `0` em caso de sucesso ou `1` se o salvamento falhar. Espere o processo terminar e confirme no log que o salvamento foi concluído antes de copiar o banco.

### Save global diário

Quando o save global diário continua depois que a cobrança dos aluguéis termina sem erro, com o save ordenado do mundo e o serviço de aluguel ativos, o OTZ lê os arquivos de monstros enquanto os jogadores seguem com o catálogo que já têm. Esse catálogo continua valendo até a recarga ser aplicada, e o mundo permanece em fechamento até lá. Se o desligamento começa durante uma leitura, essa leitura pode terminar. O arquivo seguinte não é aberto.

## Relatos de segurança

Relate suspeitas de vulnerabilidade em privado conforme [SECURITY.md](../../SECURITY.md).
