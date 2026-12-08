-- Apply after config.lua to preserve your own map, SQL and advertised address.
-- Connection limits bound the resources used by one client and by all clients.
maxPacketsPerSecond = 40
maxConnectionsPerIP = 10  -- Raise for players sharing a public IP.
maxConnections = 512

-- Deadlines in milliseconds for the first packet, subsequent reads and writes.
firstPacketTimeoutMs = 5000
readTimeoutMs = 30000
writeTimeoutMs = 10000
loginBlockSameProtocol = true  -- Reject overlapping logins from the same connection.
enforceOutfitColorMax = true   -- Reject invalid client outfit colors.

-- Set accountManager to false when using MyAAC, Gesior or Znote for account registration.
accountManager = true
accountManagerMaxAccountsPerIP = 5
accountManagerWindowSeconds = 3600
reservedNamePatterns = "Game Master,Community Manager,Support"
forbiddenNames = "gamemaster,community manager,administrator"
deletePlayersWithMonsterName = true
inviteExhaustMs = 2000  -- Minimum time between party invitations.

-- Bound the number of items placed on a tile, including protection zones and houses.
tileLimit = 64
protectionTileLimit = 64
houseTileLimit = 64

-- Back up an existing database and verify that accounts.password can hold 60 characters.
-- Set bcryptLegacyType to the old mode only when the database has no encryption marker.
encryptionType = "bcrypt"
bcryptLegacyType = ""
bcryptUpgradeOnLogin = true  -- Rehash each legacy password after a successful login.

-- Keep metrics and profiling on loopback. Enable profiling temporarily when diagnosing issues.
metricsListen = "127.0.0.1:9090"
enablePprof = false
slowScriptThresholdMs = 50  -- Record Lua callbacks that exceed this duration.
slowTickThresholdMs = 50    -- Record dispatcher ticks that exceed this duration.

-- PROXY protocol v1/v2 only for a trusted TCP proxy. Restrict game ports to that proxy
-- at the firewall, and enter its real address or network below.
-- proxyProtocol = true
-- proxyTrustedCIDRs = "192.0.2.10/32"
