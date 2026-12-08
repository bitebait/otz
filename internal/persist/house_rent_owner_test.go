// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import "testing"

func TestHouseRentOwners(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		d := worldSaveFixture(t, env)
		w := NewWorldSaveWriter(d, Config{})
		mustExec(t, d, "UPDATE `players` SET `group_id` = 3, `lastlogin` = 321, `balance` = 42, `save` = 0 WHERE `id` = 100")
		mustExec(t, d, "UPDATE `accounts` SET `premdays` = 12 WHERE `id` = 10")
		player, guild := HouseRentOwnerKey{ID: 100}, HouseRentOwnerKey{ID: 1, Guild: true}
		otherGuild := HouseRentOwnerKey{ID: 2, Guild: true}
		keys := []HouseRentOwnerKey{player, player, guild, otherGuild, {ID: 102}, {ID: 103}}
		for id := uint32(1000); id < 1300; id++ {
			keys = append(keys, HouseRentOwnerKey{ID: id}, HouseRentOwnerKey{ID: id, Guild: true})
		}
		owners, err := w.LoadHouseRentOwners(t.Context(), 0, keys)
		if err != nil || len(owners) != len(keys)-1 {
			t.Fatalf("rent owners count=%d: %v", len(owners), err)
		}
		want := HouseRentOwner{Key: player, GUID: 100, PlayerFound: true, Name: "Dono", AccountID: 10, AccountFound: true,
			GroupID: 3, PremiumDays: 12, LastLogin: 321, Balance: 42}
		if owners[player] != want {
			t.Fatalf("player = %+v, want %+v", owners[player], want)
		}
		want.Key, want.GuildFound = guild, true
		if owners[guild] != want || owners[otherGuild].GuildFound || owners[HouseRentOwnerKey{ID: 102}].PlayerFound ||
			owners[HouseRentOwnerKey{ID: 103}].PlayerFound {
			t.Fatalf("unexpected guild or player resolution: %+v %+v", owners[guild], owners[otherGuild])
		}
		owners, err = w.LoadHouseRentOwners(t.Context(), 1, []HouseRentOwnerKey{otherGuild})
		if err != nil || !owners[otherGuild].GuildFound || owners[otherGuild].PlayerFound || owners[otherGuild].GUID != 100 {
			t.Fatalf("world 1 guild = %+v: %v", owners[otherGuild], err)
		}
	})
}
