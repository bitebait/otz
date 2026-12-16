# AGENTS.md

Guidance for coding agents and contributors working in the **OTZ** repository. Read this alongside [CONTRIBUTING.md](CONTRIBUTING.md); the same engineering, testing, and compatibility standards apply to all changes.

## Project overview

OTZ is an independent OpenTibia 8.60 server engine written in pure Go (`CGO_ENABLED=0`, GPL-3.0-or-later) for TFS 0.4 datapacks (using `r3777` as the API and behavior reference). Server output (`--version`, `/software`, status XML) identifies the server as **OTZ** using SemVer (`internal/enums`, `SoftwareVersion` without a `v` prefix; `dev` in local builds).

## Repository layout

The starter datapack, sample mods, and SQL schemas live in `data/`, `mods/`, and `schemas/`. The root Compose stack runs only OTZ and MariaDB. Deployment examples live in `deploy/`, the compatibility registry in `scripts/compat/`, and standalone tools in `tools/`.

## Essential commands (clean clone)

Install the Go version in `go.mod`. Use Bash for `./build.sh` and Make for `make` commands.

```sh
# Build ./otz (or .\build.bat on Windows for .\otz.exe)
./build.sh
make build

# Format and static checks (staticcheck is optional; make lint skips it if absent)
gofmt -s -l cmd internal scripts tools
go vet ./...
go run ./tools/archlint
staticcheck ./...

# Package tests (run changed packages and their reverse importers in both modes)
go test -count=1 ./internal/<pkg>
go test -tags=tfsassert -count=1 ./internal/<pkg>

# Race tests require CGO and a C compiler. CI enables CGO for these tests.
go test -race -count=20 ./internal/<pkg>

# Local Compose stack (Linux/macOS/Windows, with OTZ_DB_PASSWORD in .env) and Linux Docker smoke
docker compose -f docker-compose.local.yml up -d --build
bash deploy/docker-smoke.sh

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

Follow [Architecture](CONTRIBUTING.md#architecture) and [Code](CONTRIBUTING.md#code).

- Network goroutines post gameplay work via `Queue.Post`. Access each `*lua.LState` on its owning goroutine (`Queue.OnQueue`). Use the ordered queue clock (`MinTicks = 50 ms`) for gameplay timing, cooldowns, and decay.
- Sort map keys explicitly whenever order matters to wire encoding or database serialization. Keep multi-entity writes atomic and commit before confirming changes to clients.
- Return domain errors as game cancellations or `ReturnValue` messages. Close sessions only on protocol or validation failure.
- Keep the server build pure Go (`CGO_ENABLED=0`). Ship the engine without external build stacks or bundled account websites.
- Keep `third_party/gopher-lua` a separate Go module. Changes may fix compatibility or deliver measured improvements that preserve Lua 5.1 behavior. Run `go test ./...` in that module and update [PATCHES.md](third_party/gopher-lua/PATCHES.md) with each change.

## Compatibility and community standard

Follow [Compatibility](CONTRIBUTING.md#compatibility). Preserve legitimate gameplay, including formulas and exact numeric units, widths, signedness, and overflow behavior. Most config durations use milliseconds. `sqlKeepAlive`, `mysqlReadTimeout`, and `mysqlWriteTimeout` use seconds.

Never preserve crashes, security flaws, item dupes, memory/goroutine leaks, or broken accidental compiler bugs. Fix the underlying mechanism rather than adding item- or monster-specific hacks. Add an operator-visible note to [CHANGELOG.md](CHANGELOG.md) for intentional behavior differences.

## Tests and portability

Follow [Tests](CONTRIBUTING.md#tests). Keep tests portable across Linux, Windows, macOS, time zones, path separators, and CRLF checkouts. Put long or heavy tests behind `//go:build stress`. Never delete or weaken an existing test without explicit justification and maintained coverage.

Tests that require a live MySQL or MariaDB server (`TFS3777_MYSQL_TEST`) use a disposable loopback database and skip cleanly when it is unavailable.

## Documentation, PRs, and issues

- Follow [Comments, messages, and commits](CONTRIBUTING.md#comments-messages-and-commits) and [Documentation](CONTRIBUTING.md#documentation). Write identifiers in clear English and keep C++ file names and macros out of Go comments.
- Keep READMEs at a target of 120 lines, with no fixed OTZ version or link to `MATRIX.md`. Keep the four core guides per language in `docs/{en,es,pt-BR}/` (`INSTALL`, `MIGRATION`, `OPERATIONS`, `COMPATIBILITY`) up to 250 lines each, alongside `CONFIG.md` and `UPGRADING.md` synced across all three languages, with natural wording, no fixed OTZ version, and no C++ comparisons.
- Use the [pull request template](https://github.com/bitebait/otz/blob/main/.github/PULL_REQUEST_TEMPLATE.md) and include the exact verification commands and results, including failures. Open an issue before large changes. Report vulnerabilities privately via [SECURITY.md](SECURITY.md).
- Follow [Secrets and local testing](CONTRIBUTING.md#secrets-and-local-testing). The only binary exceptions are the Windows icon resources `cmd/otz/rsrc_windows_amd64.syso` and `cmd/otz/rsrc_windows_arm64.syso`, regenerated with `make icon`.
