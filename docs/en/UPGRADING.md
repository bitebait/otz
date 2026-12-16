# Upgrading OTZ

**English** · [Español](../es/UPGRADING.md) · [Português](../pt-BR/UPGRADING.md)

Use this guide whenever you move an OTZ server to a newer release. It covers the standard backup and validation flow, release-specific notes starting with `v0.1.0` to `v0.2.0`, and how to roll back cleanly if an update does not fit your setup.

## Standard upgrade steps

Follow this sequence for every OTZ release (native binary or Docker Compose):

1. **Read the release notes.** Check the [Changelog](../../CHANGELOG.md) and the version section below before touching a live server.
2. **Stop the server cleanly.** Send `SIGTERM` or press `Ctrl+C` (or run `docker compose stop otz` with Docker Compose to keep `mariadb` running for the SQL dump, or `docker compose stop` for an offline volume backup) and wait for the world save to finish and the process to exit. Never stop OTZ with `kill -9`.
3. **Take a full backup.**
   - **SQLite:** copy your `.s3db` database only after OTZ has stopped and any `-wal` journal is closed (on Linux/macOS with Bash, you can also run `deploy/backup-safe.sh sqlite <source.s3db> <backup.s3db>`).
   - **MySQL:** run `mysqldump --single-transaction --routines --triggers <database> > backup.sql` (with a `.cnf` file so credentials stay off the command line).
   - **MariaDB (InnoDB):** on Linux/macOS with Bash, run `deploy/backup-safe.sh mariadb <client.cnf> <database> <backup.sql>` (or `mysqldump --single-transaction --routines --triggers <database> > backup.sql` with a `.cnf` file). With Docker Compose on Linux, macOS, or Windows, stop the stack (`docker compose stop`) for an offline volume backup, or export a UTF-8 dump while `mariadb` is running (one command per line, without `>`):

     ```bash
     docker compose exec mariadb mariadb-dump --single-transaction --routines --triggers --result-file=/tmp/otz.sql -u otz -p forgottenserver
     docker compose cp mariadb:/tmp/otz.sql ./otz.sql
     docker compose exec mariadb rm -f /tmp/otz.sql
     ```

     On Linux/macOS, run `chmod 600 ./otz.sql` right after the copy so the dump (including `accounts`) is not left world-readable (`0644`).
   - Keep a copy of the previous OTZ executable and your `config.lua`.
4. **Replace the executable or image tag.** Download the release archive, verify `SHA256SUMS.txt`, and swap the binary. With Docker Compose, pin `OTZ_IMAGE` in `.env` to the exact release tag (for example `ghcr.io/bitebait/otz:v0.2.0`) instead of `:latest` and run `docker compose pull otz`, or rebuild locally.
5. **Validate with `--check`.** Run a read-only check before opening ports to players:

```bash
# Linux / macOS
./otz --check --config config.lua

# Windows PowerShell
.\otz.exe --check --config config.lua

# Docker Compose
docker compose run --rm otz --check --config=/etc/otz/config.lua
```

Fix any errors and review warnings before starting the server.

6. **Start and verify.** Bring OTZ back up (with a published Docker Compose image, run `docker compose pull otz` followed by `docker compose up -d --no-build`) and check login, items, depot, houses, world saves, your AAC website (if used), and startup logs.
7. **Roll back if needed.** Stop OTZ cleanly and restore the previous executable. If the newer release wrote database data that the older version cannot read, restore the database backup from step 3. Restoring an earlier backup discards progress saved after that backup.

<a id="v0-1-0-to-v0-2-0"></a>
## Upgrading from v0.1.0 to v0.2.0

This is a direct upgrade with no database recreation required. It also resolves the four open issues from `v0.1.0`: accurate `bcrypt` logging on boot, clean handling of `managerPort = 0`, NPC focus preserved while a logout save is pending, and the `statusTimeout` default for server lists.

| Item | What changed in `v0.2.0` | Recommended action |
|---|---|---|
| `statusTimeout` | Defaults to `5000` ms (`5 s`) per IP so server lists polling every minute stop marking online servers as offline. Explicit values in `config.lua` still take precedence. | No change needed unless you want a custom interval. Match your AAC status cache if you override it. |
| Text keys in Lua storage | Creature and global storage accept text keys alongside numeric keys. MySQL and MariaDB store text keys in auxiliary InnoDB tables (`otz_player_storage_text`, `otz_global_storage_text`) and require InnoDB on `player_storage` and `global_storage`. MyISAM keeps working for numeric keys only. | Convert `player_storage` and `global_storage` to InnoDB before using text keys. Stop all OTZ instances before editing those auxiliary tables directly in SQL. |
| Docker Compose and auto GC | Automatic GC tuning runs once after boot when live memory exceeds `768 MiB`, only if `GOGC`, `GOMEMLIMIT`, and `OTZ_GOMEMLIMIT` are unset. Docker Compose no longer applies a `768 MiB` fallback when `OTZ_GOMEMLIMIT` is omitted. | Comment out `OTZ_GOMEMLIMIT=768MiB` in `.env` to use automatic GC tuning, or set an explicit value sized for your map and RAM. |
| `runFile`, `outputLog`, and logs | `"0"`, `"false"`, and `"no"` (or `--runfile=0` and `--log=0`) disable `runFile` and `outputLog` cleanly. Console timestamps use `HH:MM:SS`, log files use `DD/MM/YYYY HH:MM:SS`, ready prints `>> All systems ready, starting server...`, and shutdown prints `Preparing to shut down the server...` ending with `... done.` or `... failed.`. | Update scripts or log parsers that matched older wording. Pass an explicit path if an existing setup used a log file literally named `false`. |
| Optional features and GHCR | `antiPushDelay` (in milliseconds, reloadable) is off by default. Official multi-arch images are published at `ghcr.io/bitebait/otz:v0.2.0`. | Enable `antiPushDelay` in `config.lua` only if desired. Pin `OTZ_IMAGE=ghcr.io/bitebait/otz:v0.2.0` in `.env` if you want published images instead of a local build. |

### Rolling back from v0.2.0 to v0.1.0

- **Direct binary swap:** if no script wrote text storage keys (`otz_player_storage_text`, `otz_global_storage_text`) and no accounts were converted to `bcrypt` for an AAC that cannot read it, stop `v0.2.0` cleanly and start `v0.1.0` again without restoring the database.
- **Database restore needed:** if text storage keys were saved, or if accounts were converted to `bcrypt` and your AAC does not support `bcrypt` hashes, restore the database backup taken before the upgrade (progress saved after that backup is discarded).
- **Config check:** remove or comment out any `v0.2.0`-only options you added (such as `antiPushDelay`) and run `./otz --check --config config.lua` with the `v0.1.0` binary before reopening.

## Future releases

Every upcoming OTZ release (`v0.3.0`, `v1.0.0`, and later versions) will add its own dedicated section here with schema notes, `config.lua` defaults, Docker changes, and rollback details, always kept in sync with the [Changelog](../../CHANGELOG.md). Before updating a live server, test the new release on a copy of your datapack and database with `--check`.

For full key reference, production backups, and first-time TFS 0.4 setup, see [config.lua Reference](CONFIG.md), [Operations and Docker](OPERATIONS.md), and [Migrating from TFS 0.4](MIGRATION.md).
