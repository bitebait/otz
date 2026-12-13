// SPDX-License-Identifier: GPL-3.0-or-later

package world

import "github.com/bitebait/otz/internal/persist"

// SetPersistence wires all world persistence ports to the same backend.
func (g *Game) SetPersistence(store interface {
	persist.AccountAuth
	persist.PlayerDirectory
	persist.PlayerRecords
	persist.WorldMetadata
	persist.Moderation
	persist.HouseRecords
	persist.GuildRecords
}) {
	g.saves.transfer, _ = store.(worldTransferWriter)
	g.Accounts = store
	g.Directory = store
	g.Players = store
	g.Metadata = store
	g.Moderation = store
	g.invalidateHouseSaves()
	g.HouseRecords = store
	g.GuildRecords = store
}
