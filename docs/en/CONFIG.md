# config.lua Reference

**English** · [Español](../es/CONFIG.md) · [Português](../pt-BR/CONFIG.md)

`config.lua` defines OTZ network, database, rates, combat and optional features. Below are all **318 canonical keys** and **20 legacy aliases**, with the default value and effect.

Use `Ctrl+F` to jump to any key.

## Set it up without mistakes

1. **Automatic first run.** Without `--config`, if `config.lua` is missing, OTZ copies `config.lua.dist`. With SQLite and `sqlFile = "theforgottenserver.s3db"`, it creates the initial database file from `schemas/sqlite.sql`.
2. **Validate before opening (`--check`).** Run `./otz --check` (`.\otz.exe --check` on Windows) to validate syntax, key names, aliases and limits in read-only mode without opening ports.
3. **Restart (`*`) or live reload (`/reload config`).** An asterisk `*` in the **Key** column marks the `73` keys that apply only after you restart the server. The other `245` apply immediately: in game, run `/reload config`. Players stay connected.
4. **How `true` and `false` are written.** Keys marked `Lua boolean` in sections 10, 11 and 12 require unquoted `true` or `false` (prefer `true`/`false` everywhere in the file).
5. **Before you open the server,** check `ip`, `sqlType`, `sqlHost`, `sqlUser`, `sqlPass`, `encryptionType`, `accountManager`, `clientEncoding`, `maxConnectionsPerIP` and `maxPacketsPerSecond`.
6. **Extra variables from your datapack.** Any extra global in `config.lua` stays available to your Lua scripts through `getConfigValue("keyName")`.

## Ready-to-copy scenarios

### Quick local test (SQLite)

```lua
-- This machine only. To open the server publicly, switch to your IP or domain.
ip = "127.0.0.1"
sqlType = "sqlite"
-- File OTZ creates from schemas/sqlite.sql on first run.
sqlFile = "theforgottenserver.s3db"
encryptionType = "plain"
accountManager = true
-- Experience rate for this test. Change it for your server.
rateExperience = 5.0
-- Accents on the 8.60 client.
clientEncoding = "latin1"
```

### Public server with MySQL or MariaDB and network limits

```lua
-- Public IP or domain the client uses to connect.
ip = "203.0.113.10"
sqlType = "mysql"
sqlHost = "127.0.0.1"
-- Change the database name, user and password.
sqlDatabase = "otz"
sqlUser = "otz_server"
sqlPass = "change-this-password"
-- New server: store passwords with bcrypt.
encryptionType = "bcrypt"
maxPacketsPerSecond = 40
maxConnectionsPerIP = 10
maxConnections = 512
```

### Optional OTZ features (AutoLoot, Cast System, and `/metrics`)

```lua
autoLootEnabled = true
-- Coin item IDs from your datapack (gold, platinum, crystal). Change them if yours differ.
autoLootMoneyIds = "2148,2152,2160"
autoLootMaxItems = 10
autoLootMaxItemsPremium = 20
enableCast = true
castMaxViewers = 50
castExpBonusPercent = 5
-- Keep this on 127.0.0.1 so metrics are not exposed on the internet.
metricsListen = "127.0.0.1:9090"
slowScriptThresholdMs = 50
slowTickThresholdMs = 50
```

## CLI overrides and environment variables

### CLI flags that override `config.lua`

Options taking a value accept both `--flag VALUE` and `--flag=VALUE`. If a value contains `=`, pass it separated by a space (`--config a=b.lua`).

| Flag | What it overrides at startup |
|---|---|
| `--config FILE` | Loads a different configuration file instead of `config.lua`. |
| `--data-directory DIR` | Overrides `dataDirectory` with another datapack folder. |
| `--ip ADDRESS` | Overrides the `ip` address advertised to clients. |
| `--login-port PORT` | Overrides `loginPort`. |
| `--game-port PORT` | Overrides `gamePort`. |
| `--admin-port PORT` | Overrides `adminPort`. |
| `--manager-port PORT` | Overrides `managerPort`. |
| `--status-port PORT` | Overrides `statusPort`. |
| `--runfile FILE` | Overrides `runFile`. `0`, `false` or `no` disables it (`--runfile=0`); an empty value keeps `config.lua`. |
| `--log FILE` | Overrides `outputLog` (`0`, `false`, or `no` disables it; empty keeps `config.lua`). |
| `--closed` | Starts the server with player logins closed. |
| `--no-script` | Skips loading the main Lua script systems. |

### Mode and operation flags

These flags choose how OTZ starts. They do not replace a `config.lua` key.

| Flag | What it does |
|---|---|
| `-h`, `--help` | Shows this help. |
| `-v`, `--version` | Shows the version, build, platform and compatibility line. |
| `--check` | Read-only check of config, paths, database, Lua and the datapack. It does not open ports. |
| `--check --fix-case` | On a Linux terminal, previews each filename case rename and asks before applying it. |
| `--init-sqlite [FILE]` | Creates a SQLite database from `schemas/sqlite.sql` (default `sqlFile` or `theforgottenserver.s3db`). |
| `--no-color` | Disables ANSI colors. |
| `--admission-control-socket=PATH` | Linux only. Serves admission control on this absolute Unix socket. Off by default. |

### Useful environment variables

| Variable | What it does |
|---|---|
| `GOGC`, `GOMEMLIMIT` | Tune Go garbage-collection cadence and soft memory limit. When neither variable is set, OTZ lowers `GOGC` once after startup only if live heap exceeds `768 MiB`, keeping a floor of `60`. |
| `NO_COLOR`, `CI`, `TERM=dumb` | Disable ANSI terminal colors (non-empty `NO_COLOR` or `CI`, or `TERM=dumb`). |
| `LC_ALL`, `LC_MESSAGES`, `LANG` | Select output language for `otz --check` (checked in this order: EN, ES, or PT-BR; defaults to EN). |
| `TFS_FORCE_LOOPBACK=1` | Binds listeners to loopback for a local test, even when `ip` advertises another address. |

## Complete reference of all 318 keys

**How to read the tables.** **Key** is the name in `config.lua` (`*` means restart, as in step 3 above). **Default** is the engine value when the line is omitted (`config.lua.dist` already includes examples such as `rateExperience = 5.0`). **What it does** states the effect.

### 1. Network, ports, and server identity

| Key | Default | What it does |
|---|---|---|
| `worldId`* | `0` | Numeric world identifier (used in multi-world setups). |
| `ip`* | `"127.0.0.1"` | IP address or hostname advertised to clients on login. |
| `bindOnlyGlobalAddress`* | `true` | When `true`, binds only to the address set in `ip`; `false` listens on all interfaces. |
| `loginPort`* | `7171` | TCP port for the login server (character list). |
| `gamePort`* | `7172` | TCP port for the game server. |
| `statusPort`* | `7171` | TCP port used for server status queries. |
| `adminPort`* | `7171` | TCP port for the OTAdmin protocol (loopback-only in OTZ). |
| `managerPort`* | `7171` | TCP port for the Manager protocol (loopback-only in OTZ). |
| `serverName` | `""` | Public server name shown in status replies and messages. |
| `ownerName` | `""` | Server owner name reported in status queries. |
| `ownerEmail` | `""` | Contact email reported in status queries. |
| `url` | `""` | Official website URL reported in status queries. |
| `location` | `""` | Server region or country reported in status queries. |
| `motd` | `""` | Message of the day shown to players on the login screen. |
| `maxPlayers` | `1000` | Maximum number of players allowed online at once. |
| `loginTries` | `3` | Failed login attempts before a temporary IP lock applies (`0` disables). |
| `retryTimeout` | `30000` | Wait time (ms) before retrying login after a failed attempt. |
| `loginTimeout` | `5000` | Duration (ms) of the temporary IP lock after exceeding `loginTries`. |
| `statusTimeout` | `5000` | Minimum interval (ms) between status replies to the same IP. |
| `replaceKickOnLogin` | `true` | Kicks the previous session when the same character logs in again. |
| `forceSlowConnectionsToDisconnect` | `false` | Disconnects clients whose connection cannot keep up with outbound packets. |
| `loginOnlyWithLoginServer`* | `false` | Requires authentication through a dedicated login server before entering the game. |
| `premiumPlayerSkipWaitList` | `false` | Allows premium accounts to bypass the login queue when the server is full. |
| `autoBanishUnknownBytes` | `false` | Automatically IP-bans clients that send unknown protocol headers. |
| `managerPassword` | `""` | Password for the Manager protocol (leave empty to keep it disabled). |
| `managerLocalhostOnly` | `true` | Keeps the Manager protocol bound to `127.0.0.1` (`false` is ignored in OTZ; use an SSH tunnel or VPN). |
| `managerConnectionsLimit` | `1` | Maximum concurrent connections to the Manager protocol. |
| `managerLogs` | `false` | Logs events and commands received over the Manager protocol. |
| `adminPassword` | `""` | Password for the OTAdmin protocol (leave empty to keep it disabled). |
| `adminLocalhostOnly` | `true` | Keeps OTAdmin bound to `127.0.0.1` (`false` is ignored in OTZ; use an SSH tunnel or VPN). |
| `adminConnectionsLimit` | `1` | Maximum concurrent connections to the OTAdmin protocol. |
| `adminRequireLogin` | `true` | Requires password login before accepting OTAdmin commands. |
| `adminEncryption` | `""` | Encryption mode for the OTAdmin protocol (empty or `rsa1024xtea`). |
| `adminEncryptionData` | `""` | Key path or data used when `adminEncryption` is enabled. |
| `adminLogs` | `false` | Logs sessions and commands executed over the OTAdmin protocol. |
| `defaultPriority`* | `"high"` | Accepted for TFS 0.4 `config.lua` compatibility; no effect on the OTZ runtime. |
| `niceLevel` | `5` | Accepted for TFS 0.4 `config.lua` compatibility; set process priority through the OS instead. |
| `coresUsed` | `"-1"` | Accepted for TFS 0.4 `config.lua` compatibility; OTZ delegates CPU scheduling to the Go runtime. |
| `promptExceptionTracerErrorBox` | `true` | Accepted for TFS 0.4 `config.lua` compatibility; no effect in OTZ. |

### 2. Database, passwords (`encryptionType`/`bcrypt`), and RSA

| Key | Default | What it does |
|---|---|---|
| `sqlType`* | `"sqlite"` | Database backend: `sqlite` or `mysql` (covers MySQL and MariaDB). |
| `sqlHost`* | `"localhost"` | Hostname or IP of the MySQL or MariaDB server. |
| `sqlPort`* | `3306` | TCP port of the MySQL or MariaDB server. |
| `sqlDatabase`* | `"theforgottenserver"` | Database name used when `sqlType = "mysql"`. |
| `sqlUser`* | `"root"` | Username for connecting to MySQL or MariaDB. |
| `sqlPass`* | `""` | Password for the `sqlUser` account. |
| `sqlFile`* | `"forgottenserver.s3db"` | Path to the SQLite database file used when `sqlType = "sqlite"`. |
| `sqlKeepAlive`* | `0` | Interval (s) for SQL keep-alive checks (`0` disables). |
| `mysqlReadTimeout`* | `10` | Timeout (s) for MySQL/MariaDB read operations (`0` disables). |
| `mysqlWriteTimeout`* | `10` | Timeout (s) for MySQL/MariaDB write operations (`0` disables). |
| `startupDatabaseOptimization`* | `true` | Runs SQL table optimization during server startup. |
| `encryptionType`* | `"sha1"` | Account password format: `plain`, `md5`, `sha1`, `sha256`, `sha512`, or `bcrypt`. |
| `bcryptLegacyType`* | `""` | Legacy hash type (`plain`, `md5`, `sha1`, `sha256`, `sha512`) used to verify existing passwords when migrating to `bcrypt` without a stored marker. |
| `bcryptUpgradeOnLogin` | `false` | Automatically rehashes legacy passwords to `bcrypt` after a valid login when `encryptionType = "bcrypt"`. |
| `generateAccountSalt` | `false` | Generates a per-account random salt when creating or updating passwords on schemas with `accounts.salt`. |
| `rsaModulus`* | `""` | Custom RSA modulus (decimal) to override the default 8.60 protocol key. |
| `rsaPrime1`* | `""` | First RSA prime `p` (decimal) for a custom key. |
| `rsaPrime2`* | `""` | Second RSA prime `q` (decimal) for a custom key. |
| `rsaPrivate`* | `""` | Private RSA exponent `d` (decimal) for a custom key. |
| `rsaPublic`* | `""` | Public RSA exponent `e` (decimal) for a custom key. |

### 3. Map, directories, saves, and cleanup

| Key | Default | What it does |
|---|---|---|
| `dataDirectory`* | `"data/"` | Root folder of the datapack containing map, scripts, monsters, NPCs, and XMLs. |
| `logsDirectory`* | `"logs/"` | Directory where the server writes output, channel, admin, and manager logs. |
| `mapName`* | `"forgotten.otbm"` | Name of the `.otbm` map file loaded from `data/world/`. |
| `mapAuthor` | `"Unknown"` | Map author reported in server status queries. |
| `randomizeTiles`* | `true` | Applies visual tile randomization to matching grounds when loading the map. |
| `storeTrash`* | `true` | Tracks trash items on the map to speed up map cleanups at a small extra RAM cost. |
| `cleanProtectedZones` | `true` | Includes Protection Zone tiles during map cleanup. |
| `mailboxDisabledTowns` | `""` | Comma-separated list of town IDs where mailboxes are disabled. |
| `tileLimit` | `0` | Maximum stacked items allowed on regular tiles (`0` disables). |
| `protectionTileLimit` | `0` | Maximum stacked items allowed on Protection Zone tiles (`0` disables). |
| `houseTileLimit` | `0` | Maximum stacked items allowed on house tiles (`0` disables). |
| `globalSaveEnabled`* | `true` | Enables the scheduled daily global Server Save. |
| `globalSaveHour`* | `8` | Hour (`0`–`23`) when the daily global Server Save runs. |
| `globalSaveMinute`* | `0` | Minute (`0`–`59`) when the daily global Server Save runs. |
| `shutdownAtGlobalSave` | `false` | Shuts down the server process after the global Server Save completes. |
| `cleanMapAtGlobalSave` | `true` | Cleans loose items from the map during the global Server Save. |
| `saveGlobalStorage` | `true` | Persists global storage values to the database when saving the server. |
| `savePlayerData` | `true` | Saves player state to the database on logout and saves (`false` is only for test setups). |
| `storePlayerDirection` | `false` | Saves and restores the direction the character was facing on logout. |
| `confirmOutdatedVersion` | `true` | Requires confirmation when loading outdated map or item file versions. |
| `skipItemsVersionCheck` | `true` | Skips strict `items.otb` version checks during startup. |
| `maximumDoorLevel` | `500` | Maximum level accepted by level doors on the map. |

### 4. Rates, experience, stamina, and progression

| Key | Default | What it does |
|---|---|---|
| `experienceStages`* | `false` | Enables level-based experience stages configured in `data/XML/stages.xml`. |
| `rateExperience` | `1` | Base multiplier for experience gained from killing creatures. |
| `rateExperienceFromPlayers` | `0` | Multiplier for experience gained from killing players (`0` disables). |
| `rateSkill` | `1` | Multiplier for melee, distance, shielding, and fishing skill advancement. |
| `rateMagic` | `1` | Multiplier for Magic Level progression when spending mana. |
| `rateLoot` | `1` | Multiplier for creature loot drop chance. |
| `rateSpawn` | `1` | Multiplier for monster respawn speed across the map. |
| `rateSpawnMin` | `= rateSpawn` | Minimum respawn rate bound (`r3749`–`r3973`; also serves as fallback if `rateSpawn` is omitted). |
| `rateSpawnMax` | `= rateSpawn` | Maximum respawn rate bound (`r3749`–`r3973`; also serves as fallback if `rateSpawn` is omitted). |
| `minLevelThresholdForKilledPlayer` | `0.9` | Minimum victim-to-killer level ratio required to grant PvP experience (`0` removes the floor). |
| `maxLevelThresholdForKilledPlayer` | `1.1` | Maximum victim-to-killer level ratio allowed to grant PvP experience (`0` removes the cap). |
| `rateStaminaLoss` | `1` | Multiplier for stamina consumption during combat. |
| `rateStaminaGain` | `3` | Offline minutes required to recover 1 minute of stamina in the normal range. |
| `rateStaminaThresholdGain` | `12` | Offline minutes required to recover 1 minute of stamina in the bonus range. |
| `staminaRatingLimitTop` | `2460` | Stamina threshold (min) above which `rateStaminaAboveNormal` applies (default `2460` = 41 h). |
| `staminaRatingLimitBottom` | `840` | Stamina threshold (min) below which `rateStaminaUnderNormal` applies (default `840` = 14 h). |
| `staminaLootLimit` | `840` | Minimum stamina (min) required to receive monster loot (default `840` = 14 h). |
| `rateStaminaAboveNormal` | `1.5` | Experience multiplier applied during bonus stamina. |
| `rateStaminaUnderNormal` | `0.5` | Experience multiplier applied when stamina drops below `staminaRatingLimitBottom`. |
| `staminaThresholdOnlyPremium` | `true` | Restricts the bonus stamina experience multiplier to premium accounts. |
| `gainExperienceColor` | `215` | Color code for animated experience gain text in the 8.60 client. |
| `displaySkillLevelOnAdvance` | `false` | Includes the newly reached level in skill advance messages. |
| `freePremium` | `false` | Grants premium account benefits to all players. |
| `premiumForPromotion` | `true` | Requires a premium account to keep vocation promotion active. |
| `updatePremiumStateAtStartup` | `true` | Refreshes premium days and status in the database on startup. |
| `highscoreDisplayPlayers` | `10` | Number of players shown in each in-game highscore list. |
| `updateHighscoresAfterMinutes` | `60` | Interval (min) between automatic highscore cache refreshes (`0` disables). |
| `bankSystem` | `true` | Enables the character bank balance for houses, guilds, and NPC transactions. |

### 5. Combat, PvP, skulls, frags, and death penalty

| Key | Default | What it does |
|---|---|---|
| `worldType` | `"open"` | World PvP rule set: `open`, `optional`, or `hardcore`. |
| `protectionLevel` | `1` | Minimum character level required to engage in PvP combat. |
| `pvpTileIgnoreLevelAndVocationProtection` | `true` | Allows combat on PvP tiles (arenas) regardless of `protectionLevel` or vocation protection. |
| `pzLocked` | `60000` | Duration (ms) the attacker cannot enter a Protection Zone or log out after an unjustified attack. |
| `huntingDuration` | `60000` | Duration (ms) of the in-fight lock after dealing or taking damage. |
| `loginProtectionPeriod` | `10000` | Attack lockout duration (ms) right after login (anti-magebomb protection). |
| `stairhopDelay` | `2000` | Delay (ms) before attacking after changing floors via stairs, ramps, or holes. |
| `pushCreatureDelay` | `2000` | Minimum delay (ms) between pushing creatures. |
| `fieldOwnershipDuration` | `5000` | Duration (ms) a player remains credited for damage from a magic field they cast. |
| `stopAttackingAtExit` | `false` | Stops auto-attacking when the client drops its connection abruptly. |
| `noDamageToSameLookfeet` | `false` | Prevents PvP damage between players wearing the same boot color (`lookFeet`, common on war servers). |
| `allowFightback` | `true` | Allows an attacked player to fight back without receiving an attacker PZ lock. |
| `optionalWarAttackableAlly` | `false` | Allows attacking allies during guild wars on `optional` PvP worlds. |
| `fistBaseAttack` | `7` | Base attack power for unarmed combat (Fist Fighting). |
| `criticalHitChance` | `1` | Percentage chance (`0`–`100`) to land a physical critical hit. |
| `criticalHitMultiplier` | `1` | Damage multiplier applied when a critical hit triggers. |
| `displayCriticalHitNotify` | `false` | Shows an animated floating notice when a critical hit occurs. |
| `removeWeaponAmmunition` | `true` | Consumes ammunition (arrows, bolts, throwing stars) on ranged attacks. |
| `removeWeaponCharges` | `true` | Consumes charges from charge-based weapons on attack. |
| `removeRuneCharges` | `true` | Consumes charges from runes when cast. |
| `showHealingDamage` | `false` | Displays animated health healing numbers on players. |
| `showHealingDamageForMonsters` | `false` | Displays animated health healing numbers on monsters. |
| `healthHealingColor` | `18` | Color code for animated health healing numbers. |
| `manaHealingColor` | `112` | Color code for animated mana recovery numbers. |
| `showManaChange` | `false` | Displays animated mana gain or loss numbers on players. |
| `showManaChangeForMonsters` | `false` | Displays animated mana change numbers on monsters. |
| `addManaSpentInPvPZone` | `true` | Counts mana spent inside PvP zones toward Magic Level progression. |
| `squareColor` | `0` | Color code of the combat square drawn around an attacker. |
| `whiteSkullTime` | `900000` | Duration (ms) of the White Skull after an unjustified attack. |
| `useFragHandler` | `true` | Enables unjustified kill (frag) tracking for Red Skull, Black Skull, and bans. |
| `useBlackSkull` | `false` | Enables the Black Skull system; when `false`, exceeding frag limits triggers automatic bans. |
| `redSkullLength` | `2592000` | Duration (s) of a Red Skull (default `2592000` = 30 days). |
| `blackSkullLength` | `3888000` | Duration (s) of a Black Skull (default `3888000` = 45 days). |
| `dailyFragsToRedSkull` | `3` | Unjustified kills within the first window (`fragsFirstLimit`) to receive a Red Skull. |
| `weeklyFragsToRedSkull` | `5` | Unjustified kills within the second window (`fragsSecondLimit`) to receive a Red Skull. |
| `monthlyFragsToRedSkull` | `10` | Unjustified kills within the third window (`fragsThirdLimit`) to receive a Red Skull. |
| `dailyFragsToBlackSkull` | `= dailyFragsToRedSkull` | Additional daily frags added on top of `dailyFragsToRedSkull` to trigger a Black Skull. |
| `weeklyFragsToBlackSkull` | `= weeklyFragsToRedSkull` | Additional weekly frags added on top of `weeklyFragsToRedSkull` to trigger a Black Skull. |
| `monthlyFragsToBlackSkull` | `= monthlyFragsToRedSkull` | Additional monthly frags added on top of `monthlyFragsToRedSkull` to trigger a Black Skull. |
| `dailyFragsToBanishment` | `= dailyFragsToRedSkull` | Additional daily frags added on top of `dailyFragsToRedSkull` for auto-ban when `useBlackSkull = false`. |
| `weeklyFragsToBanishment` | `= weeklyFragsToRedSkull` | Additional weekly frags added on top of `weeklyFragsToRedSkull` for auto-ban when `useBlackSkull = false`. |
| `monthlyFragsToBanishment` | `= monthlyFragsToRedSkull` | Additional monthly frags added on top of `monthlyFragsToRedSkull` for auto-ban when `useBlackSkull = false`. |
| `fragsFirstLimit` | `86400` | Duration (s) of the first frag counting window (default `86400` = 1 day). |
| `fragsSecondLimit` | `604800` | Duration (s) of the second frag counting window (default `604800` = 7 days). |
| `fragsThirdLimit` | `2592000` | Duration (s) of the third frag counting window (default `2592000` = 30 days). |
| `blackSkulledDeathHealth` | `40` | Health points a Black Skull player respawns with after dying. |
| `blackSkulledDeathMana` | `0` | Mana points a Black Skull player respawns with after dying. |
| `deathContainerId` | `1987` | Container item ID (default `1987`, bag) given to a player who respawns without a backpack. |
| `deathListEnabled` | `true` | Records player death history in the database. |
| `deathListRequiredTime` | `60000` | Time window (ms) before death during which attackers are listed as killers. |
| `deathAssistCount` | `1` | Maximum number of extra assists recorded for a PvP death. |
| `blessings` | `true` | Enables the blessings system to reduce death penalties. |
| `blessingOnlyPremium` | `true` | Restricts blessing benefits to premium accounts. |
| `blessingReductionBase` | `30` | Base percentage reduction in item drop chance with the first blessing. |
| `blessingReductionDecrement` | `5` | Additional percentage decrement applied per extra blessing for item loss. |
| `eachBlessReduction` | `8` | Percentage reduction per blessing on experience, Magic Level, and skill loss on death. |
| `notationsToBan` | `3` | Number of rule notations that escalate to an automatic ban. |
| `warningsToFinalBan` | `4` | Number of ban warnings required to issue a final warning ban. |
| `warningsToDeletion` | `5` | Number of ban warnings that result in account deletion. |
| `banLength` | `604800` | Default duration (s) of a standard ban (default `604800` = 7 days). |
| `killsBanLength` | `604800` | Duration (s) of an unjustified-kills ban when `useBlackSkull = false`. |
| `finalBanLength` | `2592000` | Duration (s) of a final warning ban (default `2592000` = 30 days). |
| `ipBanishmentLength` | `86400` | Duration (s) of an IP ban (default `86400` = 24 h). |
| `broadcastBanishments` | `true` | Broadcasts banishments globally to all online players. |
| `maxViolationCommentSize` | `60` | Maximum character length of a rule violation comment. |
| `violationNameReportActionType` | `2` | Default action for name reports: `1` report only, `2` namelock, `3` banishment. |

### 6. Characters, Account Manager, Rookgaard, and login

| Key | Default | What it does |
|---|---|---|
| `accountManager` | `true` | Enables the in-game Account Manager to create accounts and characters (disable when using an AAC website). |
| `namelockManager` | `false` | Allows namelocked players to pick a new name through the Account Manager. |
| `generateAccountNumber` | `true` | Automatically generates a random account number in the Account Manager. |
| `newPlayerDefaultTownId` | `1` | Default town ID assigned to characters created via the Account Manager. |
| `newPlayerSpawnPosX` | `0` | Initial `X` spawn coordinate for new characters (`0` uses the temple of `newPlayerDefaultTownId`). |
| `newPlayerSpawnPosY` | `0` | Initial `Y` spawn coordinate for new characters (`0` uses the temple of `newPlayerDefaultTownId`). |
| `newPlayerSpawnPosZ` | `0` | Initial `Z` floor for new characters (`0` uses the temple of `newPlayerDefaultTownId`). |
| `newPlayerLevel` | `1` | Starting level for characters created via the Account Manager. |
| `newPlayerMagicLevel` | `0` | Starting Magic Level for characters created via the Account Manager. |
| `newPlayerChooseVoc` | `false` | Allows choosing a vocation during character creation in the Account Manager. |
| `newPlayerChooseTown` | `false` | Allows choosing the starting town during character creation in the Account Manager. |
| `onePlayerOnlinePerAccount` | `true` | Allows only one character online per account at a time. |
| `allowClones` | `0` | Allows multiple simultaneous logins on the same character (`0` disables). |
| `displayOnOrOffAtCharlist` | `false` | Shows `(Online)` or `(Offline)` next to each character in the login list. |
| `allowChangeOutfit` | `true` | Allows players to change their outfit through the client. |
| `allowChangeColors` | `true` | Allows players to customize outfit colors. |
| `allowChangeAddons` | `true` | Allows players to toggle unlocked outfit addons. |
| `disableOutfitsForPrivilegedPlayers` | `false` | Disables outfit changes for privileged staff characters. |
| `addonsOnlyPremium` | `true` | Restricts outfit addons to premium accounts. |
| `changeOutfit` | `500` | Minimum delay (ms) between outfit changes to prevent spam. |
| `ghostModeInvisibleEffect` | `false` | Displays a magic effect when toggling Ghost mode (`/ghost`). |
| `ghostModeSpellEffects` | `true` | Shows spell effects cast by characters in Ghost mode. |
| `separateVipListPerCharacter` | `false` | Keeps a separate VIP list per character instead of sharing one across the account. |
| `vipListDefaultLimit` | `20` | Maximum number of VIP contacts for free accounts. |
| `vipListDefaultPremiumLimit` | `100` | Maximum number of VIP contacts for premium accounts. |
| `useRookSystem` | `false` | Enables the Rookgaard reset system when a player drops below the minimum level. |
| `rookLevelToGetRooked` | `0` | Level at which a character is reset to Rookgaard on death (`0` disables). |
| `rookLevelToLeaveRook` | `0` | Minimum level configured to leave Rookgaard. |
| `rookTownId` | `0` | Town ID used as the Rookgaard destination. |

### 7. Houses, rent, and guilds

| Key | Default | What it does |
|---|---|---|
| `buyableAndSellableHouses` | `true` | Allows players to buy, sell, and transfer houses. |
| `houseNeedPremium` | `true` | Requires a premium account to buy or keep a house. |
| `bedsRequirePremium` | `true` | Requires a premium account to sleep in house beds. |
| `levelToBuyHouse` | `1` | Minimum character level required to buy a house. |
| `housesPerAccount` | `0` | Maximum number of houses per account (`0` means unlimited). |
| `housePriceEachSquare` | `1000` | Gold price per square meter (sqm) used to calculate house value. |
| `houseRentPeriod`* | `"monthly"` | House rent billing cycle: `daily`, `weekly`, `monthly`, `yearly`, or `never`. |
| `houseRentAsPrice` | `false` | Uses the map rent value as the house purchase price. |
| `housePriceAsRent` | `false` | Uses the calculated house purchase price as its recurring rent. |
| `houseCleanOld` | `0` | Owner inactivity time (s) after which a house is cleared automatically (`0` disables). |
| `guildHalls`* | `false` | Enables guildhalls (houses tied to guilds). |
| `useHouseDataStorage` | `true` | Saves house items as a binary blob (`house_data`) instead of individual item rows. |
| `houseDataStorage` | `"binary"` (if `useHouseDataStorage = true`) | House storage format (`binary`, `binary-tilebased`, or `relational`) used when `useHouseDataStorage` is omitted. |
| `houseProtection` | `false` | Prevents regular guests from moving items inside a house without explicit permission. |
| `houseSkipInitialRent` | `false` | Skips charging the first rent period when a house is purchased. |
| `ingameGuildManagement` | `true` | Enables in-game guild creation and management commands (`!createguild`, `!joinguild`). |
| `levelToFormGuild` | `8` | Minimum character level required to found a guild in-game. |
| `premiumDaysToFormGuild` | `0` | Minimum premium days required to create a guild (`0` disables). |
| `guildNameMinLength` | `4` | Minimum character length allowed for a guild name. |
| `guildNameMaxLength` | `20` | Maximum character length allowed for a guild name. |

### 8. Chat, channels, trade, party, depot, and items

| Key | Default | What it does |
|---|---|---|
| `maxMessageBuffer` | `4` | Chat message buffer threshold before muting a player for spam (`0` disables). |
| `prefixChannelLogs` | `""` | Filename prefix added to public channel log files. |
| `experienceShareRadiusX` | `30` | Maximum horizontal (`X`) distance between party members for shared experience. |
| `experienceShareRadiusY` | `30` | Maximum vertical (`Y`) distance between party members for shared experience. |
| `experienceShareRadiusZ` | `1` | Maximum floor (`Z`) difference between party members for shared experience. |
| `experienceShareLevelDifference` | `2/3` | Minimum level ratio relative to the highest party member for shared experience (default `2/3`). |
| `extraPartyExperienceLimit` | `20` | Maximum percentage cap for extra party shared experience bonus. |
| `extraPartyExperiencePercent` | `5` | Extra experience percentage added per additional party member. |
| `experienceShareActivity` | `120000` | Inactivity timeout (ms) without combat or healing before party shared experience pauses. |
| `tradeLimit` | `100` | Maximum number of items allowed in a player-to-player safe trade window. |
| `onBuy` | `500` | Minimum delay (ms) between NPC shop buy requests. |
| `onSell` | `500` | Minimum delay (ms) between NPC shop sell requests. |
| `defaultDepotSize` | `500` | Default depot item limit for free accounts. |
| `defaultDepotSizePremium` | `1000` | Default depot item limit for premium accounts. |
| `useCapacity` | `true` | Enables character capacity (cap) checks when picking up, buying, or receiving items. |
| `playerQueryDeepness` | `0` | Container nesting check depth for player item queries (`0` keeps default behavior). |
| `timeBetweenActions` | `200` | Minimum delay (ms) between standard item actions. |
| `timeBetweenExActions` | `1000` | Minimum delay (ms) between extended item actions (such as use-with). |
| `timeBetweenCustomActions` | `0` | Minimum delay (ms) for custom scripted actions (`0` disables). |
| `hotkeyAimbotEnabled` | `true` | Allows targeting creatures with items and runes through client hotkeys. |
| `checkCorpseOwner` | `true` | Prevents other players from opening a monster corpse before the loot owner for a short window. |
| `monsterLootMessage` | `3` | Loot message audience: `0` off, `1` party only, `2` player only, `3` party or player. |
| `monsterLootMessageType` | `25` | Client message type ID used for monster loot announcements (for example `25` for server log). |

### 9. Monsters, summons, spells, and Lua runtime

| Key | Default | What it does |
|---|---|---|
| `deSpawnRange` | `2` | Vertical floor distance beyond which a lured monster despawns. |
| `deSpawnRadius` | `50` | Radius in tiles from its spawn point beyond which a lured monster despawns. |
| `allowBlockSpawn` | `false` | Allows player presence on screen to block nearby monster respawns. |
| `monsterSpawnWalkback` | `false` | Makes monsters walk back toward their spawn point when losing target instead of immediately despawning. |
| `rateMonsterHealth` | `1` | Global multiplier for monster maximum health. |
| `rateMonsterMana` | `1` | Global multiplier for monster mana. |
| `rateMonsterAttack` | `1` | Global multiplier for monster attack damage. |
| `rateMonsterDefense` | `1` | Global multiplier for monster defense. |
| `maxPlayerSummons` | `2` | Maximum number of active summons allowed per player. |
| `teleportAllSummons` | `false` | Teleports both player and monster summons along with their master across floors or teleports. |
| `teleportPlayerSummons` | `false` | Teleports player summons along with their owner when changing floors or using teleports. |
| `formulaLevel` | `5.0` | Level divisor used in TFS 0.4 spell damage and healing formulas. |
| `formulaMagic` | `1.0` | Magic Level factor used in TFS 0.4 spell damage and healing formulas. |
| `bufferMutedOnSpellFailure` | `false` | Adds chat mute buffer pressure when a player fails to cast a spell. |
| `spellNameInsteadOfWords` | `false` | Displays the spell name instead of its spoken words when cast. |
| `emoteSpells` | `false` | Displays cast spells in orange emote text instead of standard chat. |
| `unifiedSpells` | `false` | Enables unified spell matching rules (`r3749`–`r3973` compatibility). |
| `disableLuaErrors` | `false` | Suppresses Lua script runtime error output in the console. |

### 10. Network protection, PROXY protocol, and anti-abuse (OTZ opt-in)

| Key | Default | What it does |
|---|---|---|
| `maxPacketsPerSecond`* | `0` | Per-session client packet rate cap per second (`0` disables; Lua integer). |
| `maxConnectionsPerIP`* | `0` | Maximum concurrent TCP connections per IP across all ports (`0` disables; Lua integer). |
| `maxConnections`* | `0` | Global cap on concurrent TCP connections across the server (`0` disables; Lua integer). |
| `firstPacketTimeoutMs`* | `0` | Maximum time (ms) to receive the first packet after connecting (`0` disables; Lua integer). |
| `readTimeoutMs`* | `0` | Read deadline (ms) for subsequent packets on a connection (`0` disables; Lua integer). |
| `writeTimeoutMs`* | `0` | Write deadline (ms) for sending packets to a client (`0` disables; Lua integer). |
| `proxyProtocol`* | `false` | Accepts PROXY protocol headers behind a trusted proxy (`proxyTrustedCIDRs` required; Lua boolean `true`/`false`). |
| `proxyTrustedCIDRs`* | `""` | CSV list of trusted CIDR ranges allowed to send PROXY protocol headers (e.g. `"192.0.2.10/32"`). |
| `loginBlockSameProtocol` | `false` | Rejects overlapping login attempts sent over the same connection. |
| `enforceOutfitColorMax` | `false` | Rejects outfit change packets with color indices outside the 8.60 palette. |
| `accountManagerMaxAccountsPerIP` | `0` | Maximum accounts created via Account Manager per IP within the window (`0` disables; Lua integer). |
| `accountManagerWindowSeconds` | `3600` | Rolling window duration (s, `>= 1`) for `accountManagerMaxAccountsPerIP` (Lua integer). |
| `inviteExhaustMs` | `0` | Minimum delay (ms) between party invitations to prevent spam (`0` disables; Lua integer). |
| `reservedNamePatterns` | `""` | CSV list of reserved name patterns (e.g. `"Game Master,Support"`) blocked during character creation. |
| `forbiddenNames`* | `""` | CSV list of forbidden terms in character names created via Account Manager (Lua string). |
| `deletePlayersWithMonsterName`* | `false` | Blocks creating characters whose name matches any loaded monster (Lua boolean `true`/`false`). |
| `antiAdvertising`* | `false` | Enables the chat advertising filter using terms from `antiAdvertisingList` (Lua boolean `true`/`false`). |
| `antiAdvertisingShadowMute`* | `true` (with `antiAdvertising`) | Silently hides blocked messages from other players while keeping them visible to the sender (Lua boolean `true`/`false`). |
| `antiAdvertisingList`* | `""` | CSV list of domains or phrases blocked by the anti-advertising filter (e.g. `".com,.net,.org"`). |
| `antiAdvertisingNormalize` | `false` | Normalizes accents, spacing, and obfuscated punctuation before matching `antiAdvertisingList` (Lua boolean `true`/`false`). |

### 11. AutoLoot, Cast System, and optional gameplay (OTZ opt-in)

| Key | Default | What it does |
|---|---|---|
| `autoLootEnabled`* | `false` | Enables automatic loot collection when killing monsters (Lua boolean `true`/`false`). |
| `autoLootMaxItems`* | `10` | Maximum items (`0`–`40`) allowed in the AutoLoot list for free accounts (Lua integer). |
| `autoLootMaxItemsPremium`* | `20` | Maximum items (`autoLootMaxItems`–`40`) allowed in the AutoLoot list for premium accounts (Lua integer). |
| `autoLootStorageKey`* | `9000000` | Base player storage key (`1`–`2147483647`, outside engine-reserved ranges) used by AutoLoot (Lua integer). |
| `autoLootMoneyIds`* | `""` | CSV list of currency item IDs collected automatically (e.g. `"2148,2152,2160"`; Lua string). |
| `enableCast` | `true` | Enables the built-in Cast System so spectators can watch live gameplay. |
| `castMaxViewers`* | `0` | Maximum simultaneous spectators per cast (`0`–`255`; `0` for no extra cap; Lua integer). |
| `castChatIntervalMs`* | `0` | Minimum interval (ms, `0`–`60000`) between spectator chat messages (`0` disables; Lua integer). |
| `castStableModeration`* | `false` | Tracks Cast mutes per active spectator instead of matching by IP only (Lua boolean `true`/`false`). |
| `castExpBonusPercent`* | `0` | Bonus experience percentage (`0`–`100`) granted while broadcasting on Cast (Lua integer). |
| `antiPushDelay` | `0` | Minimum delay (ms) between moving items on the ground or under the player to curb anti-push spam (`0` disables; Lua integer). |
| `useMaxAbsorbAll`* | `false` | Enables the combined damage absorption cap configured in `maxAbsorbPercent` (Lua boolean `true`/`false`). |
| `maxAbsorbPercent`* | `100` | Maximum combined damage absorption percentage (`0`–`100`) when `useMaxAbsorbAll = true` (Lua integer). |
| `monsterWalkFields`* | `false` | Allows monsters to cross damaging fields without default movement checks (applies while `monstersCanWalkInFields` is `false`; Lua boolean `true`/`false`). |
| `monstersCanWalkInFields`* | `false` | Enforces each monster's field-walk flags (`canWalkOn*`) or post-hit field bypass during pathing (takes precedence over `monsterWalkFields`; Lua boolean `true`/`false`). |
| `modifyDamageInK`* | `false` | Abbreviates large damage numbers using compact `k` notation (Lua boolean `true`/`false`). |

### 12. Observability, logs, encoding, and datapack keys (`r3777`)

| Key | Default | What it does |
|---|---|---|
| `runFile`* | `""` | File path where the running server writes its process ID. Empty, `0`, `false` or `no` disables it. |
| `outputLog`* | `""` | Console output log file (relative to `logsDirectory` or an absolute path). Empty, `0`, `false` or `no` disables it. |
| `truncateLogOnStartup`* | `true` | Clears the `outputLog` file on each startup instead of appending. |
| `displayPlayersLogging` | `true` | Logs player logins and logouts to the console. |
| `metricsListen`* | `""` | HTTP `IP:port` address for `/healthz` and `/metrics` (requires an explicit unicast IP such as `"127.0.0.1:9090"`; empty disables; Lua string). |
| `enablePprof`* | `false` | Exposes `/debug/pprof/` endpoints on the `metricsListen` HTTP server for diagnostics (Lua boolean `true`/`false`). |
| `slowScriptThresholdMs`* | `0` | Logs Lua callbacks that run longer than this duration in ms (`0` disables; Lua integer). |
| `slowTickThresholdMs`* | `0` | Logs main-loop ticks that take longer than this duration in ms (`0` disables; Lua integer). |
| `clientEncoding` | `"raw"` | Text encoding on the 8.60 wire: `"raw"` preserves original bytes; `"latin1"` converts to ISO-8859-1 for classic clients (Lua string). |
| `advancedFragList` | Datapack (`getConfigValue`) | Datapack key (`r3777`): shows the detailed frag list in the `!frags` command. |
| `deathLostPercent` | Datapack (`getConfigValue`) | Datapack key (`r3777`): base percentage of experience, Magic Level, and skills lost on death. |
| `displayGamemastersWithOnlineCommand` | Datapack (`getConfigValue`) | Datapack key (`r3777`): includes gamemasters in the `!online` command list. |
| `idleKickTime` | Datapack (`getConfigValue`) | Datapack key (`r3777`): inactivity time (ms) before kicking an idle player (e.g. `15 * 60 * 1000`). |
| `idleWarningTime` | Datapack (`getConfigValue`) | Datapack key (`r3777`): inactivity time (ms) before sending the idle kick warning (e.g. `14 * 60 * 1000`). |
| `loginMessage` | Datapack (`getConfigValue`) | Datapack key (`r3777`): welcome message shown to the player right after entering the world. |
| `maxDeathRecords` | Datapack (`getConfigValue`) | Datapack key (`r3777`): maximum number of recent deaths kept per player. |
| `reportsExpirationAfterReads` | Datapack (`getConfigValue`) | Datapack key (`r3777`): number of reads after which a rule violation report expires. |

## Legacy compatibility aliases (`r3749`–`r3973`)

To stay compatible with `config.lua` files across TFS 0.4 revisions, OTZ accepts the `20` legacy names below whenever the canonical key is not set. Running `otz --check` flags any legacy alias in use so you can migrate cleanly.

| Legacy alias | Canonical key |
|---|---|
| `newPlayerTownId` | `newPlayerDefaultTownId` |
| `showHealthChange` | `showHealingDamage` |
| `showHealthChangeForPlayers` | `showHealingDamage` |
| `showHealthChangeForMonsters` | `showHealingDamageForMonsters` |
| `healthChangeColor` | `healthHealingColor` |
| `manaChangeColor` | `manaHealingColor` |
| `showManaChangeForPlayers` | `showManaChange` |
| `ipBanLength` | `ipBanishmentLength` |
| `rateSpawnMin` (see section 4) | `rateSpawn` |
| `rateSpawnMax` (see section 4) | `rateSpawn` |
| `fragsToRedSkull` | `dailyFragsToRedSkull` |
| `fragsSecondToRedSkull` | `weeklyFragsToRedSkull` |
| `fragsThirdToRedSkull` | `monthlyFragsToRedSkull` |
| `fragsToBlackSkull` | `dailyFragsToBlackSkull` |
| `fragsSecondToBlackSkull` | `weeklyFragsToBlackSkull` |
| `fragsThirdToBlackSkull` | `monthlyFragsToBlackSkull` |
| `fragsToBanishment` | `dailyFragsToBanishment` |
| `fragsSecondToBanishment` | `weeklyFragsToBanishment` |
| `fragsThirdToBanishment` | `monthlyFragsToBanishment` |
| `fragsLimit` | `fragsFirstLimit` |
