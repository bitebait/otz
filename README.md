# OTZ

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/otz-logo-dark.svg">
  <img src="docs/assets/otz-logo-light.svg" alt="OTZ Engine · Go" width="212">
</picture>

**English** · [Español](README.es.md) · [Português](README.pt-BR.md)

[Website & Docs](https://otzengine.dev) · [Releases](https://github.com/bitebait/otz/releases/latest) · [Changelog](https://otzengine.dev/en/changelog/) · [Compatibility](docs/en/COMPATIBILITY.md) · [Public Test Server](https://test.otzengine.dev) · [Discussions](https://github.com/bitebait/otz/discussions) · [Benchmarks](https://otzengine.dev/en/compare/)

**Run your TFS 0.4 server on a modern Go engine.** OTZ is a new OpenTibia 8.60 server engine written in Go, based on TFS 0.4. Bring your datapack, SQL database, and AAC website in a single standalone executable for Windows (with the OTZ icon), Linux, and macOS, with no C++ compiler, Boost, or autotools.

It implements the 8.60 protocol, TFS 0.4 Lua API, combat, spells, monsters, NPCs, houses and auctions, guilds and wars, trade, depot, mail, raids, and Cast, alongside tested integrations with MyAAC, Gesior2012, and Znote AAC.

## Quick start

You need an 8.60 client. To build from source, install Git and the Go version in [go.mod](go.mod).

### 1. Fresh local test (SQLite)

1. Download and extract the Windows, Linux, or macOS package from [GitHub Releases](https://github.com/bitebait/otz/releases/latest) (or build from the repository root with `.\build.bat` on Windows or `./build.sh` on Linux/macOS; see [Install](docs/en/INSTALL.md)).
2. Keep TCP `7171`/`7172` private at the firewall or start with `TFS_FORCE_LOOPBACK=1` ([Start with SQLite](docs/en/INSTALL.md#start-with-sqlite)). Run `.\otz.exe` (or double-click `otz.exe`) on Windows, or `./otz` on Linux/macOS, as a regular user. On an empty folder, OTZ creates `config.lua` from `config.lua.dist` and initializes `theforgottenserver.s3db` using the minimal starter world in [`data/`](data/README.md) (one town, a spawn area, and Account Manager for local testing).
3. Connect your 8.60 client to `127.0.0.1:7171`, log in with account `1` and password `1`, and use **Account Manager** to create your account and character.

### 2. Test on an existing TFS 0.4 server

1. Copy `data/`, `mods/`, `config.lua`, and your database into a test folder (never run `--init-sqlite` or import `schemas/*.sql` over an existing database).
2. Point `config.lua` at that database and run `.\otz.exe --check` (Windows PowerShell) or `./otz --check` (Linux/macOS) to inspect config keys, paths, SQL tables used by scripts, Lua syntax, and 8.60 text encoding without opening ports or changing files. On Linux, `./otz --check --fix-case` previews filename case fixes and asks before renaming each file.
3. Fix any reported errors, then start with `.\otz.exe` or `./otz` to verify login, saving, and restart.

For a local Docker Compose stack with MariaDB, run `bash deploy/docker-local.sh` from the repository root ([local setup](docs/en/OPERATIONS.md#try-docker-compose-locally) · [VPS guide](docs/en/OPERATIONS.md#docker-compose-vps)). Multi-arch release images (`linux/amd64`, `linux/arm64`) are published at `ghcr.io/bitebait/otz` ([choose the image](docs/en/OPERATIONS.md#choose-the-otz-image)). For MySQL or MariaDB with an external account website, [Install](docs/en/INSTALL.md#use-with-an-external-account-website-aac) covers the tested MyAAC + Gesior Shop System setup, alongside checked account flows for Gesior2012 and Znote AAC.

Tested your TFS 0.4 datapack with `--check`? Share a 3-line report (datapack revision, OS/database, and `--check` result) in [Discussion #1](https://github.com/bitebait/otz/discussions/1). Use **Watch -> Releases only** or **Star** to follow new releases.

<img src="docs/assets/otz-cli.png" alt="OTZ startup preview with SQLite" width="520">

## Datapack compatibility

OTZ uses TFS 0.4 `r3777` as its API and behavior reference, implementing `1,499` of `1,500` tracked items (`77` incoming and `139` outgoing 8.60 opcodes, `399` Lua API functions, `234` engine `config.lua` keys, and `31` SQL tables; only unused legacy `ProtocolHTTP` is absent). Tests covered `r3749`, `r3777`, `r3884`, and `r3973` on SQLite, `r3777` and `r3884` on MariaDB 11, and `r3884` on MySQL 8 (strict mode). For `r3749`, remove the upstream trailing comma from `data/lib/000-constant.lua` first.

Full OTX2 datapacks are not validated yet; test your scripts, database, and account website together before switching a live server. Selected TFS 0.3.7 and OTX2 options (such as AutoLoot and monster field rules) stay opt-in in `config.lua`. See [Compatibility](docs/en/COMPATIBILITY.md) for revision details and current limits.

## Key fixes over TFS 0.4

Alongside TFS 0.4 gameplay rules, OTZ fixes classic defects inherited from the reference server:

1. **Security:** closes Lua code injection, SQL escaping flaws, buffer overflows, and malformed packet or map reads.
2. **Items and economy:** trades, house sales, bank transfers, offline mail, and guild wars save atomically; coin removals and NPC purchases validate payment before delivery; items inside removed map containers are rescued to the house or depot on startup.
3. **Stability:** reloading vocations, `config.lua`, mods, or events stays safe, with guards against NPC or teleport loops and divide-by-zero crashes.
4. **Bans, houses, and GMs:** bans verify the persisted character record, house lists and beds recheck permissions when edited or used, invisible targets and ghost-mode GMs stay hidden, and Admin requires encryption and local access.
5. **Database, commands, and 8.60 accents:** writes complete MySQL batches, fixes 24-hour frag windows, `/attr`, `/reload mods`/`all`, creates `logs/talkactions/` automatically, and renders clean accents on official 8.60 clients (`clientEncoding = "latin1"`).

See the full summary table of [inherited TFS 0.4 fixes](docs/en/COMPATIBILITY.md#inherited-tfs-04-fixes).

## Why Go

- **Single binary, simple builds:** pure Go compiles into one static executable using only Go, with no Boost, autotools, or external build libraries. Prebuilt packages ship with `SHA256SUMS.txt` checksums and GitHub build attestations.
- **Memory safety and predictable concurrency:** an ordered single-writer game queue with panic recovery isolates gameplay and Lua state from network I/O, avoiding memory-corruption crashes while keeping packages modular to read and extend.
- **Built-in diagnostics and operations:** read-only `--check`, clean shutdown with full world save, opt-in loopback `/healthz` and Prometheus `/metrics`, slow-script and slow-tick logs, local-only Admin/Manager, optional `bcrypt` passwords, PROXY protocol v1/v2, per-IP connection and packet limits, Docker Compose, hardened `systemd`, and an online backup script.
- **Testable from a clean clone:** verify changes locally with `go test ./...`, Go's race detector (`-race`), `-tags=tfsassert`, and `81` native Go fuzz targets covering protocol parsers, map/item loaders, Lua, and persistence.

<details>
<summary>CLI, runtime, and compatibility details</summary>

- **Custom SQLite path and CLI flags:** copy `config.lua.dist` to `config.lua`, set `sqlFile`, and run `./otz --init-sqlite local.s3db` (`.\otz.exe --init-sqlite local.s3db`). Run `./otz --help` for all options: value flags accept `--flag VALUE` and `--flag=VALUE` (if a value contains `=`, use the separate form such as `--config profiles/a=b.lua`). Build scripts accept `VERSION` to embed a release version; colors, PID file, and `--check` hint languages are in [Operate](docs/en/OPERATIONS.md#command-line-options).
- **Runtime efficiency and automatic GC tuning:** OTZ streamlines tile movement, chunked viewport reads, indexed instant spells, right-sized Lua tables, and network read deadlines during bursts. When both `GOGC` and `GOMEMLIMIT` are unset, OTZ tunes garbage collection once after startup for large heaps.
- **Extra `r3884` item fields and console options:** `items.xml` reads `pickupable`, `text`, and `date` (items inherit type text and date when absent, and cleared text on editable items stays blank after saving and reloading). Cast spectator mode is enabled in `config.lua.dist` (`enableCast = true`), and `displayPlayersLogging = true` prints player login/logout lines to the console.
- **Admission logs and `/metrics` visibility:** failed RSA handshakes close the connection immediately with per-address warning throttling (at most once per minute). When `/metrics` is enabled, it exposes world save counts and durations by type/outcome plus write queue totals and oldest frame age (see [Operate](docs/en/OPERATIONS.md)).

</details>

## Documentation

- [Install](docs/en/INSTALL.md): release packages, building from source, MySQL/MariaDB, and external account website (AAC) example.
- [Migrate](docs/en/MIGRATION.md): testing an existing TFS 0.4 or OTX2 server, text storage keys, opt-in features, and AAC setup.
- [Operate](docs/en/OPERATIONS.md): Docker Compose, systemd, connection limits, optional item movement cooldown (`antiPushDelay`), logs, backups, monitoring, and the [daily global save](docs/en/OPERATIONS.md#daily-global-save).
- [Compatibility](docs/en/COMPATIBILITY.md): tested revisions, inherited TFS 0.4 fixes table, AACs, text encoding, and known limits.
- [Contribute](CONTRIBUTING.md): architecture, tests, local benchmarks, and pull requests. Report security issues privately via [SECURITY.md](SECURITY.md).

[All guides and languages](docs/README.md)

## Developing with AI agents

Coding agents can read [AGENTS.md](AGENTS.md) (also imported by [CLAUDE.md](CLAUDE.md)) together with [CONTRIBUTING.md](CONTRIBUTING.md) for the repository layout, clean-clone build and test commands, architecture invariants, and compatibility rules. Review all generated code and run the checks locally before opening a pull request.

## Credits and license

OTZ builds on the work of OpenTibia, The Forgotten Server 0.4 (`r3777`), Fir3element, and the OTX and TFS communities. See [NOTICE](NOTICE) for dependencies and full attributions.

Licensed under [GPL-3.0-or-later](LICENSE).

OTZ is an independent open-source project, not affiliated with or endorsed by CipSoft GmbH. *Tibia* is a registered trademark of CipSoft GmbH. This repository does not distribute the official client, sprites, artwork, or maps.
