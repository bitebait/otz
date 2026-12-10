// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"bytes"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
	lua "github.com/yuin/gopher-lua"
)

func TestCurrentVocations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vocations.xml")
	load := func(base, promotion int) *datapack.Vocations {
		t.Helper()
		content := fmt.Sprintf(`<vocations>
			<vocation id="%d" name="Ranger" fromvoc="%d"/>
			<vocation id="%d" name="Royal Ranger" fromvoc="%d"/>
			<vocation id="20" name="Warden" fromvoc="20"/>
		</vocations>`, base, base, promotion, base)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		catalog, warns, err := datapack.LoadVocations(path)
		if err != nil || len(warns) != 0 {
			t.Fatalf("vocations: %v, %v", err, warns)
		}
		return catalog
	}
	doc, err := tools.ParseXML("events.xml", []byte(`<events>
		<instant name="Ranger Test"><vocation name="Ranger"/><vocation id="20"/></instant>
		<movevent type="equip"><vocation name="Ranger"/><vocation id="20"/></movevent>
		<melee id="2376"><vocation name="Ranger"/><vocation id="20"/></melee>
	</events>`))
	if err != nil {
		t.Fatal(err)
	}
	events := make(map[string]*tools.XMLNode)
	for _, child := range doc.Root.Children {
		if child.Type == tools.ElementNode {
			events[child.Name] = child
		}
	}

	d := &Deps{Stack: luavm.NewEnvStack(os.Stderr), Vocations: load(3, 7)}
	check := func(base, promotion int32) {
		t.Helper()
		spell := newSpell()
		move := newMoveEvent(d, nil)
		weapon := newWeapon(d, nil, WeaponKindMelee)
		if !spell.configureSpell(d, events["instant"]) ||
			!move.configureEvent(events["movevent"]) || !weapon.configureEvent(events["melee"]) {
			t.Fatal("configuration of the events failed")
		}
		want := map[int32]bool{base: true, promotion: true, 20: true}
		for _, result := range []struct {
			name string
			got  map[int32]bool
		}{
			{"spell", spell.VocationMap()}, {"moveevent", move.VocEquipMap()}, {"weapon", weapon.VocationMap()},
		} {
			if !maps.Equal(result.got, want) {
				t.Errorf("%s: vocations = %v, wants %v", result.name, result.got, want)
			}
		}
		if got := move.VocationString(); got != "rangers and wardens" {
			t.Errorf("description = %q", got)
		}
	}
	check(3, 7)
	current := load(4, 8)
	d.CurrentVocations = func() *datapack.Vocations { return current }
	check(4, 8)
	current = load(9, 11)
	check(9, 11)
}

func TestTileEffectsShootTextAndSpectators(t *testing.T) {
	w := newTestWorld(t)
	w.host.cleanTileOK, w.host.tileAdd = true, enums.RET_NOERROR
	w.mustCast(t, `
		assert(doSendAnimatedText({x = 0xFFFF, y = 0, z = 0}, "hi", 5))
		assert(doSendAnimatedText({x = 5, y = 6, z = 7}, "to", 256 + 3, cid))
		assert(doSendAnimatedText({x = 5, y = 6, z = 7}, "bad", 1, `+ghostCID+`))
		assert(doSendDistanceShoot({x = 0xFFFF, y = 0, z = 0}, {x = 1, y = 2, z = 3}, 256 + 7))
		assert(doSendDistanceShoot({x = 1, y = 2, z = 3}, {x = 0xFFFF, y = 0, z = 0}, 4, cid))
		assert(getSpectators({x = 100, y = 100, z = 7}, 4294967296 - 1, 2) == nil)
		assert(doCleanTile({x = 100, y = 100, z = 7}) and doCleanTile({x = 100, y = 100, z = 7}, true))
		assert(doTileAddItemEx({x = 100, y = 100, z = 7}, doCreateItemEx(2160, 1)) == 1)
	`)
	pos := func(x, y, z uint16) string { return position.Position{X: x, Y: y, Z: z}.String() }
	want := []string{
		"AnimatedText(" + testPos.String() + `,"hi",5,all)`,
		"AnimatedText(" + pos(5, 6, 7) + `,"to",3,268435457)`,
		"AnimatedText(" + pos(5, 6, 7) + `,"bad",1,all)`,
		"DistanceShoot(" + testPos.String() + "," + pos(1, 2, 3) + ",7,all)",
		"DistanceShoot(" + pos(1, 2, 3) + "," + testPos.String() + ",4,268435457)",
		"Spectators(" + testPos.String() + ",-1,2,false)",
		"CleanTile(" + testPos.String() + ",false)", "CleanTile(" + testPos.String() + ",true)",
		"TileAddItem(" + testPos.String() + ")",
	}
	if !slices.Equal(w.host.calls, want) {
		t.Errorf("Host = %q\nwant %q", w.host.calls, want)
	}
	other := w.host.add(&fakeUnit{id: 0x10000002, name: "Other", pos: testPos})
	w.host.spectators = []Creature{w.p, other}
	w.mustCast(t, `local s = getSpectators({x = 100, y = 100, z = 7}, 3, 3, 1) assert(#s == 2 and s[1] == cid and s[2] == 0x10000002)`)
	w.host.cleanTileOK = false
	w.castBody(t, `
		assert(doCleanTile({x = 1, y = 1, z = 1}) == false)
		assert(doTileAddItemEx({x = 1, y = 1, z = 1}, 5) == false)
		assert(doTileAddItemEx({x = 100, y = 100, z = 7}, 123456) == false)
		assert(doTileAddItemEx({x = 100, y = 100, z = 7}, cid) == false)`)
	w.wantLog(t, "(luaDoCleanTile) Tile not found\n", "(luaDoTileAddItemEx) Tile not found\n", "(luaDoTileAddItemEx) Item not found\n")
}

func TestGetSpectatorsPreservesOrderAndSkipsLoggingOut(t *testing.T) {
	w := newTestWorld(t)
	leaving := w.host.add(newFakePlayer(0x10000002, "Leaving", testPos))
	leaving.loggingOut = true
	monster := w.host.add(&fakeUnit{id: 0x40000003, name: "Monster", pos: testPos, monster: true})

	for _, tc := range []struct {
		name       string
		spectators []Creature
		args       string
		query      string
		check      string
	}{
		{name: "empty", args: "0, 0", query: "0,0,false", check: "s == nil"},
		{name: "all leaving", spectators: []Creature{leaving}, args: "0, 0, 0", query: "0,0,false", check: "s == nil"},
		{name: "one", spectators: []Creature{leaving, w.p}, args: "0, 0, 1", query: "0,0,true", check: "#s == 1 and s[1] == cid"},
		{
			name: "mixed with repetition", spectators: []Creature{monster, leaving, w.p, monster},
			args: "4294967295, 2, 1", query: "-1,2,true",
			check: "#s == 3 and s[1] == 0x40000003 and s[2] == cid and s[3] == s[1] and getCreatureName(s[1]) == 'Monster'",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w.host.spectators = tc.spectators
			w.host.calls = nil
			w.mustCast(t, `local s = getSpectators({x = 100, y = 100, z = 7}, `+tc.args+`) assert(`+tc.check+`)`)
			want := []string{"Spectators(" + testPos.String() + "," + tc.query + ")"}
			if !slices.Equal(w.host.calls, want) {
				t.Errorf("host calls = %q, want %q", w.host.calls, want)
			}
		})
	}
}

func BenchmarkGetSpectators(b *testing.B) {
	for _, tc := range []struct {
		name    string
		count   int
		leaving bool
	}{
		{name: "empty"},
		{name: "filtered", count: 32, leaving: true},
		{name: "crowd", count: 128},
	} {
		b.Run(tc.name, func(b *testing.B) {
			host := newFakeHost(new(items.Catalog))
			for i := range tc.count {
				c := &fakeUnit{id: uint32(0x40000001 + i), pos: testPos, monster: true, loggingOut: tc.leaving}
				host.spectators = append(host.spectators, c)
			}
			var log bytes.Buffer
			deps := &Deps{Stack: luavm.NewEnvStack(&log), EntityLookup: host}
			in := luavm.New(luavm.Options{Stack: deps.Stack})
			in.InitState()
			defer in.Close()
			if !in.ReserveEnv() {
				b.Fatal("could not reserve script environment")
			}
			defer in.ReleaseEnv()
			api := luaAPI{d: deps}
			L := in.State()
			pos := pushPosition(L, testPos, 0)
			getSpectators := L.NewFunction(api.getSpectators)
			b.ReportAllocs()
			for b.Loop() {
				L.Push(getSpectators)
				L.Push(pos)
				L.Push(lua.LNumber(3))
				L.Push(lua.LNumber(3))
				L.Call(3, 1)
				L.Pop(1)
				host.calls = host.calls[:0]
			}
		})
	}
}

func TestNameGUIDAccountAndIPLookups(t *testing.T) {
	w := newTestWorld(t)
	w.host.byName = map[string]Creature{"Tester": w.p}
	w.host.wildcard = func(name string) (Player, enums.ReturnValue) {
		switch name {
		case "te~":
			return w.p, enums.RET_NOERROR
		case "bo~":
			return nil, enums.RET_NAMEISTOOAMBIGUOUS
		}
		return nil, enums.RET_PLAYERWITHTHISNAMEISNOTONLINE
	}
	w.host.guidByName = map[string]uint32{"Bob": 77}
	w.host.nameByGUID = map[uint32]string{77: "Bob"}
	w.host.ipByName = map[string]uint32{"Bob": 0x0100007F}
	w.host.accByName = map[string]uint32{"Bob": 1234}
	w.host.accByAccount = map[string]uint32{"bobacc": 55}
	w.mustCast(t, `
		assert(getCreatureByName("Tester") == cid and getCreatureByName("nobody") == nil)
		assert(getPlayerByNameWildcard("te~") == cid and getPlayerByNameWildcard("bo~") == nil)
		assert(getPlayerByNameWildcard("bo~", true) == `+enumNum(enums.RET_NAMEISTOOAMBIGUOUS)+` and getPlayerByNameWildcard("zz~", 1) == `+enumNum(enums.RET_PLAYERWITHTHISNAMEISNOTONLINE)+`)
		assert(getPlayerGUIDByName("Bob") == 77 and getPlayerGUIDByName("Bob", true) == 77 and getPlayerGUIDByName("x") == nil)
		assert(getPlayerNameByGUID(77) == "Bob" and getPlayerNameByGUID(77, 1, 0) == "Bob")
		assert(getPlayerNameByGUID(5, false, false) == nil)
		assert(getIpByName("Bob") == 16777343 and getIpByName("x") == 0)
		assert(getAccountIdByName("Bob") == 1234 and getAccountIdByName("x") == 0 and getAccountIdByAccount("bobacc") == 55 and getAccountIdByAccount("z") == 0)
	`)
	if want := []string{`PlayerGUIDByName("Bob",false)`, `PlayerGUIDByName("Bob",true)`, `PlayerGUIDByName("x",false)`, "PlayerNameByGUID(77,false)", "PlayerNameByGUID(77,true)", "PlayerNameByGUID(5,false)"}; !slices.Equal(w.host.calls, want) {
		t.Errorf("Host = %q", w.host.calls)
	}
	w.castBody(t, `assert(getPlayerNameByGUID(5) == nil)`)
	w.wantLog(t, "(luaGetPlayerNameByGUID) Player not found\n")
}

func TestGroupMonsterItemVocationAndWaypointInfo(t *testing.T) {
	w := newTestWorld(t)
	w.host.groups = map[uint32]*datapack.Group{3: {ID: 3, Name: "gm", Access: 4, GhostAccess: 6, ViolationReasons: 9,
		NameViolationFlags: -2, StatementViolationFlags: 5, Outfit: 75, Flags: 0xFFFFFFFF, CustomFlags: 1<<33 | 5, DepotLimitValue: 0xFFFFFFF0}}
	voc := &datapack.Vocation{ID: 2, Name: "Druid", Description: "a druid", FromVocation: 0, BaseSpeed: 220, AttackSpeed: 1500,
		GainCap: 10, Attackable: true, NeedPremium: false}
	voc.Gain[0], voc.GainTicks[0], voc.GainAmount[0] = 1, 6000, 2
	voc.Gain[1], voc.GainTicks[1], voc.GainAmount[1] = 3, 4000, 4
	voc.Gain[2], voc.GainTicks[2], voc.GainAmount[2] = 5, 120000, 6
	w.host.vocations = map[uint32]*datapack.Vocation{2: voc, 9: {ID: 9, Name: "None"}}
	w.host.promoted = map[uint32]int32{2: 6, 9: -1}
	mt := &datapack.MonsterType{Name: "rat", NameDescription: "a rat", Experience: 1<<32 | 5, Health: 20, HealthMax: 20, BaseSpeed: 200,
		IsAttackable: true, IsHostile: true, Outfit: enums.Outfit{LookType: 21},
		Summons: []datapack.MonsterSummon{{Name: "cave rat", Chance: 10, Interval: 2000, Amount: 1}},
		Loot:    []datapack.MonsterLoot{{IDs: []uint16{2148, 2152}, Count: 5, Chance: 100000, Children: []datapack.MonsterLoot{{IDs: []uint16{2160}, Count: 1}}}, {IDs: []uint16{2666}, Count: 1}},
		Attacks: []datapack.MonsterSpell{{Interval: 2000, Chance: 100, Range: 1, MinCombatValue: 0, MaxCombatValue: -20, IsMelee: true}}}
	w.host.monsters = map[string]*datapack.MonsterType{"rat": mt}
	w.host.itemIDs = map[string]uint16{"gold coin": 2148}
	w.host.waypoints = []world.Waypoint{{Name: "a", Pos: position.Position{X: 1000, Y: 2, Z: 7}}, {Name: "b", Pos: position.Position{X: 5, Y: 6, Z: 7}}}
	w.host.stage = 2.5
	w.mustCast(t, `
		local g = getGroupInfo(3)
		assert(g.id == 3 and g.name == "gm" and g.access == 4 and g.ghostAccess == 6 and g.violationReasons == 9 and g.outfit == 75)
		assert(g.nameViolationFlags == -2 and g.statementViolationFlags == 5)
		assert(g.flags == -1 and g.customFlags == 5)           -- uint64 → int32
		assert(g.depotLimit == -16)                            -- uint32 → int32
		assert(getGroupInfo(3, true).depotLimit == -16 and getGroupInfo(99) == false)
		local v = getVocationInfo(2)
		assert(v.id == 2 and v.name == "Druid" and v.description == "a druid" and v.attackSpeed == 1500 and v.baseSpeed == 220)
		assert(v.healthGain == 1 and v.healthGainTicks == 6000 and v.healthGainAmount == 2 and v.manaGain == 3 and v.manaGainTicks == 4000)
		assert(v.manaGainAmount == 4 and v.soul == 5 and v.soulTicks == 120000 and v.soulAmount == 6 and v.capacity == 10)
		assert(v.promotedVocation == 6 and v.fromVocation == 0 and v.attackable == true and v.needPremium == false)
		assert(type(v.experienceMultiplier) == "number" and getVocationInfo(9).promotedVocation == -1)
		local m = getMonsterInfo("rat")
		assert(m.name == "rat" and m.description == "a rat" and m.experience == 5 and m.health == 20 and m.hostile == true)
		assert(m.outfit.lookType == 21 and m.summons[1].name == "cave rat" and m.summons[1].interval == 2000)
		assert(m.attacks[1].speed == 2000 and m.attacks[1].maxCombatValue == -20 and m.attacks[1].isMelee == true and #m.defenses == 0)
		assert(m.loot[1].ids[2] == 2152 and m.loot[1].id == nil and m.loot[1].child[1].id == 2160 and m.loot[2].id == 2666 and m.loot[2].child == nil)
		assert(getItemIdByName("gold coin") == 2148 and getItemIdByName("nope", false) == false)
		local wl = getWaypointList()
		assert(#wl == 2 and wl[1].name == "a" and wl[1].pos == 1000)
		assert(wl[1].position.x == 1000 and wl[1].position.y == 2 and wl[1].position.z == 7)
		assert(getWaypointPosition("b").x == 5 and getWaypointPosition("zz") == false)
		assert(doWaypointAddTemporial("c", {x = 7, y = 8, z = 9}) and getWaypointPosition("c").z == 9)
		assert(getExperienceStage(8, 2.5) == 2.5 and getExperienceStage(8) == 2.5)
	`)
	if want := []string{`AddWaypoint("c",` + (position.Position{X: 7, Y: 8, Z: 9}).String() + ")", "ExperienceStage(8,2.5)", "ExperienceStage(8,1)"}; !slices.Equal(w.host.calls, want) {
		t.Errorf("Host = %q", w.host.calls)
	}
	w.castBody(t, `assert(getMonsterInfo("dragon") == false and getItemIdByName("nope") == false)`)
	w.wantLog(t, "(luaGetMonsterInfo) Monster not found\n", "(luaGetItemIdByName) Item not found\n")
}

func TestStateAndTalk(t *testing.T) {
	w := newTestWorld(t)
	w.loadTalk(t, `<talkactions>
	<talkaction words="/z;!a" access="2" log="yes" hide="yes" channel="7" event="buffer"><![CDATA[ xval = 1 ]]></talkaction>
	<talkaction words="!native" function="guildjoin" access="1"/>
	<talkaction words="!echo" event="buffer"><![CDATA[ doPlayerSendTextMessage(cid, 24, "w=" .. words .. "|p=" .. param .. "|c=" .. channel) ]]></talkaction>
	<talkaction words="!mon" event="buffer"><![CDATA[ seen = cid ]]></talkaction>
</talkactions>`, "")
	w.host.gameState, w.host.worldType, w.host.cleanedMap, w.host.upTime = 3, 2, 42, 6
	w.mustCast(t, `
		local l = getTalkActionList()
		assert(#l == 5 and l[1].words == "!a" and l[2].words == "!echo" and l[3].words == "!mon" and l[4].words == "!native" and l[5].words == "/z")
		assert(l[1].access == 2 and l[1].log == true and l[1].logged == true and l[1].hide == true and l[1].hidden == true)
		assert(l[1].functionName == "" and l[1].channel == 7 and l[2].channel == -1 and l[4].functionName == "guildjoin")
		assert(doSaveServer() == nil and doSaveServer(true) == nil and doCleanMap() == 42)
		assert(doSetGameState(0) == false and doSetGameState(8) == false and doSetGameState(7) == true and getGameState() == 3)
		assert(getWorldUpTime() == 6 and getWorldType() == 2 and setWorldType(0) == false and setWorldType(4) == false and setWorldType(3) == true)
	`)
	if want := []string{"SaveServer(false)", "SaveServer(true)", "SetGameState(7)", "SetWorldType(3)"}; !slices.Equal(w.host.calls, want) {
		t.Errorf("Host = %q", w.host.calls)
	}

	w.host.add(&fakeUnit{id: 0x10000005, name: "Rat", pos: testPos, monster: true})
	w.p.texts = nil
	w.mustCast(t, `
		assert(doCreatureExecuteTalkAction(cid, "!echo hi there") == true)
		assert(doCreatureExecuteTalkAction(0x10000005, "!mon", false, 9) == true)          -- Monsters bypass access checks
		assert(doCreatureExecuteTalkAction(cid, "!a x", false) == false)                       -- Required access 2 exceeds the fake player's 0
		assert(doCreatureExecuteTalkAction(cid, "!a x", 1, 7) == true)
	`)
	talkVM := w.m.TalkActions.Interface().State()
	if got := talkVM.GetGlobal("seen"); got != lua.LNumber(0x10000005) || talkVM.GetGlobal("xval") != lua.LNumber(1) {
		t.Errorf("seen = %v, xval = %v", got, talkVM.GetGlobal("xval"))
	}
	if got := strings.Join(w.textsOf(w.p), "|"); !strings.HasPrefix(got, "24 w=!echo|p=hi there|c=65534") {
		t.Errorf("messages = %q", got)
	}
	w.castBody(t, `assert(doCreatureExecuteTalkAction(`+ghostCID+`, "!echo") == false)`)
	w.wantLog(t, "(luaDoCreatureExecuteTalkAction) Creature not found\n")

	w.writeCreatureXML(t, `<creaturescripts>
	<event type="login" name="L1" event="script"><![CDATA[function onLogin(cid) return true end]]></event>
</creaturescripts>`)
	w.p.events = []string{"L1", "Other"}
	w.mustCast(t, `
		assert(unregisterCreatureEvent(cid, "L1") == true and unregisterCreatureEvent(cid, "L1") == false)
		assert(unregisterCreatureEvent(cid, "Other") == false and unregisterCreatureEvent(cid, "nope") == false)
		assert(registerCreatureEvent(cid, "L1") == true and registerCreatureEvent(cid, "L1") == false)
	`)
	if !slices.Equal(w.p.events, []string{"Other", "L1"}) {
		t.Errorf("events = %v", w.p.events)
	}
	w.castBody(t, `assert(unregisterCreatureEvent(`+ghostCID+`, "L1") == false)`)
	w.wantLog(t, "(luaUnregisterCreatureEvent) Creature not found\n")
}

func TestDoReloadInfoAcceptsModsAndAll(t *testing.T) {
	tests := []struct {
		name      string
		args      string
		wantCalls []string
	}{
		{"below first kind", "0", nil},
		{"above last kind with player", "24, cid", nil},
		{"weapons without player", "21", []string{"ReloadInfo(21,0)"}},
		{"config with player", "3, cid", []string{"ReloadInfo(3,268435457)"}},
		{"mods with player", "22, cid", []string{"ReloadInfo(22,268435457)"}},
		{"all with player", "23, cid", []string{"ReloadInfo(23,268435457)"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := newTestWorld(t)
			w.mustCast(t, fmt.Sprintf(`assert(doReloadInfo(%s) == %t)`, tc.args, len(tc.wantCalls) != 0))
			if !slices.Equal(w.host.calls, tc.wantCalls) {
				t.Errorf("host calls %q, want %q", w.host.calls, tc.wantCalls)
			}
		})
	}
}

func TestChatAPIs(t *testing.T) {
	w := newTestWorld(t)
	other := w.host.add(&fakeUnit{id: 0x10000002, name: "Other", pos: testPos})
	w.host.channelUsers = map[uint16][]Player{5: {w.p, other}, 8: {}}
	w.mustCast(t, `
		local u = getChannelUsers(5)
		assert(#u == 2 and u[1] == cid and u[2] == 0x10000002 and #getChannelUsers(8) == 0)
		assert(getChannelUsers(0) == false and getChannelUsers(1) == false and getChannelUsers(100) == false and getChannelUsers(65536 + 5) ~= false)
		assert(doPlayerSendChannelMessage(cid, "Author", "text", 7, 65536 + 5) == true)
		assert(doPlayerSendToChannel(cid, 0x10000002, 7, "hi", 5) == true and doPlayerSendToChannel(cid, 0x10000002, 4294967296 + 3, "hi", 6, 99) == true)
	`)
	want := []string{`SendChannelMessage("Author","text",7,5)`, "SendToChannel(268435458,7,\"hi\",5,0)", "SendToChannel(268435458,3,\"hi\",6,99)"}
	if !slices.Equal(w.p.calls, want) {
		t.Errorf("Player = %q\nwant %q", w.p.calls, want)
	}
	w.castBody(t, `
		assert(doPlayerSendChannelMessage(`+ghostCID+`, "a", "b", 1, 1) == false)
		assert(doPlayerSendToChannel(`+ghostCID+`, 0x10000002, 1, "x", 1) == false)
		assert(doPlayerSendToChannel(cid, `+ghostCID+`, 1, "x", 1) == false)`)
	if n := strings.Count(w.log.String(), "Player not found\n"); n != 2 || strings.Count(w.log.String(), "Creature not found\n") != 1 {
		t.Errorf("log:\n%s", w.log.String())
	}
}

type playerSaveHost struct {
	WorldAdminHost
	savePlayer func(shallow bool)
}

func (h playerSaveHost) SaveServer(shallow bool) { h.savePlayer(shallow) }

func TestDoSaveServerSelectsPlayerSaveMode(t *testing.T) {
	for _, tt := range []struct {
		name    string
		arg     string
		shallow bool
	}{
		{name: "omitted"},
		{name: "nil", arg: "nil"},
		{name: "false", arg: "false"},
		{name: "true", arg: "true", shallow: true},
		{name: "empty flags", arg: "0"},
		{name: "player flag", arg: "1"},
		{name: "shallow flag", arg: "2", shallow: true},
		{name: "full save flags", arg: "13"},
		{name: "combined shallow flags", arg: "15", shallow: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			database := dbtest.NewPureSchema(t)
			dbtest.AddAccount(t, database, dbtest.Account{ID: 10, Name: "Tester"})
			dbtest.AddPlayer(t, database, dbtest.Player{ID: 10, Name: "Tester", AccountID: 10})
			store := persist.New(database, persist.Config{})
			player, ok := store.LoadPlayer("Tester", false)
			if !ok {
				t.Fatal("failed to load player fixture")
			}
			player.Saving = true
			player.Balance = 50
			player.Inventory = []persist.ItemRecord{{Slot: 1, ID: 2148, Count: 3}}
			player.Storage = []persist.StorageEntry{{Key: persist.NumericStorageKey(100), Value: "saved"}}
			host := playerSaveHost{savePlayer: func(shallow bool) {
				if !store.SavePlayer(&player, false, shallow) {
					t.Fatal("failed to save player")
				}
			}}
			stack := luavm.NewEnvStack(io.Discard)
			binder := NewBinder(BinderOptions{Stack: stack})
			registerWorldAPI(&luaAPI{d: &Deps{Binder: binder, WorldAdmin: host}})
			vm := luavm.New(luavm.Options{Stack: stack, Register: binder.Register})
			vm.InitState()
			t.Cleanup(vm.Close)
			if err := vm.State().DoString(`assert(doSaveServer(` + tt.arg + `) == nil)`); err != nil {
				t.Fatal(err)
			}
			saved, ok := store.LoadPlayer("Tester", false)
			if !ok || saved.Balance != player.Balance {
				t.Fatalf("basic fields were not saved: loaded=%t balance=%d", ok, saved.Balance)
			}
			if tt.shallow {
				if len(saved.Inventory) != 0 || len(saved.Storage) != 0 {
					t.Errorf("shallow save wrote inventory=%+v or storage=%+v", saved.Inventory, saved.Storage)
				}
				return
			}
			if want := player.Inventory[0]; len(saved.Inventory) != 1 || saved.Inventory[0].Slot != want.Slot || saved.Inventory[0].ID != want.ID || saved.Inventory[0].Count != want.Count {
				t.Errorf("full save wrote inventory=%+v, want %+v", saved.Inventory, want)
			}
			if len(saved.Storage) != 1 || saved.Storage[0] != player.Storage[0] {
				t.Errorf("full save wrote storage=%+v, want %+v", saved.Storage, player.Storage)
			}
		})
	}
}
