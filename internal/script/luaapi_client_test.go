// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/enums"
)

type clientPlayer struct {
	*fakeUnit
	connected bool
	os        enums.OperatingSystem
	outputs   []clientOutput
}

type clientHost struct {
	*fakeHost
	player *clientPlayer
}

func TestHasPlayerClientAndOtclientQueries(t *testing.T) {
	player := &clientPlayer{fakeUnit: newFakePlayer(0x10000001, "Tester", testPos)}
	host := &fakeHost{units: map[uint32]*fakeUnit{0x10000002: {id: 0x10000002, monster: true}}}
	run, log := clientLuaFixture(t, player, host)
	player.connected = true
	player.os = enums.CLIENTOS_WINDOWS
	run("assert(hasPlayerClient(tostring(cid) .. '.5') == true and isPlayerUsingOtclient(cid) == false)")
	for _, os := range []enums.OperatingSystem{
		enums.CLIENTOS_OTCLIENT_LINUX, enums.CLIENTOS_OTCLIENT_WINDOWS, enums.CLIENTOS_OTCLIENT_MAC, 0x0D,
	} {
		player.os = os
		run(`
			assert(hasPlayerClient(cid) == true and isPlayerUsingOtclient(cid) == true)
			assert(select("#", isPlayerUsingOtclient(cid)) == 1)
		`)
	}
	player.connected = false
	run(`
		assert(hasPlayerClient(cid) == false and isPlayerUsingOtclient(cid) == true)
		assert(isPlayerUsingOtclient(0x10000099) == false)
		assert(isPlayerUsingOtclient(0x10000002) == false)
	`)
	if log.Len() != 0 {
		t.Fatalf("silent queries produced a log:\n%s", log)
	}

	run(`
		assert(hasPlayerClient(0x10000099) == false)
		assert(hasPlayerClient(0x10000002) == false)
	`)
	const diagnostic = "(internalGetPlayerInfo) Player not found when requesting player info #34\n"
	if n := strings.Count(log.String(), diagnostic); n != 2 {
		t.Fatalf("missing CID diagnostics per creature = %d, want 2:\n%s", n, log)
	}
}
