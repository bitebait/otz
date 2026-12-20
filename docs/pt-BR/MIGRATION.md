# Migrar um servidor TFS 0.4 ou OTX2 para o OTZ

[English](../en/MIGRATION.md) · [Español](../es/MIGRATION.md) · **Português**

O OTZ segue o TFS 0.4 (`r3777` como referência de API, com quatro revisões testadas em [Compatibilidade](COMPATIBILITY.md#datapacks-do-tfs-04)). Teste seu datapack e o banco numa **cópia** antes de migrar um servidor em produção e consulte as [proteções integradas](COMPATIBILITY.md#estabilidade-e-proteções-integradas).

Se você vem do OTX2, separe uma cópia do schema original e do datapack. Confira [o que já foi testado](COMPATIBILITY.md#otx2-e-tfs-037) antes de migrar o banco em produção.

## Resumo da migração

1. **Copiar.** Pare o servidor e pause as gravações do site. Faça backup do banco, do `config.lua`, de `data/` e de `mods/` e restaure tudo num ambiente de teste separado.
2. **Verificar.** Aponte `sqlType` e as credenciais do `config.lua` para a cópia e rode `./otz --check --config config.lua`. Corrija os erros e leia os avisos.
3. **Iniciar e testar.** Rode `./otz --config config.lua` e entre com um cliente 8.60. Salve, pare o servidor, suba de novo e teste o seu site.

> **Importe `schemas/mysql.sql` e `schemas/sqlite.sql` só num banco novo e vazio.** Eles criam as tabelas e a conta inicial `1`.

Já roda OTZ e vai atualizar para uma versão nova? Siga [Atualizar o OTZ](UPGRADING.md) para o passo a passo de atualização e volta atrás.

## Preparar e validar uma cópia

1. Com o jogo parado e as gravações do site pausadas, faça backup do banco, da configuração, do datapack e dos mods. No Linux/macOS com Bash, use `deploy/backup-safe.sh mariadb CLIENT.cnf DATABASE DEST.sql` para MariaDB InnoDB ou `deploy/backup-safe.sh sqlite SOURCE.sqlite DEST.sqlite` para SQLite (após concluir qualquer checkpoint pendente do WAL). Para MySQL, use `mysqldump --single-transaction --routines --triggers`; no Docker Compose no Linux, macOS ou Windows, pare a pilha (`docker compose stop`) para backup offline do volume, ou exporte um dump UTF-8 com o `mariadb` ativo (um comando por linha, sem `>`):

   ```bash
   docker compose exec mariadb mariadb-dump --single-transaction --routines --triggers --result-file=/tmp/otz.sql -u otz -p forgottenserver
   docker compose cp mariadb:/tmp/otz.sql ./otz.sql
   docker compose exec mariadb rm -f /tmp/otz.sql
   ```

   No Linux/macOS, rode `chmod 600 ./otz.sql` logo após a cópia para que o dump (incluindo a tabela `accounts`) não fique legível por outros usuários (`0644`).
2. Restaure o backup num ambiente de teste. Trabalhe na pasta do servidor, com `config.lua`, `data/` e `mods/` nos caminhos esperados pelo OTZ. Mantenha o mapa junto dos arquivos de casas e spawns. Crie uma pasta `mods/` vazia se você não usa mods. Compare a sua configuração com o `config.lua.dist` (veja a [referência do config.lua](CONFIG.md)) e confira as extensões Lua de que seu datapack precisa.
3. Prepare o banco de teste com os ajustes abaixo. Na pasta de teste, rode `./otz --check --config config.lua` (`.\otz.exe --check --config config.lua` no PowerShell) para conferir a cópia antes de subir o servidor. Leia os avisos mesmo se a checagem passar. Uma tabela que falta pode ser de um recurso Lua opcional ou de um complemento do site. O relatório informa o arquivo e a linha quando consegue encontrá-los.

   O Linux distingue maiúsculas de minúsculas nos caminhos, por isso, ao migrar um datapack do Windows, confira se as referências nos XMLs e scripts têm a mesma grafia dos caminhos no disco, como no TFS 0.4. Antes de subir o servidor, rode `./otz --check` e corrija na cópia os caminhos que o relatório indicar como ausentes.

   Em um terminal interativo no Linux, rode `./otz --check --fix-case` para ver os ajustes de maiúsculas e minúsculas nos nomes dos arquivos. O comando pede confirmação antes de renomear cada arquivo e repete a checagem ao final.
   O comando ajusta apenas o nome do arquivo. Confira primeiro os nomes das pastas e aponte `dataDirectory` para um caminho sem links simbólicos, inclusive nas pastas acima do datapack.

4. Suba a cópia com `./otz --config config.lua`. O OTZ faz as checagens essenciais automaticamente e, ao subir, pode rodar migrações no banco. Mantenha o banco e as credenciais de teste separados dos de produção. Teste o login e crie um personagem. Depois de salvar, parar e subir de novo, confira se o inventário, o depot, as casas e a guilda foram mantidos. Se você usa um site de contas, teste cadastro, login, troca de senha e os recursos de loja e casas que estiver usando.

O `--check` confere a sintaxe das bibliotecas Lua em `data/lib/` e dos scripts registrados nos XMLs sem executá-los. Se houver um erro de sintaxe, o relatório aponta o arquivo e a linha. O comando consulta o banco em modo somente leitura e mantém as portas do servidor fechadas. Como o comando executa o `config.lua`, use apenas um arquivo de configuração confiável. O código de saída é `0` se não houver erros, mesmo com avisos, e `1` se a checagem encontrar erros ou não conseguir gravar o relatório.

Na migração definitiva, pare o servidor e pause de novo as gravações do site. Faça um backup novo, restaure no servidor de destino e confira a cópia antes de liberar o acesso. Para voltar atrás, pare o OTZ, restaure o banco e a configuração anteriores e inicie o servidor antigo com o executável que você guardou. Planeje o que fazer com o progresso dos jogadores depois da troca.

## Ajustes do banco

- **SQLite.** Defina `sqlType = "sqlite"` e aponte `sqlFile` para o banco copiado. O serviço precisa de escrita no arquivo e na pasta dele, inclusive para o journal. Crie um banco novo com `./otz --init-sqlite` só quando você começa do zero.
- **MySQL ou MariaDB.** Defina `sqlType = "mysql"` e preencha `sqlHost`, `sqlPort`, `sqlDatabase`, `sqlUser` e `sqlPass`. Mantenha o modo SQL estrito ativo. Os schemas originais do TFS estão em [Fir3element/3777](https://github.com/Fir3element/3777/tree/29eb7a67e6994950687967f5afb69c39b04dd622/schemas).

No Linux, `sqlHost = "localhost"` (ou vazio) usa o socket de `MYSQL_UNIX_PORT`, quando definido, ou o que existir entre `/run/mysqld/mysqld.sock`, `/var/run/mysqld/mysqld.sock` e `/tmp/mysql.sock`, nessa ordem. Para TCP, informe `sqlHost = "127.0.0.1"` ou o endereço do banco. No Windows, `localhost` e valor vazio usam TCP em `127.0.0.1`. No Docker, use o nome do serviço do banco. Em TCP, a porta vem de `sqlPort`, de `MYSQL_TCP_PORT` (quando `sqlPort` é `0`) ou do padrão `3306`.

Mantenha o modo estrito ao validar. O `--check` mostra o `@@SESSION.sql_mode` em ordem alfabética e avisa se `max_allowed_packet` for menor que 16.776.192 bytes com o armazenamento de casas ativo.

O storage de criaturas e o global do Lua aceitam chaves de até 32 caracteres UTF-8. O texto `"1"` identifica a mesma chave que o número `1`. `"01"` e `"-1"` são chaves de texto distintas. As colunas inteiras existentes mantêm as chaves numéricas e usam tabelas auxiliares para texto. As colunas de texto gravam os dois tipos de chave na própria coluna e seguem seu limite de tamanho, conjunto de caracteres e regras de comparação. Se a gravação alterar os bytes da chave ou causar colisão com outra chave, a operação falha.

Na inicialização, o OTZ prepara e verifica separadamente o storage dos personagens e o do mundo. Se a conta não tiver permissão para criar uma auxiliar necessária e a ausência da tabela for confirmada, o OTZ emite um aviso e aceita apenas gravações numéricas nesse storage. Erros inesperados de schema ou acesso interrompem a inicialização. Ao voltar para uma versão anterior do OTZ que só trata chaves numéricas, mantenha as tabelas auxiliares. Os números em colunas inteiras continuam disponíveis e a versão anterior não lê nem altera as linhas de texto das auxiliares.

Antes de editar diretamente `otz_player_storage_text` ou `otz_global_storage_text`, pare todas as instâncias do OTZ que gravam no banco. Depois da edição, reinicie essas instâncias antes de retomar a operação para que o OTZ volte a identificar quais personagens e mundos têm chaves de texto.

Chaves de texto exigem InnoDB na tabela base correspondente, `player_storage` ou `global_storage`. Com a base em MyISAM, as chaves numéricas continuam sendo gravadas, mas o OTZ recusa qualquer gravação que precise reconciliar chaves de texto, inclusive a que só precisa remover linhas de texto existentes. As tabelas auxiliares de texto devem continuar em InnoDB.

## Senhas

Mantenha o modo de senha atual durante o teste. O diagnóstico avisa se um `encryptionType` desconhecido cair para `plain` ou se a troca de hash for incompatível. Ao subir, o servidor pode converter senhas em texto puro para hash. Antes de reabrir os cadastros, confira se o site usa o mesmo modo e o mesmo formato de salt. Se mudar o tratamento de senhas, teste à parte o cadastro, a redefinição pelo site e o login com uma conta antiga.

Para adotar `bcrypt`, veja [Operação](OPERATIONS.md#senhas).

## Recursos nativos e opcionais

Recursos do TFS 0.3.7 e do OTX2 e os controles próprios do OTZ ficam desligados até você incluir a chave no `config.lua`, exceto recursos do TFS original como o modo espectador do Cast. Percorra a lista e ative só o que o seu servidor precisa.

| Recurso | Chaves | Estado |
|---|---|---|
| Cast (modo espectador) | `enableCast` | Ligado por padrão. Extras opcionais: `castMaxViewers`, `castExpBonusPercent`, `castStableModeration`. |
| AutoLoot | `autoLootEnabled`, `autoLootMoneyIds`, `autoLootMaxItems`, `autoLootMaxItemsPremium`, `autoLootStorageKey` | Desligado. |
| Dano abreviado e teto de absorção | `modifyDamageInK`, `useMaxAbsorbAll`, `maxAbsorbPercent` | Desligado. |
| Monstros andando sobre fields | `monsterWalkFields` | Desligado. Ative só se o seu datapack espera esse comportamento. |
| Monstros cruzando fields (estilo OTX2) | `monstersCanWalkInFields` | Desligado por padrão. Permite pisar no field num passo que ignora o dano dele (se o monstro permitir aquele tipo de field ou fugir após um golpe); o OTX2 usa `true`. |
| Atraso ao mover itens | `antiPushDelay` | Desligado (`0`). Um valor positivo, em milissegundos, limita a frequência com que cada jogador pode mover itens entre tiles distintos ou entre um slot do inventário e o tile em que está. |
| Formato de senha | `encryptionType`, `bcryptUpgradeOnLogin`, `bcryptLegacyType` | Padrão da engine: `"sha1"` (`"plain"` no `config.lua.dist`; `"bcrypt"` em `deploy/config.production.lua`). Mude só depois que o seu site suportar o formato. |
| Account Manager e proteções | `accountManager`, `accountManagerMaxAccountsPerIP`, `accountManagerWindowSeconds`, `maxPacketsPerSecond`, `maxConnectionsPerIP`, `proxyProtocol` | O Account Manager vem ligado em `config.lua.dist` e `deploy/config.production.lua`. Os limites de cadastro e os controles de rede são configurações separadas (veja [Operação](OPERATIONS.md#perfil-de-produção)). |
| Tabelas extras | Tabelas que os seus scripts ou o seu site consultam | O `--check` procura tabelas ausentes no SQL literal das chamadas Lua `db` que reconhece. Nomes de tabelas montados em tempo de execução podem passar despercebidos. Adicione as tabelas necessárias a partir do schema do seu datapack. |

Num banco SQLite existente, importe só o SQL complementar do seu datapack, por exemplo `sqlite3 yourdatabase.s3db < schemas/extra.sqlite.sql`. Não reaplique `schemas/sqlite.sql` num banco que já contém dados.

Consulte `config.lua.dist` e a [referência completa do `config.lua` (318 chaves)](https://otzengine.dev/pt-br/docs/configuration/), e rode `./otz --check --config config.lua` antes de reiniciar.

## Codificação de texto para clientes

O `config.lua.dist` vem com `clientEncoding = "latin1"` para clientes oficiais 8.60 (convertendo textos e nomes acentuados em UTF-8 para ISO-8859-1). Se um `config.lua` antigo omitir a chave, o OTZ mantém `"raw"` para datapacks Latin-1 legados ou servidores com OTClient em UTF-8.
`WARN encoding` indica texto que pode aparecer incorretamente. Veja [Codificação de texto](COMPATIBILITY.md#codificação-de-texto).

## Sites de contas (AAC)

Os sites de contas (AAC, *automatic account creators*) gerenciam contas e funções relacionadas. Os testes de compatibilidade cobriram fluxos SQL selecionados e o servidor 8.60 em MySQL e MariaDB com `STRICT_TRANS_TABLES`. Valide páginas PHP, sessões HTTP e formulários no seu ambiente.

| AAC | Resultado e o que validar |
|---|---|
| MyAAC e Gesior Shop System | Cadastro, login, loja, ranking por experiência e banimento passaram. A leitura de casas pelo AAC e a transferência de posse pelo leilão nativo do servidor passaram em verificações separadas. Teste os lances pelo site e as rotas de guerra de guilda no seu ambiente. |
| Gesior2012 para TFS 0.4 rev. 3703+ | Os schemas fornecidos para MySQL e SQLite incluem `accounts.salt`. O login funcionou com SHA-1 do salt seguido da senha. No cadastro de contas, confira se o Gesior envia um inteiro para `accounts.email_new_time`, coluna criada pelo instalador. Uma string vazia causou o erro `1366` em modo estrito. A página de personagens exige a extensão `bcmath` do PHP para usar `bcdiv()`. Um personagem clonado com `players.save=0` recebeu o item da loja online, mas o item só foi gravado depois de habilitar o salvamento na cópia. |
| Znote AAC, `TFS_03`, com salt desativado | Cadastro, login, ranking e banimentos funcionaram. A loja entregou na zona de proteção, conforme o Lua do AAC. A lista de guerras consulta `guild_wars` por `guild_id`, `enemy_id`, `begin` e `end`. A lista de casas filtra por `houses.town`. Ajuste os IDs das cidades e as posições iniciais do Znote ao mapa antes de criar personagens. |

Revisões testadas: [Gesior2012](https://github.com/gesior/Gesior2012/tree/7178c39480d3de2199b1cfd3096612810b3bae30), [MyAAC](https://github.com/slawkens/myaac/tree/1ba781664b83a180eb1567a75f1bedfd396145ef), [Gesior Shop System](https://github.com/slawkens/myaac-plugins/tree/eea15e74e334cd3ad076410ef1ae7bf83fb4b985/gesior-shop-system) e [Znote AAC](https://github.com/Znote/ZnoteAAC/tree/dbc1e14ea7826942ebbc14b6671db860ccd059f2). Notas detalhadas de compatibilidade estão na [matriz de referência técnica](https://github.com/bitebait/otz/blob/main/scripts/compat/MATRIX.md) do repositório no GitHub.

## Solução de problemas

Se algo falhar na migração, comece por estes casos:

| # | Sintoma | Causa | Solução |
|---|---|---|---|
| 1 | A conexão com o banco falha, ou chega ao servidor errado, com `sqlHost = "localhost"` | No Linux, `localhost` seleciona um socket Unix, não TCP. No Windows usa TCP em `127.0.0.1`. Dentro do Docker é o próprio container. | Para TCP use `sqlHost = "127.0.0.1"` e a `sqlPort` correta. No Docker Compose use o nome do serviço do banco (`mariadb`). |
| 2 | Cadastro ou login no site falha, ou o banco informa que falta uma coluna (`1054 / 42S22`) | O schema ou o algoritmo de senha esperado pelo AAC pode diferir do banco ativo ou da configuração do servidor. Os schemas fornecidos pelo OTZ incluem `accounts.salt`. | Confira o banco ativo, sobretudo se você importou um schema antigo. Compare-o com o instalador do AAC numa **cópia** e ajuste `encryptionType` ao algoritmo do AAC. Veja [Sites de contas (AAC)](#sites-de-contas-aac). |
| 3 | O `--check` relata erro em `mods directory` | O OTZ procura uma pasta `mods/` na pasta de trabalho. | Crie uma pasta `mods/` vazia ou copie a sua. |
| 4 | O `--check` mostra `ERROR datapack data/items/items.otb`, ou o servidor para de subir com `Unable to load items (OTB)!` | `data/items/items.otb` não existe, está em outra pasta ou vem de uma revisão diferente do `items.xml`. | Copie `items.otb` e `items.xml` juntos do seu datapack para `<dataDirectory>items/` e confirme `dataDirectory` no `config.lua`. |
| 5 | O mapa não é encontrado | O OTZ abre o `mapName` em `world/` na pasta de trabalho ou em `world/` dentro de `dataDirectory`. | Coloque o `.otbm` e os arquivos de casas e spawns numa dessas pastas e confirme o `mapName`. |
| 6 | Depois de iniciar, clientes de outras máquinas não conectam ou não entram no mundo | `TFS_FORCE_LOOPBACK=1` está definida. O servidor então escuta e anuncia só `127.0.0.1`. A variável serve para testar uma cópia da produção com segurança numa única máquina. | Remova-a (`unset TFS_FORCE_LOOPBACK`, ou no PowerShell `Remove-Item Env:TFS_FORCE_LOOPBACK`) para aceitar conexões externas. Nunca a mantenha em produção. |
| 7 | Clientes não alcançam o servidor de fora ou travam na lista de personagens | As portas `7171` (login) ou `7172` (jogo) estão bloqueadas pelo firewall do sistema, pelo firewall da nuvem ou pelo roteador, ou o `ip` está errado. | Libere TCP `7171` e `7172`, redirecione-as no roteador e defina `ip` com o endereço público. Nunca abra a `3306`. |
| 8 | O servidor recusa iniciar com `proxyTrustedCIDRs: at least one prefix is required with proxyProtocol enabled`, ou todos os jogadores parecem vir de um único IP | `proxyProtocol = true` exige os endereços do proxy. Atrás de um proxy e sem ele, os limites por IP enxergam o endereço do proxy. | Ative `proxyProtocol` só atrás de um proxy confiável que envie PROXY protocol v1/v2 e liste os endereços dele em `proxyTrustedCIDRs`. Veja [Operação](OPERATIONS.md#rede-e-firewall). |

Se o OTZ colocar uma casa em quarentena ou não carregar os itens após uma mudança no mapa ou no `items.otb`, procure o ID da casa e a causa no log de inicialização. Restaure a posição da casa ou a definição do item, ou corrija os registros numa cópia do banco, e reinicie para conferir se os itens carregam.

Para problemas com um download ou com um teste local, veja [Instalação](INSTALL.md).
