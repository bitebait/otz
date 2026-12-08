// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/enums"
)

type partnerCall struct {
	cid  uint32
	guid uint32
}

type partyIconCall struct {
	kind  string
	cid   uint32
	value uint32
}

type partnerShieldHost struct {
	*fakeHost
	minutes  int32
	partners []partnerCall
	shields  map[uint32]enums.PartyShields
	icons    []partyIconCall
	pairs    [][2]uint32
}

func TestPartnerShieldAndWorldTimeLua(t *testing.T) {
	d, log := realDeps(t)
	const player, other, monster = 0x10000001, 0x10000002, 0x40000001
	host := &partnerShieldHost{
		fakeHost: &fakeHost{units: map[uint32]*fakeUnit{
			player:  newFakePlayer(player, "Tester", testPos),
			other:   newFakePlayer(other, "Partner", testPos),
			monster: {id: monster, monster: true},
		}},
		shields: map[uint32]enums.PartyShields{player: enums.SHIELD_YELLOW, other: enums.SHIELD_WHITEBLUE},
	}
	setTestPorts(d, host)
	NewScriptRuntime(d)
	in := d.newInterface("World time and partner API")
	in.InitState()
	defer in.CloseState()

	run := func(code string) {
		t.Helper()
		if !in.LoadBuffer("local cid, other, monster = 0x10000001, 0x10000002, 0x40000001\n" + code) {
			t.Fatalf("Lua: %s\n%s", code, log)
		}
	}
	log.Reset()
	for _, tc := range []struct{ at, hours, minutes int32 }{
		{0, 0, 0}, {60, 0, 60}, {61, 1, 1}, {1440, 23, 60},
	} {
		host.minutes = tc.at
		run(fmt.Sprintf(`
			assert(select('#', getWorldTime()) == 1 and getWorldTime() == %d)
			local t = getTibiaTime()
			assert(t.hours == %d and t.minutes == %d)
		`, tc.at, tc.hours, tc.minutes))
	}
	run(`
		assert(select('#', doPlayerSetPartner(cid, '4294967303.75')) == 1)
		assert(doPlayerSetPartner(cid, true) == true)
		assert(doPlayerSetPartner(cid, 0) == true)
		assert(doPlayerSetPartner(monster, 7) == false)
		assert(doPlayerSetPartner(0, 7) == false)
	`)
	if want := []partnerCall{{player, 7}, {player, 1}, {player, 0}}; !slices.Equal(host.partners, want) {
		t.Fatalf("partner calls = %v, want %v", host.partners, want)
	}

	run(`
		assert(getCreaturePartyShield(cid) == 4)
		assert(getCreaturePartyShield(cid, nil) == 4)
		assert(getCreaturePartyShield(cid, 4294967296) == 4)
		assert(getCreaturePartyShield(cid, '4563402754.5') == 3)
		assert(getCreaturePartyShield(monster, other) == 2)
		assert(doCreatureSetPartyShield(monster, '4294967553.9') == true)
		assert(getCreaturePartyShield(monster) == 257)
		assert(getCreaturePartyShield(cid, monster) == 257)
		assert(doCreatureSetPartyShield(monster, 257) == true)
		assert(doCreatureSetPartyShield(monster, -1) == true)
		assert(getCreaturePartyShield(monster) == 4294967295)
		assert(getCreaturePartyShield(cid, monster) == 4294967295)
		assert(doCreatureSetSkullType(monster, -1.9) == true)
		assert(doCreatureSetSkullType(cid, true) == true)
		assert(getCreaturePartyShield(cid, 0x40000099) == false)
		assert(getCreaturePartyShield(0x40000099, other) == false)
		assert(doCreatureSetPartyShield(0x40000099, 1) == false)
		assert(doCreatureSetSkullType(0x40000099, 1) == false)
	`)
	if want := [][2]uint32{{player, other}, {monster, other}, {player, monster}, {player, monster}}; !slices.Equal(host.pairs, want) {
		t.Fatalf("shield pairs = %v, want %v", host.pairs, want)
	}
	want := []partyIconCall{
		{"shield", monster, 257},
		{"shield", monster, 257},
		{"shield", monster, 0xffffffff},
		{"skull", monster, 0xffffffff},
		{"skull", player, 1},
	}
	if !slices.Equal(host.icons, want) {
		t.Fatalf("icon calls = %v, want %v", host.icons, want)
	}
	for diagnostic, count := range map[string]int{
		"(luaDoPlayerSetPartner) Player not found":         2,
		"(luaGetCreaturePartyShield) Creature not found":   2,
		"(luaDoCreatureSetPartyShield) Creature not found": 1,
		"(luaDoCreatureSetSkullType) Creature not found":   1,
	} {
		if n := strings.Count(log.String(), diagnostic); n != count {
			t.Fatalf("log count for %q = %d, want %d:\n%s", diagnostic, n, count, log)
		}
	}
}

func TestPartnerShieldAndWorldTimeLuaWithoutPorts(t *testing.T) {
	d, log := realDeps(t)
	setTestPorts(d, &fakeHost{})
	NewScriptRuntime(d)
	in := d.newInterface("World time and partner API without ports")
	in.InitState()
	defer in.CloseState()

	if !in.LoadBuffer(`
		for _, name in ipairs({
			'getWorldTime', 'doPlayerSetPartner', 'getCreaturePartyShield',
			'doCreatureSetPartyShield', 'doCreatureSetSkullType'
		}) do
			local ok, err = pcall(_G[name])
			assert(not ok and tostring(err):find(name, 1, true), name)
		end
	`) {
		t.Fatalf("named stub missing:\n%s", log)
	}
}
