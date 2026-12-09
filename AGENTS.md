# AGENTS.md

Guidance for coding agents and contributors working in the **OTZ** repository. Read this alongside [CONTRIBUTING.md](CONTRIBUTING.md); the same engineering, testing, and compatibility standards apply to all changes.

## Project overview

OTZ is an independent OpenTibia 8.60 server engine written in pure Go (`CGO_ENABLED=0`, GPL-3.0-or-later) for TFS 0.4 datapacks (using `r3777` as the API and behavior reference). Server output (`--version`, `/software`, status XML) identifies the server as **OTZ** using SemVer (`internal/enums`, `SoftwareVersion` without a `v` prefix; `dev` in local builds).

## Repository layout

- `cmd/otz` — server entry point.
- `internal/boot` — startup, config preflight, `--check`, `--init-sqlite`, and graceful shutdown.
- `internal/config`, `internal/datapack`, `internal/items`, `internal/otb`, `internal/otbm` — config and game data loaders.
- `internal/server`, `internal/netmsg`, `internal/proto*` (`protologin`, `protogame`, `protostatus`, `protoadmin`, `protomanager`) — connections and 8.60 / admin wire protocols.
- `internal/dispatch` — ordered game event queue.
- `internal/world`, `internal/position`, `internal/enums` — game world, creatures, combat, items, houses, guilds, raids, and Cast.
- `internal/script`, `internal/luavm` — Lua script loading and TFS 0.4 Lua API bindings (backed by patched `third_party/gopher-lua`).
- `internal/db`, `internal/persist` — SQLite, MariaDB 11, and MySQL 8 Strict access and atomic multi-entity transactions.
- `internal/textlog`, `internal/testclient` — server logging and in-process 8.60 test client.
- `internal/tools` — focused shared primitives only (game name normalization, password hashing, Latin-1 encoding, and `PowGlibc`); do not use it as a generic helper drawer.
- `docker-compose.yml`, `.env.example`, `deploy/` — root Docker Compose stack (`otz` + `mariadb`), production config profile (`deploy/config.production.lua`), container config (`deploy/docker-config.lua`), systemd unit (`deploy/otz.service`), backup script, and Grafana dashboard.
- `data/`, `mods/`, `schemas/` — starter datapack, sample mods, and SQL schemas.
- `docs/{en,es,pt-BR}/` — user guides (`INSTALL`, `MIGRATION`, `OPERATIONS`, `COMPATIBILITY`).
- `scripts/compat/` — compatibility registry (`motivos.tsv` and generated `MATRIX.md`).
- `tools/` — standalone helpers (`community-check.sh`, `otz-loadgen`).

## Essential commands (clean clone)

Install the Go version in `go.mod`. Use Bash for `./build.sh` and Make for `make` commands.

```sh
# Build ./otz (or .\build.bat on Windows for .\otz.exe)
./build.sh
make build

# Format and static checks (staticcheck is optional; make lint skips it if absent)
gofmt -s -l cmd internal scripts tools
go vet ./...
staticcheck ./cmd/... ./internal/...

# Package tests (run changed packages and their reverse importers in both modes)
go test -count=1 ./internal/<pkg>
go test -tags=tfsassert -count=1 ./internal/<pkg>

# Race tests require CGO and a C compiler. CI enables CGO for these tests.
go test -race -count=20 ./internal/<pkg>

# Full Makefile check (lint, unit/package tests, and boot suite)
make check

# Read-only preflight / Lua syntax check on a fresh clone (remove disposable files before committing)
cp config.lua.dist config.lua
./otz --init-sqlite
./otz --check --config config.lua

# Verification requires Bash, Git, Make, Go, GNU timeout, and a C compiler for race tests.
# Go tests use GOMAXPROCS=2 and -p 2 to limit concurrency.
# It cross-builds five targets, runs tests in LF and core.autocrlf=true checkouts, and runs a smoke check.
bash tools/community-check.sh HEAD
```

## Architecture and code invariants

- **Single writer for world state and Lua VMs:** network goroutines only enqueue work via `Queue.Post`. Mutate gameplay state in `internal/world` and access each `*lua.LState` only on its owning goroutine (`Queue.OnQueue`), with one owner per Lua VM.
- **Ordered queue clock:** gameplay timing, cooldowns, and decay use the ordered queue clock (`MinTicks = 50 ms`), not raw `time.Now()`.
- **Goroutines and shutdown:** every goroutine needs a clear owner, cancellation context, and clean shutdown path. Avoid new mutable package-level globals.
- **Determinism:** wire encoding and database serialization must never depend on Go `map` iteration order; sort keys explicitly whenever output order matters.
- **Persistence safety:** commit database transactions before confirming state changes to clients. Keep multi-entity economy, trade, house, bank, mail, and guild operations atomic.
- **Protocol and errors:** return domain errors as game cancellations / `ReturnValue` messages; close a session only on protocol or validation failure. Wrap returned errors with `%w` and avoid panics on server paths.
- **No external build stacks or bundled websites:** keep `CGO_ENABLED=0` pure Go. Do not add C toolchains, PHP stacks, or website/AAC containers to the repository. Justify new Go dependencies, verify GPL-3.0-or-later compatibility, and document them in [NOTICE](NOTICE).
- **`third_party/gopher-lua`:** separate Go module with minimal Lua 5.1 patches (`third_party/gopher-lua/PATCHES.md`). Avoid touching it unless fixing Lua 5.1 compatibility; if modified, run `go test ./...` inside `third_party/gopher-lua` and update `PATCHES.md`.

## Compatibility and community standard

- Preserve legitimate TFS 0.4 gameplay rules, formulas, protocol 8.60 bytes, `config.lua` keys, SQL schemas, and Lua API signatures, along with exact numeric units, widths, signedness, and overflow behavior. Most config durations use milliseconds. `sqlKeepAlive`, `mysqlReadTimeout`, and `mysqlWriteTimeout` use seconds.
- Never preserve crashes, security flaws, item dupes, memory/goroutine leaks, or broken accidental compiler bugs. Fix the underlying mechanism rather than adding item- or monster-specific hacks.
- Record intentional behavior differences (including inherited bug fixes) in `scripts/compat/motivos.tsv`, regenerate `scripts/compat/MATRIX.md` with `go run ./scripts/compat` (when an optional `reference/3777` checkout is available), verify with `make compat`, and add an operator-visible note to [CHANGELOG.md](CHANGELOG.md).

## Tests and portability

- Place tests in `<file>_test.go` next to the code, named after the behavior under test, using table-driven subtests (`t.Run`) where cases share structure.
- Keep tests deterministic and portable across Linux, Windows, macOS, timezones, path separators, and CRLF checkouts: use `t.TempDir()`, `t.Cleanup`, and injected clocks/channels rather than `time.Sleep` or fixed local paths. Put long or heavy tests behind `//go:build stress`.
- Add a regression test for every bug fix and verify neighboring cases of the same mechanism. Never delete or weaken an existing test without explicit justification and maintained coverage.
- Tests that require an optional external reference checkout or a live MySQL/MariaDB server (`TFS3777_MYSQL_TEST`, using a disposable loopback DB) must skip cleanly when absent so a fresh clone always passes `go test ./...`.

## Documentation, PRs, and issues

- **Code and comments:** write identifiers, comments, logs, errors, and commit subjects (imperative, one purpose per commit) in clear English. Explain *why* a decision or invariant matters; do not mirror C++ filenames or macros in Go comments.
- **Docs in sync:** when behavior, flags, config keys, or commands change, update `README.md`, `README.es.md`, and `README.pt-BR.md` (target `<= 120` lines, no fixed OTZ version, no `MATRIX.md` link) and the affected guides in `docs/{en,es,pt-BR}/{INSTALL,MIGRATION,OPERATIONS,COMPATIBILITY}.md` (`<= 250` lines each, natural native wording, no fixed OTZ version, no `C++` comparisons inside `docs/`). Declare only tested configurations; mark untested targets explicitly.
- **Pull requests and issues:** follow [the pull request template](https://github.com/bitebait/otz/blob/main/.github/PULL_REQUEST_TEMPLATE.md) and include the exact verification commands and outputs you ran (never fabricate or omit failing results). Open an issue before large changes. Report security issues privately via [SECURITY.md](SECURITY.md).
- **Secrets and repository hygiene:** never commit credentials, `.env` files, real IPs, personal paths, binaries, `.s3db`/database dumps, logs, or proprietary client assets (`.spr`/`.dat`/maps). The only binary exceptions are the Windows icon resources `cmd/otz/rsrc_windows_amd64.syso` and `cmd/otz/rsrc_windows_arm64.syso`, regenerated with `make icon`. Use fictitious placeholders in examples and run server tests only on loopback with disposable data.
