# Changelog

## Unreleased

- `otz-loadgen queue-profile` checks a loopback fixture for a slow client, a partial write, or a burst of large map frames and prints one JSON result on stdout. `queue-profile -h` prints usage on stderr and exits 0 with empty stdout. Invalid input exits 2 with the reason on stderr and empty stdout.
- Docker Compose passes `GOGC` and `GOMEMLIMIT` to OTZ only when they are set, and `GOMEMLIMIT` takes precedence over the alias `OTZ_GOMEMLIMIT`. When `OTZ_GOMEMLIMIT` is unset, the former Compose default of `768MiB` no longer applies, so the automatic GC adjustment can run. `.env.example` still sets `OTZ_GOMEMLIMIT=768MiB`; comment it out to use the adjustment.
- OTZ lowers `GOGC` once after startup, to no less than 60, when the live heap is above 768 MiB and neither `GOGC` nor `GOMEMLIMIT` is set in the environment, even to an empty value or `off`. A heap up to 768 MiB keeps the Go default, and so does a heap a few MiB above it, because the percentage is rounded to 100 (for example at 769 MiB). The adjustment never sets a memory limit.
- Each release publishes an attested OTZ container image for `linux/amd64` and `linux/arm64` at `ghcr.io/bitebait/otz`, tagged `vX.Y.Z` and `X.Y.Z`; `latest` moves only after you publish the newest stable release and the attested digest of both version tags is verified. Version tags are never rewritten: a run fails once the release exists. An interrupted run resumes only when both version tags point to the same digest and both architectures were built from the commit of that run. The release is created as a draft until you publish it. Docker Compose builds `otz:local` by default and runs a published image or digest when you set `OTZ_IMAGE`. See [Operate](docs/en/OPERATIONS.md#choose-the-otz-image).
- Set `VERSION` when building with `build.sh` or `build.bat` to embed a release version.
- Set `antiPushDelay` in milliseconds to limit how often players can move items between ground tiles or between an inventory slot and the tile under them. The setting is off by default and can be reloaded.
- When the daily global save continues after house rent charges finish without error, with the ordered world save and the rent service enabled, monster XML is prepared off the game queue. The current catalog stays in use until that reload is applied. On shutdown, a file read already in progress can return, and preparation checks cancellation before the next file.
- A full reload reads and parses each monster XML file once, then applies those documents again after spells reload.
- World saves skip unchanged house ownership, access lists, and items after a successful save.
- The world save writer can batch relational house-item updates when given a list of houses to update. Houses outside that list keep their stored rows and tile IDs.
- Player login and logout lines are written to the server console when displayPlayersLogging is enabled.
- OTClientv8 8.60 can read Cast join, leave, and viewer rename notices and guild war score notices in red, with no sender prefix.
- `--check` reports independent item and map problems with source locations and keeps checking other datapack resources after a load failure. Content diagnostics from item and map inspection use the `datapack` group. An unreadable or missing map file and an item file whose name differs only by case remain in the `paths` group. When `items.xml` is missing or unreadable and `items.otb` is valid, the check reports `WARN datapack` and continues with the OTB catalog.
- PID files now accept short paths such as `r` and `ab`. The exact values `""`, `"0"`, `"false"`, and `"no"` disable PID file creation. Startup continues and warns with the path and reason if the PID cannot be written.
- Console output uses color on interactive terminals for help headings, check results, and server status. `--no-color`, `NO_COLOR`, `CI`, and `TERM=dumb` disable it, and log files stay plain.
- Command-line options with values accept `--flag VALUE` and `--flag=VALUE`. `--help` groups options by purpose and lists the environment variables that affect output.
- Run `bash deploy/docker-local.sh` to start OTZ and MariaDB for a local test. Login and game ports are published on loopback, and the database is kept between runs.
- Prometheus metrics track world save counts, phase runs, and phase duration by save type and outcome.
- Lua creature and global storage accept text keys alongside numeric keys. Player and global text keys survive world saves and reloads. Existing integer schemas keep numeric keys in their original tables and use auxiliary tables for text. See [Migration](docs/en/MIGRATION.md#database-settings).
- An older player snapshot retained to finish saving items no longer overwrites the current account VIP list when both snapshots are saved together.
- On MySQL and MariaDB, a Lua `db.query` or `db.storeQuery` statement that is not a plain `SELECT`, `INSERT`, `UPDATE`, `DELETE`, `REPLACE`, `WITH`, `SHOW`, `DESCRIBE` or `EXPLAIN` statement (for example `SET`, `USE`, `PREPARE`/`EXECUTE`, `CALL`, `BEGIN ... END` or `START TRANSACTION`, after optional comments) no longer returns its connection to the pool, so `SET sql_mode` or `SET NAMES` cannot change how later `db.escapeString` text is escaped. The statement runs and returns as before.
- On MySQL and MariaDB, startup table optimization doubles backticks in table names read from `information_schema` before building `OPTIMIZE TABLE`, so a table name that contains a backtick cannot alter the statement.
- A failed RSA decryption on the login protocols now closes the connection as an invalid packet, the same classification the game protocol already uses. Repeated warnings for the same address and the same failure are written at most once a minute, unlike TFS 0.4, which logged every failure. The first warning is still immediate, and a different failure text is still logged at once.
- Reduced allocations when building Lua tables for positions and creature outfits.
- Fixed Lua `table.remove(t)` and sequence length `#t` after assigning `nil` to `t[#t+1]`, matching Lua 5.1 behavior.
- Direct edits to the text storage tables require stopping every OTZ instance that writes to the database and restarting those instances after the edit, before resuming normal operation. See [Migration](docs/en/MIGRATION.md#database-settings).
- On MySQL and MariaDB, a save that has to reconcile text storage keys is refused when the matching `player_storage` or `global_storage` table is MyISAM, even when it only removes existing text rows. Numeric keys still save. See [Migration](docs/en/MIGRATION.md#database-settings).
- On MySQL and MariaDB, a server that starts with a MyISAM `player_storage` or `global_storage` table reads at startup which owners hold text storage rows, so numeric-key saves keep working instead of being refused.
- Status queries now default to a 5-second interval per IP (`statusTimeout = 5000`), preventing false offline reports from server lists that poll once a minute. Explicit `statusTimeout` settings still apply.
- The `items.xml` loader reads TFS 0.4 `r3884` item type attributes `pickupable`, `text`, and `date`. Items inherit the type's text and date when those fields are absent on the item. Text cleared on an editable item stays blank after saving and reloading.
- Item decay processes up to 4,096 items per pass and lets other game tasks run between passes while preserving decay order.
- Lua supports the optional `r3884` skill, maximum health, maximum mana, and soul arguments. Two-argument `getPlayerSkillLevel` still returns the base skill, and `getTownTemplePosition` always reads the town ID from its first argument.
- Lua's `dodirectory` loads from the configured data directory and supports an optional recursive flag. The root can be a symlink, and links and Windows junctions below it are rejected.
- `--check` validates Lua references in XML files rooted at `<npc>` in `data/npc`. An NPC keeps its focus on a player whose logout is pending until the disappearance callback releases it.
- Startup reports bcrypt when it is selected in `encryptionType`.
- Setting `managerPort = 0` disables the Manager protocol and produces an informational startup message.
- On an interactive Linux terminal, `--check --fix-case` previews filename case corrections and asks before each rename.
- CLI help describes the read-only checks and when to use `--init-sqlite`.
- The opt-in `/metrics` endpoint exposes `tfs_go_*` series for Go memory use, garbage collection cycles and pauses, GC CPU time (including mark assist), and scheduler latency.
- The opt-in `/metrics` endpoint exposes Go garbage collection scan gauges in bytes for total memory (`tfs_go_gc_scan_bytes`), the heap (`tfs_go_gc_scan_heap_bytes`), stacks scanned in the previous cycle (`tfs_go_gc_scan_stack_bytes`), and global variables (`tfs_go_gc_scan_globals_bytes`). Available gauges include zero values.
- The opt-in `/metrics` endpoint counts connections refused by `maxConnectionsPerIP` and `maxConnections` as `tfs_admission_refused_total` with reason `per_ip` or `max_conns`. Both series stay present at zero. Shutting down does not increase them.
- The opt-in `/metrics` endpoint reports dispatcher task durations in seconds with sub-millisecond buckets, including when slow tick logging is disabled.
- The connection-rate table tracks at most 65,536 client addresses. When it is full after the scheduled purge, a connection from an untracked address is refused without evicting any entry, so addresses already tracked keep their window and block. While the table stays full, expired entries are purged at most once a minute and a warning is logged at most once a minute. TFS 0.4 grows that table without limit.
- Status XML replies reuse the cached document for less than one second while the uptime second, status data, configuration, and player list remain unchanged. Each query is still rate-limited per IP before the reply is chosen, and the binary status protocol is unchanged.
- `make bench` includes the Lua packages and accepts `BENCH_COUNT` to set the number of runs per benchmark (five by default).
- With `accountManagerMaxAccountsPerIP` enabled, the Account Manager tracks at most 65,536 addresses inside the `accountManagerWindowSeconds` window. When that many addresses are active, an account creation from an untracked address is refused and a warning is logged at most once a minute. Tracked history is never evicted, and a reload that shortens the window frees expired entries on the next creation attempt.
- **Extended opcodes:** a client extended opcode (`0x32`) longer than 8192 bytes, or beyond 32 admissions per second with a burst of 64, is discarded before the game queue and the connection stays open. A short header or a length past the frame still closes the session. Fight modes (`0xA0`) are unchanged.
- **Lua diagnostics:** missing Lua API logs now identify the source file, line, API name, and callback when known, with each Lua VM summarizing repeats and errors beyond 256 distinct keys that it suppresses in a 60-second window. The VM logs the summary on its next diagnostic after the window expires or at shutdown.
- Console timestamps use `HH:MM:SS`, and log files and chat channel logs use `DD/MM/YYYY HH:MM:SS`. Item authorship dates keep their original format.
- The `outputLog` setting accepts short file names, and `--check` applies the same rule. An empty value, `0`, `false` and `no` disable the output log. An installation that uses a file literally named `false` must rename it or give a path.
- The `--log` help and the operations guides in English, Spanish, and Portuguese describe the short names, the values that disable the output log, and the log date format.
- Startup lists of local addresses and bound ports use a comma and a space instead of tabs.
- The shutdown messages read `Preparing to shut down the server...`, ending with `... done.` or `... failed.`.
- The ready line reads `>> All systems ready, starting server...` and the map descriptions header has no trailing space. Scripts that match the old console wording must follow.

## v0.1.0 — 2026-12-08

Initial public release of **OTZ**, an OpenTibia 8.60 server engine written in pure Go (`CGO_ENABLED=0`) for TFS 0.4 datapacks (using `r3777` as the API and behavior reference). OTZ is under active development: it already runs tested TFS 0.4 datapacks, and integration with external account websites (AAC) has been validated, though real-world setups and custom scripts may still uncover issues — test on a copy before migrating a live server, and community testing, bug reports, and contributions are very welcome.

- Download packages from [GitHub Releases](https://github.com/bitebait/otz/releases/tag/v0.1.0).
- [Report issues on GitHub](https://github.com/bitebait/otz/issues) with the OTZ version, OS, datapack revision, database engine/version, and steps to reproduce. For security reports, follow [SECURITY.md](SECURITY.md).

### Highlights

- **Pure Go 8.60 engine with tracked TFS 0.4 coverage:** implements the 8.60 protocol, TFS 0.4 Lua API, combat, spells, monsters, NPCs, houses and auctions, guilds and wars, parties, trade, depot, mail, raids, and Cast in one static executable without a C++ build toolchain (`1,499` of `1,500` tracked `r3777` items implemented across `77` incoming and `139` outgoing opcodes, `54` Admin and Manager protocol messages and commands, `399` Lua API functions, `234` engine `config.lua` keys, and `31` SQL tables; only legacy `ProtocolHTTP` is absent). See [Compatibility](docs/en/COMPATIBILITY.md) and the [technical compatibility matrix](https://github.com/bitebait/otz/blob/main/scripts/compat/MATRIX.md).
- **Tested datapacks and external account websites:** Tested `r3749`, `r3777`, `r3884`, and `r3973` datapacks on SQLite, `r3777` and `r3884` on MariaDB 11, and `r3884` on MySQL 8 (strict mode). Before loading `r3749`, remove the upstream trailing comma from `data/lib/000-constant.lua` in a copy of the datapack. MyAAC with Gesior Shop System was tested end to end. Selected flows and schemas were checked for Gesior2012 and Znote AAC.
- **Transactional persistence and crash resilience:** commits trades, house sales, bank transfers, offline mail, and guild wars in atomic SQL transactions; rescues movable items from removed fixed house containers on startup (or quarantines corrupted records without deleting rows); runs mutable game state and Lua VMs on an ordered single-writer queue with panic recovery; and saves players, houses, and the world on clean shutdown (`SIGTERM`/`Ctrl+C`).
- **Security and inherited TFS 0.4 fixes:** closes classic reference defects — Lua code injection, SQL escaping flaws, buffer overflows, malformed packet and map reads, non-atomic economy dupes, reload and divide-by-zero crashes, invisible-target and ghost-mode leaks, and broken `/attr` and `/reload` behavior — keeps Admin and Manager local-only, and adds opt-in `bcrypt` passwords with login upgrades (`bcryptUpgradeOnLogin`), trusted PROXY protocol v1/v2 (`proxyProtocol`, `proxyTrustedCIDRs`), per-IP/packet admission limits (`maxConnectionsPerIP`, `maxPacketsPerSecond`), and Account Manager registration quotas (`accountManagerMaxAccountsPerIP`). See [Inherited TFS 0.4 fixes](docs/en/COMPATIBILITY.md#inherited-tfs-04-fixes).
- **Runtime efficiency:** OTZ runs on Go 1.27, streamlines movement between tiles, reads map viewports by chunk, and indexes instant spells. It sizes Lua combat and outfit tables to fit and updates network read deadlines less often during packet bursts.
- **Open test and fuzzing suite:** modular Go packages verifiable from a clean clone with `go test ./...`, `-race` concurrency detection, `-tags=tfsassert`, `78` native Go fuzz targets across protocol parsers, map/item loaders, Lua, and persistence, and `make compat`.

### Setup, diagnostics, and operations

- **First run:** Without `--config`, OTZ creates a missing `config.lua` from the template and initializes a missing `theforgottenserver.s3db`. Use `--init-sqlite <file>` for a custom path. The template advertises `127.0.0.1` and listens on `0.0.0.0` (all IPv4 interfaces) on ports `7171` and `7172`. With the initial Account Manager login (`1` / `1`), block those ports at the firewall before starting or run with `TFS_FORCE_LOOPBACK=1`.
- **Automatic startup checks and read-only `--check`:** startup validates configuration keys, paths, databases, and MySQL/MariaDB `max_allowed_packet` (when house storage is enabled). `./otz --check` validates Lua syntax across `data/lib/` and registered scripts, SQL tables referenced in Lua, and 8.60 text encoding without opening ports or writing to the database.
- **Built-in observability and production deployment:** loopback `/healthz`, Prometheus `/metrics` (`metricsListen`), optional `pprof` (`enablePprof`), slow Lua callback (`slowScriptThresholdMs`) and slow game tick (`slowTickThresholdMs`) logging, a ready-to-use production config profile (`deploy/config.production.lua`), engine-only Docker Compose (`otz` + `mariadb`), a hardened `systemd` unit (`deploy/otz.service`), a Grafana dashboard, and an online backup script (`deploy/backup-safe.sh`). See [Operations](docs/en/OPERATIONS.md).
- **Terminal banner, build progress, and Windows icon:** The startup banner shows the OTZ version, build, and platform. `./build.sh` and `.\build.bat` show build progress, and every Windows build includes the OTZ icon. Double-clicking `build.bat` keeps the result visible, and `otz.exe` pauses on startup error when opened by double-click.

### Configuration and database

- **SQLite, MySQL 8 Strict, and MariaDB 11:** ships ready-to-use schemas (including `accounts.salt`, SHA-1/256/512 `accounts.key`, and `guilds.balance`) with safe startup migrations for imported TFS 0.4 databases.
- **Defaults and opt-in features:** `config.lua.dist` defaults to SQLite, `enableCast = true`, and `clientEncoding = "latin1"` for official 8.60 clients (omitting `clientEncoding` in an existing `config.lua` keeps `"raw"` to preserve legacy bytes). Selected TFS 0.3.7 and OTX2 options (AutoLoot, `monstersCanWalkInFields`, `monsterWalkFields`, abbreviated damage, absorption cap) stay opt-in in `config.lua`. See [Native and opt-in features](docs/en/MIGRATION.md#native-and-opt-in-features).

### Behavior and compatibility notes

- **Economy and payment integrity:** trades, house sales, bank transfers, offline mail, and guild wars commit atomically; `doPlayerRemoveMoney` checks selected coins before debiting; and NPC `buyitem` and `takemoney` validate and collect payment before delivering items or running subsequent actions (with safe refunds for undelivered items).
- **House item rescue and quarantine:** on startup, movable items inside removed fixed containers are restored to their house tile or sent to the owner's depot; unresolvable or corrupted house data quarantines the house safely without dropping database rows.
- **Game login character resolution:** during game login (`0x0A`), OTZ resolves a single active character belonging to the account and configured world before verifying credentials, rejecting deleted or ambiguous matches and pinning the resolved character GUID through admission and load (preserving the dedicated Account Manager path).
- **Admin commands and Lua:** `/attr` argument order and bounds, `/reload mods` and `/reload all`, automatic `logs/talkactions/` creation, numeric `doSaveServer` masks, optional slot filters in condition helpers, and Cast spectator Lua helpers work as documented.
- **Identity:** status replies, `/software`, and `--version` identify the server as `OTZ` (`dev` in local builds, release tag version in release builds) with protocol string `8.6`.

### Known issues

- While a logout save is pending, an NPC's think callback can treat the focused player as gone and log errors until the removal callback clears the focus. In NPC libraries, check `isCreature(cid)` before using `cid` and clear the focus if the player is unavailable.

### Distribution

- Automated GitHub Releases packages for Windows (`amd64`), Linux (`amd64`/`arm64`), and macOS (`amd64`/`arm64`) with `SHA256SUMS.txt` and GitHub Build Provenance attestations. On `macos-latest`, CI runs package tests and `build.sh`, with a separate job for `internal/boot`. The packaged binaries still need end-to-end testing on macOS.
