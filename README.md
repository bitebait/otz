# OTZ

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/otz-logo-dark.svg">
  <img src="docs/assets/otz-logo-light.svg" alt="OTZ Engine · Go" width="212">
</picture>

**English** · [Español](README.es.md) · [Português](README.pt-BR.md)

OTZ is an OpenTibia 8.60 server engine written in Go for TFS 0.4 datapacks. It implements the 8.60 game protocol, TFS 0.4 Lua API, combat, spells, monsters, NPCs, houses and auctions, guilds and wars, trade, depot, mail, raids, and Cast in a single standalone executable. It requires no C++ build stack.
OTZ is under active development. It already runs tested TFS 0.4 datapacks and supports validated integrations with external account websites (AAC). Custom servers and edge cases may still surface issues. Community testing, bug reports, and contributions are welcome.

## Quick start

You need an 8.60 client. To build from source, install Git and the Go version in [go.mod](go.mod).

### 1. Fresh local test (SQLite)

1. Download and extract the Windows, Linux, or macOS package from [GitHub Releases](https://github.com/bitebait/otz/releases/latest) (check the release notes for configuration notes), or build from the repository root with `./build.sh` (Linux/macOS) or `.\build.bat` (Windows). Both scripts show build progress. The Windows executable includes the OTZ icon. Set `VERSION` to embed a release version (see [Install](docs/en/INSTALL.md)).
2. Block external access to the login and game ports before the first start. Run `./otz` (Linux/macOS) or `.\otz.exe` / double-click `otz.exe` (Windows) as a regular user to create `config.lua` from `config.lua.dist` and the default SQLite database (`theforgottenserver.s3db`) if missing.
3. Connect your 8.60 client to `127.0.0.1:7171`, log in with account `1` and password `1`, and use **Account Manager** to create your account and character.

To use another SQLite file name, copy `config.lua.dist` to `config.lua`, update `sqlFile`, and run `./otz --init-sqlite local.s3db` (`.\otz.exe --init-sqlite local.s3db`).

Run `./otz --help` for all options. Options with a value accept `--flag VALUE` and `--flag=VALUE`. If the value contains `=`, use the separate form (`--config profiles/a=b.lua`). Colors, the PID file, and `--check` hint languages are in [Operate](docs/en/OPERATIONS.md#command-line-options).

### 2. Test on an existing TFS 0.4 server

1. Always work on a copy of `data/`, `mods/`, `config.lua`, and your database. Do not import `schemas/*.sql` over an existing database or run `--init-sqlite` on that copy.
2. Point the copied `config.lua` at your copied database and run `./otz --check` (`.\otz.exe --check`). It checks config keys, paths, SQL tables used by scripts, Lua syntax, and text encoding, querying the database in read-only mode without opening server ports or modifying data.
3. Fix any reported errors and start the copy with `./otz` (`.\otz.exe`) to verify login, saving, and restart before switching a live server.

For a local Docker Compose test, run `bash deploy/docker-local.sh` from the repository root. See [local setup](docs/en/OPERATIONS.md#try-docker-compose-locally) or the [VPS deployment guide](docs/en/OPERATIONS.md#docker-compose-vps). Release images for `linux/amd64` and `linux/arm64` are published at `ghcr.io/bitebait/otz` ([choose the image](docs/en/OPERATIONS.md#choose-the-otz-image)). For external account websites on MySQL or MariaDB, the [install guide](docs/en/INSTALL.md#use-with-an-external-account-website-aac) walks through the MyAAC setup tested end to end with Gesior Shop System. Selected account flows and schemas were checked for Gesior2012 and Znote AAC.

## Datapack compatibility

OTZ uses TFS 0.4 `r3777` as its API and behavior reference, implementing `1,499` of `1,500` tracked items (including `77` incoming and `139` outgoing 8.60 opcodes, `399` Lua API functions, `234` engine `config.lua` keys, and `31` SQL tables; only unused legacy `ProtocolHTTP` is absent). Tests covered `r3749`, `r3777`, `r3884`, and `r3973` datapacks on SQLite, `r3777` and `r3884` on MariaDB 11, and `r3884` on MySQL 8 (strict mode). For `r3749`, remove the upstream trailing comma from `data/lib/000-constant.lua` in a copy of the datapack.

OTZ reads `pickupable`, `text`, and `date` from `r3884` item definitions. An item inherits its type's text and date when those fields are absent on the item, and text cleared on an editable item stays blank after saving and reloading.

Cast spectator mode is enabled in `config.lua.dist` (`enableCast = true`). When `displayPlayersLogging = true`, player login and logout lines are written to the server console. Additional TFS 0.3.7 and OTX2 features (such as AutoLoot and monster field rules) stay opt-in in `config.lua`. Details by revision, custom script notes, and current scope are in [Compatibility](docs/en/COMPATIBILITY.md).

## Key fixes over TFS 0.4

In addition to preserving TFS 0.4 gameplay rules, OTZ fixes long-standing defects inherited from the reference server:

1. **Security:** closes Lua code injection, SQL escaping flaws, buffer overflows, and malformed packet or map reads.
2. **Items and economy:** trades, house sales, bank transfers, offline mail, and guild wars save atomically; coin removals and NPC purchases validate payment before delivery; items inside removed map containers are rescued to the house or depot on startup.
3. **Stability:** reloading vocations, `config.lua`, mods, or events stays safe, with guards against NPC or teleport loops and divide-by-zero crashes.
4. **Bans, houses, and GMs:** bans verify the persisted character record, house lists and beds recheck permission when updated or used, invisible targets and ghost-mode GMs stay hidden, and Admin requires encryption and local-only access.
5. **Database, commands, and 8.60 accents:** writes complete MySQL batches, fixes 24-hour frag windows, `/attr`, `/reload mods`/`all`, creates `logs/talkactions/` automatically, and renders clean accents on official 8.60 clients (`clientEncoding = "latin1"`).

See the full summary table of [inherited TFS 0.4 fixes](docs/en/COMPATIBILITY.md#inherited-tfs-04-fixes).

## Why Go

- **Single binary, simple builds.** Pure Go (`CGO_ENABLED=0`) compiles into one static executable using only Go, with no Boost, autotools, or external build libraries. Prebuilt packages come with SHA-256 checksums and build attestations.
- **Memory safety and predictable concurrency:** an ordered single-writer game queue with panic recovery isolates gameplay and Lua state from network I/O, avoiding classic memory-corruption crashes and keeping packages modular to read and extend.
- **Runtime efficiency:** OTZ uses the stable Go runtime, with streamlined tile movement, chunked viewport reads, indexed instant spells, right-sized Lua tables, and fewer deadline updates during network bursts. If `GOGC` and `GOMEMLIMIT` are both unset, OTZ tunes garbage collection once after startup for large heaps.
- **Built to test and fuzz locally:** verify changes from a clean clone with `go test ./...`, `-race` concurrency checks, `-tags=tfsassert`, and `81` native Go fuzz targets covering protocol parsers, map/item loaders, Lua, and persistence.
- **Startup checks and full diagnostics:** on startup, OTZ checks the configuration and paths, opens the database, and can initialize the default SQLite database. Run `--check` for the full read-only diagnostics, including Lua syntax, SQL tables used by scripts, and 8.60 text encoding. It reports independent datapack errors with file names and line numbers or byte offsets when available.
  On an interactive Linux terminal, `--check --fix-case` previews datapack filename case changes and asks before applying each one.
- **Security and admission controls:** local-only Admin and Manager protocols, plus optional `bcrypt` passwords with automatic login upgrade, trusted PROXY protocol v1/v2, and per-IP/session connection and packet limits. A failed RSA handshake closes the connection, and repeat warnings for the same address are logged at most once a minute (see [Operate](docs/en/OPERATIONS.md)).
- **Day-to-day operation:** clean shutdown with full world save, `/healthz` and Prometheus `/metrics` (opt-in, on loopback by default in the production profile), slow-script and slow-tick logs, plus ready-to-use Docker Compose, hardened `systemd`, and an online backup script. World save counts and duration by save type and outcome, plus write queue gauges (frames and bytes summed over connections, age of the oldest frame, zeros when empty), are available in `/metrics`.

<img src="docs/assets/otz-cli.png" alt="OTZ startup preview with SQLite" width="520">

## Documentation

- [Install](docs/en/INSTALL.md): release packages, building from source, MySQL/MariaDB, and external account website (AAC) example.
- [Migrate](docs/en/MIGRATION.md): testing an existing TFS 0.4 or OTX2 server on a copy, text storage keys, opt-in features, and AAC setup.
- [Operate](docs/en/OPERATIONS.md): Docker Compose, systemd, connection limits, optional item movement cooldown (`antiPushDelay`), logs, backups, monitoring, loopback queue checks, and the [daily global save](docs/en/OPERATIONS.md#daily-global-save).
- [Compatibility](docs/en/COMPATIBILITY.md): tested revisions, inherited TFS 0.4 fixes table, AACs, text encoding, and known limits.
- [Contribute](CONTRIBUTING.md): architecture, tests, local benchmarks, and pull requests. Report security issues privately via [SECURITY.md](SECURITY.md).

[All guides and languages](docs/README.md)

## Developing with AI agents

Coding agents can read [AGENTS.md](AGENTS.md) (also imported by [CLAUDE.md](CLAUDE.md)) together with [CONTRIBUTING.md](CONTRIBUTING.md) for the repository layout, clean-clone build and test commands, architecture invariants, and compatibility rules.

Review all agent-generated code and run the verification commands locally before opening a pull request.

## Credits and license

OTZ builds on the work of OpenTibia, The Forgotten Server 0.4 (`r3777`), Fir3element, and the OTX and TFS communities. See [NOTICE](NOTICE) for dependencies and full attributions.

Licensed under [GPL-3.0-or-later](LICENSE).

OTZ is an independent open-source project, not affiliated with or endorsed by CipSoft GmbH. *Tibia* is a registered trademark of CipSoft GmbH. This repository does not distribute the official client, sprites, artwork, or maps.
