// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"github.com/bitebait/otz/internal/db"
)

type storeSchema struct {
	salt                      schemaColumn
	playerKey, globalKey      storageSchema
	guildCheckData            bool
	tileStore, tileStoreWorld bool
	// killerWar is false only when the column is confirmed absent.
	// A lookup error keeps the four-column statements.
	killerWar bool
}

type schemaColumn struct {
	known, present bool
}

// Detect the physical schema once after boot migrations.
func detectSchema(d db.Source, cfg Config) storeSchema {
	column := func(table, name string) schemaColumn {
		typ, err := d.ColumnType(table, name)
		return schemaColumn{known: err == nil, present: typ != ""}
	}
	layout := cfg.StorageLayout
	if layout == nil {
		schemaDB := db.SchemaDiagnostics(d)
		detected := detectStorageLayout(schemaDB)
		detected.prepare(schemaDB)
		detected.attachLegacyCoordinator(schemaDB)
		layout = &detected
	}
	s := storeSchema{salt: column("accounts", "salt"), playerKey: layout.player, globalKey: layout.global}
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
