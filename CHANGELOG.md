# Changelog

## Unreleased

### Features and gameplay

- **Text storage keys:** Lua creature and global storage now accept text keys alongside numeric keys and persist them across world saves and reloads using auxiliary tables, preserving existing integer schemas. See [Migration](https://github.com/bitebait/otz/blob/main/docs/en/MIGRATION.md#database-settings).
- **Anti-push delay:** Set `antiPushDelay` (in milliseconds, off by default, reloadable) in `config.lua` to limit how often players can move items between ground tiles or between an inventory slot and the tile beneath them.
- **TFS 0.4 `r3884` datapack compatibility:** `items.xml` now reads the `pickupable`, `text`, and `date` item type attributes (items inherit type text and date when absent, and cleared text on editable items stays blank after saving and reloading). Lua supports the optional `r3884` skill, max health, max mana, and soul arguments, while two-argument `getPlayerSkillLevel` still returns the base skill and `getTownTemplePosition` reads the town ID from its first argument.
- **Recursive `dodirectory`:** Lua's `dodirectory` loads from the configured data directory with an optional recursive flag. The root may be a symlink, while symlinks and Windows junctions inside it are rejected.

### Performance and runtime

- **Automatic GC tuning:** When neither `GOGC` nor `GOMEMLIMIT` is set in the environment (even to an empty value or `off`), OTZ lowers `GOGC` once after startup (to a floor of 60) if the live heap exceeds 768 MiB, without setting a hard memory limit.
- **Selective house saves:** After a successful world save, subsequent saves skip unchanged house ownership, access lists, and items.
- **Faster global saves and full reloads:** During daily global saves (with ordered world save and rent service enabled), monster XML is prepared off the game queue while the current catalog stays in use. Full reloads parse each monster XML file once and reapply the parsed data after spells reload.
- **Faster online private chat:** Opening a private conversation with a player who is already online resolves the live session directly instead of querying the database or waiting for a world save.
- **Bounded item decay passes:** Item decay processes up to 4,096 items per pass and lets other game tasks run between passes while preserving decay order.
- **Short-lived status XML cache:** Status XML replies reuse the cached document for under one second while status data, configuration, player list, and uptime second remain unchanged, keeping per-IP rate limiting active and the binary status protocol unchanged.
- **Lower Lua table overhead:** Reduced memory allocations when building Lua tables for positions and creature outfits.

### Security

- **Bounded connection-rate and Account Manager tracking:** Both the connection-rate table and `accountManagerMaxAccountsPerIP` now cap tracked client addresses at 65,536. When full, untracked addresses are refused without evicting active blocks or history, and warning logs are throttled to once per minute. Shortening `accountManagerWindowSeconds` on reload frees expired entries on the next attempt.
- **Extended opcode limits:** Client extended opcodes (`0x32`) larger than 8,192 bytes or exceeding 32 per second (burst 64) are discarded before the game queue while keeping the connection open; malformed headers or lengths still close the session, and fight modes (`0xA0`) are unchanged.
- **MySQL/MariaDB session and query hardening:** Lua `db.query` and `db.storeQuery` statements outside plain DML/query commands (such as `SET`, `USE`, `PREPARE`/`EXECUTE`, `CALL`, or `START TRANSACTION`) no longer return their connection to the pool, preventing `SET sql_mode` or `SET NAMES` from affecting later `db.escapeString` calls. Startup `OPTIMIZE TABLE` now escapes backticks in table names read from `information_schema`.
- **Login RSA failure handling:** Failed RSA decryption on login protocols now closes the connection as an invalid packet (matching the game protocol) and throttles repeated warnings for the same address and failure to once per minute, while logging the first occurrence immediately.

### Operations, CLI, and deployment

- **Official GHCR container images and local Docker script:** Releases publish attested `linux/amd64` and `linux/arm64` images at `ghcr.io/bitebait/otz` (`vX.Y.Z`, `X.Y.Z`, and `latest` on stable releases). Docker Compose builds `otz:local` by default and runs a published image or digest when `OTZ_IMAGE` is set; run `bash deploy/docker-local.sh` for a quick loopback test stack with persistent MariaDB data (the script verifies Docker Compose 2.24.1+ and Docker Buildx before building). See [Operations](https://github.com/bitebait/otz/blob/main/docs/en/OPERATIONS.md#choose-the-otz-image).
- **Linux admission control socket:** The opt-in `--admission-control-socket=/absolute/path` flag opens a Unix control socket in a `0700` directory restricted to the server user, starting with both admissions closed before accepting traffic (unsupported on Windows, macOS, and `--check`). See [Operations](https://github.com/bitebait/otz/blob/main/docs/en/OPERATIONS.md#connection-limits-and-admission).
- **Improved `--check` diagnostics and `--fix-case`:** `--check` reports independent item and map issues with source locations (`datapack` group for content diagnostics, `paths` for missing or unreadable map files and case-mismatched item files), continues with `items.otb` on a `WARN datapack` if `items.xml` is missing or unreadable, and validates Lua references in `<npc>` XML files under `data/npc`. On interactive Linux terminals, `--check --fix-case` previews filename case fixes and confirms each rename.
- **CLI usability and terminal color:** Options with values accept both `--flag VALUE` and `--flag=VALUE`. `--help` groups options by purpose and documents read-only checks, `--init-sqlite`, and environment variables. Interactive terminals colorize help headings, check results, and server status (`--no-color`, `NO_COLOR`, `CI`, and `TERM=dumb` disable color; log files stay plain). `build.sh` and `build.bat` accept `VERSION` to embed a release version.
- **Expanded Prometheus `/metrics`:** When `metricsListen` is enabled, `/metrics` adds world save counts and phase durations, connection write queue depth/bytes/age (`tfs_conn_write_queue_*`), admission refusals (`tfs_admission_refused_total` by `per_ip` and `max_conns`), Go runtime and GC scan metrics (`tfs_go_*`, `tfs_go_gc_scan_*`), and sub-millisecond dispatcher task duration buckets (even when slow tick logging is disabled).
- **Actionable Lua diagnostics and config controls:** Missing Lua API logs now include the source file, line, API name, and callback when known, with per-VM 60-second suppression summaries (beyond 256 distinct keys). Setting `managerPort = 0` disables the Manager protocol cleanly, startup reports `bcrypt` when selected in `encryptionType`, and `runFile`/`outputLog` accept short file names or `""`, `"0"`, `"false"`, and `"no"` to disable them (`--runfile=0` and `--log=0` on the CLI; empty `--runfile=` or `--log=` keeps the configured value; unwritable PID files warn and continue).

### Fixes

- **Nested teleport loop guard:** A portal that sends a creature or item through a teleport already used in that move is stopped, logging `[Warning - Teleport]` with the portal position at most once a minute so a broken portal does not flood logs. A script that calls `doTeleportThing` recursively for the same creature or item during a move stops after 64 nested teleports and returns failure for that call, while unrelated creatures, items, and chains of distinct portals continue normally.
- **VIP list preservation during player saves:** An older player snapshot kept to finish saving items no longer overwrites the current account VIP list when both snapshots are saved together.
- **Lua 5.1 table sequence parity:** Fixed `table.remove(t)` and `#t` after assigning `nil` to `t[#t+1]`, matching Lua 5.1 behavior.
- **OTClientv8 Cast and guild war notices:** OTClientv8 8.60 now displays Cast join, leave, and viewer rename notices and guild war score notices in red without a sender prefix.
- **NPC focus on pending logout:** An NPC now keeps its focus on a player whose logout is pending until the disappearance callback releases it.
- **Console logging and startup diagnostics:** Player login and logout lines now print to the console when `displayPlayersLogging` is enabled. Startup summaries count loaded mods (including disabled ones) separately from failed loads; item descriptions zero-pad `|TIME|`; client assertion headers use consistent zero-padded timestamps; unknown-byte logs emit a single timestamp and line ending; and raid, duplicate Lua ID, monster loot/spell, map cleanup, reload, rent, connection refusal, and Account Manager messages were refined.

### Upgrade notes

- **Status query default interval:** `statusTimeout` now defaults to 5 seconds per IP (`statusTimeout = 5000`) to avoid false offline reports on server lists polling once a minute; explicit values in `config.lua` still apply.
- **Docker Compose GC environment variables:** Docker Compose now forwards `GOGC` and `GOMEMLIMIT` only when set (`GOMEMLIMIT` takes precedence over `OTZ_GOMEMLIMIT`). When `OTZ_GOMEMLIMIT` is unset, the former `768MiB` Compose default no longer applies so automatic GC tuning can run; `.env.example` still sets `OTZ_GOMEMLIMIT=768MiB` (comment it out to use automatic tuning).
- **Text storage with MyISAM and direct SQL edits:** On MySQL and MariaDB, saves that reconcile text storage keys are refused if `player_storage` or `global_storage` uses MyISAM (numeric-key saves keep working, as startup reads which owners hold text rows). Before editing text storage tables directly in SQL, stop every OTZ instance writing to the database and restart them afterward. See [Migration](https://github.com/bitebait/otz/blob/main/docs/en/MIGRATION.md#database-settings).
- **Log files and console output parsers:** Console timestamps now use `HH:MM:SS`, while log files and chat channel logs use `DD/MM/YYYY HH:MM:SS` (item authorship dates are unchanged). Startup address and port lists use commas instead of tabs, the ready line reads `>> All systems ready, starting server...` (with no trailing space on the map descriptions header), and shutdown lines read `Preparing to shut down the server...` ending with `... done.` or `... failed.`. Update monitoring scripts that match the older wording, and rename or pass a path if an installation used an `outputLog` file literally named `false`.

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
