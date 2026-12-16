# Referência do config.lua

[English](../en/CONFIG.md) · [Español](../es/CONFIG.md) · **Português**

O `config.lua` define rede, banco, rates, combate e recursos opcionais do OTZ. Abaixo estão todas as **318 chaves canônicas** e **20 aliases legados**, com valor padrão e efeito.

Use `Ctrl+F` para achar qualquer chave na hora.

## Como configurar sem errar

1. **Primeiro uso automático.** Sem `--config`, se não existir `config.lua`, o OTZ copia `config.lua.dist`. Com SQLite e `sqlFile = "theforgottenserver.s3db"`, ele cria o arquivo do banco inicial a partir de `schemas/sqlite.sql`.
2. **Valide antes de abrir (`--check`).** Rode `./otz --check` (`.\otz.exe --check` no Windows) para conferir sintaxe, nomes de chaves, aliases e limites em modo somente leitura, sem abrir portas.
3. **Reinício (`*`) ou recarga ao vivo (`/reload config`).** O asterisco `*` na coluna **Chave** marca as `73` chaves que só passam a valer depois de reiniciar o servidor. As outras `245` entram na hora: dentro do jogo, rode `/reload config`. Quem está online continua conectado.
4. **Formato de `true` e `false`.** As chaves novas marcadas como `booleano Lua` nas seções 10, 11 e 12 exigem `true` ou `false` sem aspas (prefira `true`/`false` no arquivo inteiro).
5. **Antes de abrir o servidor,** confira `ip`, `sqlType`, `sqlHost`, `sqlUser`, `sqlPass`, `encryptionType`, `accountManager`, `clientEncoding`, `maxConnectionsPerIP` e `maxPacketsPerSecond`.
6. **Variáveis extras do seu datapack.** Qualquer variável global extra no `config.lua` continua acessível nos seus scripts Lua com `getConfigValue("nomeDaChave")`.

## Exemplos prontos por cenário

### Teste local rápido (SQLite)

```lua
-- Só esta máquina. Para abrir ao público, troque pelo IP ou domínio.
ip = "127.0.0.1"
sqlType = "sqlite"
-- Arquivo que o OTZ cria a partir de schemas/sqlite.sql no primeiro uso.
sqlFile = "theforgottenserver.s3db"
encryptionType = "plain"
accountManager = true
-- Rate de experiência deste teste. Ajuste ao seu servidor.
rateExperience = 5.0
-- Acentos no cliente 8.60.
clientEncoding = "latin1"
```

### Servidor aberto com MySQL ou MariaDB e limites de rede

```lua
-- IP público ou domínio que o cliente usa para entrar.
ip = "203.0.113.10"
sqlType = "mysql"
sqlHost = "127.0.0.1"
-- Troque o nome do banco, o usuário e a senha.
sqlDatabase = "otz"
sqlUser = "otz_server"
sqlPass = "troque-esta-senha"
-- Servidor novo: senhas com bcrypt.
encryptionType = "bcrypt"
maxPacketsPerSecond = 40
maxConnectionsPerIP = 10
maxConnections = 512
```

### Recursos opcionais do OTZ (AutoLoot, Cast System e `/metrics`)

```lua
autoLootEnabled = true
-- IDs das moedas do seu datapack (gold, platinum, crystal). Ajuste se o seu for diferente.
autoLootMoneyIds = "2148,2152,2160"
autoLootMaxItems = 10
autoLootMaxItemsPremium = 20
enableCast = true
castMaxViewers = 50
castExpBonusPercent = 5
-- Deixe em 127.0.0.1 para as métricas não ficarem abertas na internet.
metricsListen = "127.0.0.1:9090"
slowScriptThresholdMs = 50
slowTickThresholdMs = 50
```

## Sobrescrita via CLI e variáveis de ambiente

### Flags de CLI que sobrescrevem o `config.lua`

Opções com valor aceitam `--flag VALOR` ou `--flag=VALOR`. Se o valor contiver `=`, use o formato separado por espaço (`--config a=b.lua`).

| Flag | O que sobrescreve na inicialização |
|---|---|
| `--config ARQUIVO` | Carrega outro arquivo de configuração em vez de `config.lua`. |
| `--data-directory PASTA` | Sobrescreve `dataDirectory` com outra pasta de datapack. |
| `--ip ENDEREÇO` | Sobrescreve `ip` anunciado aos clientes. |
| `--login-port PORTA` | Sobrescreve `loginPort`. |
| `--game-port PORTA` | Sobrescreve `gamePort`. |
| `--admin-port PORTA` | Sobrescreve `adminPort`. |
| `--manager-port PORTA` | Sobrescreve `managerPort`. |
| `--status-port PORTA` | Sobrescreve `statusPort`. |
| `--runfile ARQUIVO` | Sobrescreve `runFile`. `0`, `false` ou `no` desativam (`--runfile=0`); vazio mantém o `config.lua`. |
| `--log ARQUIVO` | Sobrescreve `outputLog` (`0`, `false` ou `no` desativam; vazio mantém o `config.lua`). |
| `--closed` | Inicia o servidor com login de jogadores fechado. |
| `--no-script` | Pula o carregamento dos sistemas principais de scripts Lua. |

### Flags de modo e operação

Estas flags escolhem como o OTZ inicia. Elas não substituem uma chave do `config.lua`.

| Flag | O que faz |
|---|---|
| `-h`, `--help` | Mostra esta ajuda. |
| `-v`, `--version` | Mostra versão, build, plataforma e a linha de compatibilidade. |
| `--check` | Conferência somente leitura de config, caminhos, banco, Lua e datapack. Não abre portas. |
| `--check --fix-case` | Num terminal Linux, mostra cada renomeação de maiúsculas e pede confirmação antes de aplicar. |
| `--init-sqlite [ARQUIVO]` | Cria um banco SQLite a partir de `schemas/sqlite.sql` (padrão `sqlFile` ou `theforgottenserver.s3db`). |
| `--no-color` | Desativa cores ANSI. |
| `--admission-control-socket=CAMINHO` | Só Linux. Atende o controle de admissão neste socket Unix absoluto. Desligado por padrão. |

### Variáveis de ambiente úteis

| Variável | Para que serve |
|---|---|
| `GOGC`, `GOMEMLIMIT` | Ajustam a frequência de pausas de memória (GC) e o teto de RAM do runtime Go. Sem essas variáveis definidas, o OTZ reduz `GOGC` uma única vez após o boot apenas se o heap vivo passar de `768 MiB`, mantendo piso `60`. |
| `NO_COLOR`, `CI`, `TERM=dumb` | Desativam cores ANSI na saída do terminal (`NO_COLOR` ou `CI` não vazios, ou `TERM=dumb`). |
| `LC_ALL`, `LC_MESSAGES`, `LANG` | Definem o idioma da saída de `otz --check` (prioridade nesta ordem: EN, ES ou PT-BR; padrão EN). |
| `TFS_FORCE_LOOPBACK=1` | Amarra os listeners ao loopback num teste local, mesmo quando `ip` anuncia outro endereço. |

## Referência completa das 318 chaves

**Como ler as tabelas.** **Chave** é o nome no `config.lua` (`*` significa reinício, como no passo 3 acima). **Padrão** é o valor da engine quando a linha é omitida (`config.lua.dist` já traz exemplos como `rateExperience = 5.0`). **Para que serve** diz o efeito.

### 1. Rede, portas e identificação do servidor

| Chave | Padrão | Para que serve |
|---|---|---|
| `worldId`* | `0` | Identificador numérico do mundo (útil em ambientes com múltiplos mundos). |
| `ip`* | `"127.0.0.1"` | Endereço IP ou domínio anunciado aos clientes na conexão. |
| `bindOnlyGlobalAddress`* | `true` | Quando `true`, aceita conexões apenas no endereço configurado em `ip`; `false` escuta em todas as interfaces. |
| `loginPort`* | `7171` | Porta TCP do servidor de login (lista de personagens). |
| `gamePort`* | `7172` | Porta TCP do servidor de jogo. |
| `statusPort`* | `7171` | Porta TCP usada para consultas de status do servidor. |
| `adminPort`* | `7171` | Porta TCP do protocolo OTAdmin (restrito a loopback no OTZ). |
| `managerPort`* | `7171` | Porta TCP do protocolo Manager (restrito a loopback no OTZ). |
| `serverName` | `""` | Nome público do servidor exibido no status e nas mensagens. |
| `ownerName` | `""` | Nome do administrador exibido nas consultas de status. |
| `ownerEmail` | `""` | E-mail de contato informado nas consultas de status. |
| `url` | `""` | Endereço do site oficial informado nas consultas de status. |
| `location` | `""` | Região ou país do servidor informado nas consultas de status. |
| `motd` | `""` | Mensagem do dia exibida ao jogador na tela de login. |
| `maxPlayers` | `1000` | Limite máximo de jogadores conectados ao mesmo tempo. |
| `loginTries` | `3` | Tentativas de login malsucedidas antes de aplicar bloqueio temporário por IP (`0` desativa). |
| `retryTimeout` | `30000` | Tempo de espera (ms) antes de tentar novo login após falha. |
| `loginTimeout` | `5000` | Duração (ms) do bloqueio temporário de IP após exceder `loginTries`. |
| `statusTimeout` | `5000` | Intervalo mínimo (ms) entre respostas de status para o mesmo IP. |
| `replaceKickOnLogin` | `true` | Desconecta a sessão anterior quando o mesmo personagem faz login novamente. |
| `forceSlowConnectionsToDisconnect` | `false` | Desconecta clientes cuja conexão não consegue acompanhar o envio de pacotes. |
| `loginOnlyWithLoginServer`* | `false` | Exige passagem pelo servidor de login dedicado antes da conexão de jogo. |
| `premiumPlayerSkipWaitList` | `false` | Permite que contas premium ignorem a fila de espera quando o servidor está cheio. |
| `autoBanishUnknownBytes` | `false` | Bane automaticamente o IP ao receber cabeçalhos de protocolo desconhecidos. |
| `managerPassword` | `""` | Senha do protocolo Manager (deixe vazio para manter o serviço desativado). |
| `managerLocalhostOnly` | `true` | Mantém o protocolo Manager restrito a `127.0.0.1` (`false` é ignorado no OTZ; use túnel SSH ou VPN). |
| `managerConnectionsLimit` | `1` | Número máximo de conexões simultâneas no protocolo Manager. |
| `managerLogs` | `false` | Registra eventos e comandos recebidos pelo protocolo Manager em arquivo de log. |
| `adminPassword` | `""` | Senha do protocolo OTAdmin (deixe vazio para manter o serviço desativado). |
| `adminLocalhostOnly` | `true` | Mantém o OTAdmin restrito a `127.0.0.1` (`false` é ignorado no OTZ; use túnel SSH ou VPN). |
| `adminConnectionsLimit` | `1` | Número máximo de conexões simultâneas no protocolo OTAdmin. |
| `adminRequireLogin` | `true` | Exige autenticação com senha antes de aceitar comandos via OTAdmin. |
| `adminEncryption` | `""` | Modo de criptografia do protocolo OTAdmin (vazio ou `rsa1024xtea`). |
| `adminEncryptionData` | `""` | Caminho ou dados da chave usada quando `adminEncryption` está ativo. |
| `adminLogs` | `false` | Registra sessões e comandos executados via protocolo OTAdmin. |
| `defaultPriority`* | `"high"` | Aceita por compatibilidade com `config.lua` do TFS 0.4; sem efeito no agendador do OTZ. |
| `niceLevel` | `5` | Aceita por compatibilidade com `config.lua` do TFS 0.4; ajuste prioridade pelo sistema operacional. |
| `coresUsed` | `"-1"` | Aceita por compatibilidade com `config.lua` do TFS 0.4; o OTZ usa afinidade do runtime Go. |
| `promptExceptionTracerErrorBox` | `true` | Aceita por compatibilidade com `config.lua` do TFS 0.4; sem efeito no OTZ. |

### 2. Banco de dados, senhas (`encryptionType`/`bcrypt`) e RSA

| Chave | Padrão | Para que serve |
|---|---|---|
| `sqlType`* | `"sqlite"` | Motor de banco de dados: `sqlite` ou `mysql` (cobre MySQL e MariaDB). |
| `sqlHost`* | `"localhost"` | Endereço do servidor MySQL ou MariaDB. |
| `sqlPort`* | `3306` | Porta TCP do servidor MySQL ou MariaDB. |
| `sqlDatabase`* | `"theforgottenserver"` | Nome do banco de dados usado com `sqlType = "mysql"`. |
| `sqlUser`* | `"root"` | Usuário de acesso ao MySQL ou MariaDB. |
| `sqlPass`* | `""` | Senha do usuário configurado em `sqlUser`. |
| `sqlFile`* | `"forgottenserver.s3db"` | Caminho do arquivo SQLite usado quando `sqlType = "sqlite"`. |
| `sqlKeepAlive`* | `0` | Intervalo (s) para manter a conexão SQL ativa (`0` desativa). |
| `mysqlReadTimeout`* | `10` | Tempo limite (s) para leitura de consultas MySQL/MariaDB (`0` desativa). |
| `mysqlWriteTimeout`* | `10` | Tempo limite (s) para gravação em MySQL/MariaDB (`0` desativa). |
| `startupDatabaseOptimization`* | `true` | Executa otimização de tabelas SQL na inicialização do servidor. |
| `encryptionType`* | `"sha1"` | Algoritmo de senha das contas: `plain`, `md5`, `sha1`, `sha256`, `sha512` ou `bcrypt`. |
| `bcryptLegacyType`* | `""` | Algoritmo antigo (`plain`, `md5`, `sha1`, `sha256`, `sha512`) usado para validar contas legadas ao migrar para `bcrypt` sem marcador no banco. |
| `bcryptUpgradeOnLogin` | `false` | Regrava automaticamente hashes antigos para `bcrypt` após login válido quando `encryptionType = "bcrypt"`. |
| `generateAccountSalt` | `false` | Gera salt aleatório por conta ao criar ou atualizar senhas em esquemas com a coluna `accounts.salt`. |
| `rsaModulus`* | `""` | Módulo RSA personalizado (decimal) para sobrescrever a chave padrão do protocolo 8.60. |
| `rsaPrime1`* | `""` | Primeiro primo RSA `p` (decimal) para chave personalizada. |
| `rsaPrime2`* | `""` | Segundo primo RSA `q` (decimal) para chave personalizada. |
| `rsaPrivate`* | `""` | Expoente privado RSA `d` (decimal) para chave personalizada. |
| `rsaPublic`* | `""` | Expoente público RSA `e` (decimal) para chave personalizada. |

### 3. Mapa, diretórios, saves e limpeza

| Chave | Padrão | Para que serve |
|---|---|---|
| `dataDirectory`* | `"data/"` | Pasta raiz do datapack contendo mapa, scripts, monstros, NPCs e XMLs. |
| `logsDirectory`* | `"logs/"` | Pasta onde o servidor grava logs de saída, chat, admin e manager. |
| `mapName`* | `"forgotten.otbm"` | Nome do arquivo `.otbm` carregado de `data/world/`. |
| `mapAuthor` | `"Unknown"` | Autor do mapa informado nas consultas de status. |
| `randomizeTiles`* | `true` | Aplica variação visual em pisos compatíveis ao carregar o mapa. |
| `storeTrash`* | `true` | Indexa itens descartados no mapa para acelerar limpezas (`cleanMap`) ao custo de um pouco mais de RAM. |
| `cleanProtectedZones` | `true` | Inclui pisos de Protection Zone na limpeza do mapa. |
| `mailboxDisabledTowns` | `""` | Lista separada por vírgulas com IDs de cidades onde caixas de correio ficam desativadas. |
| `tileLimit` | `0` | Limite de itens empilhados em tiles comuns (`0` desativa). |
| `protectionTileLimit` | `0` | Limite de itens empilhados em tiles de Protection Zone (`0` desativa). |
| `houseTileLimit` | `0` | Limite de itens empilhados em tiles de casas (`0` desativa). |
| `globalSaveEnabled`* | `true` | Ativa o agendamento diário de Server Save global. |
| `globalSaveHour`* | `8` | Hora (`0`–`23`) em que o Server Save global é disparado. |
| `globalSaveMinute`* | `0` | Minuto (`0`–`59`) em que o Server Save global é disparado. |
| `shutdownAtGlobalSave` | `false` | Encerra o processo após concluir o Server Save global. |
| `cleanMapAtGlobalSave` | `true` | Limpa itens soltos do mapa durante o Server Save global. |
| `saveGlobalStorage` | `true` | Persiste chaves de global storage no banco de dados ao salvar o servidor. |
| `savePlayerData` | `true` | Grava o estado dos jogadores no banco ao sair ou salvar (`false` útil apenas em servidores de teste). |
| `storePlayerDirection` | `false` | Salva e restaura a direção para a qual o personagem olhava ao sair. |
| `confirmOutdatedVersion` | `true` | Exige confirmação ao carregar arquivos de mapa ou itens com versão desatualizada. |
| `skipItemsVersionCheck` | `true` | Ignora a verificação estrita de versão do arquivo `items.otb` na inicialização. |
| `maximumDoorLevel` | `500` | Nível máximo aceito em portas de nível no mapa. |

### 4. Rates, experiência, stamina e progressão

| Chave | Padrão | Para que serve |
|---|---|---|
| `experienceStages`* | `false` | Ativa faixas de experiência por nível definidas em `data/XML/stages.xml`. |
| `rateExperience` | `1` | Multiplicador base de experiência ganha ao derrotar criaturas. |
| `rateExperienceFromPlayers` | `0` | Multiplicador de experiência ganha ao matar jogadores (`0` desativa). |
| `rateSkill` | `1` | Multiplicador de avanço de skills de combate e fishing. |
| `rateMagic` | `1` | Multiplicador de avanço de Magic Level ao gastar mana. |
| `rateLoot` | `1` | Multiplicador de chance de drop de loot em criaturas. |
| `rateSpawn` | `1` | Multiplicador da velocidade de respawn de monstros no mapa. |
| `rateSpawnMin` | `= rateSpawn` | Limite mínimo da taxa de respawn (`r3749`–`r3973`; também atua como fallback se `rateSpawn` for omitido). |
| `rateSpawnMax` | `= rateSpawn` | Limite máximo da taxa de respawn (`r3749`–`r3973`; também atua como fallback se `rateSpawn` for omitido). |
| `minLevelThresholdForKilledPlayer` | `0.9` | Fração mínima de nível da vítima em relação ao atacante para gerar experiência PvP (`0` remove o piso). |
| `maxLevelThresholdForKilledPlayer` | `1.1` | Fração máxima de nível da vítima em relação ao atacante para gerar experiência PvP (`0` remove o teto). |
| `rateStaminaLoss` | `1` | Multiplicador do consumo de stamina durante combate. |
| `rateStaminaGain` | `3` | Minutos offline necessários para recuperar 1 minuto de stamina na faixa normal. |
| `rateStaminaThresholdGain` | `12` | Minutos offline necessários para recuperar 1 minuto de stamina na faixa de bônus. |
| `staminaRatingLimitTop` | `2460` | Limiar de stamina (min) acima do qual aplica-se o bônus `rateStaminaAboveNormal` (padrão `2460` = 41 h). |
| `staminaRatingLimitBottom` | `840` | Limiar de stamina (min) abaixo do qual aplica-se `rateStaminaUnderNormal` (padrão `840` = 14 h). |
| `staminaLootLimit` | `840` | Stamina mínima (min) para receber loot de monstros (padrão `840` = 14 h). |
| `rateStaminaAboveNormal` | `1.5` | Multiplicador de experiência aplicado na hora bônus de stamina. |
| `rateStaminaUnderNormal` | `0.5` | Multiplicador de experiência aplicado quando a stamina cai abaixo de `staminaRatingLimitBottom`. |
| `staminaThresholdOnlyPremium` | `true` | Restringe o bônus de experiência por stamina alta apenas a contas premium. |
| `gainExperienceColor` | `215` | Código de cor do texto animado de ganho de experiência no cliente 8.60. |
| `displaySkillLevelOnAdvance` | `false` | Mostra o nível alcançado na mensagem de avanço de skill. |
| `freePremium` | `false` | Concede benefícios de conta premium a todos os jogadores. |
| `premiumForPromotion` | `true` | Exige conta premium para manter a promoção de vocação ativa. |
| `updatePremiumStateAtStartup` | `true` | Atualiza dias e status de premium no banco ao iniciar o servidor. |
| `highscoreDisplayPlayers` | `10` | Quantidade de jogadores exibida em cada lista de highscores no jogo. |
| `updateHighscoresAfterMinutes` | `60` | Intervalo (min) de atualização automática do cache de highscores (`0` desativa). |
| `bankSystem` | `true` | Ativa o saldo bancário do personagem para pagamentos de casas, guildas e NPCs. |

### 5. Combate, PvP, skulls, frags e penalidade de morte

| Chave | Padrão | Para que serve |
|---|---|---|
| `worldType` | `"open"` | Regra de PvP do mundo: `open`, `optional` ou `hardcore`. |
| `protectionLevel` | `1` | Nível mínimo para participar de combate PvP. |
| `pvpTileIgnoreLevelAndVocationProtection` | `true` | Permite combate em tiles PvP (arenas) ignorando `protectionLevel` e proteção de vocação. |
| `pzLocked` | `60000` | Tempo (ms) em que o atacante fica impedido de entrar em Protection Zone ou deslogar após agressão. |
| `huntingDuration` | `60000` | Tempo (ms) do estado de combate (in-fight) após atacar ou receber dano. |
| `loginProtectionPeriod` | `10000` | Tempo (ms) de bloqueio de ataque após login (proteção contra magebomb). |
| `stairhopDelay` | `2000` | Atraso (ms) antes de atacar após subir ou descer escadas, rampas e buracos. |
| `pushCreatureDelay` | `2000` | Intervalo mínimo (ms) entre empurrões de criaturas por um jogador. |
| `fieldOwnershipDuration` | `5000` | Tempo (ms) em que o jogador permanece responsável pelo dano de um campo mágico criado. |
| `stopAttackingAtExit` | `false` | Interrompe o ataque automático quando o cliente fecha a conexão abruptamente. |
| `noDamageToSameLookfeet` | `false` | Impede dano PvP entre jogadores usando a mesma cor de botas (`lookFeet`, comum em servidores de guerra). |
| `allowFightback` | `true` | Permite que o jogador atacado revide sem receber PZ lock adicional de agressor. |
| `optionalWarAttackableAlly` | `false` | Permite atacar aliados durante guerras de guilda em mundos `optional` PvP. |
| `fistBaseAttack` | `7` | Valor base de ataque desarmado (Fist Fighting). |
| `criticalHitChance` | `1` | Chance percentual (`0`–`100`) de acertar um golpe crítico físico. |
| `criticalHitMultiplier` | `1` | Multiplicador aplicado ao dano quando ocorre um golpe crítico. |
| `displayCriticalHitNotify` | `false` | Exibe texto animado de aviso no mapa quando um golpe crítico acontece. |
| `removeWeaponAmmunition` | `true` | Consome munição (flechas, bolts, estrelas) ao atacar à distância. |
| `removeWeaponCharges` | `true` | Consome cargas de armas com usos limitados ao atacar. |
| `removeRuneCharges` | `true` | Consome cargas de runas ao usá-las. |
| `showHealingDamage` | `false` | Exibe o valor animado de cura de vida recebida por jogadores. |
| `showHealingDamageForMonsters` | `false` | Exibe o valor animado de cura de vida recebida por monstros. |
| `healthHealingColor` | `18` | Código de cor do texto animado de cura de vida. |
| `manaHealingColor` | `112` | Código de cor do texto animado de recuperação de mana. |
| `showManaChange` | `false` | Exibe o valor animado de ganho ou gasto de mana em jogadores. |
| `showManaChangeForMonsters` | `false` | Exibe o valor animado de variação de mana em monstros. |
| `addManaSpentInPvPZone` | `true` | Conta mana gasta dentro de arenas PvP para evolução de Magic Level. |
| `squareColor` | `0` | Código de cor do quadrado exibido ao redor do atacante em combate. |
| `whiteSkullTime` | `900000` | Duração (ms) da White Skull após atacar outro jogador sem justificativa. |
| `useFragHandler` | `true` | Ativa a contagem de mortes injustificadas (frags) para Red Skull, Black Skull e banimentos. |
| `useBlackSkull` | `false` | Ativa o sistema de Black Skull; quando `false`, exceder os frags aplica banimento automático. |
| `redSkullLength` | `2592000` | Duração (s) da Red Skull (padrão `2592000` = 30 dias). |
| `blackSkullLength` | `3888000` | Duração (s) da Black Skull (padrão `3888000` = 45 dias). |
| `dailyFragsToRedSkull` | `3` | Mortes injustificadas no primeiro período (`fragsFirstLimit`) para receber Red Skull. |
| `weeklyFragsToRedSkull` | `5` | Mortes injustificadas no segundo período (`fragsSecondLimit`) para receber Red Skull. |
| `monthlyFragsToRedSkull` | `10` | Mortes injustificadas no terceiro período (`fragsThirdLimit`) para receber Red Skull. |
| `dailyFragsToBlackSkull` | `= dailyFragsToRedSkull` | Frags extras somados a `dailyFragsToRedSkull` para receber Black Skull. |
| `weeklyFragsToBlackSkull` | `= weeklyFragsToRedSkull` | Frags extras somados a `weeklyFragsToRedSkull` para receber Black Skull. |
| `monthlyFragsToBlackSkull` | `= monthlyFragsToRedSkull` | Frags extras somados a `monthlyFragsToRedSkull` para receber Black Skull. |
| `dailyFragsToBanishment` | `= dailyFragsToRedSkull` | Frags extras somados a `dailyFragsToRedSkull` para banimento automático quando `useBlackSkull = false`. |
| `weeklyFragsToBanishment` | `= weeklyFragsToRedSkull` | Frags extras somados a `weeklyFragsToRedSkull` para banimento automático quando `useBlackSkull = false`. |
| `monthlyFragsToBanishment` | `= monthlyFragsToRedSkull` | Frags extras somados a `monthlyFragsToRedSkull` para banimento automático quando `useBlackSkull = false`. |
| `fragsFirstLimit` | `86400` | Duração (s) da primeira janela de contagem de frags (padrão `86400` = 1 dia). |
| `fragsSecondLimit` | `604800` | Duração (s) da segunda janela de contagem de frags (padrão `604800` = 7 dias). |
| `fragsThirdLimit` | `2592000` | Duração (s) da terceira janela de contagem de frags (padrão `2592000` = 30 dias). |
| `blackSkulledDeathHealth` | `40` | Vida com a qual um jogador Black Skull renasce no templo após morrer. |
| `blackSkulledDeathMana` | `0` | Mana com a qual um jogador Black Skull renasce no templo após morrer. |
| `deathContainerId` | `1987` | ID do container (padrão `1987`, bag) entregue ao jogador ao renascer sem mochila. |
| `deathListEnabled` | `true` | Grava o histórico de mortes de jogadores no banco de dados. |
| `deathListRequiredTime` | `60000` | Janela (ms) anterior à morte na qual atacantes entram na lista de responsáveis. |
| `deathAssistCount` | `1` | Número máximo de assistências adicionais registradas em uma morte PvP. |
| `blessings` | `true` | Ativa o sistema de bênçãos para reduzir perdas ao morrer. |
| `blessingOnlyPremium` | `true` | Restringe o efeito das bênçãos apenas a contas premium. |
| `blessingReductionBase` | `30` | Redução base percentual na chance de perda de itens com a primeira bênção. |
| `blessingReductionDecrement` | `5` | Redução adicional percentual aplicada a cada bênção subsequente na perda de itens. |
| `eachBlessReduction` | `8` | Redução percentual por bênção na perda de experiência, Magic Level e skills ao morrer. |
| `notationsToBan` | `3` | Quantidade de anotações de regra que convertem em banimento automático. |
| `warningsToFinalBan` | `4` | Quantidade de avisos de banimento necessários para aplicar banimento final. |
| `warningsToDeletion` | `5` | Quantidade de avisos que resultam na exclusão da conta. |
| `banLength` | `604800` | Duração padrão (s) de um banimento comum (padrão `604800` = 7 dias). |
| `killsBanLength` | `604800` | Duração (s) do banimento por excesso de frags quando `useBlackSkull = false`. |
| `finalBanLength` | `2592000` | Duração (s) do banimento final (padrão `2592000` = 30 dias). |
| `ipBanishmentLength` | `86400` | Duração (s) de um banimento de endereço IP (padrão `86400` = 24 h). |
| `broadcastBanishments` | `true` | Anuncia banimentos em mensagem global para todos os jogadores online. |
| `maxViolationCommentSize` | `60` | Tamanho máximo em caracteres do comentário de uma punição ou violação. |
| `violationNameReportActionType` | `2` | Ação padrão ao reportar nome: `1` apenas relatório, `2` namelock, `3` banimento. |

### 6. Personagens, Account Manager, Rookgaard e login

| Chave | Padrão | Para que serve |
|---|---|---|
| `accountManager` | `true` | Ativa o Account Manager dentro do jogo para criar contas e personagens (desative ao usar site AAC). |
| `namelockManager` | `false` | Permite que jogadores com namelock escolham um novo nome pelo Account Manager. |
| `generateAccountNumber` | `true` | Gera automaticamente um número de conta aleatório no Account Manager. |
| `newPlayerDefaultTownId` | `1` | ID da cidade padrão atribuída a personagens criados pelo Account Manager. |
| `newPlayerSpawnPosX` | `0` | Coordenada `X` inicial para personagens novos (`0` usa o templo de `newPlayerDefaultTownId`). |
| `newPlayerSpawnPosY` | `0` | Coordenada `Y` inicial para personagens novos (`0` usa o templo de `newPlayerDefaultTownId`). |
| `newPlayerSpawnPosZ` | `0` | Andar `Z` inicial para personagens novos (`0` usa o templo de `newPlayerDefaultTownId`). |
| `newPlayerLevel` | `1` | Nível inicial dos personagens criados pelo Account Manager. |
| `newPlayerMagicLevel` | `0` | Magic Level inicial dos personagens criados pelo Account Manager. |
| `newPlayerChooseVoc` | `false` | Permite escolher vocação durante a criação de personagem no Account Manager. |
| `newPlayerChooseTown` | `false` | Permite escolher a cidade inicial durante a criação no Account Manager. |
| `onePlayerOnlinePerAccount` | `true` | Permite apenas um personagem online por conta ao mesmo tempo. |
| `allowClones` | `0` | Permite conexões simultâneas com o mesmo personagem (`0` desativa). |
| `displayOnOrOffAtCharlist` | `false` | Exibe o rótulo `(Online)` ou `(Offline)` ao lado de cada personagem na tela de login. |
| `allowChangeOutfit` | `true` | Permite que jogadores troquem o visual do outfit pelo cliente. |
| `allowChangeColors` | `true` | Permite que jogadores alterem as cores do outfit. |
| `allowChangeAddons` | `true` | Permite que jogadores ativem ou removam addons desbloqueados. |
| `disableOutfitsForPrivilegedPlayers` | `false` | Bloqueia a janela de troca de outfit para personagens com privilégios de staff. |
| `addonsOnlyPremium` | `true` | Restringe o uso de addons de outfit apenas a contas premium. |
| `changeOutfit` | `500` | Intervalo mínimo (ms) entre trocas de outfit para evitar spam visual. |
| `ghostModeInvisibleEffect` | `false` | Exibe efeito mágico ao ativar ou desativar o modo Ghost (`/ghost`). |
| `ghostModeSpellEffects` | `true` | Exibe efeitos de magias lançadas por personagens em modo Ghost. |
| `separateVipListPerCharacter` | `false` | Mantém listas VIP separadas por personagem em vez de compartilhadas pela conta. |
| `vipListDefaultLimit` | `20` | Quantidade máxima de contatos na lista VIP para contas gratuitas. |
| `vipListDefaultPremiumLimit` | `100` | Quantidade máxima de contatos na lista VIP para contas premium. |
| `useRookSystem` | `false` | Ativa a regra de envio para Rookgaard quando o jogador cai abaixo do nível mínimo. |
| `rookLevelToGetRooked` | `0` | Nível no qual o personagem volta para Rookgaard ao morrer (`0` desativa). |
| `rookLevelToLeaveRook` | `0` | Nível mínimo configurado para sair de Rookgaard. |
| `rookTownId` | `0` | ID da cidade usada como destino de Rookgaard. |

### 7. Casas, aluguel e guildas

| Chave | Padrão | Para que serve |
|---|---|---|
| `buyableAndSellableHouses` | `true` | Permite comprar, vender e transferir casas entre jogadores. |
| `houseNeedPremium` | `true` | Exige conta premium para comprar ou manter uma casa. |
| `bedsRequirePremium` | `true` | Exige conta premium para dormir em camas dentro de casas. |
| `levelToBuyHouse` | `1` | Nível mínimo necessário para comprar uma casa. |
| `housesPerAccount` | `0` | Limite de casas por conta (`0` permite sem limite). |
| `housePriceEachSquare` | `1000` | Preço em ouro por sqm usado ao calcular o valor de uma casa. |
| `houseRentPeriod`* | `"monthly"` | Periodicidade da cobrança de aluguel: `daily`, `weekly`, `monthly`, `yearly` ou `never`. |
| `houseRentAsPrice` | `false` | Usa o valor de aluguel definido no mapa como preço de compra da casa. |
| `housePriceAsRent` | `false` | Usa o preço calculado da casa também como valor do aluguel periódico. |
| `houseCleanOld` | `0` | Tempo (s) de inatividade do dono após o qual a casa é liberada automaticamente (`0` desativa). |
| `guildHalls`* | `false` | Habilita suporte a guildhalls (casas vinculadas a guildas). |
| `useHouseDataStorage` | `true` | Salva itens das casas em bloco binário (`house_data`) em vez de linha por item. |
| `houseDataStorage` | `"binary"` (se `useHouseDataStorage = true`) | Formato de armazenamento de casas (`binary`, `binary-tilebased` ou `relational`) quando `useHouseDataStorage` não é definido. |
| `houseProtection` | `false` | Impede que visitantes sem permissão movam itens dentro da casa mesmo estando convidados. |
| `houseSkipInitialRent` | `false` | Dispensa a cobrança do primeiro aluguel no momento da compra da casa. |
| `ingameGuildManagement` | `true` | Ativa comandos de criação e gestão de guildas dentro do jogo (`!createguild`, `!joinguild`). |
| `levelToFormGuild` | `8` | Nível mínimo necessário para fundar uma guilda no jogo. |
| `premiumDaysToFormGuild` | `0` | Dias de conta premium exigidos para criar uma guilda (`0` dispensa). |
| `guildNameMinLength` | `4` | Número mínimo de caracteres aceito para o nome de uma guilda. |
| `guildNameMaxLength` | `20` | Número máximo de caracteres aceito para o nome de uma guilda. |

### 8. Chat, canais, trade, party, depot e itens

| Chave | Padrão | Para que serve |
|---|---|---|
| `maxMessageBuffer` | `4` | Limite do buffer de mensagens antes de silenciar o jogador por flood no chat (`0` desativa). |
| `prefixChannelLogs` | `""` | Prefixo adicionado aos nomes dos arquivos de log de canais públicos. |
| `experienceShareRadiusX` | `30` | Distância máxima horizontal (`X`) entre membros da party para dividir experiência. |
| `experienceShareRadiusY` | `30` | Distância máxima vertical (`Y`) entre membros da party para dividir experiência. |
| `experienceShareRadiusZ` | `1` | Diferença máxima de andares (`Z`) entre membros da party para dividir experiência. |
| `experienceShareLevelDifference` | `2/3` | Fração mínima de nível em relação ao membro mais forte para ativar experiência compartilhada (padrão `2/3`). |
| `extraPartyExperienceLimit` | `20` | Teto percentual do bônus de experiência por tamanho da party. |
| `extraPartyExperiencePercent` | `5` | Bônus percentual de experiência adicionado por membro extra na party. |
| `experienceShareActivity` | `120000` | Tempo (ms) sem ação de combate ou cura antes de suspender a experiência compartilhada da party. |
| `tradeLimit` | `100` | Número máximo de itens permitidos em uma janela de troca segura entre jogadores. |
| `onBuy` | `500` | Intervalo mínimo (ms) entre compras em janelas de comércio com NPCs. |
| `onSell` | `500` | Intervalo mínimo (ms) entre vendas em janelas de comércio com NPCs. |
| `defaultDepotSize` | `500` | Limite padrão de itens no depot para contas gratuitas. |
| `defaultDepotSizePremium` | `1000` | Limite padrão de itens no depot para contas premium. |
| `useCapacity` | `true` | Ativa verificação de capacidade (cap) ao pegar, comprar ou receber itens. |
| `playerQueryDeepness` | `0` | Profundidade de verificação de containers aninhados em consultas de itens do jogador (`0` desativa limite extra). |
| `timeBetweenActions` | `200` | Intervalo mínimo (ms) entre ações comuns de uso ou movimentação de itens. |
| `timeBetweenExActions` | `1000` | Intervalo mínimo (ms) entre ações estendidas (como usar item com mira em outro alvo). |
| `timeBetweenCustomActions` | `0` | Intervalo mínimo (ms) para ações personalizadas de scripts (`0` desativa). |
| `hotkeyAimbotEnabled` | `true` | Permite usar itens e runas em alvos diretamente pelas hotkeys do cliente. |
| `checkCorpseOwner` | `true` | Impede que outros jogadores abram o corpo de um monstro antes do dono do loot por alguns segundos. |
| `monsterLootMessage` | `3` | Destino da mensagem de loot: `0` desativa, `1` só party, `2` só jogador, `3` party ou jogador. |
| `monsterLootMessageType` | `25` | Tipo visual da mensagem de loot no cliente 8.60 (ex.: `25` para canal de servidor). |

### 9. Monstros, summons, magias e runtime Lua

| Chave | Padrão | Para que serve |
|---|---|---|
| `deSpawnRange` | `2` | Distância vertical em andares a partir da qual um monstro longe do spawn desaparece. |
| `deSpawnRadius` | `50` | Raio em sqms a partir do ponto de origem além do qual um monstro desaparece. |
| `allowBlockSpawn` | `false` | Permite que a presença de jogadores na tela bloqueie o respawn daquela área. |
| `monsterSpawnWalkback` | `false` | Faz monstros retornarem ao ponto de spawn ao perderem o alvo em vez de sumirem imediatamente. |
| `rateMonsterHealth` | `1` | Multiplicador global da vida máxima dos monstros. |
| `rateMonsterMana` | `1` | Multiplicador global da mana dos monstros. |
| `rateMonsterAttack` | `1` | Multiplicador global do dano causado por monstros. |
| `rateMonsterDefense` | `1` | Multiplicador global da defesa dos monstros. |
| `maxPlayerSummons` | `2` | Número máximo de criaturas invocadas simultaneamente por um jogador. |
| `teleportAllSummons` | `false` | Teleporta summons de jogadores e monstros junto com o invocador ao mudar de andar ou área. |
| `teleportPlayerSummons` | `false` | Teleporta apenas summons de jogadores junto com o dono ao trocar de andar ou usar teleportes. |
| `formulaLevel` | `5.0` | Divisor de nível usado nas fórmulas de dano e cura de magias do TFS 0.4. |
| `formulaMagic` | `1.0` | Fator de Magic Level usado nas fórmulas de dano e cura de magias do TFS 0.4. |
| `bufferMutedOnSpellFailure` | `false` | Aplica penalidade no buffer de chat quando o jogador tenta lançar uma magia sem sucesso. |
| `spellNameInsteadOfWords` | `false` | Mostra o nome da magia em vez das palavras mágicas ao lançá-la. |
| `emoteSpells` | `false` | Exibe magias lançadas em cor laranja de emote, sem aparecer no chat padrão. |
| `unifiedSpells` | `false` | Permite que palavras de magia correspondam em formato unificado (compatibilidade `r3749`–`r3973`). |
| `disableLuaErrors` | `false` | Suprime a impressão de erros de execução de scripts Lua no console. |

### 10. Proteção de rede, PROXY protocol e anti-abuso (opt-in OTZ)

| Chave | Padrão | Para que serve |
|---|---|---|
| `maxPacketsPerSecond`* | `0` | Limite de pacotes por segundo por sessão de cliente (`0` desativa; inteiro Lua). |
| `maxConnectionsPerIP`* | `0` | Limite de conexões TCP simultâneas por IP em todas as portas (`0` desativa; inteiro Lua). |
| `maxConnections`* | `0` | Limite global de conexões TCP simultâneas no servidor (`0` desativa; inteiro Lua). |
| `firstPacketTimeoutMs`* | `0` | Prazo máximo (ms) para receber o primeiro pacote após abrir a conexão (`0` desativa; inteiro Lua). |
| `readTimeoutMs`* | `0` | Prazo máximo (ms) de leitura de pacotes subsequentes por conexão (`0` desativa; inteiro Lua). |
| `writeTimeoutMs`* | `0` | Prazo máximo (ms) de escrita de resposta para o cliente (`0` desativa; inteiro Lua). |
| `proxyProtocol`* | `false` | Aceita cabeçalhos PROXY protocol atrás de proxy confiável (`proxyTrustedCIDRs` obrigatório; booleano Lua `true`/`false`). |
| `proxyTrustedCIDRs`* | `""` | Lista CSV de faixas CIDR confiáveis autorizadas a enviar PROXY protocol (ex.: `"192.0.2.10/32"`). |
| `loginBlockSameProtocol` | `false` | Rejeita tentativas de login sobrepostas na mesma conexão antes da conclusão da anterior. |
| `enforceOutfitColorMax` | `false` | Rejeita pacotes de troca de outfit com índices de cor fora da paleta 8.60. |
| `accountManagerMaxAccountsPerIP` | `0` | Limite de contas criadas pelo Account Manager por IP na janela configurada (`0` desativa; inteiro Lua). |
| `accountManagerWindowSeconds` | `3600` | Duração da janela (s, `>= 1`) para contabilizar `accountManagerMaxAccountsPerIP` (inteiro Lua). |
| `inviteExhaustMs` | `0` | Intervalo mínimo (ms) entre convites de party para evitar spam (`0` desativa; inteiro Lua). |
| `reservedNamePatterns` | `""` | Lista CSV de padrões de nomes reservados (ex.: `"Game Master,Support"`) bloqueados na criação de personagens. |
| `forbiddenNames`* | `""` | Lista CSV de termos proibidos em nomes de personagens criados pelo Account Manager (string Lua). |
| `deletePlayersWithMonsterName`* | `false` | Bloqueia a criação de personagens com nomes iguais aos de monstros carregados (booleano Lua `true`/`false`). |
| `antiAdvertising`* | `false` | Ativa o filtro de divulgação no chat com base nos termos de `antiAdvertisingList` (booleano Lua `true`/`false`). |
| `antiAdvertisingShadowMute`* | `true` (com `antiAdvertising`) | Oculta silenciosamente mensagens bloqueadas para outros jogadores mantendo-as visíveis ao remetente (booleano Lua `true`/`false`). |
| `antiAdvertisingList`* | `""` | Lista CSV de domínios ou trechos bloqueados pelo filtro anti-propaganda (ex.: `".com,.net,.br"`). |
| `antiAdvertisingNormalize` | `false` | Normaliza acentos, espaços e símbolos disfarçados antes de aplicar `antiAdvertisingList` (booleano Lua `true`/`false`). |

### 11. AutoLoot, Cast System e gameplay opcional (opt-in OTZ)

| Chave | Padrão | Para que serve |
|---|---|---|
| `autoLootEnabled`* | `false` | Ativa a coleta automática de loot ao derrotar monstros (booleano Lua `true`/`false`). |
| `autoLootMaxItems`* | `10` | Quantidade máxima (`0`–`40`) de itens na lista de AutoLoot para contas gratuitas (inteiro Lua). |
| `autoLootMaxItemsPremium`* | `20` | Quantidade máxima (`autoLootMaxItems`–`40`) de itens na lista de AutoLoot para contas premium (inteiro Lua). |
| `autoLootStorageKey`* | `9000000` | Chave base de storage do jogador (`1`–`2147483647`, fora da faixa reservada) usada pelo AutoLoot (inteiro Lua). |
| `autoLootMoneyIds`* | `""` | Lista CSV de IDs de moedas coletadas automaticamente (ex.: `"2148,2152,2160"`; string Lua). |
| `enableCast` | `true` | Ativa o Cast System nativo para transmissão de partidas a espectadores. |
| `castMaxViewers`* | `0` | Limite de espectadores simultâneos por transmissão (`0`–`255`; `0` sem limite extra; inteiro Lua). |
| `castChatIntervalMs`* | `0` | Intervalo mínimo (ms, `0`–`60000`) entre mensagens de espectadores no chat do Cast (`0` desativa; inteiro Lua). |
| `castStableModeration`* | `false` | Aplica mutes do Cast por espectador ativo em vez de apenas por IP (booleano Lua `true`/`false`). |
| `castExpBonusPercent`* | `0` | Bônus percentual (`0`–`100`) de experiência concedido enquanto o jogador transmite no Cast (inteiro Lua). |
| `antiPushDelay` | `0` | Intervalo mínimo (ms) ao mover itens no chão ou sob o personagem para conter spam de anti-push (`0` desativa; inteiro Lua). |
| `useMaxAbsorbAll`* | `false` | Ativa o teto máximo combinado de absorção de dano definido em `maxAbsorbPercent` (booleano Lua `true`/`false`). |
| `maxAbsorbPercent`* | `100` | Percentual máximo (`0`–`100`) de absorção total de dano quando `useMaxAbsorbAll = true` (inteiro Lua). |
| `monsterWalkFields`* | `false` | Permite que monstros atravessem campos de dano sem as restrições padrão (usado quando `monstersCanWalkInFields` é `false`; booleano Lua `true`/`false`). |
| `monstersCanWalkInFields`* | `false` | Aplica as flags de travessia de campo de cada monstro (`canWalkOn*`) ou reação a dano ao escolher rota (tem precedência sobre `monsterWalkFields`; booleano Lua `true`/`false`). |
| `modifyDamageInK`* | `false` | Abrevia valores altos de dano em formato compacto (`k`) no texto exibido (booleano Lua `true`/`false`). |

### 12. Observabilidade, logs, encoding e chaves de datapack (`r3777`)

| Chave | Padrão | Para que serve |
|---|---|---|
| `runFile`* | `""` | Caminho onde o processo grava seu PID enquanto está em execução. Vazio, `0`, `false` ou `no` desativam. |
| `outputLog`* | `""` | Arquivo de saída do console (relativo a `logsDirectory` ou caminho absoluto). Vazio, `0`, `false` ou `no` desativam. |
| `truncateLogOnStartup`* | `true` | Limpa o arquivo `outputLog` a cada inicialização em vez de anexar ao final. |
| `displayPlayersLogging` | `true` | Registra no console quando jogadores entram ou saem do servidor. |
| `metricsListen`* | `""` | Endereço HTTP `IP:porta` para `/healthz` e `/metrics` (exige IP unicast explícito, ex.: `"127.0.0.1:9090"`; vazio desativa; string Lua). |
| `enablePprof`* | `false` | Expõe endpoints `/debug/pprof/` no servidor HTTP de `metricsListen` para diagnóstico pontual (booleano Lua `true`/`false`). |
| `slowScriptThresholdMs`* | `0` | Registra no log callbacks Lua que excederem esta duração em ms (`0` desativa; inteiro Lua). |
| `slowTickThresholdMs`* | `0` | Registra no log ticks do loop principal que excederem esta duração em ms (`0` desativa; inteiro Lua). |
| `clientEncoding` | `"raw"` | Codificação de texto na conexão 8.60: `"raw"` preserva bytes originais; `"latin1"` converte para ISO-8859-1 em clientes clássicos (string Lua). |
| `advancedFragList` | Datapack (`getConfigValue`) | Chave de datapack (`r3777`): exibe a lista detalhada de frags no comando `!frags`. |
| `deathLostPercent` | Datapack (`getConfigValue`) | Chave de datapack (`r3777`): percentual base de perda de experiência, Magic Level e skills ao morrer. |
| `displayGamemastersWithOnlineCommand` | Datapack (`getConfigValue`) | Chave de datapack (`r3777`): inclui gamemasters na listagem do comando `!online`. |
| `idleKickTime` | Datapack (`getConfigValue`) | Chave de datapack (`r3777`): tempo (ms) de inatividade antes de desconectar o jogador (ex.: `15 * 60 * 1000`). |
| `idleWarningTime` | Datapack (`getConfigValue`) | Chave de datapack (`r3777`): tempo (ms) de inatividade antes de enviar o aviso de desconexão (ex.: `14 * 60 * 1000`). |
| `loginMessage` | Datapack (`getConfigValue`) | Chave de datapack (`r3777`): mensagem de boas-vindas exibida ao jogador logo após entrar no mundo. |
| `maxDeathRecords` | Datapack (`getConfigValue`) | Chave de datapack (`r3777`): número máximo de mortes mantidas no histórico recente de cada jogador. |
| `reportsExpirationAfterReads` | Datapack (`getConfigValue`) | Chave de datapack (`r3777`): quantidade de leituras após a qual um relatório de regra expira. |

## Aliases legados de compatibilidade (`r3749`–`r3973`)

Para manter compatibilidade com arquivos `config.lua` de diferentes revisões do TFS 0.4, o OTZ reconhece os `20` nomes legados abaixo quando a chave canônica correspondente não está definida. O comando `otz --check` avisa quando encontra um alias legado para ajudar na padronização.

| Alias legado | Chave canônica |
|---|---|
| `newPlayerTownId` | `newPlayerDefaultTownId` |
| `showHealthChange` | `showHealingDamage` |
| `showHealthChangeForPlayers` | `showHealingDamage` |
| `showHealthChangeForMonsters` | `showHealingDamageForMonsters` |
| `healthChangeColor` | `healthHealingColor` |
| `manaChangeColor` | `manaHealingColor` |
| `showManaChangeForPlayers` | `showManaChange` |
| `ipBanLength` | `ipBanishmentLength` |
| `rateSpawnMin` (ver seção 4) | `rateSpawn` |
| `rateSpawnMax` (ver seção 4) | `rateSpawn` |
| `fragsToRedSkull` | `dailyFragsToRedSkull` |
| `fragsSecondToRedSkull` | `weeklyFragsToRedSkull` |
| `fragsThirdToRedSkull` | `monthlyFragsToRedSkull` |
| `fragsToBlackSkull` | `dailyFragsToBlackSkull` |
| `fragsSecondToBlackSkull` | `weeklyFragsToBlackSkull` |
| `fragsThirdToBlackSkull` | `monthlyFragsToBlackSkull` |
| `fragsToBanishment` | `dailyFragsToBanishment` |
| `fragsSecondToBanishment` | `weeklyFragsToBanishment` |
| `fragsThirdToBanishment` | `monthlyFragsToBanishment` |
| `fragsLimit` | `fragsFirstLimit` |
