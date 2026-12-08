// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"strconv"
	"strings"

	"github.com/bitebait/otz/internal/db"
)

type storeSchema struct {
	salt, playerKey, globalKey schemaColumn
	guildCheckData             bool
	tileStore, tileStoreWorld  bool
	// killerWar is false only when the column is confirmed absent.
	// A lookup error keeps the four-column statements.
	killerWar bool
}

type schemaColumn struct {
	known, present, text bool
}

// Detect the physical schema once after boot migrations.
func detectSchema(d db.Source, cfg Config) storeSchema {
	column := func(table, name string) schemaColumn {
		typ, err := d.ColumnType(table, name)
		typ = strings.ToUpper(typ)
		return schemaColumn{known: err == nil, present: typ != "", text: strings.Contains(typ, "CHAR") || strings.Contains(typ, "TEXT")}
	}
	s := storeSchema{
		salt:      column("accounts", "salt"),
		playerKey: column("player_storage", "key"),
		globalKey: column("global_storage", "key"),
	}
	if d.Engine() == db.EngineMySQL {
		checkData := column("guilds", "checkdata")
		s.guildCheckData = checkData.present || !checkData.known
	}
	if cfg.TileBasedHouseStorage && d.TableExists("tile_store") {
		world := column("tile_store", "world_id")
		s.tileStore = world.known
		s.tileStoreWorld = world.present
	}
	// Version is shared by schemas that differ on this column, so the
	// declared type is the signal. An empty type means it is absent.
	war := column("killers", "war")
	s.killerWar = war.present || !war.known
	return s
}

func storageKey(r db.Result, column schemaColumn) (uint32, bool) {
	if !column.text {
		return uint32(r.Int("key")), true // getDataInt (int32) becomes a uint32 key.
	}
	raw := string(r.Blob("key"))
	n, err := strconv.ParseUint(raw, 10, 32)
	return uint32(n), err == nil && raw == strconv.FormatUint(n, 10)
}

// For VARCHAR storage, preserve keys outside the uint32 domain, including
// alternate spellings of numeric keys.
func storageKeyFilter(engine db.Engine, column schemaColumn) string {
	if !column.text {
		return ""
	}
	if engine == db.EngineMySQL {
		return " AND `key` <> '' AND `key` NOT REGEXP '[^0-9]' AND (`key` = '0' OR `key` NOT LIKE '0%') AND (LENGTH(`key`) < 10 OR (LENGTH(`key`) = 10 AND `key` <= '4294967295'))"
	}
	return " AND `key` = CAST(CAST(`key` AS INTEGER) AS TEXT) AND CAST(`key` AS INTEGER) BETWEEN 0 AND 4294967295"
}

func storageKeyParam(column schemaColumn, key uint32) any {
	if column.text {
		return strconv.FormatUint(uint64(key), 10)
	}
	return int64(key)
}
