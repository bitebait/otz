# Install OTZ

**English** · [Español](../es/INSTALL.md) · [Português](../pt-BR/INSTALL.md)

Use your own 8.60 client for the first login.

## Get the server

Download the archive for your system from [GitHub Releases](https://github.com/bitebait/otz/releases/latest) and extract it to a folder you can write to. It contains the executable, `config.lua.dist`, the starter datapack, the mods folder, and the database schemas.

| System | Archive suffix |
|---|---|
| Windows x86-64 | `windows-amd64.zip` |
| Linux x86-64 or ARM64 | `linux-amd64.tar.gz` or `linux-arm64.tar.gz` |
| macOS Intel or Apple silicon | `macos-amd64.tar.gz` or `macos-arm64.tar.gz` |

### Verify a download

Compare the archive's SHA-256 hash with its entry in `SHA256SUMS.txt`. Use `sha256sum -c SHA256SUMS.txt --ignore-missing` on Linux, `shasum -a 256 <archive>` on macOS, or `Get-FileHash -LiteralPath '<archive>' -Algorithm SHA256` in PowerShell. If the hash differs, download the archive again.

Windows SmartScreen may flag the executable because it is unsigned. Keep SmartScreen on. If the release includes a build attestation, verify it with the [GitHub CLI](https://cli.github.com/): `gh attestation verify '<archive>' --repo bitebait/otz`.

To verify the container image, use its digest instead of a tag: `gh attestation verify 'oci://ghcr.io/bitebait/otz@sha256:<digest>' --repo bitebait/otz`.

### Build from source

Install Git and the Go version specified in [go.mod](../../go.mod), then clone the repository. If you use a minimal Linux installation, install Bash for `./build.sh`.

```sh
git clone https://github.com/bitebait/otz.git
cd otz
```

| System | From the source root | Output |
|---|---|---|
| Linux or macOS | `go build ./cmd/otz`, `./build.sh`, or `make build` | `./otz` |
| Windows | `go build ./cmd/otz` or `.\build.bat` | `.\otz.exe` |

Direct `go build ./cmd/otz` produces a standalone executable (with the OTZ icon automatically embedded on Windows). `./build.sh` and `.\build.bat` compile with CGO disabled, show build progress, and accept `VERSION` (for example `VERSION=X.Y.Z ./build.sh`, defaulting to `dev`). Double-clicking `build.bat` keeps the window open until you press a key; if Windows policy blocks that check, run `.\build.bat` from a terminal. Linux and macOS packages include the logo at `docs/assets/otz-mark.svg`.

For the local Docker Compose stack on Linux, macOS, or Windows, install Docker Compose (Docker Engine with the Compose and Buildx plugins on Linux, or Docker Desktop on Windows and macOS), copy `.env.example` to `.env` (`chmod 600 .env` on Linux/macOS), set `OTZ_DB_PASSWORD`, and run `docker compose -f docker-compose.local.yml up -d --build`. See [Try Docker Compose locally](OPERATIONS.md#try-docker-compose-locally).

## Start with SQLite

Before starting, block access to TCP ports `7171` and `7172` at the firewall or use the local-only commands below. The template advertises `127.0.0.1`, listens on `0.0.0.0` (all IPv4 interfaces), and enables Account Manager with account `1` and password `1`.

Run these commands from the extracted package folder (which includes `config.lua.dist`, `data/`, `mods/`, and `schemas/sqlite.sql`) or source root as a regular user.

**Linux or macOS (Bash)**

```bash
TFS_FORCE_LOOPBACK=1 ./otz
```

**Windows (PowerShell)**

```powershell
$env:TFS_FORCE_LOOPBACK = '1'
.\otz.exe
```

With the ports blocked at the firewall, you can also run `./otz` without the variable, or double-click `otz.exe` on Windows. If startup fails and OTZ is the only process attached to its console, it waits for Enter so you can read the error.

Without `--config`, OTZ copies `config.lua.dist` to `config.lua` if missing and initializes a missing `theforgottenserver.s3db` from `schemas/sqlite.sql`. Follow the [quick start](../../README.md#quick-start) to create your account in the included datapack.

By default, `--init-sqlite` uses the `sqlFile` path in `config.lua` or falls back to `theforgottenserver.s3db`. To choose a different file, run `./otz --init-sqlite local.s3db` and set `sqlFile` to match before starting. The command refuses to overwrite an existing database.

## Use MySQL or MariaDB

For a fresh server, import `schemas/mysql.sql` into an empty database. If you don't have a `config.lua` yet, copy `config.lua.dist` to `config.lua`. Set `sqlType = "mysql"`, `sqlHost`, `sqlPort`, `sqlDatabase`, `sqlUser`, and `sqlPass` before starting. The schema creates triggers, so ask the database administrator to import it if binary logging requires elevated privileges. Run the server with a dedicated database user. Use the [migration guide](MIGRATION.md) for an existing database.

## Use with an external account website (AAC)

OTZ ships only the server engine. It works with [tested external account websites](MIGRATION.md#account-websites) that share its MySQL or MariaDB database (`schemas/mysql.sql`).

### Example (OTZ + MyAAC on the same host)

1. Import `schemas/mysql.sql` into an empty database and create a dedicated database user for OTZ (plus a separate user for the website if you want isolated privileges).
2. In OTZ's `config.lua`, configure MySQL/MariaDB, turn off the in-game Account Manager, and align password hashing and status polling:

```lua
accountManager = false
sqlType = "mysql"
sqlHost = "127.0.0.1"
sqlPort = 3306
sqlUser = "otz"
sqlPass = "<your_db_password>"
sqlDatabase = "forgottenserver"
encryptionType = "bcrypt"       -- match your AAC's password hash (for example, bcrypt or sha1)
statusTimeout = 5000           -- 5 seconds between status queries from the same IP
```

3. In MyAAC's installer (or `config.local.php`), point `server_path` to your OTZ folder. By default, MyAAC reads `sql*`, `encryptionType`, and `data/` directly from `config.lua`, just like TFS 0.4:

```php
<?php
$config['server_path'] = '/srv/otz/';
$config['client'] = '860';
$config['character_towns'] = [1]; // match the town_id values on your map
```

To use a **separate database user** for the website (or another host/hash), add `$config['database_overwrite'] = true;` along with `database_host`, `database_port`, `database_user`, `database_password`, `database_name`, and `database_encryption` (without `database_overwrite`, MyAAC ignores those fields and reads `config.lua`).

MyAAC's **Create Character** copies a template from the `players` table for the chosen vocation (`Sorcerer Sample`, `Druid Sample`, `Paladin Sample`, and `Knight Sample` by default, with `Rook Sample` optional for vocation 0). Use the MyAAC installer to create the templates or create them manually if you imported the schema yourself, then set their names in **Admin Panel → Settings → Create Character** (this setting replaces the legacy option `$config['character_samples']`).

4. Before opening to players: change or remove the initial `1`/`1` account in the database, run `./otz --check`, keep the site's status polling interval at or above `statusTimeout` (to avoid false offline notices), serve the website over HTTPS, and keep port `3306` closed to the public.

For Docker Compose setup, see the [operations guide](OPERATIONS.md#use-an-external-account-website-aac). The Docker image is built for `linux/amd64` and `linux/arm64`; to pin a published version or digest, see [Choose the OTZ image](OPERATIONS.md#choose-the-otz-image).

## Check the configuration

At startup, OTZ checks the `config.lua` keys, datapack and mods folders, item files, the map and the SQLite file. For MySQL or MariaDB, it also warns about a low `max_allowed_packet` when house storage is enabled. Startup messages tell you what to fix.

On an existing server copy (with `config.lua` and a database already in place), run the read-only `./otz --check` (`.\otz.exe --check`) to validate Lua syntax, missing SQL tables, and 8.60 text encoding without opening ports or changing files. Use `./otz --help` for all CLI flags, and see the [`config.lua` reference (318 keys)](https://otzengine.dev/en/docs/configuration/) or the [Upgrading guide](https://otzengine.dev/en/docs/upgrading/).

If local login fails, verify that the server is online and the client targets port `7171`. If you are testing from another machine, check the advertised `ip` and allow only the required clients through your firewall on the login and game ports (`7171` and `7172` by default).

See how to open the server to players and manage the initial account (account 1, password 1) in the [operations guide](OPERATIONS.md).
