// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

type clientOutput struct {
	kind  string
	value uint8
	pos   position.Position
	text  string
}

func TestMapMarkTutorialAndExtendedOpcode(t *testing.T) {
	player := &clientPlayer{
		fakeUnit:  newFakePlayer(0x10000001, "Tester", testPos),
		connected: true,
		os:        enums.CLIENTOS_OTCLIENT_LINUX,
	}
	run, log := clientLuaFixture(t, player, &fakeHost{})
	run(`
		assert(doPlayerSendTutorial(tostring(cid) .. '.5', 0x1F2) == true)
		local pos = {x = 65537, y = -2, z = 65799, stackpos = 999}
		assert(doPlayerAddMapMark(cid, pos, 0x183) == true)
		assert(doPlayerAddMapMark(cid, pos, 1, 123) == true)
		assert(doPlayerAddMapMark(cid, pos, 2, "X\000Y") == true)
		local function justTrue(...)
			assert(select("#", ...) == 1 and (...) == true)
		end
		justTrue(doPlayerSendExtendedOpcode(cid, 0x100000045, "X\000Y"))
		justTrue(doPlayerSendExtendedOpcode(cid, -1, 12.5))
	`)
	player.connected = false
	run(`
		assert(hasPlayerClient(cid) == false and isPlayerUsingOtclient(cid) == true)
		assert(doPlayerSendTutorial(cid, true) == true)
		assert(doPlayerAddMapMark(cid, false, 0) == true)
		assert(doPlayerSendExtendedOpcode(cid, 7, "") == true)
	`)
	if log.Len() != 0 {
		t.Fatalf("valid CID produced a log:\n%s", log)
	}

	run(`
		local missing = 0x10000099
		assert(hasPlayerClient(missing) == false and isPlayerUsingOtclient(missing) == false)
		assert(doPlayerSendTutorial(missing, 1) == false)
		assert(doPlayerAddMapMark(missing, {x = 1, y = 2, z = 3}, 4) == false)
		assert(doPlayerSendExtendedOpcode(missing, 5, "X") == false)
	`)
	wantedDiagnostics := []string{
		"(internalGetPlayerInfo) Player not found when requesting player info #34\n",
		"(luaDoPlayerSendTutorial) Player not found\n",
		"(luaDoPlayerAddMapMark) Player not found\n",
	}
	for _, diagnostic := range wantedDiagnostics {
		if !strings.Contains(log.String(), diagnostic) {
			t.Errorf("log missing diagnostic %q:\n%s", diagnostic, log)
		}
	}
	if n := strings.Count(log.String(), "Player not found"); n != len(wantedDiagnostics) {
		t.Errorf("%d diagnostics for a missing CID, want %d:\n%s", n, len(wantedDiagnostics), log)
	}

	pos := position.Position{X: 1, Y: 65534, Z: 263}
	want := []clientOutput{
		{kind: "tutorial", value: 0xF2},
		{kind: "marker", value: 0x83, pos: pos},
		{kind: "marker", value: 1, pos: pos, text: "123"},
		{kind: "marker", value: 2, pos: pos, text: "X"},
		{kind: "extended", value: 0x45, text: "X"},
		{kind: "extended", value: 0xFF, text: "12.5"},
		{kind: "tutorial", value: 1},
		{kind: "marker"},
		{kind: "extended", value: 7},
	}
	if !slices.Equal(player.outputs, want) {
		t.Fatalf("messages sent by the script = %+v, want %+v", player.outputs, want)
	}
}
