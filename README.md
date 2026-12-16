# OTZ

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/otz-logo-dark.svg">
  <img src="docs/assets/otz-logo-light.svg" alt="OTZ Engine · Go" width="212">
</picture>

**English** · [Español](README.es.md) · [Português](README.pt-BR.md)

[Website & Docs](https://otzengine.dev/en/) · [Releases](https://github.com/bitebait/otz/releases/latest) · [Changelog](https://otzengine.dev/en/changelog/) · [Upgrading](docs/en/UPGRADING.md) · [config.lua](docs/en/CONFIG.md) · [Compatibility](docs/en/COMPATIBILITY.md) · [Benchmarks](https://otzengine.dev/en/compare/) · [Public Test Server (Brazil)](https://test.otzengine.dev) · [Discussions](https://github.com/bitebait/otz/discussions)

OTZ is an open-source OpenTibia 8.60 server engine written in Go, based on TFS 0.4. Run your datapack, SQL database, and AAC website in a single standalone executable (Windows with the OTZ icon, Linux, macOS, Docker) or compile straight from source with `go build ./cmd/otz` (no CMake, Boost, or autotools).

It implements the 8.60 protocol, TFS 0.4 Lua API, combat, spells, monsters, NPCs, houses and auctions, guilds and wars, trade, depot, mail, raids, and Cast, alongside tested integrations with MyAAC, Gesior2012, and Znote AAC.

## Quick start

You need an 8.60 client. To build from source, install Git and the Go version in [go.mod](go.mod).

### 1. Fresh local test (SQLite)

1. Download and extract the Windows, Linux, or macOS package from [GitHub Releases](https://github.com/bitebait/otz/releases/latest) (or build from the repository root with `go build ./cmd/otz`, `.\build.bat`, or `./build.sh`; see [Install](docs/en/INSTALL.md)).
2. Inside the extracted package folder, run `.\otz.exe` (or double-click `otz.exe`) on Windows, or `./otz` on Linux/macOS, as a regular user. OTZ creates `config.lua` from `config.lua.dist` and initializes `theforgottenserver.s3db` from `schemas/sqlite.sql` with the starter world in [`data/`](data/README.md). Keep TCP `7171`/`7172` private at your firewall during local tests, or start with `TFS_FORCE_LOOPBACK=1` ([Start with SQLite](docs/en/INSTALL.md#start-with-sqlite)).
3. Connect your 8.60 client to `127.0.0.1:7171`, log in with account `1` and password `1`, and use **Account Manager** to create your account and character.

### 2. Test on an existing TFS 0.4 server

1. Copy `data/`, `mods/`, `config.lua`, and your database into a test folder (never run `--init-sqlite` or import `schemas/*.sql` over an existing database).
2. Point `config.lua` at that database and run `.\otz.exe --check` (PowerShell) or `./otz --check` (Linux/macOS) to inspect config keys, paths, SQL tables used by scripts, Lua syntax, and 8.60 text encoding without opening ports or changing files. On Linux, `./otz --check --fix-case` previews filename case fixes and asks before renaming each file.
3. Fix any reported errors, then start with `.\otz.exe` or `./otz` to verify login, saving, and restart.

For a local Docker Compose stack with MariaDB on Linux, macOS, or Windows, copy `.env.example` to `.env` (`chmod 600 .env` on Linux/macOS), set `OTZ_DB_PASSWORD`, and run `docker compose -f docker-compose.local.yml up -d --build` from the repository root ([local setup](docs/en/OPERATIONS.md#try-docker-compose-locally) · [VPS guide](docs/en/OPERATIONS.md#docker-compose-vps)). Multi-arch images (`linux/amd64`, `linux/arm64`) are published at `ghcr.io/bitebait/otz` ([choose the image](docs/en/OPERATIONS.md#choose-the-otz-image)). For MySQL or MariaDB with an external account website, [Install](docs/en/INSTALL.md#use-with-an-external-account-website-aac) covers MyAAC + Gesior Shop System, alongside checked flows for Gesior2012 and Znote AAC.

Tested your TFS 0.4 datapack with `--check`? Share a 3-line report (datapack revision, OS/database, and `--check` result) in [Discussion #1](https://github.com/bitebait/otz/discussions/1). If you run a server on OTZ, you can also list it for free at [otzengine.dev/en/servers/submit/](https://otzengine.dev/en/servers/submit/) purely to help development with real-world tests and feedback.

<img src="docs/assets/otz-cli.png" alt="OTZ startup preview with SQLite" width="520">

## Datapack compatibility

OTZ uses TFS 0.4 `r3777` as its API and behavior reference. End-to-end tests covered `r3749`, `r3777`, `r3884`, and `r3973` on SQLite, `r3777` and `r3884` on MariaDB, and `r3884` on MySQL (strict mode), plus MyAAC, Gesior2012, and Znote AAC workflows. For `r3749`, remove the upstream trailing comma from `data/lib/000-constant.lua` first (`--check` points to the exact line).

Full OTX2 datapacks are not validated yet; test your scripts, database, and account website together on a copy before switching a live server. Selected TFS 0.3.7 and OTX2 options (such as AutoLoot and monster field rules) stay opt-in in `config.lua`. See [Compatibility](docs/en/COMPATIBILITY.md) or the [online compatibility guide](https://otzengine.dev/en/docs/compatibility/) for details and limits.

## Key fixes over TFS 0.4

Alongside TFS 0.4 gameplay rules, OTZ fixes classic defects inherited from the reference server:

1. **Security:** closes Lua code injection, SQL escaping flaws, buffer overflows, and malformed packet or map reads.
2. **Items and economy:** trades, house sales, bank transfers, offline mail, and guild wars save atomically; coin removals and NPC purchases validate payment before delivery; items inside removed map containers are rescued to the house or depot on startup.
3. **Stability:** reloading vocations, `config.lua`, mods, or events stays safe, with guards against NPC or teleport loops and divide-by-zero crashes.
4. **Bans, houses, and GMs:** bans verify the persisted character record, house lists and beds recheck permissions when edited or used, invisible targets and ghost-mode GMs stay hidden, and Admin requires encryption and local access.
5. **Database, commands, and 8.60 accents:** writes complete MySQL batches, fixes 24-hour frag windows, `/attr`, `/reload mods`/`all`, creates `logs/talkactions/` automatically, and renders clean accents on official 8.60 clients (`clientEncoding = "latin1"`).

See the full summary table of [inherited TFS 0.4 fixes](docs/en/COMPATIBILITY.md#inherited-tfs-04-fixes).

## Why Go

- **Single binary, simple builds:** compiles into one static executable with `go build ./cmd/otz` (no CMake, Boost, or autotools). Release packages ship with `SHA256SUMS.txt` checksums and GitHub build attestations.
- **Memory safety and predictable concurrency:** an ordered single-writer game queue with panic recovery isolates gameplay and Lua state from network I/O, avoiding memory-corruption crashes while keeping packages modular.
- **Built-in diagnostics and operations:** read-only `--check`, clean shutdown with full world save, opt-in loopback `/healthz` and Prometheus `/metrics`, slow-script and slow-tick logs, local-only Admin/Manager, optional `bcrypt` passwords, PROXY protocol v1/v2, per-IP limits, Docker Compose, hardened `systemd`, and an online backup script.
- **Testable from a clean clone:** verify changes locally with `go test ./...`, `-race`, `-tags=tfsassert`, and `81` native Go fuzz targets covering protocol parsers, map/item loaders, Lua, and persistence.

<details>
<summary>CLI, runtime, and compatibility details</summary>

- **Custom SQLite path and CLI flags:** copy `config.lua.dist` to `config.lua`, set `sqlFile`, and run `./otz --init-sqlite local.s3db` (`.\otz.exe --init-sqlite local.s3db`). Value flags accept `--flag VALUE` and `--flag=VALUE` (use the separate form when a value contains `=`). See `./otz --help` and [Operate](docs/en/OPERATIONS.md#command-line-options).
- **Runtime efficiency and automatic GC:** selective house saves, background monster reload preparation during daily global save, bounded item decay passes, and one-time automatic GC tuning on large heaps when `GOGC` and `GOMEMLIMIT` are unset.
- **Extra `r3884` fields, Cast, and `/metrics`:** `items.xml` reads `pickupable`, `text`, and `date`; `config.lua.dist` enables Cast (`enableCast = true`) and `displayPlayersLogging = true`; opt-in `/metrics` exposes save durations, write-queue depth/age, admission refusals, and runtime stats (see [Operate](docs/en/OPERATIONS.md)).

</details>

## Documentation

- [Install](docs/en/INSTALL.md): release packages, `go build ./cmd/otz`, MySQL/MariaDB, and external AAC example.
- [Migrate](docs/en/MIGRATION.md): testing a TFS 0.4 or OTX2 copy, text storage keys, opt-in features, and AAC setup.
- [Operate](docs/en/OPERATIONS.md): Docker Compose, systemd, connection limits, `antiPushDelay`, logs, backups, monitoring, and the [daily global save](docs/en/OPERATIONS.md#daily-global-save).
- [Compatibility](docs/en/COMPATIBILITY.md): tested revisions, inherited TFS 0.4 fixes, AACs, text encoding, and known limits.
- [Upgrading](docs/en/UPGRADING.md) and [`config.lua` reference (318 keys)](docs/en/CONFIG.md): release upgrades, rollback steps, and every configuration key.
- [Contribute](CONTRIBUTING.md): architecture, tests, local benchmarks, and pull requests. Security issues: [SECURITY.md](SECURITY.md).

[All guides and languages](docs/README.md)

## Developing with AI agents

Coding agents can read [AGENTS.md](AGENTS.md) (also imported by [CLAUDE.md](CLAUDE.md)) together with [CONTRIBUTING.md](CONTRIBUTING.md) for the repository layout, clean-clone build and test commands, architecture invariants, and compatibility rules. Review all generated code and run the checks locally before opening a pull request.

## Project status

OTZ is under active development with AI assistance, backed by automated tests (including `-race`) and real runs with TFS 0.4 datapacks and AAC sites. I am constantly reviewing the engine and server behavior, tracking down bugs, and preparing fixes for upcoming releases; since this is a one-person project, updates can sometimes take a bit longer, but I am doing my best to maintain and improve it.

## Credits and license

OTZ builds on OpenTibia, TFS 0.4 r3777 (Fir3element), and the OTX/TFS communities. See [NOTICE](NOTICE) for dependencies and full attributions.

Licensed under [GPL-3.0-or-later](LICENSE).

OTZ is an independent open-source project, not affiliated with or endorsed by CipSoft GmbH. *Tibia* is a registered trademark of CipSoft GmbH. This repository does not distribute the official client, sprites, artwork, or maps.
