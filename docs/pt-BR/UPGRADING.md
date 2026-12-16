# Atualizar o OTZ

[English](../en/UPGRADING.md) · [Español](../es/UPGRADING.md) · **Português**

Use este guia sempre que atualizar seu servidor OTZ para uma nova versão. Ele reúne o passo a passo padrão de backup e validação, as notas por versão começando pela passagem da `v0.1.0` para a `v0.2.0`, e como voltar para a versão anterior com segurança se precisar.

## Passo a passo padrão

Siga esta ordem em toda atualização do OTZ (executável nativo ou Docker Compose):

1. **Leia as notas da versão.** Confira o [Changelog](../../CHANGELOG.md) e a seção da versão abaixo antes de mexer em um servidor em produção.
2. **Pare o servidor de forma limpa.** Envie `SIGTERM` ou aperte `Ctrl+C` (ou rode `docker compose stop otz` no Docker Compose para manter o `mariadb` ativo para o dump SQL, ou `docker compose stop` para backup offline do volume) e aguarde o fim do save do mundo e o encerramento do processo. Nunca pare o OTZ com `kill -9`.
3. **Faça um backup completo.**
   - **SQLite:** copie o arquivo `.s3db` só depois de parar o OTZ e fechar qualquer `-wal` pendente (no Linux/macOS com Bash você também pode rodar `deploy/backup-safe.sh sqlite <origem.s3db> <backup.s3db>`).
   - **MySQL:** rode `mysqldump --single-transaction --routines --triggers <banco> > backup.sql` (com arquivo `.cnf` para não expor senhas na linha de comando).
   - **MariaDB (InnoDB):** no Linux/macOS com Bash, rode `deploy/backup-safe.sh mariadb <cliente.cnf> <banco> <backup.sql>` (ou `mysqldump --single-transaction --routines --triggers <banco> > backup.sql` com arquivo `.cnf`). No Docker Compose no Linux, macOS ou Windows, pare a pilha (`docker compose stop`) para backup offline do volume, ou exporte um dump UTF-8 com o `mariadb` ativo (um comando por linha, sem `>`):

     ```bash
     docker compose exec mariadb mariadb-dump --single-transaction --routines --triggers --result-file=/tmp/otz.sql -u otz -p forgottenserver
     docker compose cp mariadb:/tmp/otz.sql ./otz.sql
     docker compose exec mariadb rm -f /tmp/otz.sql
     ```

     No Linux/macOS, rode `chmod 600 ./otz.sql` logo após a cópia para que o dump (incluindo a tabela `accounts`) não fique legível por outros usuários (`0644`).
   - Guarde também uma cópia do executável anterior e do seu `config.lua`.
4. **Troque o executável ou a tag Docker.** Baixe o pacote da nova versão, confira `SHA256SUMS.txt` e substitua o binário. No Docker Compose, fixe `OTZ_IMAGE` no `.env` com a tag exata (por exemplo `ghcr.io/bitebait/otz:v0.2.0`) em vez de `:latest` e rode `docker compose pull otz`, ou recompile localmente.
5. **Valide com `--check`.** Rode a conferência somente leitura antes de reabrir ao público:

```bash
# Linux / macOS
./otz --check --config config.lua

# Windows PowerShell
.\otz.exe --check --config config.lua

# Docker Compose
docker compose run --rm otz --check --config=/etc/otz/config.lua
```

Corrija eventuais erros e revise os avisos antes de subir o servidor.

6. **Suba e confira o servidor.** Inicie o OTZ (com imagem publicada no Docker Compose, rode `docker compose pull otz` e em seguida `docker compose up -d --no-build`) e teste login, itens, depot, casas, saves, seu site AAC (se usar) e os logs de inicialização.
7. **Volte atrás se precisar (rollback).** Pare o OTZ de forma limpa e restaure o executável anterior. Se a versão nova gravou recursos no banco incompatíveis com a versão anterior, restaure também o backup do passo 3. Restaurar um backup antigo volta o progresso do servidor ao momento daquele backup.

<a id="v0-1-0-para-v0-2-0"></a>
## Migrando da v0.1.0 para a v0.2.0

A atualização é direta e não exige recriar o banco de dados. Ela também corrige os quatro pontos abertos da `v0.1.0`: log correto de `bcrypt` no boot, desligamento limpo com `managerPort = 0`, foco de NPC preservado enquanto há save de logout pendente e padrão de `statusTimeout` para listas de servidores.

| Item | O que mudou na `v0.2.0` | Ação recomendada |
|---|---|---|
| `statusTimeout` | Passa a `5000` ms (`5 s`) por IP por padrão para que listas de servidores que consultam a cada minuto não marquem servidores online como offline. Valores explícitos no `config.lua` continuam valendo. | Nenhuma ação necessária, salvo se você quiser outro intervalo. Alinhe o cache de status do AAC se usar valor próprio. |
| Chaves de texto no storage Lua | O storage de criaturas e o storage global aceitam chaves de texto junto às numéricas. No MySQL e MariaDB, usam as tabelas auxiliares InnoDB `otz_player_storage_text` e `otz_global_storage_text`, exigindo InnoDB em `player_storage` e `global_storage`. MyISAM segue funcionando só com chaves numéricas. | Converta `player_storage` e `global_storage` para InnoDB antes de usar chaves de texto. Pare todas as instâncias do OTZ antes de editar essas tabelas auxiliares direto no SQL. |
| Docker Compose e GC automático | O ajuste automático de GC roda uma vez após o boot acima de `768 MiB` de memória ativa, apenas quando `GOGC`, `GOMEMLIMIT` e `OTZ_GOMEMLIMIT` não estão definidos. O Docker Compose não aplica mais um limite de `768 MiB` sozinho quando `OTZ_GOMEMLIMIT` é omitido. | Comente `OTZ_GOMEMLIMIT=768MiB` no `.env` se quiser usar o ajuste automático de GC, ou defina um valor ajustado ao seu mapa e RAM. |
| `runFile`, `outputLog` e logs | `"0"`, `"false"` e `"no"` (ou `--runfile=0` e `--log=0`) desativam `runFile` e `outputLog` sem criar arquivos. O console usa `HH:MM:SS`, arquivos de log usam `DD/MM/YYYY HH:MM:SS`, a linha de pronto exibe `>> All systems ready, starting server...` e o encerramento usa `Preparing to shut down the server...` terminando em `... done.` ou `... failed.`. | Atualize scripts de monitoramento que buscavam o texto antigo. Se alguma instalação gravava em um arquivo chamado literalmente `false`, informe um caminho explícito. |
| Recursos opcionais e GHCR | `antiPushDelay` (em milissegundos, recarregável) vem desligada por padrão. As imagens multiarquitetura oficiais ficam em `ghcr.io/bitebait/otz:v0.2.0`. | Ative `antiPushDelay` no `config.lua` apenas se quiser usar. Fixe `OTZ_IMAGE=ghcr.io/bitebait/otz:v0.2.0` no `.env` se preferir baixar a imagem pronta em vez de compilar localmente. |

### Rollback da v0.2.0 para a v0.1.0

- **Troca direta de executável:** se nenhum script gravou chaves de texto no storage (`otz_player_storage_text`, `otz_global_storage_text`) nem converteu contas para `bcrypt` em um ambiente cujo AAC não aceita esse formato, pare a `v0.2.0` de forma limpa e inicie a `v0.1.0` de volta sem restaurar o banco.
- **Restauração do banco necessária:** se chaves de texto já foram gravadas, ou se contas foram convertidas para `bcrypt` e seu AAC não aceita hashes `bcrypt`, restaure o backup do banco feito antes da atualização (o progresso salvo depois daquele backup é descartado).
- **Conferência do `config.lua`:** remova ou comente opções exclusivas da `v0.2.0` que você tenha ativado (como `antiPushDelay`) e rode `./otz --check --config config.lua` com o binário da `v0.1.0` antes de reabrir.

## Versões futuras

Toda nova versão do OTZ (`v0.3.0`, `v1.0.0` e próximas releases) terá sua própria seção dedicada nesta página com mudanças de schema, padrões de `config.lua`, ajustes de Docker e notas de rollback, sempre sincronizada com o [Changelog](../../CHANGELOG.md). Antes de atualizar um servidor ativo, teste primeiro a nova versão em uma cópia do datapack e do banco com `--check`.

Para ver todas as chaves de configuração, rotinas de backup em produção ou a migração inicial a partir do TFS 0.4, acesse [Referência do config.lua](CONFIG.md), [Operação e Docker](OPERATIONS.md) e [Migração do TFS 0.4](MIGRATION.md).
