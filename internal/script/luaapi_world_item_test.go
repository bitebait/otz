// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
)

type itemTeleportCall struct {
	id              uint16
	at, destination position.Position
}

type searchCall struct {
	from, to                     position.Position
	fromIsCreature, toIsCreature bool
}

type worldItemHost struct {
	*fakeHost
	creatureKinds  []uint32
	creates        []uint16
	teleports      []itemTeleportCall
	teleportRet    enums.ReturnValue
	teleportParent bool
	parents        map[*world.Item]*world.Item
	raidItems      map[*world.Item]bool
	raidReleases   int
	searches       []searchCall
}

func newWorldItemLua(t *testing.T) (*worldItemHost, func(string), func() string) {
	t.Helper()
	d, log := realDeps(t)
	host := &worldItemHost{
		fakeHost:  newFakeHost(d.Items.(*items.Catalog)),
		parents:   map[*world.Item]*world.Item{},
		raidItems: map[*world.Item]bool{},
	}
	setTestPorts(d, host)
	NewScriptRuntime(d)
	in := d.newInterface("World and item API")
	in.InitState()
	t.Cleanup(func() { in.CloseState() })
	log.Reset()

	run := func(code string) {
		t.Helper()
		if !in.LoadBuffer(code) {
			t.Fatalf("Lua: %s\n%s", code, log)
		}
	}
	return host, run, log.String
}

func TestWorldQueriesLua(t *testing.T) {
	host, run, log := newWorldItemLua(t)
	run(`
		local level, color = getWorldLight()
		assert(level == 256 and color == 0xd7 and select('#', getWorldLight()) == 2)
		assert(getWorldCreatures() == 3)
		assert(getWorldCreatures(true) == 8)
		assert(getWorldCreatures('4294967298.75') == 5)
		assert(getWorldCreatures(3) == 4294967295)
		assert(getWorldCreatures(-1) == false and getWorldCreatures(4) == false)
	`)
	if want := []uint32{0, 1, 2, 3}; !slices.Equal(host.creatureKinds, want) {
		t.Fatalf("count selectors = %v, want %v", host.creatureKinds, want)
	}
	if got := log(); got != "" {
		t.Fatalf("unexpected diagnostics:\n%s", got)
	}
}

func TestCreateTeleportLua(t *testing.T) {
	host, run, log := newWorldItemLua(t)
	if err := host.g.LoadTile(testPos, 0, 0, []otbm.ItemData{{ID: 103}}); err != nil {
		t.Fatal(err)
	}
	host.teleportRet, host.teleportParent = enums.RET_NOERROR, true
	run(`
		local at = {x = 65636, y = 100, z = 7, stackpos = 11}
		local dest = {x = 684, y = 999, z = 65544, stackpos = 12}
		assert(doCreateTeleport(0, dest, {x = 101, y = 100, z = 7}) == false)
		assert(doCreateTeleport(0, dest, at) == false)
		assert(doCreateTeleport(2376, dest, at) == false)
		local uid = doCreateTeleport('4295034219.5', dest, at)
		assert(type(uid) == 'number' and getThing(uid).itemid == 1387)
	`)
	host.teleportRet, host.teleportParent = enums.RET_NOTPOSSIBLE, false
	run(`assert(doCreateTeleport(1387, {x=684,y=999,z=8}, {x=100,y=100,z=7}) == false)`)
	host.teleportRet = enums.RET_NOERROR
	run(`
		local function create() return doCreateTeleport(1387, {x=684,y=999,z=8}, {x=100,y=100,z=7}) end
		local count, item = select('#', create()), create()
		assert(count == 1 and item == nil)
	`)
	if want := []uint16{0, 2376, 1387, 1387, 1387, 1387}; !slices.Equal(host.creates, want) {
		t.Fatalf("create calls = %v, want %v", host.creates, want)
	}
	want := itemTeleportCall{1387, testPos, position.Position{X: 684, Y: 999, Z: 8}}
	if wantCalls := []itemTeleportCall{want, want, want, want}; !slices.Equal(host.teleports, wantCalls) {
		t.Fatalf("teleport calls = %v, want %v", host.teleports, wantCalls)
	}
	if got := strings.Count(log(), "(luaDoCreateTeleport) Tile not found"); got != 1 {
		t.Fatalf("tile diagnostic count = %d:\n%s", got, log())
	}
}

func TestItemRelationsLua(t *testing.T) {
	host, run, log := newWorldItemLua(t)
	run(`
		assert(getItemParent(0) == nil and doItemRaidUnref(0) == false)
		local bag = doCreateItemEx(1988)
		local cash = doCreateItemEx(2148, 3)
		local parent = getItemParent(cash)
		assert(parent.uid == 0 and parent.itemid == 0 and parent.type == 0 and parent.actionid == 0)
		assert(doAddContainerItemEx(bag, cash) == RETURNVALUE_NOERROR)
		parent = getItemParent(cash + 4294967296)
		assert(parent.uid == bag and parent.itemid == 1988)
		assert(doItemRaidUnref(bag) == false)
		assert(doItemRaidUnref(cash) == true and doItemRaidUnref(cash) == false)
		assert(getItemParent(cash).uid == bag and getThing(cash).itemid == 2148)
	`)
	if host.raidReleases != 1 {
		t.Fatalf("raid releases = %d, want 1", host.raidReleases)
	}
	for _, fn := range []string{"luaGetItemParent", "luaDoItemRaidUnref"} {
		if got := strings.Count(log(), "("+fn+") Item not found"); got != 1 {
			t.Fatalf("diagnostic count for %s = %d:\n%s", fn, got, log())
		}
	}
}

func TestSearchStringLua(t *testing.T) {
	host, run, log := newWorldItemLua(t)
	run(`
		local from = {x=65636,y=100,z=7,stackpos=2}
		local to = {x=102,y=103,z=6,stackpos=4}
		assert(getSearchString(from, to) == 'is above ')
		assert(getSearchString(from, to, true) == 'is above ')
		assert(getSearchString(from, to, '4294967296', '-0.75') == 'is above ')
		assert(getSearchString(from, to, false, '-2.75') == 'is above ')
		assert(getSearchString(false, to) == false)
		assert(getSearchString(from, {x=65536,y=1,z=6}) == false)
	`)
	to := position.Position{X: 102, Y: 103, Z: 6}
	want := []searchCall{
		{testPos, to, false, false}, {testPos, to, true, false},
		{testPos, to, true, false}, {testPos, to, false, true},
	}
	if !slices.Equal(host.searches, want) {
		t.Fatalf("search calls = %v, want %v", host.searches, want)
	}
	if got := strings.Count(log(), "(luaGetSearchString) wrong position(s) specified."); got != 2 {
		t.Fatalf("position diagnostic count = %d:\n%s", got, log())
	}
}
