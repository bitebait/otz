// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"fmt"
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/world"
)

type profileFake struct {
	freeCap           float64
	light             enums.LightInfo
	weapon            *world.Item
	weaponIgnoreAmmo  []bool
	nameDesc, special string
	lossSkill, saving bool
	lastLoad          int64
	rates             [enums.SKILL__LAST + 1]float64
}

func TestPlayerProfileLossLightAndDescription(t *testing.T) {
	w := newTestWorld(t)
	w.p.freeCap = 4294967308.75
	w.p.light = enums.LightInfo{Level: 4294967295, Color: 215}
	w.p.weapon = w.host.g.CreateItem(2148, 3)
	w.p.weapon.SetActionID(123)
	w.host.Tile(testPos).InternalAddItem(w.p.weapon)
	w.p.loss[0] = 4294967295
	w.p.lastLoad = 1700000000123
	for skill := range w.p.rates {
		w.p.rates[skill] = float64(skill) + 0.25
	}
	w.assemble(t, fmt.Sprintf("local cid = %d\n", w.p.ID())+`
		assert(getPlayerFreeCap(cid) == 4294967308)
		local level, color = getPlayerLight(cid)
		assert(level == 4294967295 and color == 215 and select("#", getPlayerLight(cid)) == 2)
		local empty = getPlayerWeapon(cid)
		assert(empty.uid == 0 and empty.itemid == 0 and empty.type == 0 and empty.actionid == 0)
		local weapon = getPlayerWeapon(cid, -1)
		assert(weapon.uid > 0 and weapon.itemid == 2148 and weapon.type == 3 and weapon.actionid == 123)
		assert(getThing(weapon.uid).itemid == 2148)
		assert(doPlayerSetNameDescription(cid, "First") and doPlayerSetNameDescription(cid, " and second"))
		assert(getPlayerNameDescription(cid) == "First and second")
		assert(doPlayerSetSpecialDescription(cid, "before") and doPlayerSetSpecialDescription(cid, "after"))
		assert(getPlayerSpecialDescription(cid) == "after")
		assert(getPlayerLossPercent(cid, 256) == 4294967295 and getPlayerLossPercent(cid, 255) == false)
		assert(getPlayerLossSkill(cid) == false and doPlayerSetLossSkill(cid, -2) and getPlayerLossSkill(cid))
		assert(doPlayerSetLossSkill(cid, "0") and getPlayerLossSkill(cid) == false)
		assert(isPlayerSaving(cid) == false and doPlayerSwitchSaving(cid) and isPlayerSaving(cid))
		assert(doPlayerSwitchSaving(cid) and isPlayerSaving(cid) == false)
		assert(getPlayerLastLoad(cid) == 1700000000123)
		local rates = getPlayerRates(cid)
		for skill = 0, 8 do assert(rates[skill] == skill + 0.25) end
		assert(rates[9] == nil)
		rates[0] = 9
		assert(getPlayerRates(cid)[0] == 0.25)
		assert(getPlayerWeapon(0) == nil)
		assert(getPlayerLight(0) == false and select("#", getPlayerLight(0)) == 1)
		assert(getPlayerFreeCap(0) == false and getPlayerLastLoad(0) == false)
		assert(getPlayerNameDescription(0) == false and doPlayerSetNameDescription(0, "") == false)
		assert(getPlayerSpecialDescription(0) == false and doPlayerSetSpecialDescription(0, "") == false)
		assert(getPlayerLossPercent(0, 0) == false and doPlayerSetLossSkill(0, 1) == false)
		assert(getPlayerLossSkill(0) == false and doPlayerSwitchSaving(0) == false and isPlayerSaving(0) == false)
		assert(getPlayerRates(0) == false)
	`)
	if !slices.Equal(w.p.weaponIgnoreAmmo, []bool{false, true}) {
		t.Fatalf("ignoreAmmo = %v", w.p.weaponIgnoreAmmo)
	}
	w.wantLog(t, "(luaGetPlayerWeapon) Player not found", "Player not found when requesting player info #10",
		"Player not found when requesting player info #35")
}
