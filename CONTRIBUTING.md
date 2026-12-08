# Contributing to OTZ

Follow the [code of conduct](CODE_OF_CONDUCT.md) when participating in the project. Coding agents should also read [AGENTS.md](AGENTS.md) (also imported by [CLAUDE.md](CLAUDE.md)); the same engineering, testing, and compatibility standards apply to AI-assisted contributions.

For a broad change, open an issue to discuss the scope before implementation. Build from source using the [installation guide](docs/en/INSTALL.md).

You can build and test engine changes with the standard Go toolchain, without a C++ toolchain.
Use `go build ./cmd/otz` to compile the server and `go test` to check the packages you modify.

## Architecture

- `cmd/otz` starts the server. `internal/boot` owns startup, preflight, diagnostics, and shutdown. `internal/config`, `internal/datapack`, `internal/items`, `internal/otb`, and `internal/otbm` load configuration and game data.
- `internal/server` owns connections. The `internal/proto*` packages translate network messages and hand game actions to the ordered queue in `internal/dispatch`.
- The game queue owns mutable state in `internal/world` and the gameplay Lua VMs. `internal/script` loads scripts and provides bindings on top of `internal/luavm`.
- `internal/db` provides database access. `internal/persist` groups related writes in transactions.

## Code

- Format Go code with `gofmt -s` and check it with `go vet` and `staticcheck`. Use names that describe domain responsibilities. Keep functions focused and remove duplication, dead code, and debugging scaffolding.
- Return errors with context and wrap underlying errors with `%w`. Include the source file and input position where available for invalid input. Avoid panics on server paths.
- Give every goroutine an owner and a shutdown path. Change game state through the game queue and avoid new mutable global state.
- Justify each new dependency, check that its license is compatible with GPL-3.0-or-later, and record it in [NOTICE](NOTICE).

## Tests

- Put tests beside the code they cover in `<file>_test.go`. Name them after the behavior under test and group similar cases in a table with descriptive subtest names.
- Keep tests deterministic. Inject clocks and randomness as needed and avoid sleeps, external network access, and execution-order dependencies. If a test requires the reference checkout and it is unavailable, skip that test with a brief reason.
- Add a regression test for every bug fix and check neighboring cases that exercise the same mechanism. Use `t.Helper`, `t.Cleanup`, and `t.TempDir` where appropriate. Keep fixtures minimal and store them in `testdata/`.
- Run tests for the affected packages and packages that import them, both normally and with `-tags tfsassert`. Run tests that exercise goroutines or timers with `-race -count=20`. Include the commands and results in the pull request. Get approval before removing a test and verify that package coverage is at least as high afterward.

For example, run the configuration package tests in both modes from the repository root.

```sh
go test ./internal/config
go test -tags=tfsassert ./internal/config
```

## Local benchmarks

Run `make bench` from the repository root, or focus on one package.

```sh
go test -p 2 -timeout=2m -run='^$' -bench=. -benchmem -count=5 ./internal/dispatch
```

Keep the machine, Go version, and runtime settings consistent across runs. Compare the saved outputs with `benchstat`. For measurements that boot the server, use a disposable database and loopback networking. Record the datapack, time to a successful login, peak memory, and save time for the scenario you measured.

## Comments, messages, and commits

- Document exported Go identifiers using Go doc conventions. Keep comments in technical English and use them to explain why a decision matters, which invariant it preserves, or which compatibility requirement it serves. Keep reference source citations in the compatibility records. Track unfinished work in issues.
- Write errors, logs, and CLI help in clear English. Give each commit one purpose and use an imperative English subject that describes the change.

## Compatibility

- OTZ is an independent Go port. Use OTZ's name and version in server output. Preserve protocol 8.60, datapack and `config.lua` support, SQL schemas, and the Lua API.
- For a behavior change, identify the reference revision and describe what players or operators will observe. Include the datapack revision and database engine when they affect the result. Record intentional differences, including fixes for defects in the reference behavior, in [the compatibility reasons](scripts/compat/motivos.tsv), regenerate the [compatibility matrix](https://github.com/bitebait/otz/blob/main/scripts/compat/MATRIX.md) with `go run ./scripts/compat` when a `reference/3777` checkout is available, and verify it with `make compat`.
- Put changes to network behavior, CLI, configuration, schemas, or the Lua API in a dedicated commit. Add a test that captures the observable behavior and an entry in the [changelog](CHANGELOG.md), and request a compatibility review.

## Secrets and local testing

Use disposable data and loopback networking for server tests. Keep credentials, `.env` files, real addresses, personal paths, production records, proprietary assets, generated binaries, databases, logs, and temporary files out of commits and public attachments. Use fictitious values and documentation address ranges in examples. Check that documented commands and examples work from a clean clone.

## Documentation

Update the relevant README and guides in English, Spanish, and Brazilian Portuguese when behavior, flags, configuration, or commands change. Check examples against the current binary. Link to the source of record for each fact, and use the [compatibility matrix](https://github.com/bitebait/otz/blob/main/scripts/compat/MATRIX.md) to support test claims. Mark untested cases explicitly.

Help improve the guides, contribute translations, or submit fixes and examples for freely licensed datapacks. For datapack contributions, include the source, license, and steps to verify the change.

Use [GitHub Issues](https://github.com/bitebait/otz/issues) for public reports. Report vulnerabilities through the [private reporting process](SECURITY.md). Contributions are distributed under [GPL-3.0-or-later](LICENSE).
