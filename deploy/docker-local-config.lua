-- SPDX-License-Identifier: GPL-3.0-or-later

dofile("/etc/otz/defaults.lua")
ip = "127.0.0.1"
-- OTZ listens on the wildcard address in this mode and advertises only ip.
bindOnlyGlobalAddress = true
dataDirectory = "/data/data/"
logsDirectory = "/data/logs/"
sqlType = "mysql"
sqlHost = "mariadb"
sqlPort = 3306
sqlDatabase = "forgottenserver"
sqlUser = "otz"
sqlPass = assert(os.getenv("OTZ_DB_PASSWORD"))
