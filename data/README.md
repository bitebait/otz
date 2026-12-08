# Starter datapack

This starter world includes one town, a protected spawn area, and the in-game Account Manager — enough to boot OTZ and verify an 8.60 login out of the box. Creature, quest, raid, and script catalogs start empty.

## Start on localhost

1. From the extracted release folder or repository root, run `./otz` (Linux/macOS) or `.\otz.exe` / double-click `otz.exe` (Windows).
   - On startup without `--config`, OTZ creates a missing `config.lua` from `config.lua.dist`. The template advertises `127.0.0.1`, listens on `0.0.0.0`, and uses SQLite.
   - OTZ initializes the default `theforgottenserver.s3db` from `schemas/sqlite.sql` if it is missing. Use `--init-sqlite` to initialize SQLite explicitly or with a custom path.
2. For MySQL 8 or MariaDB 11, import `schemas/mysql.sql` into a new database (the schema creates triggers, which may require elevated privileges when binary logging is enabled), copy `config.lua.dist` to `config.lua`, configure a dedicated database user in `sql*`, and run `./otz --check` before starting.
3. Connect an 8.60 client to `127.0.0.1:7171`, log in with account `1` and password `1`, and select **Account Manager** to create your own account and character.

The default `encryptionType = "plain"` is intended for local first run only. Before opening a server publicly, change the password of account `1` (or disable/remove it in the database — setting `accountManager = false` does not delete account `1`), choose a password hash supported by your AAC, and keep the database private.

## Sources

| Files | Source |
|---|---|
| `items/items.otb` | OpenTibia / TFS 0.4 `r3777` server item metadata (IDs and server properties). |
| `items/items.xml` | Minimal item definitions adapted from the `r3777` item catalog. |
| `XML/{channels,groups,stages,vocations}.xml`, `XML/outfits.xml` | `r3777` catalogs with a reduced outfit list. |
| `world/forgotten.otbm` and `world/build_starter.py` | Original 21 × 17 tile starter layout by OTZ contributors (`python3 data/world/build_starter.py` rebuilds it). |
| Other XML files | Starter configuration and empty catalogs authored for OTZ. |

See [NOTICE](../NOTICE) for pinned upstream revisions and attributions. Licensed under GPL-3.0-or-later.
