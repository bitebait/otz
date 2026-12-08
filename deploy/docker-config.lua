dofile("/etc/otz/site.lua")
dofile("/etc/otz/production.lua")
ip = assert(os.getenv("OTZ_PUBLIC_IP"))
bindOnlyGlobalAddress = true
loginPort = assert(tonumber(os.getenv("OTZ_LOGIN_PORT")))
gamePort = assert(tonumber(os.getenv("OTZ_GAME_PORT")))
statusPort = loginPort
dataDirectory = "/data/data/"
logsDirectory = "/data/logs/"
sqlType = "mysql"
sqlHost = "mariadb"
sqlPort = 3306
sqlDatabase = "forgottenserver"
sqlUser = "otz"
sqlPass = assert(os.getenv("OTZ_DB_PASSWORD"))
