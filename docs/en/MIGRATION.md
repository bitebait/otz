# Migrate a TFS 0.4 or OTX2 server to OTZ

**English** · [Español](../es/MIGRATION.md) · [Português](../pt-BR/MIGRATION.md)

OTZ follows TFS 0.4 (`r3777` as API reference, with four tested revisions in [Compatibility](COMPATIBILITY.md#tfs-04-datapacks)). Test your datapack and database on a **copy** before switching a live server, and review the [built-in safeguards](COMPATIBILITY.md#built-in-stability-and-safeguards).

For OTX2, bring a copy of the original database schema and the datapack. Review [what has been tested](COMPATIBILITY.md#otx2-and-tfs-037) before moving live data.

## Migration overview

1. **Copy.** Stop the game server and pause website writes. Back up the database, `config.lua`, `data/`, and `mods/`, then restore them to a separate test environment.
2. **Check.** Point `sqlType` and the credentials in `config.lua` at the copy, then run `./otz --check --config config.lua`. Fix the errors and read the warnings.
3. **Start and test.** Run `./otz --config config.lua`, log in with an 8.60 client, save, stop, and restart, and test your website.

> **Import `schemas/mysql.sql` and `schemas/sqlite.sql` only into a new, empty database.** They create the tables and the initial account `1`.

Already running OTZ and moving to a newer release? Follow [Upgrading OTZ](UPGRADING.md) for version-to-version upgrade and rollback steps.

## Prepare and validate a copy

1. Stop game and website writes and take a consistent backup of the database, configuration, datapack, and mods. On Linux/macOS with Bash, use `deploy/backup-safe.sh mariadb CLIENT.cnf DATABASE DEST.sql` for MariaDB InnoDB or `deploy/backup-safe.sh sqlite SOURCE.sqlite DEST.sqlite` for SQLite (after completing any pending WAL checkpoint). For MySQL, use `mysqldump --single-transaction --routines --triggers`; for Docker Compose on Linux, macOS, or Windows, stop the stack (`docker compose stop`) for an offline volume backup, or export a UTF-8 dump while `mariadb` is running (one command per line, without `>`):

   ```bash
   docker compose exec mariadb mariadb-dump --single-transaction --routines --triggers --result-file=/tmp/otz.sql -u otz -p forgottenserver
   docker compose cp mariadb:/tmp/otz.sql ./otz.sql
   docker compose exec mariadb rm -f /tmp/otz.sql
   ```

   On Linux/macOS, run `chmod 600 ./otz.sql` right after the copy so the dump (including `accounts`) is not left world-readable (`0644`).
2. Restore that backup into staging. Use the staging folder as the working directory and keep `config.lua`, `data/`, and `mods/` where OTZ expects them. Keep the map together with its house and spawn files. Use an empty `mods/` directory if your server uses no mods. Start from your existing configuration and compare it with `config.lua.dist` (see [config.lua reference](CONFIG.md)). Review any local Lua extensions your datapack relies on.
3. Set up the test database using the settings below. From the test directory, run `./otz --check --config config.lua` (`.\otz.exe --check --config config.lua` in PowerShell) to check the copy before starting it. Review the warnings, even if the check passes. A missing table can belong to an optional Lua feature or website add-on. The report gives the file and line when available.

   Linux file paths are case-sensitive, so when moving a datapack from Windows, match the capitalization in XML and script references to the files on disk, just as with TFS 0.4. Run `./otz --check` before starting and correct any paths it reports as missing in the copy.

   In an interactive Linux terminal, run `./otz --check --fix-case` to preview filename case corrections. The command asks for confirmation before renaming each file and runs the check again afterward.
   It corrects only the filename. Verify directory names first and point `dataDirectory` to a path with no symbolic links in any component, including above the datapack.

4. Start the copy with `./otz --config config.lua`. OTZ automatically runs its essential checks, then normal startup may apply database migrations. Keep the test database and credentials separate from production. Test login and character creation, then save, stop, and restart to make sure inventory, depot, houses, and guild data persist. If you run an account website, test registration, login, password changes, and any store and house features you use.

`--check` checks the syntax of Lua libraries in `data/lib/` and scripts registered in XML without running them. It reports syntax errors with the file and line number. It reads the database without changing it or opening server ports. It runs `config.lua`, so use a trusted configuration file. The exit code is `0` when there are no errors, even if warnings appear, or `1` if the check finds errors or cannot write the report.

When you are ready to switch, stop the game server and pause website writes again. Take a fresh backup, restore it to the new server, and check it before letting players in. To roll back, stop OTZ, restore the previous database and configuration, and start the old server with the binary you kept. Plan ahead for progress made after the switch.

## Database settings

- **SQLite.** Set `sqlType = "sqlite"` and point `sqlFile` at the copied database. The service needs write access to the file and its directory. Create a new database with `./otz --init-sqlite` only when you start from zero.
- **MySQL or MariaDB.** Set `sqlType = "mysql"` and configure `sqlHost`, `sqlPort`, `sqlDatabase`, `sqlUser`, and `sqlPass`. Keep strict SQL mode enabled. The original TFS schemas are in [Fir3element/3777](https://github.com/Fir3element/3777/tree/29eb7a67e6994950687967f5afb69c39b04dd622/schemas).

On Linux, `sqlHost = "localhost"` (or empty) uses the socket from `MYSQL_UNIX_PORT` when set, or the socket that exists among `/run/mysqld/mysqld.sock`, `/var/run/mysqld/mysqld.sock`, and `/tmp/mysql.sock`, checked in that order. For TCP, use `sqlHost = "127.0.0.1"` or the database address. On Windows, `localhost` and an empty value use TCP at `127.0.0.1`. In Docker, use the database service name. With TCP, the port comes from `sqlPort`, from `MYSQL_TCP_PORT` when `sqlPort` is `0`, or defaults to `3306`.

Keep strict mode while validating. `--check` shows `@@SESSION.sql_mode` in alphabetical order and warns when `max_allowed_packet` is below 16,776,192 bytes with house storage on.

Lua creature and global storage accept keys of up to 32 UTF-8 characters. The text `"1"` identifies the same key as the number `1`. `"01"` and `"-1"` are separate text keys. Existing integer columns keep numeric keys in place and use the auxiliary tables for text. Existing text columns store both kinds of key directly, subject to their own width, character set, and collation. A write that would change the key's bytes or collide with another key fails.

At startup, OTZ prepares and checks storage for players and the world separately. If an account lacks permission to create a needed auxiliary table and the table is confirmed missing, OTZ warns and accepts only numeric writes for that storage. Unexpected schema or access errors stop startup. When returning to an earlier OTZ version that only handles numeric keys, keep the auxiliary tables. Numeric storage on integer columns remains available and the earlier version does not read or change the auxiliary text rows.

Before editing `otz_player_storage_text` or `otz_global_storage_text` directly, stop every OTZ instance that writes to the database. After the edit, restart those instances before resuming normal operation so OTZ can reload which players and worlds have text keys.

Text storage keys require InnoDB on the matching base table, `player_storage` or `global_storage`. On a MyISAM base table, numeric keys still save, but OTZ refuses any save that has to reconcile text keys, including one that only needs to remove existing text rows. The auxiliary text tables must stay InnoDB.

## Passwords

Keep your existing password mode while testing the migration. The diagnostic warns when an unknown `encryptionType` falls back to `plain` or when a hash change is incompatible. Startup can convert plaintext passwords to hashes. Before reopening registrations, make sure your account website uses the same mode and salt format. Test password changes separately. Try website signup, a password reset, and login with an existing account.

To adopt `bcrypt`, see [Operations](OPERATIONS.md#passwords).

## Native and opt-in features

Features from TFS 0.3.7 and OTX2 and OTZ's own controls stay off until you add the key to `config.lua`, except stock features such as Cast spectator mode. Go through this list and enable only what your server needs.

| Feature | Keys | State |
|---|---|---|
| Cast (spectator mode) | `enableCast` | On by default. Optional extras: `castMaxViewers`, `castExpBonusPercent`, `castStableModeration`. |
| AutoLoot | `autoLootEnabled`, `autoLootMoneyIds`, `autoLootMaxItems`, `autoLootMaxItemsPremium`, `autoLootStorageKey` | Off. |
| Abbreviated damage and absorption cap | `modifyDamageInK`, `useMaxAbsorbAll`, `maxAbsorbPercent` | Off. |
| Monsters walking over fields | `monsterWalkFields` | Off. Enable only if your datapack expects this behavior. |
| Monsters crossing fields (OTX2 style) | `monstersCanWalkInFields` | Off by default. Lets monsters step on a field when ignoring field damage (if allowed by their field flags or after taking a hit); OTX2 sets this to `true`. |
| Item movement delay | `antiPushDelay` | Off (`0`). A positive value, in milliseconds, limits how often each player can move items between different ground tiles or between an inventory slot and the tile under them. |
| Password format | `encryptionType`, `bcryptUpgradeOnLogin`, `bcryptLegacyType` | Engine default: `"sha1"` (`"plain"` in `config.lua.dist`; `"bcrypt"` in `deploy/config.production.lua`). Change it only after your website supports the format. |
| Account Manager and protections | `accountManager`, `accountManagerMaxAccountsPerIP`, `accountManagerWindowSeconds`, `maxPacketsPerSecond`, `maxConnectionsPerIP`, `proxyProtocol` | Account Manager is on in `config.lua.dist` and `deploy/config.production.lua`. Registration limits and network controls are configured separately (see [Operations](OPERATIONS.md#production-profile)). |
| Extra tables | Tables that your scripts or website query | `--check` scans literal SQL in recognized Lua `db` calls for missing tables. It can miss table names built at runtime. Add any required tables from your datapack's own schema. |

For an existing SQLite database, import only the extra SQL supplied by your datapack, for example `sqlite3 yourdatabase.s3db < schemas/extra.sqlite.sql`. Never reapply `schemas/sqlite.sql` to a database that already contains data.

See `config.lua.dist` and the full [`config.lua` reference (318 keys)](https://otzengine.dev/en/docs/configuration/) for every option, then run `./otz --check --config config.lua` before restarting.

## Client text encoding

`config.lua.dist` defaults to `clientEncoding = "latin1"` for official 8.60 clients (converting UTF-8 display text and accented names to ISO-8859-1). If an existing `config.lua` omits the key, OTZ keeps `"raw"` for legacy Latin-1 datapacks or UTF-8 OTClient servers.
`WARN encoding` flags text that may display incorrectly. See [Text encoding](COMPATIBILITY.md#text-encoding).

## Account websites

Automatic account creators (AACs) manage accounts and related features through a website. Compatibility tests covered selected SQL flows and the 8.60 server on MySQL and MariaDB with `STRICT_TRANS_TABLES`. Validate PHP pages, HTTP sessions, and forms in your environment.

| AAC | Result and what to validate |
|---|---|
| MyAAC with Gesior Shop System | Registration, login, shop, experience ranking, and bans passed. Reading houses through the AAC and ownership transfer through the server's native auction passed in separate checks. Test bids through the website and the guild war routes in your environment. |
| Gesior2012 for TFS 0.4 rev. 3703+ | The supplied MySQL and SQLite schemas include `accounts.salt`. Login worked with SHA-1 of the salt followed by the password. For new accounts, check that Gesior supplies an integer for `accounts.email_new_time`, a column added by its installer. An empty string caused error `1366` in strict mode. The character page needs PHP's `bcmath` extension for `bcdiv()`. A cloned character with `players.save=0` received the online shop item, but it persisted only after saving was enabled on the copy. |
| Znote AAC, `TFS_03` profile, salt disabled | Registration, login, ranking, and bans passed. The shop delivered inside the protection zone, as the AAC's Lua does. The war list reads `guild_wars` using `guild_id`, `enemy_id`, `begin`, and `end`. The house list filters by `houses.town`. Match Znote's town IDs and starting positions to the map before creating characters. |

Tested revisions: [Gesior2012](https://github.com/gesior/Gesior2012/tree/7178c39480d3de2199b1cfd3096612810b3bae30), [MyAAC](https://github.com/slawkens/myaac/tree/1ba781664b83a180eb1567a75f1bedfd396145ef), [Gesior Shop System](https://github.com/slawkens/myaac-plugins/tree/eea15e74e334cd3ad076410ef1ae7bf83fb4b985/gesior-shop-system), and [Znote AAC](https://github.com/Znote/ZnoteAAC/tree/dbc1e14ea7826942ebbc14b6671db860ccd059f2). See the [technical reference matrix](https://github.com/bitebait/otz/blob/main/scripts/compat/MATRIX.md) in the GitHub repository for detailed compatibility notes.

## Troubleshooting

Eight problems you may run into when moving a server:

| # | Symptom | Cause | Fix |
|---|---|---|---|
| 1 | The database connection fails, or reaches the wrong server, with `sqlHost = "localhost"` | On Linux, `localhost` selects a Unix socket, not TCP. On Windows it uses TCP at `127.0.0.1`. Inside Docker it is the container itself. | For TCP use `sqlHost = "127.0.0.1"` and the right `sqlPort`. In Docker Compose use the database service name (`mariadb`). |
| 2 | Registration or login on the website fails, or the database reports a missing column (`1054 / 42S22`) | The AAC's expected schema or password algorithm may differ from the active database or server settings. OTZ's supplied schemas include `accounts.salt`. | Check the active database, especially if you imported an older schema. Compare it with the AAC's installer on a **copy** and match `encryptionType` to the AAC's algorithm. See [Account websites](#account-websites). |
| 3 | `--check` reports a `mods directory` error | OTZ looks for a `mods/` directory in the working directory. | Create an empty `mods/` directory, or copy your own. |
| 4 | `--check` reports `ERROR datapack data/items/items.otb`, or startup stops with `Unable to load items (OTB)!` | `data/items/items.otb` is missing, is in another folder, or comes from a different revision than `items.xml`. | Copy `items.otb` and `items.xml` together from your datapack into `<dataDirectory>items/`, and confirm `dataDirectory` in `config.lua`. |
| 5 | The map is not found | OTZ opens `mapName` from `world/` in the working directory, or from `world/` inside `dataDirectory`. | Place the `.otbm` file and its house and spawn files in one of those folders and confirm `mapName`. |
| 6 | After starting, clients on other machines cannot connect or cannot enter the world | `TFS_FORCE_LOOPBACK=1` is set. The server then listens and advertises only `127.0.0.1`. This variable is for testing a copy of production safely on one machine. | Unset it (`unset TFS_FORCE_LOOPBACK`, or in PowerShell `Remove-Item Env:TFS_FORCE_LOOPBACK`) to accept outside connections. Never keep it in production. |
| 7 | Clients cannot reach the server from outside, or hang at the character list | Ports `7171` (login) or `7172` (game) are blocked by the system firewall, the cloud firewall, or the router, or `ip` is wrong. | Allow TCP `7171` and `7172`, forward them on the router, and set `ip` to the public address. Never open `3306`. |
| 8 | The server refuses to start with `proxyTrustedCIDRs: at least one prefix is required with proxyProtocol enabled`, or all players appear to come from one IP | `proxyProtocol = true` needs the proxy's addresses. Without it behind a proxy, the per-IP limits see the proxy's address. | Enable `proxyProtocol` only behind a trusted proxy that sends PROXY protocol v1/v2, and list its addresses in `proxyTrustedCIDRs`. See [Operations](OPERATIONS.md#network-and-firewall). |

If OTZ quarantines a house or cannot load its items after an edit to the map or `items.otb`, check the startup log for the house ID and the cause. Restore the house tile or item definition, or repair the affected records on a copy of the database, then restart and check that the items load.

For problems with a download or a local test, see [Installation](INSTALL.md).
