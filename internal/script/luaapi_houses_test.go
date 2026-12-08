// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/world"
)

func TestHouseAndTownAPIs(t *testing.T) {
	w, _, _ := houseWorld(t, 100, "", "")
	w.host.houseOfGUID = map[uint32]uint32{100: 1}
	w.host.houses = []HouseRef{{1, 2}, {2, 3}, {3, 2}, {4, 5}}
	w.host.towns = []TownRef{{1, "Thais"}, {2, "Carlin"}, {3, "carlin"}}
	w.host.housesKnown = map[uint32]bool{1: true}
	w.host.auctions = true
	w.host.setOwner = func(h, o uint32, clean bool) (bool, bool) { return o != 0, h == 1 }
	w.mustCast(t, `
		assert(getHouseByPlayerGUID(100) == 1 and getHouseByPlayerGUID(7) == nil)
		local a, b = getTownHouses(2), getTownHouses()
		assert(#a == 2 and a[1] == 1 and a[2] == 3 and a[3] == nil)
		assert(#b == 4 and getTownHouses(9)[1] == nil)
		local n = 0
		for i, id in ipairs(getTownHouses(3)) do
			assert(i == 1 and id == 2)
			n = n + 1
		end
		assert(n == 1)
		assert(setHouseAccessList(1, 0x100, "Visitor") == true and setHouseOwner(1, 5) == true and setHouseOwner(1, 0, false) == false)
		assert(doCleanHouse(1) == true and doCleanHouse(9) == false and doUpdateHouseAuctions() == true)
		assert(getTownId("CARLIN") == 2 and getTownId("nope") == false and getTownName(3) == "carlin" and getTownName(9) == false)
		local l = getTownList()
		assert(#l == 3 and l[2].id == 2 and l[2].name == "Carlin")
	`)
	if want := []string{`SetHouseAccessList(1,256,"Visitor")`, "SetHouseOwner(1,5,true)", "SetHouseOwner(1,0,false)", "CleanHouse(1)", "CleanHouse(9)"}; !slices.Equal(w.host.calls, want) {
		t.Errorf("Host = %q", w.host.calls)
	}
	w.castBody(t, `assert(setHouseAccessList(99, 1, "x") == false and setHouseOwner(99, 1) == false)`)
	if n := strings.Count(w.log.String(), "House not found\n"); n != 2 {
		t.Errorf("log:\n%s", w.log.String())
	}
}

func TestGuildAPIs(t *testing.T) {
	w := newTestWorld(t)
	other := w.host.add(&fakeUnit{id: 0x10000002, name: "Other", pos: testPos})
	other.emblem = enums.EMBLEM_BLUE
	w.p.emblem = enums.EMBLEM_GREEN
	w.host.guildIDs = map[string]uint32{"Clan": 4}
	w.host.motds = map[uint32]string{4: "Bem-vindos"}
	w.host.guildAdd, w.host.emblemFor = 3, enums.EMBLEM_RED
	w.mustCast(t, `
		assert(doPlayerSetGuildId(cid, 4) == true and doPlayerSetGuildId(cid, 0) == false)
		assert(doPlayerSetGuildLevel(cid, 3) == true and doPlayerSetGuildLevel(cid, 2, 9) == true and doPlayerSetGuildNick(cid, "n") == true)
		assert(getGuildId("Clan") == 4 and getGuildId("x") == false and getGuildMotd(4) == "Bem-vindos" and getGuildMotd(5) == false)
		assert(doGuildAddEnemy(4, 5, 77, 1) == 3 and doGuildRemoveEnemy(4, 5) == 3)
		assert(getCreatureGuildEmblem(cid) == 1 and getCreatureGuildEmblem(cid, 0x10000002) == 2 and getCreatureGuildEmblem(cid, 0) == 1)
		assert(doCreatureSetGuildEmblem(cid, 4294967296 + 3) == true)
	`)
	want := []string{"SetPlayerGuildID(268435457,4)", "SetPlayerGuildID(268435457,0)", "SetPlayerGuildLevel(268435457,3,0)", "SetPlayerGuildLevel(268435457,2,9)",
		`SetPlayerGuildNick(268435457,"n")`, "GuildAddEnemy(4,5,77,1)", "GuildRemoveEnemy(4,5)", "GuildEmblemFor(268435457,268435458)", "SetGuildEmblem(268435457,3)"}
	if !slices.Equal(w.host.calls, want) {
		t.Errorf("Host = %q\nwant %q", w.host.calls, want)
	}
	w.castBody(t, `
		assert(getCreatureGuildEmblem(cid, `+ghostCID+`) == false and getCreatureGuildEmblem(`+ghostCID+`) == false)
		assert(doCreatureSetGuildEmblem(`+ghostCID+`, 1) == false and doPlayerSetGuildNick(`+ghostCID+`, "x") == false)`)
	if n := strings.Count(w.log.String(), "Creature not found\n"); n != 3 || strings.Count(w.log.String(), "Player not found\n") != 1 {
		t.Errorf("log:\n%s", w.log.String())
	}
}

func TestGuildWarSide(t *testing.T) {
	w := newTestWorld(t)
	w.host.guildAdd = 3
	w.mustCast(t, `
		assert(doGuildAddEnemy(4, 5, 7, 0) == 3)
		assert(doGuildAddEnemy(4, 5, 8, 1) == 3)
		assert(doGuildAddEnemy(4, 5, 9, nil) == 3)
		assert(doGuildAddEnemy(4, 5, 10, 2) == false)
		assert(doGuildAddEnemy(4, 5, 10, -1) == false)
		assert(doGuildAddEnemy(4, 5, 10, 4294967296) == false)
	`)
	w.host.guildAdd = 0
	w.mustCast(t, `assert(doGuildAddEnemy(4, 5, 11, 1) == 0)`)
	want := []string{"GuildAddEnemy(4,5,7,0)", "GuildAddEnemy(4,5,8,1)", "GuildAddEnemy(4,5,9,0)", "GuildAddEnemy(4,5,11,1)"}
	if !slices.Equal(w.host.calls, want) {
		t.Errorf("calls to World = %v, want %v", w.host.calls, want)
	}
}

func TestGuildMotd(t *testing.T) {
	w := newTestWorld(t)
	w.p.events = []string{"GuildMotd"}
	w.p.guildID = 4
	w.host.motds = map[uint32]string{4: "Bem-vindos", 5: ""}
	pa := new(world.Player)
	w.hooks.OnJoinChannel(pa, 5, nil)
	w.hooks.OnJoinChannel(pa, 0, nil)
	if delays := w.sched.drain(); !slices.Equal(delays, []int64{150}) {
		t.Fatalf("delays = %v", delays)
	}
	if want := []string{`SendChannelMessage("","Message of the Day: Bem-vindos",` + itoaClass(enums.MessageClasses(enums.SPEAK_CHANNEL_W)) + `,0)`}; !slices.Equal(w.p.calls, want) {
		t.Errorf("Player = %q\nwant %q", w.p.calls, want)
	}
	w.p.calls, w.p.guildID = nil, 5
	w.hooks.OnJoinChannel(pa, 0, nil)
	if len(w.sched.pending) != 0 {
		t.Errorf("an empty MOTD should not schedule delivery: %d", len(w.sched.pending))
	}
	if w.log.Len() != 0 {
		t.Errorf("log:\n%s", w.log.String())
	}
}
