# Compatibility

**English** · [Español](../es/COMPATIBILITY.md) · [Português](../pt-BR/COMPATIBILITY.md)

OTZ implements the 8.60 protocol and the TFS 0.4 server model, using `r3777` as the reference codebase for datapacks, `config.lua`, SQL schemas, and the Lua API. For line-by-line coverage, see the [technical compatibility matrix](https://github.com/bitebait/otz/blob/main/scripts/compat/MATRIX.md).

OTZ implements `1,499` of the `1,500` tracked `r3777` items, including `77` incoming and `139` outgoing 8.60 opcodes, `54` Admin and Manager protocol messages and commands, `399` engine Lua API functions, `130` `data/lib` helpers, `93` constant prefixes, `234` engine `config.lua` keys, `234` XML records, and `31` SQL tables. The only missing entry is legacy `ProtocolHTTP`, which was disabled in the default `r3777` build. There are no pending or partial entries.

## TFS 0.4 datapacks

Automated 8.60 end-to-end tests validated original datapacks and mods across four revisions. They covered configuration checks, startup, login, movement, chat, combat, spells, NPC dialogue, chat commands, monster death records, and persistence across clean restarts. The tests used unchanged datapack files except for the `r3749` adjustment below.

| Revision | SQLite | MySQL (strict) / MariaDB | Notes |
|---|---|---|---|
| `r3777` | Passed | MariaDB passed | API and behavior reference revision. |
| `r3884` | Passed | Both passed | OTZ reads `pickupable`, `text`, and `date` from `items.xml` and uses the type's text and date when the item has no value of its own. Text cleared on an editable item stays blank after saving and reloading. Dates in the XML use unsigned 32-bit Unix seconds. See the Lua notes below. |
| `r3973` | Passed | — | Original datapack validated on 8.60. |
| `r3749` | Passed, with upstream note | — | Upstream `data/lib/000-constant.lua` has a trailing comma that stops Lua lib loading until removed on a copy; login, combat, death records, and saves work out of the box. |

Run `./otz --check` to locate Lua syntax errors by file and line before starting the server.

On macOS, CI runs package tests and `build.sh`, with a separate job for `internal/boot`. The packaged binaries still need end-to-end testing on macOS.

### Lua in custom r3884 scripts

- `getPlayerSkillLevel(cid, skill)` keeps the `r3777` base skill by default. Pass `false` as the third argument for the effective skill. For `getCreatureMaxHealth`, `getCreatureMaxMana`, and `getPlayerSoul`, pass `true` as the second argument for the base value. Use Lua booleans for these flags. Lua treats `0` and `"0"` as true.
- `getTownTemplePosition` always reads the town ID from its first argument. Lua creature and global storage accept numeric and text keys; see [Migration](MIGRATION.md#database-settings).
- `dodirectory` loads Lua files relative to the configured data directory. Pass `true` as the second argument to include subdirectories. The configured root can be a symbolic link, and links or Windows junctions below it are rejected.
- `--check` checks Lua scripts referenced by XML files in `data/npc` whose root is `<npc>`. During logout, an NPC keeps its focus on the player until the disappearance callback releases it. In NPC sales, `doPlayerRemoveItem` respects the client's *ignore equipped* option when `ignoreEquipped` is omitted.

## Built-in stability and safeguards

OTZ preserves 8.60 gameplay while focusing on security, atomic persistence, and runtime stability.

| Area | How OTZ handles it |
|---|---|
| Lua input isolation | Treats player input in books, reports, opcodes, talkactions, and NPCs strictly as text, never executable code. |
| SQL queries and escaping | Uses parameterized engine writes and safe escaping, including SQLite and LIKE wildcards. |
| Packet and map validation | Enforces strict length, item math, and container depth checks, dropping malformed sessions cleanly. |
| Atomic economy saves | Commits trades, house sales, bank transfers, offline mail, and guild wars in a single SQL transaction with rollback on error, so items and gold cannot be duplicated. |
| Database integrity | Writes complete MySQL batches, converts `encryptionType` for all accounts in one transaction, and stops safely on SQL errors. |
| Shops and NPC payments | Validates coins and collects NPC payment before delivery, with safe refunds. |
| House item preservation | Recovers movable items from removed fixed containers to the house tile or depot, or isolates the house safely. |
| Safe reloads and loops | Keeps the previous configuration if a reload fails and breaks teleport or NPC loops safely. |
| Bans and visibility | Revalidates persisted bans against the database and enforces visibility checks for invisible creatures and Ghost Mode. |
| Admin and IP limits | Restricts Admin and Manager protocols to `127.0.0.1` by default and bounds per-IP tracking tables. |
| Combat, frags, and sight | Applies 86400 s frag days, consistent skull rules, and multi-floor visibility checks. |
| Commands, logs, and encoding | Validates `/attr` and `/reload mods`, creates `logs/talkactions/` automatically, and converts Latin-1 accents safely. |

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
