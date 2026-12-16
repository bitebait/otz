# Operate OTZ

**English** · [Español](../es/OPERATIONS.md) · [Português](../pt-BR/OPERATIONS.md)

This guide covers running OTZ on a VPS with Docker Compose or systemd. Find the deployment and Compose files in the source repository. For a local setup, see [Installation](INSTALL.md).

## Production profile

The production settings in `deploy/config.production.lua` do not change your map, database, or advertised IP. Docker Compose applies them after `config.lua`; outside Docker, copy what you need to the end of `config.lua`. See the full [`config.lua` reference (318 keys)](CONFIG.md) for every option and default.

| Area | Options | Purpose |
|---|---|---|
| Network and login | `maxPacketsPerSecond`, `maxConnectionsPerIP`, `maxConnections`, `firstPacketTimeoutMs`, `readTimeoutMs`, `writeTimeoutMs`, `loginBlockSameProtocol` | Caps packets per session and connections per IP and in total, and sets the connection deadlines. Raise `maxConnectionsPerIP` if players share a public IP. |
| Account Manager | `accountManager`, `accountManagerMaxAccountsPerIP`, `accountManagerWindowSeconds` | The profile keeps the in-game Account Manager on (`accountManager = true`), with a default limit of 5 new accounts per IP per hour. |
| Names and appearance | `reservedNamePatterns`, `forbiddenNames`, `deletePlayersWithMonsterName`, `enforceOutfitColorMax`, `inviteExhaustMs` | Protects reserved names, rejects monster names and invalid outfit colors, and limits how often party invitations can be sent. |
| Items per tile | `tileLimit`, `protectionTileLimit`, `houseTileLimit` | Caps the items on a tile, including protection zones and houses. |
| Item movement | `antiPushDelay = 0` | A positive integer in milliseconds limits how often each player can move items between different ground tiles or between an inventory slot and the tile under them. Reloading `config.lua` applies the new delay to the next successful transfer. Zero disables the check immediately. Reenabling it preserves the end time of any active cooldown. Logging out and back in clears the cooldown. |
| Passwords | `encryptionType = "bcrypt"`, `bcryptUpgradeOnLogin`, `bcryptLegacyType` | Stores new passwords with `bcrypt` and upgrades old ones when the player logs in. |
| Observability | `metricsListen`, `enablePprof`, `slowScriptThresholdMs`, `slowTickThresholdMs` | The production profile enables metrics on loopback by default. Slow Lua callbacks and game ticks can be logged. |
| PROXY protocol | `proxyProtocol`, `proxyTrustedCIDRs` | Commented block: enable it only behind a trusted proxy. |

Cast spectator mode is enabled by default. When `displayPlayersLogging = true`, player login and logout lines are written to the server console. Optional Cast settings, AutoLoot, chat filtering, and other optional gameplay settings are commented out in `config.lua.dist`.

### Passwords

Before enabling `bcrypt` on an existing database, confirm that your account website accepts the format and that the `accounts.password` column holds 60 characters. Take a backup. Returning to an older server after `bcrypt` passwords were written requires restoring the previous passwords or resetting the converted ones. The server reads the previous hash mode from `server_config.encryption`. If it is absent, set `bcryptLegacyType` to the previous mode before enabling `bcryptUpgradeOnLogin`.

- OTZ runs its essential configuration, path, and database checks on startup. To review edits before restarting, run the optional `./otz --check --config config.lua` from the server directory. It runs the full check without listening on server ports or changing the database. It reports independent datapack errors with file names and line numbers or byte offsets when available. The map structure is still checked when the item catalog is unavailable. Look for filename case hints under `paths` on Linux or `datapack` on Windows.
- Missing Lua API logs show the API, script location, and callback when available. Each Lua VM reports suppressed repeats on its next diagnostic after the 60-second window expires or at shutdown.

### Command line options

- Options with a value accept both `--flag VALUE` and `--flag=VALUE`, and `./otz --help` groups them by purpose. If the value contains `=`, use the separate form (`--config profiles/a=b.lua`), because `--config=profiles/a=b.lua` drops the text from the second `=`. Colors appear only on interactive terminals. `--no-color`, a non-empty `NO_COLOR` or `CI`, and `TERM=dumb` turn them off, and log files never contain color codes. The first non-empty setting in `LC_ALL`, `LC_MESSAGES`, `LANG` selects the language of `--check` hints (EN, ES, or PT-BR, with English as the fallback).
- `--runfile FILE` or `runFile` writes the process ID to `FILE` while OTZ runs and leaves the file empty on a normal shutdown. Short names such as `r` work. In `runFile`, the exact values `""`, `0`, `false`, and `no` turn the PID file off. On the command line use `--runfile=0`, because an empty `--runfile=` keeps the `runFile` setting. If OTZ cannot write the PID, startup warns with the path and the cause and continues.

## Connection limits and admission

Configure these optional controls in `config.lua` or in the production profile. Test changes on a staging copy before opening the ports. These limits apply once traffic reaches the server. Use your provider’s filtering to protect the network link.

- `maxPacketsPerSecond` limits complete client frames per session. A session that goes over that limit is closed.
- `maxConnectionsPerIP` and `maxConnections` cap concurrent login, game, and status connections across all ports. OTZ reserves a slot before the handshake, releases it on close, and closes over-limit connections immediately. Allow for shared public IPs. Start with, for example, `maxConnections = 640`, `maxConnectionsPerIP = 4`, and `maxPacketsPerSecond = 40`, then adjust after a load test. Optional `/metrics` exposes `tfs_admission_refused_total` with reasons `per_ip` and `max_conns`, both visible at zero. Refusals during shutdown leave both counts unchanged.
- Set `managerPort = 0` in `config.lua` to turn the Manager protocol off. The startup log then shows `> Manager protocol disabled (managerPort = 0).` Any other value keeps the Manager on loopback only.
- The connection-rate table tracks at most 65,536 client addresses at once. When it is full after a sweep, new untracked addresses are refused without evicting tracked history or active blocks, and a warning is logged at most once a minute.
- `firstPacketTimeoutMs` covers the first complete frame, including any PROXY header. `readTimeoutMs` and `writeTimeoutMs` set subsequent I/O deadlines.
- With `proxyProtocol` enabled, `proxyTrustedCIDRs` defines which proxies may supply the client IP used for connection limits and bans. Test login through the proxy before going live.
- Use login throttling and the Account Manager quota when you allow in-game registration. See the settings in `deploy/config.production.lua` and the password guidance above. The quota tracks at most 65,536 addresses at once; while that table is full, new addresses cannot create accounts until older entries leave the window.
- A failed RSA decryption closes that connection. The first warning for an address is written at once. The same failure for that address is then logged at most once a minute, and a different failure is still logged immediately.
- On Linux only, `--admission-control-socket=/absolute/path` serves a Unix control socket for deploy tooling. The socket's directory must be mode `0700` and only the server's own user may connect. Both admissions start closed before the server accepts traffic, and the flag is off by default. Windows and macOS refuse it at startup, and so does `--check`.

## Logs and console

- `outputLog` in `config.lua`, or `--log=FILE` on the command line (which wins), copies the server output to a file. A relative name is created inside `logsDirectory`; a path that starts with `/` or a drive letter such as `C:` is used as it is. Short names such as `a` or `ab` are valid, and `otz --check` applies the same rule.
- In `outputLog`, an empty value, `0`, `false`, and `no` turn the output file off. On the command line use `--log=0`, because an empty `--log=` keeps the `outputLog` setting. If you used a file literally named `false`, `no`, or `0`, rename it or write the setting as `./false`, `./no`, or `./0`.
- Console lines start with `[HH:MM:SS]`. Log files (the output log and `admin.log`) and chat channel logs start with `[DD/MM/YYYY HH:MM:SS]`, in 24-hour server local time with zero padding. Scripts that read logs must parse that format, for example `%d/%m/%Y %H:%M:%S`. Item authorship dates inside the game keep their original `D/M/YYYY H:M:S` format.
- Startup lists of addresses and ports use a comma and a space. The ready line is `>> All systems ready, starting server...`, and shutdown prints `Preparing to shut down the server...` and then `... done.` or `... failed.` Update any monitor that matches the old console wording.

## Try Docker Compose locally

Copy `.env.example` to `.env` (`chmod 600 .env` on Linux/macOS), set `OTZ_DB_PASSWORD`, and run from the repository root on Linux, macOS, or Windows (connect your 8.60 client to `127.0.0.1:7171`):

```bash
docker compose -f docker-compose.local.yml up -d --build
docker compose -f docker-compose.local.yml logs --tail=100
docker compose -f docker-compose.local.yml stop
docker compose -f docker-compose.local.yml down
```

To use a published image without building, set `OTZ_IMAGE=ghcr.io/bitebait/otz:vX.Y.Z` in `.env`, run `docker compose -f docker-compose.local.yml pull otz`, then run `docker compose -f docker-compose.local.yml up -d --no-build`. If `.env` already sets `OTZ_IMAGE`, comment it out before running `up -d --build` so Docker does not locally re-tag the published image. On Unix hosts, `bash deploy/docker-local.sh` stays available as an optional shortcut (keeps `.env.otz-local` with its local volumes).

## Docker Compose (VPS)

### Step by step

Use Docker Compose and a loopback copy of the Compose file to check the VPS configuration before taking it public. Keep both TCP ports (login and game) bound to loopback (`127.0.0.1`) or blocked at the network firewall until you change the password for the [initial account](#initial-account-and-player-accounts) or block or remove that account.

Copy `.env.example` to `.env` (restrict permissions on Linux/macOS with `chmod 600 .env`) and set `OTZ_PUBLIC_IP=127.0.0.1` and `OTZ_DB_PASSWORD` for this local test. Connect your client to `127.0.0.1`. Copy `docker-compose.yml` to `docker-compose.loopback.yml` and prefix both `otz` port mappings with `127.0.0.1:`:

```yaml
    ports:
      - "127.0.0.1:${OTZ_LOGIN_PORT:-7171}:${OTZ_LOGIN_PORT:-7171}/tcp"
      - "127.0.0.1:${OTZ_GAME_PORT:-7172}:${OTZ_GAME_PORT:-7172}/tcp"
```

Verify with `docker compose -f docker-compose.loopback.yml config --no-interpolate` that both ports keep the literal `127.0.0.1:` prefix (without interpolating secrets from `.env`) before starting:

```bash
docker compose -f docker-compose.loopback.yml config --no-interpolate
docker compose -f docker-compose.loopback.yml up -d --build
docker compose -f docker-compose.loopback.yml ps
docker compose -f docker-compose.loopback.yml logs --tail=100
```

Once the initial account is secured, set `OTZ_PUBLIC_IP` to your public IP in `.env`, apply the firewall rules for `OTZ_LOGIN_PORT` and `OTZ_GAME_PORT`, and run `docker compose up -d` to apply the production configuration with `docker-compose.yml`.

In `.env`:

| Variable | Purpose |
|---|---|
| `OTZ_PUBLIC_IP` | Address advertised to clients (required). Use `127.0.0.1` for the local test. |
| `OTZ_DB_PASSWORD` | Database user password (required). Use single quotes if it has special characters. |
| `OTZ_LOGIN_PORT`, `OTZ_GAME_PORT` | Published ports, also advertised to the client (default `7171` and `7172`). |
| `OTZ_CONFIG_FILE` | Base configuration file. Default: `./config.lua.dist`. To customize, copy it to `config.lua` and set `OTZ_CONFIG_FILE=./config.lua`. |
| `OTZ_IMAGE` | Optional published image tag or digest (see [Choose the OTZ image](#choose-the-otz-image)). Default: build `otz:local`. |
| `OTZ_PRODUCTION_CONFIG` | Optional path to a custom production profile. Copy `./deploy/config.production.lua` and point this variable to your copy in `.env`. |
| `OTZ_GOMEMLIMIT`, `MARIADB_BUFFER_POOL`, `MARIADB_MAX_CONNECTIONS` | Go and MariaDB memory (see the table below). |

Custom configuration and datapack files must be readable by the container's UID `65532`.

### Choose the OTZ image

Each release publishes an attested `linux/amd64` and `linux/arm64` image at `ghcr.io/bitebait/otz`, tagged `vX.Y.Z` and `X.Y.Z` (`latest` moves automatically on stable releases, and version tags are never rewritten).

- **Local build (default):** `docker compose up -d --build` builds `otz:local` from this checkout. Do not run `--build` when using a published `OTZ_IMAGE`, or Docker will build locally over that tag.
- **Published GHCR image:** set `OTZ_IMAGE=ghcr.io/bitebait/otz:vX.Y.Z` (or a digest `ghcr.io/bitebait/otz@sha256:...`) in `.env`, run `docker compose pull otz`, then run `docker compose up -d --no-build`. Pin a version or digest in production instead of `latest`.

### What the compose file already does

- **OTZ** loads the base configuration, then the profile selected by `${OTZ_PRODUCTION_CONFIG:-./deploy/config.production.lua}`. It sets the public IP, ports, and database (`mariadb:3306`) in `/etc/otz/config.lua`. It mounts `./data` and `./mods` read-only and keeps writable server state in the `otz_state` volume.
- **OTZ** runs as UID `65532` on a minimal image with an open-file limit of `65535`. It restarts unless stopped (`restart: unless-stopped`) and gets up to 5 minutes to shut down (`stop_grace_period: 5m`).
- **OTZ** rotates logs (`max-size: 20m`, `max-file: 5`) and publishes only the login and game ports. Metrics stay private.
- **MariaDB** runs on the isolated backend network with no public `3306` port. It imports `schemas/mysql.sql` when initializing an empty `mariadb_data` volume. OTZ starts after the database passes its `healthcheck`.
- **MariaDB** writes committed transactions to disk immediately with `innodb_flush_log_at_trx_commit=1`. OTZ saves in-memory world changes on its own schedule. Set database memory and connection limits in `.env`.

### Optional check before opening the ports

Compose runs the essential checks at startup. To check on its own, run `docker compose run --rm otz --check --config=/etc/otz/config.lua`. Keep that internal config path because `docker compose run` replaces the service command.

### Initial account and player accounts

When Docker Compose initializes an empty MariaDB volume, the schema creates the **Account Manager** account. For a local test, sign in from an 8.60 client with account number `1` and password `1` and select **Account Manager** to create your account and character. Turning off `accountManager` does not remove account `1`.

### Use an external account website (AAC)

See the [table of tested account websites](MIGRATION.md#account-websites) and the [full MyAAC example](INSTALL.md#use-with-an-external-account-website-aac).

- Use the OTZ database with `schemas/mysql.sql` and give your AAC its own user at `mariadb:3306`. In the AAC Compose file declare the OTZ network with `external: true` and `name: <project>_backend` (use the actual OTZ Compose project name), then attach the AAC service to it. Keep port `3306` closed to the public and serve the AAC over HTTPS.
- Copy `deploy/config.production.lua` (for example, to `deploy/config.site.lua`), point `OTZ_PRODUCTION_CONFIG` to it in `.env`, and apply the same settings from [Install](INSTALL.md#use-with-an-external-account-website-aac): `accountManager = false` and `encryptionType` matched to your site (keeping `bcrypt` when supported). Change or remove account `1`/`1`.
- Query `otz` on `OTZ_LOGIN_PORT` (default `7171`). Set the website polling interval to at least OTZ’s `statusTimeout` (5 seconds by default). OTZ applies this limit per IP, so the default works with public lists that poll once a minute. Mount `./data` read-only so the site can read items, vocations, and stages, and match `town_id` values to your map.

### Memory by VPS size

Starting points for a small datapack, the same as in `.env.example`. Leave headroom for the operating system and the map.

| VPS RAM | `OTZ_GOMEMLIMIT` | `MARIADB_BUFFER_POOL` | `MARIADB_MAX_CONNECTIONS` |
|---|---|---|---|
| 2 GB | `768MiB` | `192M` | `40` |
| 4 GB | `2048MiB` | `384M` | `60` |
| 8 GB | `4096MiB` | `768M` | `100` |

### Tune Go's memory limit

`GOGC` controls heap growth between collections. Lower values use less memory and more CPU. `GOMEMLIMIT` is a soft limit on memory managed by Go. Budget separately for the database, the OS, and memory outside the Go runtime. Compose passes `GOGC` when set and uses `OTZ_GOMEMLIMIT` as a fallback for `GOMEMLIMIT`. The native name wins even when empty. Either native variable disables automatic GC tuning when present, including empty values and `off`. Copying `.env.example` sets `OTZ_GOMEMLIMIT=768MiB`. For automatic tuning, comment it out and leave both native variables unset. Compose supplies no default memory limit.

With neither native variable set, OTZ adjusts `GOGC` once after startup when the live heap exceeds 768 MiB. The rounded value stays between `60` and the Go default of `100` (769 MiB still rounds to `100`). The adjustment sets no memory limit and runs only at startup. A later `/reload` keeps the same setting.

1. Start with a limit that fits the host budget. With Compose, set `OTZ_GOMEMLIMIT` in `.env` and apply it with `docker compose up -d otz`. With systemd, run `sudo systemctl edit otz`, add `Environment=GOMEMLIMIT=768MiB` under `[Service]`, and restart the service. For a foreground test, run `GOMEMLIMIT=768MiB ./otz --config config.lua`. These examples use `768MiB` from the first row. Use the value that fits your host. To tune GC manually, set `Environment=GOGC=80` in systemd or run `GOGC=80 ./otz --config config.lua`. This Compose file reads `GOGC`.
2. Measure on the target host using a copy of your datapack and the expected player load. Include map startup, saves, and house rent. Record process or container memory peaks for OTZ and the database, and compare the Go memory, GC cycle rate, and pause buckets from [Monitoring](#monitoring). See [Local benchmarks](../../CONTRIBUTING.md#local-benchmarks) for a repeatable load test.
3. If the live heap approaches the limit and GC runs more often or pauses worsen, raise the limit only if the host has spare memory. If the host is running short of memory, lower the limit in small steps only while there's room above the live heap. Repeat the same run after each change. If neither adjustment leaves enough headroom, reduce other memory use or add capacity. Change one setting at a time. Compare GC cycle rates, pauses, and CPU in [Monitoring](#monitoring), and keep `GOMEMLIMIT` as a safety limit when tuning manually.

### Operation

| Task | Command |
|---|---|
| Check status | `docker compose ps` |
| Read logs | `docker compose logs --tail=100` |
| Validate config | `docker compose run --rm otz --check --config=/etc/otz/config.lua` |
| Stop with a complete save | Run `docker compose stop`, wait for it to finish (up to 5 minutes), and confirm the save in the log before copying state or replacing the container. |
| Update | Verify a backup first (see [Upgrading OTZ](UPGRADING.md)) and keep the database volume. Run `docker compose up -d --build` for a local build, or run `docker compose pull otz` followed by `docker compose up -d --no-build` for a published `OTZ_IMAGE`. |

## Linux without Docker (systemd)

For a native deployment, run OTZ as a dedicated unprivileged user. Do not start it as root or with `sudo`.

1. Create a dedicated user and group (for example `otz`) and a working directory writable by that user (`/var/lib/otz` in the example). Put `data/`, `mods/`, and any existing SQLite database there. Copy the configuration to `/etc/otz/config.lua` and give the service user read access.
2. Install the executable in `/usr/local/bin/` for the sample unit.
3. For a new SQLite database, put `schemas/sqlite.sql` in the working directory, keeping the `schemas/` folder. From that directory, run `/usr/local/bin/otz --config=/etc/otz/config.lua --init-sqlite` as the service user.
4. Copy `deploy/otz.service` to `/etc/systemd/system/otz.service`, edit the user and paths if needed, then run `systemctl daemon-reload` as an administrator. The example sets `LimitNOFILE=65535`, `TimeoutStopSec=300s`, `Restart=on-failure`, `NoNewPrivileges`, `ProtectSystem=strict`, `ProtectHome`, and `PrivateTmp`.
5. Optionally run `otz --check --config=/etc/otz/config.lua` as the service user from the working directory. Enable and start the service as an administrator with `systemctl enable --now otz`.

`TimeoutStopSec=300s` leaves time for the save. Never stop the server with `kill -9`.

## Network and firewall

- Open to the internet only the game ports (`7171`, `7172`) and administrative access (SSH with keys).
- **Never** expose `3306` (database) or the metrics port.
- Keep `TFS_FORCE_LOOPBACK` off in production. It is for local tests only.
- Behind a proxy or anti-DDoS protection that uses PROXY protocol v1/v2, enable `proxyProtocol = true` and list the proxy's addresses in `proxyTrustedCIDRs`. Without a trust list, the server refuses to start with `proxyProtocol` on. Forwarded connections cannot reach loopback-only services.

## Backups

On Linux and macOS hosts with Bash, `deploy/backup-safe.sh` requires GNU coreutils and a writable destination directory, plus `sqlite3` for SQLite (`deploy/backup-safe.sh sqlite SOURCE.sqlite DEST.sqlite`) or `mariadb` and `mariadb-dump` for MariaDB InnoDB (`deploy/backup-safe.sh mariadb CLIENT.cnf DATABASE DEST.sql`, using `BACKUP STAGE` and requiring `RELOAD` and dump access). For **MySQL**, run `mysqldump --single-transaction --routines --triggers`. Repeating the Bash examples below on the same day overwrites that day's file.

```bash
deploy/backup-safe.sh sqlite  /var/lib/otz/theforgottenserver.s3db   /backups/otz-$(date +%F).s3db
deploy/backup-safe.sh mariadb /etc/otz/backup.cnf forgottenserver /backups/otz-$(date +%F).sql
```

For Docker Compose on Linux, macOS, or Windows, stop the stack (`docker compose stop`) for an offline volume backup, or export a UTF-8 dump while `mariadb` is running (one command per line, without `>`):

```bash
docker compose exec mariadb mariadb-dump --single-transaction --routines --triggers --result-file=/tmp/otz.sql -u otz -p forgottenserver
docker compose cp mariadb:/tmp/otz.sql ./otz.sql
docker compose exec mariadb rm -f /tmp/otz.sql
```

On Linux/macOS, run `chmod 600 ./otz.sql` right after the copy so the dump (including `accounts`) is not left world-readable (`0644`).

Pass the client options file (`.cnf`) immediately after `mariadb` to keep the password off the command line. Schedule the routine (cron or a systemd timer), keep copies off the VPS, and test restores from time to time. Also back up the configuration, map, datapack, and mods, and verify login, inventory, depot, and house state after each restore test.

## Monitoring

Set `metricsListen = "127.0.0.1:9090"` to turn on the internal HTTP server:

- `GET /healthz`: a simple health response, useful for local monitors.
- `GET /metrics`: metrics in Prometheus format.
- `pprof` (CPU and memory diagnostics) exists only with `enablePprof = true`, on a loopback address. Leave it off except for specific investigations.
- `tfs_world_save_total` counts completed world saves by `type` (`full`, `shallow`) and `outcome` (`committed`, `rolled_back`, `indeterminate`).
- `tfs_world_save_phase_runs_total` counts runs and `tfs_world_save_phase_seconds_total` sums the seconds spent, both by the same `type` and `outcome`, plus `phase`.

With `metricsListen` set, three gauges describe the output frames that wait for a socket write. The frame being written is not counted. The three series appear together once the network services are up. When every queue is empty, a valid scrape reports three zeros. A scrape leaves all three out when any connection cannot be read at that moment.

- `tfs_conn_write_queue_frames` Frames that still hold a queue slot, summed over all connections.
- `tfs_conn_write_queue_bytes` Their size on the wire, in bytes, summed over all connections.
- `tfs_conn_write_queue_oldest_age_seconds` Age in seconds of the oldest queued frame on any connection (the maximum, not a sum).

- For a native install, read the metrics on the host with `curl -fsS http://127.0.0.1:9090/metrics`. Compare `tfs_go_memory_managed_bytes` and `tfs_go_gc_heap_live_bytes` with the effective `tfs_go_gc_memory_limit_bytes`. Use the rate of `tfs_go_gc_cycles_total` to compare GC frequency. `tfs_go_gc_pause_seconds` exposes cumulative buckets and a count for estimating percentiles. The Go runtime supplies no pause sum for this histogram. With Compose, use a scraper that shares the OTZ container’s network namespace to reach the loopback listener.
- The rate of `tfs_go_cpu_gc_seconds_total` estimates CPU time spent on garbage collection. Divide the rate of `tfs_go_cpu_gc_mark_assist_seconds_total` by that rate to estimate the share of GC CPU time that goroutines spend assisting the mark phase.
- `tfs_go_gc_scan_bytes` is the total memory subject to GC scanning. Each scrape reports four scan gauges in bytes. Zero is valid, and unavailable gauges are omitted.
- `tfs_go_gc_scan_heap_bytes` is the heap memory subject to scanning.
- `tfs_go_gc_scan_stack_bytes` is the stack memory scanned during the previous GC cycle.
- `tfs_go_gc_scan_globals_bytes` is the global variable memory subject to scanning.
- `tfs_go_sched_latencies_seconds` measures how long runnable goroutines wait before running. Go exposes cumulative buckets and a count for estimating percentiles.
- `tfs_dispatch_task_duration_seconds` measures dispatcher tasks and their end-of-task callbacks, excluding time waiting in the queue. Its cumulative buckets start at 0.1 ms and can be used to estimate percentiles below 1 ms. The histogram is collected whenever `metricsListen` is set, even with `slowTickThresholdMs = 0`.

`deploy/grafana-dashboard.json` provides an example Grafana dashboard. `slowScriptThresholdMs` and `slowTickThresholdMs` write to the log the Lua callbacks and game ticks that exceed the limit in milliseconds.

In Docker Compose, the metrics port is not published. On a native install, read the metrics from outside the VPS through an SSH tunnel (`ssh -L 9090:127.0.0.1:9090 user@vps`) instead of opening the port.

## Shutdown

`SIGTERM` and `Ctrl+C` let OTZ drain accepted tasks and save players, houses, and the world before exiting with code `0` on success or `1` if saving fails. Wait for the process to exit and confirm a successful save in the log before copying the database.

### Daily global save

When the daily global save continues after house rent charges finish without error, with the ordered world save and the rent service enabled, OTZ reads monster files while players keep the catalog already in use. That catalog stays in place until the reload is applied, and the world stays closing until then. On shutdown, a file read already in progress can finish. The next file is not opened.

## Security reports

Report suspected vulnerabilities privately through [SECURITY.md](../../SECURITY.md).
