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

Run `go run ./tools/archlint` from the repository root. Production code in
`internal/world`, `internal/netmsg`, and `internal/position` and their
subpackages cannot import `internal/db`, `internal/server`, or `internal/net`
or their subpackages. This check includes platform-specific files.

## Code

- Format Go code with `gofmt -s` and check it with `go vet` and `staticcheck`. Use names that describe domain responsibilities. Keep functions focused and remove duplication, dead code, and debugging scaffolding.
- Reserve `internal/tools` for focused shared primitives such as game name normalization, password hashing, Latin-1 encoding, and `PowGlibc`. Keep other helpers in the packages that own their behavior.
- Return errors with context and wrap underlying errors with `%w`. Include the source file and input position where available for invalid input. Avoid panics on server paths.
- Give every goroutine an owner and a shutdown path. Change game state through the game queue and avoid new mutable global state.
- Justify each new dependency, check that its license is compatible with GPL-3.0-or-later, and record it in [NOTICE](NOTICE).

## Local Docker checks

From the repository root on Linux, macOS, or Windows (with Docker Compose and
Docker Buildx, or Docker Desktop), copy `.env.example` to `.env`
(`chmod 600 .env` on Linux/macOS), set `OTZ_DB_PASSWORD`, and start the
loopback stack:

```sh
docker compose -f docker-compose.local.yml up -d --build
docker compose -f docker-compose.local.yml logs --tail=100
```

Connect an 8.60 client to `127.0.0.1:7171` and use account number `1` and
password `1` to open Account Manager. Stop the stack and keep the database with
`docker compose -f docker-compose.local.yml stop`, or remove the containers
with `docker compose -f docker-compose.local.yml down`. On Linux or macOS,
`bash deploy/docker-local.sh` remains available as an optional shortcut (keep
the generated `.env.otz-local` file with its local volumes).

Run `bash deploy/docker-smoke.sh` with Go, Bash, OpenSSL, and a local Linux
Docker daemon to reproduce the CI check. It creates a disposable database,
walks a character, restarts the server, and checks the saved position.

## Tests

- Put tests beside the code they cover in `<file>_test.go`. Name them after the behavior under test and group similar cases in a table with descriptive subtest names.
- Keep tests deterministic. Inject clocks and randomness as needed and avoid sleeps, external network access, and execution-order dependencies. If a test requires the reference checkout and it is unavailable, skip that test with a brief reason.
- Add a regression test for every bug fix and check neighboring cases that exercise the same mechanism. Use `t.Helper`, `t.Cleanup`, and `t.TempDir` where appropriate. Keep fixtures minimal and store them in `testdata/`.
- Run tests for the affected packages and packages that import them, both normally and with `-tags tfsassert`. Run tests that exercise goroutines or timers with `-race -count=20`. Include the commands and results in the pull request. Get approval before removing a test and verify that package coverage is at least as high afterward.
- From a clone, `go run ./tools/otz-loadgen queue-profile -h` prints usage on stderr and exits 0 with empty stdout. A finished `queue-profile` run checks a loopback fixture for a slow client, a partial write, or a burst of large map frames and prints one JSON result on stdout. Invalid input exits 2 with the reason on stderr and empty stdout. The command does not open the metrics port.

For example, run the configuration package tests in both modes from the repository root.

```sh
go test ./internal/config
go test -tags=tfsassert ./internal/config
```

## Local benchmarks

Run these commands from the repository root. The microbenchmarks use local fixtures and do not need a database server. `BENCH_COUNT` defaults to five runs per benchmark.

```sh
make bench > before.txt
make bench > after.txt
benchstat before.txt after.txt

go test -p 2 -timeout=2m -run='^$' -bench='Benchmark(Queue_Submit|TickMetrics|TaskDurationHistogramSnapshot)' -benchmem -count=5 ./internal/dispatch
go test -p 2 -timeout=2m -run='^$' -bench='^BenchmarkDispatchTaskDurationEncoder$' -benchmem -count=5 ./internal/boot
```

Run the two captures on the revisions you want to compare. Use the same machine, Go version, and runtime settings, and keep other workloads off the machine during each capture.

`make bench` also covers `internal/protogame`. Its map benchmarks, like `BenchmarkLoadRealMap` in `internal/otbm`, need a `reference/3777` checkout and skip without it. `make bench` does not run the `otbm` package. With that checkout, run `go test -run='^$' -bench=LoadRealMap -benchmem -count=5 ./internal/otbm` for map loading.

For a server benchmark, start OTZ with a copy of your datapack and database on loopback. Set `metricsListen = "127.0.0.1:9090"` in the copy of `config.lua`. Create a test account and character for each session. In a local `accounts.csv` file, write the header `account,password,character` and add one row per character. Use the same roster and action seed for each run.

```sh
go run ./tools/otz-loadgen --realistic --login 127.0.0.1:7171 --data data --accounts accounts.csv --bots 1 --duration 60s --seed 1
```

While the server is running, have Prometheus scrape `http://127.0.0.1:9090/metrics` every second, or use `curl` to inspect a sample. Compare GC and memory metrics, the dispatcher task duration histogram, and the load generator's login and action timings. For example, this PromQL query estimates the 99th percentile of dispatcher task duration in seconds over the last minute.

```promql
histogram_quantile(0.99, sum by (le) (rate(tfs_dispatch_task_duration_seconds_bucket[1m])))
```

Use the same load and scrape interval in both runs. Record the revision, datapack, database, CPU, Go version, runtime settings, and scenario with each result.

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
