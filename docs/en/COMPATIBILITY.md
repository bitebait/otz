# Compatibility

**English** · [Español](../es/COMPATIBILITY.md) · [Português](../pt-BR/COMPATIBILITY.md)

OTZ implements the 8.60 protocol and the TFS 0.4 server model, using `r3777` as the reference codebase for datapacks, `config.lua`, SQL schemas, and the Lua API. For line-by-line coverage and references to the original code, see the [technical compatibility matrix](https://github.com/bitebait/otz/blob/main/scripts/compat/MATRIX.md).

OTZ implements `1,499` of the `1,500` tracked `r3777` items, including `77` incoming and `139` outgoing 8.60 opcodes, `54` Admin and Manager protocol messages and commands, `399` engine Lua API functions, `130` `data/lib` helpers, `93` constant prefixes, `234` engine `config.lua` keys, `234` XML records, and `31` SQL tables. The only missing entry is legacy `ProtocolHTTP`, which was disabled in the default `r3777` build. There are no pending or partial entries.

## TFS 0.4 datapacks

Automated 8.60 end-to-end tests validated original datapacks and mods across four revisions. They covered configuration checks, startup, login, movement, chat, combat, spells, NPC dialogue, chat commands, monster death records, and persistence across clean restarts. The tests used unchanged datapack files except for the `r3749` fix below.

| Revision | SQLite | MySQL 8 Strict / MariaDB 11 | Notes |
|---|---|---|---|
| `r3777` | Passed | MariaDB 11 passed | API and behavior reference revision. |
| `r3884` | Passed | Both passed | OTZ reads `pickupable`, `text`, and `date` from `items.xml` and uses the type's text and date when the item has no value of its own. Text cleared on an editable item stays blank after saving and reloading. Dates in the XML use unsigned 32-bit Unix seconds. See the Lua notes below. |
| `r3973` | Passed | — | Original datapack validated on 8.60. |
| `r3749` | Passed, with upstream note | — | Upstream `data/lib/000-constant.lua` has a trailing comma that stops Lua lib loading until removed on a copy; login, combat, death records, and saves work out of the box. |

Run `./otz --check` to locate Lua syntax errors by file and line before starting the server.

On `macos-latest`, CI runs package tests and `build.sh`, with a separate job for `internal/boot`. The packaged binaries still need end-to-end testing on macOS.

### Lua in custom r3884 scripts

- `getPlayerSkillLevel(cid, skill)` keeps the `r3777` base skill by default. Pass `false` as the third argument for the effective skill. For `getCreatureMaxHealth`, `getCreatureMaxMana`, and `getPlayerSoul`, pass `true` as the second argument for the base value. Use Lua booleans for these flags. Lua treats `0` and `"0"` as true.
- `getTownTemplePosition` always reads the town ID from its first argument. Lua creature and global storage accept numeric and text keys; see [Migration](MIGRATION.md#database-settings).
- `dodirectory` loads Lua files relative to the configured data directory. Pass `true` as the second argument to include subdirectories. The configured root can be a symbolic link, and links or Windows junctions below it are rejected.
- `--check` checks Lua scripts referenced by XML files in `data/npc` whose root is `<npc>`. During logout, an NPC keeps its focus on the player until the disappearance callback releases it. In NPC sales, `doPlayerRemoveItem` respects the client's *ignore equipped* option when `ignoreEquipped` is omitted.

## Inherited TFS 0.4 fixes

While preserving expected TFS 0.4 gameplay, OTZ fixes defects inherited from the reference server across security, persistence, stability, and game rules. The table below summarizes each group by its visible effect; individual entries with file and line numbers are listed in the [technical compatibility matrix](https://github.com/bitebait/otz/blob/main/scripts/compat/MATRIX.md).

| Area | What was broken in TFS 0.4 | How OTZ handles it |
|---|---|---|
| **Lua code injection** | Player text from books, bug reports, extended opcodes, talkactions, and NPC scripts was inserted directly as Lua code. | Treats player input as data (text), never as executable code. |
| **SQL injection & escaping** | String-concatenated queries, truncated SQLite escaping, and unescaped `LIKE` wildcards (`%`/`_`) in account, player, and guild lookups. | Uses parameterized writes, bounds-safe escaping, invalid-byte rejection, and literal wildcard matching in SQLite. |
| **Buffer overflows & malformed packets** | Fixed stack buffers in MOTD and saves, packet reads past message end (such as autowalk), and unbounded OTBM map/container recursion. | Checks packet lengths and map/container depth limits strictly, closing sessions on truncated packets. |
| **Trade, house, bank & mail dupes** | Separate non-atomic saves allowed duplicating items or gold in trades, house sales, bank transfers, offline mail, and guild wars; `save = 0` characters could still move items. | Commits all sides in one atomic transaction, guards against balance overflow, rolls back on error, and blocks transfers for frozen (`save = 0`) characters. |
| **House item rescue on boot** | Movable items stored inside fixed containers removed from the map disappeared silently on startup. | Moves those items to the house tile or owner's depot; if no destination is valid or data is corrupted, quarantines the house without deleting database rows. |
| **Reload crashes** | Reloading vocations, a broken `config.lua`, mods, or events could crash the server or leave stale script references behind. | Applies reloads safely and keeps the previous active configuration intact if a reload fails. |
| **Divide-by-zero & infinite loops** | Items with `worth <= 0`, zero NPC or summon intervals, cyclic NPC `include` files, teleport loops, and SQLite `NULL` values crashed the server. | Validates bounds before dividing, breaks `include` and teleport cycles, logs a teleport loop at most once a minute, stops the same creature or item after 64 nested teleports, and handles SQLite `NULL` columns safely. |
| **Bans, house lists & beds** | Character bans checked runtime IDs instead of persisted records; house access lists and beds did not recheck permission when confirmed. | Revalidates IP, account, character (by persisted record), and namelock bans before world entry, and checks ownership/permission when updating lists or using beds. |
| **GM privacy & invisible monsters** | Players could attack, follow, or target invisible monsters from the battle list; party, trade, and private-channel invites leaked GMs in ghost mode. | Enforces visibility checks across combat, trade, party, and channel actions so invisible targets and hidden GMs stay unseen. |
| **Admin, Manager & IP limits** | Without an RSA key, Admin silently fell back to plaintext; Admin/Manager accepted remote peers; old IP connection entries never expired. | Refuses Admin sessions without a valid key, restricts Admin and Manager to local access (`127.0.0.1`), and clears idle IP entries after one hour. |
| **Database integrity** | MySQL batch saves could drop the last row; `encryptionType` conversion stopped after one account; house save errors were ignored; SQLite missed `guilds.balance` and had broken triggers. | Writes complete batches, converts all accounts in one transaction, fails safely on SQL errors, supports `guilds.balance`, and fixes SQLite triggers. |
| **Combat, frags, skulls & loot** | Daily frag windows lasted `84600 s` instead of `86400 s`; with `useBlackSkull = false`, clean players could get a red skull; loot chances lost precision; sight checks ignored floor differences. | Uses `86400 s` days, leaves clean players without red skull, preserves loot precision, and checks floor visibility and PvP mana rules accurately. |
| **Inventory, shops, NPCs & raids** | Removing items failed on nested identical backpacks; shop fluids, small stacks, and NPC payment steps could misbehave; `refreshMap` skipped the first tile item; raids leaked references. | Counts nested stock innermost-first, validates coins and collects NPC payment before delivery (with safe refunds), validates fluids and stacks, refreshes all tile items, and cleans up raid references. |
| **Admin commands (`/attr`, `/reload`)** | On GCC builds, `/attr destination x y z` saved `z, y, x`, `rates` and `execute` were reversed, `uid` accepted invalid ranges, and negative `balance` wrapped around; `/reload mods` and `/reload all` failed. | Uses expected argument order in `/attr`, validates `uid` in `1000..65535`, clamps negative balance to `0`, and supports `/reload mods` and `/reload all`. |
| **Logs & 8.60 accents** | Talkaction logs failed silently when `logs/talkactions/` did not exist; UTF-8 text broke accents on official 8.60 clients. | Creates `logs/talkactions/` automatically and converts display text and names to Latin-1 with `clientEncoding = "latin1"` without corrupting legacy bytes. |

Item movement keeps the original rules by default. The optional [item movement cooldown](OPERATIONS.md) applies only to player item moves on the ground or between a slot and the tile under them. Moving items into or out of a container is exempt. Moving the container itself between ground tiles starts the cooldown. Moves involving houses or active trades, moves by staff with item-movement privileges, and moves by NPCs or scripts are also exempt.

## OTX2 and TFS 0.3.7

- **TFS 0.3.7:** automated tests cover the [opt-in features](MIGRATION.md#native-and-opt-in-features) (such as Cast and monster field options); a full 0.3.7 datapack run is still pending.
- **OTX2 2.16:** opt-in keys are available, while full OTX2 datapack compatibility is not yet validated as a release target.

Cast channel notices for viewers joining, leaving, or changing names use red mode (`0x0D`) for 8.60 clients such as OTClientv8. Guild war score notices use the same mode.

## Account websites

See [Account websites](MIGRATION.md#account-websites) in the migration guide for verified workflows and setup notes with MyAAC + Gesior Shop System, Gesior2012, and Znote AAC (`TFS_03`).

## Text encoding

Official 8.60 clients render ISO-8859-1 (Latin-1), which covers Portuguese, Spanish, French, and German accents. OTClient builds configured for UTF-8 can display Polish, Russian, Chinese, Japanese, and Korean text.

- Use `clientEncoding = "latin1"` (default in `config.lua.dist` for new setups) when serving official 8.60 clients with UTF-8 configuration, scripts, or accented names. Valid UTF-8 is converted cleanly to Latin-1, legacy Latin-1 bytes are preserved, and common typography (`—`, curly quotes, ellipsis) falls back to ASCII.
- Use `clientEncoding = "raw"` (engine default when the key is omitted from an existing `config.lua`) to preserve bytes verbatim for legacy Latin-1 datapacks or UTF-8 OTClient servers. Binary extended opcodes, passwords, status XML, and admin protocols always keep their original bytes.

Follow [Prepare and validate a copy](MIGRATION.md#prepare-and-validate-a-copy) before changing encoding settings on a live server.
