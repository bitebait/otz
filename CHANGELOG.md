# Changelog

## v0.2.0 — 2026-12-15

### Features and gameplay

- **Text storage keys:** Lua creature and global storage accept text keys alongside numeric keys on existing integer schemas via auxiliary tables. See [Migration](https://github.com/bitebait/otz/blob/main/docs/en/MIGRATION.md#database-settings).
- **Optional anti-push delay:** Set `antiPushDelay` (milliseconds, off by default, reloadable with `/reload config`) to rate-limit item moves between ground tiles or between an inventory slot and the tile below.
- **TFS 0.4 `r3884` datapack compatibility:** `items.xml` reads `pickupable`, `text`, and `date` (inheriting type text/date when absent and keeping cleared text blank across saves). Lua supports the optional `r3884` skill, max health, max mana, and soul arguments while keeping `r3777` defaults.
- **Recursive `dodirectory`:** Lua `dodirectory` loads relative to the configured data directory with an optional recursive flag, rejecting symlinks and Windows junctions inside it.

### Performance and runtime

- **Automatic GC tuning:** When neither `GOGC` nor `GOMEMLIMIT` is set, OTZ lowers `GOGC` once after startup (floor `60`) if the live heap exceeds `768 MiB`, without setting a hard memory cap.
- **Selective house saves:** After the first full world save, subsequent saves skip houses whose ownership, access lists, and items did not change.
- **Lighter daily global saves and full reloads:** Daily global saves prepare monster XML off the game queue while the current catalog stays live; full reloads parse each monster XML file once.
- **Faster online private chat:** Private messages to an online player resolve the active session directly without waiting on the database or a world save.
- **Bounded item decay passes:** Item decay runs in batches of up to `4,096` items per pass so other game tasks stay responsive during heavy fights.
- **Short-lived status XML cache:** Unchanged status XML replies reuse a sub-second cache while keeping per-IP rate limiting active.
- **Lower Lua table overhead:** Reduced allocations when building Lua tables for positions and outfits.

### Security

- **Bounded connection and Account Manager tracking:** Connection-rate and `accountManagerMaxAccountsPerIP` tables cap tracked addresses at `65,536`, refusing untracked overflow without evicting active blocks and throttling repeat warnings to once per minute.
- **Extended opcode limits:** Extended opcodes (`0x32`) above `8,192` bytes or `32/s` (burst `64`) are dropped before the game queue; malformed headers or lengths still close the session.
- **MySQL and MariaDB session hardening:** Lua `db.query`/`db.storeQuery` calls that alter session state (`SET`, `USE`, `PREPARE`/`EXECUTE`, `CALL`, transactions) no longer return their connection to the pool; startup `OPTIMIZE TABLE` escapes table names.
- **Login RSA failure throttling:** Failed login RSA handshakes close the connection immediately and throttle repeated warnings per address to once per minute.

### Operations, CLI, and deployment

- **Official GHCR container images and cross-OS local Docker Compose:** Releases publish attested `linux/amd64` and `linux/arm64` images at `ghcr.io/bitebait/otz`. Copy `.env.example` to `.env`, set `OTZ_DB_PASSWORD` (and optionally `OTZ_IMAGE`), and run `docker compose -f docker-compose.local.yml up -d --build` on Linux, macOS, or Windows for a loopback stack with persistent MariaDB data. See [Operations](https://github.com/bitebait/otz/blob/main/docs/en/OPERATIONS.md#try-docker-compose-locally).
- **Linux admission control socket:** Opt-in `--admission-control-socket=/absolute/path` exposes a `0700` local Unix socket to drain new logins before maintenance (Linux only, off by default). See [Operations](https://github.com/bitebait/otz/blob/main/docs/en/OPERATIONS.md#connection-limits-and-admission).
- **Clearer `--check` diagnostics and `--fix-case`:** `--check` reports independent item, map, and `<npc>` script issues with file and line numbers, continues with `items.otb` on a warning if `items.xml` is missing, and offers interactive filename case fixes on Linux via `--check --fix-case`.
- **CLI usability and terminal color:** Value flags accept both `--flag VALUE` and `--flag=VALUE`, `--help` groups options by task, and color output is limited to interactive terminals (`--no-color`, `NO_COLOR`, `CI`, `TERM=dumb`). `build.sh` and `build.bat` accept `VERSION`.
- **Expanded Prometheus `/metrics`:** Opt-in `/metrics` adds world save counts and phase durations, write-queue depth/bytes/age (`tfs_conn_write_queue_*`), admission refusals (`tfs_admission_refused_total`), runtime/GC scan stats (`tfs_go_*`), and sub-millisecond dispatcher task buckets.
- **Actionable Lua diagnostics and config controls:** Missing Lua API logs report file, line, API, and callback with 60-second suppression summaries. `managerPort = 0` disables Manager cleanly, startup logs `bcrypt` when selected, and `runFile`/`outputLog` accept `""`, `"0"`, `"false"`, or `"no"` (`--runfile=0`, `--log=0`).

### Fixes

- **Teleport loop guard:** Stops circular portal chains (including mixed floor-change loops) and logs `[Warning - Teleport]` with the portal position at most once per minute; recursive `doTeleportThing` calls cap at `64` nested hops per entity without blocking valid portal chains.
- **VIP list preservation during saves:** Older player save snapshots no longer overwrite the current account VIP list when saved alongside newer snapshots.
- **Lua table sequence parity:** Fixed `table.remove(t)` and `#t` after assigning `nil` to `t[#t+1]`.
- **OTClientv8 Cast and guild war notices:** Cast viewer notices and guild war score updates now display cleanly in red without a sender prefix.
- **NPC focus on pending logout:** NPCs keep focus on a player with a pending logout until the removal callback clears it.
- **Console logging and startup summaries:** `displayPlayersLogging` prints player login/logout lines to the console; startup mod counts separate loaded from failed mods, and log timestamps, raid, reload, rent, and Account Manager messages were cleaned up.

### Upgrade notes

- **Upgrading guide:** Step-by-step upgrade and rollback instructions are available at [Upgrading OTZ](https://otzengine.dev/en/docs/upgrading/).
- **Status query default interval:** `statusTimeout` now defaults to `5000` (5 seconds per IP) so server lists polling every minute stop reporting false offline alerts; explicit values in `config.lua` still apply.
- **Docker Compose GC variables:** Compose forwards `GOGC` and `GOMEMLIMIT` only when set (`GOMEMLIMIT` overrides `OTZ_GOMEMLIMIT`). Comment out `OTZ_GOMEMLIMIT=768MiB` in `.env` to use automatic GC tuning.
- **Text storage with MyISAM and direct SQL edits:** On MySQL and MariaDB, text-key saves require InnoDB on `player_storage` and `global_storage` (numeric-key saves keep working). Stop all OTZ instances before editing `otz_*_storage_text` directly in SQL, then restart. See [Migration](https://github.com/bitebait/otz/blob/main/docs/en/MIGRATION.md#database-settings).
- **Log timestamps and console parser updates:** Console lines now use `[HH:MM:SS]` while log files use `[DD/MM/YYYY HH:MM:SS]`; startup ready reads `>> All systems ready, starting server...` and shutdown reads `Preparing to shut down the server... done.` / `failed.`. Update log parsers if needed, and rename any `outputLog` file literally named `false`.

## v0.1.0 — 2026-12-08

Initial public release of **OTZ**, an OpenTibia 8.60 server engine written in pure Go (`CGO_ENABLED=0`) for TFS 0.4 datapacks (using `r3777` as the API and behavior reference). OTZ runs tested TFS 0.4 datapacks, and integration with external account websites (AAC) has been validated. Test on a copy before migrating a live server; community testing, reports, and contributions are welcome.

- Download packages from [GitHub Releases](https://github.com/bitebait/otz/releases/tag/v0.1.0).
- [Report issues on GitHub](https://github.com/bitebait/otz/issues) with the OTZ version, OS, datapack revision, database engine/version, and steps to reproduce. For security reports, follow [SECURITY.md](SECURITY.md).

### Highlights

- **Pure Go 8.60 engine with tracked TFS 0.4 coverage:** implements the 8.60 protocol, TFS 0.4 Lua API, combat, spells, monsters, NPCs, houses and auctions, guilds and wars, parties, trade, depot, mail, raids, and Cast in one static executable without a C++ build toolchain (`1,499` of `1,500` tracked `r3777` items implemented across `77` incoming and `139` outgoing opcodes, `54` Admin and Manager protocol messages and commands, `399` Lua API functions, `234` engine `config.lua` keys, and `31` SQL tables; only legacy `ProtocolHTTP` is absent). See [Compatibility](docs/en/COMPATIBILITY.md) and the [technical compatibility matrix](https://github.com/bitebait/otz/blob/main/scripts/compat/MATRIX.md).
- **Tested datapacks and external account websites:** Tested `r3749`, `r3777`, `r3884`, and `r3973` datapacks on SQLite, `r3777` and `r3884` on MariaDB 11, and `r3884` on MySQL 8 (strict mode). Before loading `r3749`, remove the upstream trailing comma from `data/lib/000-constant.lua` in a copy of the datapack. MyAAC with Gesior Shop System was tested end to end. Selected flows and schemas were checked for Gesior2012 and Znote AAC.
- **Transactional persistence and crash resilience:** commits trades, house sales, bank transfers, offline mail, and guild wars in atomic SQL transactions; rescues movable items from removed fixed house containers on startup (or quarantines corrupted records without deleting rows); runs mutable game state and Lua VMs on an ordered single-writer queue with panic recovery; and saves players, houses, and the world on clean shutdown (`SIGTERM`/`Ctrl+C`).
- **Security and stability safeguards:** treats player input as text, never as Lua code; uses parameterized SQL for engine writes, with safe escaping; checks packet and map lengths strictly; saves trades, houses, bank transfers, mail, and guild wars atomically, so items and gold cannot be duplicated; keeps reloads safe with loop and value guards; keeps invisible targets and ghost-mode GMs hidden; validates `/attr` and `/reload`; keeps Admin and Manager local-only, and adds opt-in `bcrypt` passwords with login upgrades (`bcryptUpgradeOnLogin`), trusted PROXY protocol v1/v2 (`proxyProtocol`, `proxyTrustedCIDRs`), per-IP/packet admission limits (`maxConnectionsPerIP`, `maxPacketsPerSecond`), and Account Manager registration quotas (`accountManagerMaxAccountsPerIP`). See [Built-in stability and safeguards](docs/en/COMPATIBILITY.md#built-in-stability-and-safeguards).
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
