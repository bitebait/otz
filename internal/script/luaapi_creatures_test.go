// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
	lua "github.com/yuin/gopher-lua"
)

func TestCreatureConditionFourthArgumentSelectsSlot(t *testing.T) {
	w := newTestWorld(t)
	w.p.conds[[2]uint32{8, 3}] = true
	w.p.conds[[2]uint32{4194304, 0}] = true
	w.p.condSlots = map[[3]int64]bool{
		{8, 3, -1}:       true,
		{4194304, 0, -1}: true,
	}
	cases := []struct {
		name string
		body string
		want bool
		log  string
	}{
		{"two arguments use sub-id zero", `_ok = getCreatureCondition(0x10000001, 8)`, false, ""},
		{"three arguments ignore the slot", `_ok = getCreatureCondition(0x10000001, 8, 3)`, true, ""},
		{"fourth argument keeps the creature id", `_ok = getCreatureCondition(0x10000001, 8, 3, 99)`, false, ""},
		{"default slot matches", `_ok = getCreatureCondition(0x10000001, 8, 3, -1)`, true, ""},
		{"alias uses the same arguments", `_ok = hasCreatureCondition(0x10000001, 8, 3, -1)`, true, ""},
		{"missing creature still logs", `_ok = getCreatureCondition(0x10000099, 8, 3, -1)`, false, "(luaGetCreatureCondition) Creature not found\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := w.run(t, tc.body)
			in := w.m.CreatureEvents.Interface()
			if in.GlobalBool("_ok", !tc.want) != tc.want {
				t.Fatalf("result = %v, want %v", in.GlobalBool("_ok", !tc.want), tc.want)
			}
			if tc.log == "" && got != "" || tc.log != "" && !strings.Contains(got, tc.log) {
				t.Fatalf("log = %q, want %q", got, tc.log)
			}
		})
	}
}

func TestPlayerGhostFourArgumentCallFindsInvisible(t *testing.T) {
	w := newTestWorld(t)
	const gamemaster = 4194304
	w.p.conds[[2]uint32{gamemaster, 0}] = true
	w.p.condSlots = map[[3]int64]bool{{gamemaster, 0, -1}: true}
	got := w.run(t, `
		local CONDITION_GAMEMASTER = 4194304
		local GAMEMASTER_INVISIBLE = 0
		local CONDITIONID_DEFAULT = -1
		function isPlayerGhost(cid)
			return getCreatureCondition(cid, CONDITION_GAMEMASTER, GAMEMASTER_INVISIBLE, CONDITIONID_DEFAULT)
		end
		_ghost = isPlayerGhost(0x10000001)
	`)
	in := w.m.CreatureEvents.Interface()
	if !in.GlobalBool("_ghost", false) {
		t.Fatal("invisible gamemaster was not reported")
	}
	if strings.Contains(got, "Creature not found") {
		t.Fatalf("log = %q", got)
	}
	w.p.conds = map[[2]uint32]bool{}
	w.p.condSlots = map[[3]int64]bool{}
	got = w.run(t, `_ghost = isPlayerGhost(0x10000001)`)
	if in.GlobalBool("_ghost", true) || strings.Contains(got, "Creature not found") {
		t.Fatalf("ghost=%v log=%q", in.GlobalBool("_ghost", true), got)
	}
}

func TestLoginFalseKicksAndLogoutCancels(t *testing.T) {
	w := newTestWorld(t)
	w.writeCreatureXML(t, `<creaturescripts>
	<event type="login" name="Deny" event="buffer"><![CDATA[ _result = false ]]></event>
	<event type="logout" name="Stay" event="buffer"><![CDATA[ doPlayerSendTextMessage(cid, 24, "forced=" .. tostring(forceLogout)) _result = false ]]></event>
</creaturescripts>`)
	if w.hooks.OnLogin(nil) {
		t.Error("OnLogin should return false when an event vetoes login")
	}
	w.p.texts = nil
	if w.hooks.OnLogout(nil, true) {
		t.Error("OnLogout should return false when the event cancels logout")
	}
	if got := w.textsOf(w.p); len(got) != 1 || got[0] != "24 forced=true" {
		t.Errorf("logout messages = %q", got)
	}
}

func TestLuaRegisterCreatureEvent(t *testing.T) {
	w := newTestWorld(t)
	w.run(t, `
		_a = registerCreatureEvent(0x10000001, "Idle")
		_b = registerCreatureEvent(0x10000001, "Idle")
		_c = registerCreatureEvent(0x10000001, "Missing Event")
	`)
	in := w.m.CreatureEvents.Interface()
	if !in.GlobalBool("_a", false) || in.GlobalBool("_b", true) || in.GlobalBool("_c", true) {
		t.Errorf("a=%v b=%v c=%v", in.GlobalBool("_a", false), in.GlobalBool("_b", true), in.GlobalBool("_c", true))
	}
	if strings.Join(w.p.events, ",") != "Idle" {
		t.Errorf("events = %v", w.p.events)
	}
}

func TestCreatureEventExecutors(t *testing.T) {
	w := newTestWorld(t)
	events, caster := w.m.CreatureEvents, w.p
	t.Cleanup(events.Close)
	state, stack := events.Interface().State(), w.d.Stack
	target := w.host.add(newFakePlayer(0x80000002, "Target", testPos))
	state.SetGlobal("expectedTarget", lua.LNumber(target.ID()))
	var seenPosition position.Position
	state.SetGlobal("observeEventPosition", state.NewFunction(func(*lua.LState) int {
		seenPosition = w.d.envOf(stack.Env()).realPos
		return 0
	}))
	state.SetGlobal("resolvesEventUID", state.NewFunction(func(L *lua.LState) int {
		_, found := w.d.envOf(stack.Env()).getThingByUID(uint32(L.CheckNumber(1)))
		L.Push(lua.LBool(found))
		return 1
	}))
	groundPos := position.New(101, 102, 8)
	w.tile(groundPos, 0)
	tile := w.host.g.Map.TileAt(groundPos)
	tile.Ground().SetActionID(4100)
	emptyPos := position.New(104, 105, 9)
	if err := w.host.g.LoadTile(emptyPos, 0, 0, nil); err != nil {
		t.Fatal(err)
	}
	empty := w.host.g.Map.TileAt(emptyPos)
	old := enums.Outfit{LookType: 65535, LookTypeEx: 258, LookHead: 1, LookBody: 2, LookLegs: 128, LookFeet: 255, LookAddons: 0}
	current := enums.Outfit{LookType: 128, LookTypeEx: 65534, LookHead: '6', LookBody: '7', LookLegs: '8', LookFeet: '9', LookAddons: '0'}

	for _, tc := range []struct {
		name, kind, callback, params, check string
		invoke                              func(*CreatureEvent) bool
		checkGroundLookup                   bool
	}{
		{"direction", "direction", "onDirection", "cid, old, current", "old == 6 and current == 3",
			func(ev *CreatureEvent) bool { return ev.executeDirection(caster, position.NORTHWEST, position.WEST) }, false},
		{"outfit", "outfit", "onOutfit", "cid, old, current", `old.lookType == 65535 and old.lookTypeEx == 258
			and old.lookHead == 1 and old.lookBody == 2 and old.lookLegs == 128
			and old.lookFeet == 255 and old.lookAddons == 0
			and current.lookType == 128 and current.lookTypeEx == 65534 and current.lookHead == 54
			and current.lookBody == 55 and current.lookLegs == 56
			and current.lookFeet == 57 and current.lookAddons == 48`,
			func(ev *CreatureEvent) bool { return ev.executeOutfit(caster, old, current) }, false},
		{"stats", "statschange", "onStatsChange", "cid, attacker, type, combat, value",
			"attacker == expectedTarget and type == 3 and combat == 4294967295 and value == -2147483648",
			func(ev *CreatureEvent) bool { return ev.executeStatsChange(caster, target, 3, -1, -2147483648) }, false},
		{"stats_without_attacker", "statschange", "onStatsChange", "cid, attacker, type, combat, value",
			"attacker == 0 and type == 0 and combat == 128 and value == 27",
			func(ev *CreatureEvent) bool { return ev.executeStatsChange(caster, nil, 0, enums.COMBAT_HEALING, 27) }, false},
		{"area", "areacombat", "onAreaCombat", "cid, ground, position, aggressive",
			`ground.uid ~= 0 and ground.itemid == 103 and ground.type == 0 and ground.actionid == 4100
				and position.x == 101 and position.y == 102
			and position.z == 8 and position.stackpos == 0 and aggressive == true`,
			func(ev *CreatureEvent) bool { return ev.executeCombatArea(caster, tile, true) }, true},
		{"area_without_ground", "areacombat", "onAreaCombat", "cid, ground, position, aggressive",
			`ground.uid == 0 and ground.itemid == 0 and ground.type == 0 and ground.actionid == 0
			and position.x == 104 and position.y == 105 and position.z == 9 and position.stackpos == 0 and aggressive == false`,
			func(ev *CreatureEvent) bool { return ev.executeCombatArea(caster, empty, false) }, false},
		{"combat", "combat", "onCombat", "cid, target", "target == expectedTarget",
			func(ev *CreatureEvent) bool { return ev.executeCombat(caster, target) }, false},
		{"attack", "attack", "onAttack", "cid, target", "target == expectedTarget",
			func(ev *CreatureEvent) bool { return ev.executeAttack(caster, target) }, false},
		{"attack_without_target", "attack", "onAttack", "cid, target", "target == 0",
			func(ev *CreatureEvent) bool { return ev.executeAttack(caster, nil) }, false},
		{"follow", "follow", "onFollow", "cid, target", "target == expectedTarget",
			func(ev *CreatureEvent) bool { return ev.executeFollow(caster, target) }, false},
	} {
		for _, mode := range []string{"script", "buffer"} {
			name := tc.name + "_" + mode
			t.Run(name, func(t *testing.T) {
				body := `observeEventPosition()
					assert(cid == 268435457 and getCreatureName(cid) == "Tester")
					assert(` + tc.check + `)
	`
				if tc.checkGroundLookup {
					body += "assert(resolvesEventUID(ground.uid) == expectedGroundLookup, 'temporary ground UID lookup')\n"
				}
				body += `calls = calls + 1
					if failRuntime then error('creature event runtime failure') end
`
				buffer := mode == "buffer"
				wantPosition := caster.Position()
				state.SetGlobal("expectedGroundLookup", lua.LBool(!buffer))
				if buffer {
					wantPosition = position.Position{}
					body += "_result = decision"
				} else {
					arity := strconv.Itoa(strings.Count(tc.params, ",") + 1)
					body = "function " + tc.callback + "(...)\nassert(select('#', ...) == " + arity + ")\nlocal " +
						tc.params + " = ...\n" + body + "return decision\nend"
				}
				xml := fmt.Sprintf(`<event name="%s" type="%s" event="%s"><![CDATA[%s]]></event>`, name, tc.kind, mode, body)
				doc, err := tools.ParseXML("lua-l3.xml", []byte(xml))
				if err != nil || !events.ParseEventNode(doc.Root, "", false) {
					t.Fatalf("event registration: %v, %s", err, w.log)
				}
				ev := events.GetEventByName(name)
				for _, result := range []struct {
					decision   lua.LValue
					fail, want bool
				}{
					{decision: lua.LTrue, want: true},
					{decision: lua.LFalse},
					{decision: lua.LNil, want: buffer},
					{decision: lua.LFalse, fail: true, want: buffer},
				} {
					w.log.Reset()
					state.SetGlobal("calls", lua.LNumber(0))
					state.SetGlobal("decision", result.decision)
					state.SetGlobal("failRuntime", lua.LBool(result.fail))
					state.SetGlobal("_result", lua.LFalse)
					top := state.GetTop()
					seenPosition = position.Position{X: 0xFFFF}
					got := tc.invoke(ev)
					if seenPosition != wantPosition {
						t.Errorf("script environment position = %v, want %v", seenPosition, wantPosition)
					}
					if got != result.want || state.GetGlobal("calls") != lua.LNumber(1) ||
						stack.Depth() != 0 || state.GetTop() != top || strings.Contains(w.log.String(), "creature event runtime failure") != result.fail {
						t.Fatalf("return %v, want %v, calls %v, depth %d: %s", got, result.want,
							state.GetGlobal("calls"), stack.Depth(), w.log)
					}
				}
			})
		}
	}

	t.Run("reservation_exhausted", func(t *testing.T) {
		for i := 0; i < luavm.MaxEnvDepth; i++ {
			if !stack.Reserve() {
				t.Fatal("failed to reserve a control environment")
			}
			defer stack.Release()
		}
		for _, mode := range []string{"script", "buffer"} {
			w.log.Reset()
			ev := events.GetEventByName("area_" + mode)
			if ev.executeCombatArea(caster, tile, true) || stack.Depth() != luavm.MaxEnvDepth ||
				!strings.Contains(w.log.String(), "CreatureEvent::executeAreaCombat] Call stack overflow.") {
				t.Fatalf("no free environment (%s): depth %d, %s", mode, stack.Depth(), w.log)
			}
		}
	})
}

func TestReportBugAndExtendedOpcode(t *testing.T) {
	w := newTestWorld(t)
	w.p.guid, w.p.pos = 4242, testPos
	w.p.events = nil
	w.mustCast(t, `assert(registerCreatureEvent(cid, "ReportBug") == false)`)
	w.hooks.OnReportBug(new(world.Player), "bug")
	if len(w.db.queries) != 0 {
		t.Fatalf("an unregistered event should not be stored: %q", w.db.queries)
	}
	w.mustCast(t, `assert(registerCreatureEvent(cid, "SaveReportBug") == true)`)
	w.hooks.OnReportBug(new(world.Player), "it's a bug")
	if len(w.db.queries) != 1 || !strings.HasPrefix(w.db.queries[0], "INSERT INTO `server_reports`") ||
		!strings.Contains(w.db.queries[0], ", 4242, 100, 100, 7, ") || !strings.HasSuffix(w.db.queries[0], "'it's a bug')") {
		t.Errorf("SQL = %q", w.db.queries)
	}
	if got := w.textsOf(w.p); len(got) != 1 || !strings.HasPrefix(got[0], itoaClass(enums.MSG_EVENT_DEFAULT)+" Your report has been sent to ") {
		t.Errorf("response = %q", got)
	}
	w.p.events = []string{"ExtendedOpcode"}
	w.hooks.OnExtendedOpcode(new(world.Player), 1, "pt")
	w.hooks.OnExtendedOpcode(new(world.Player), 99, "x")
	if w.log.Len() != 0 {
		t.Errorf("log:\n%s", w.log.String())
	}
}

func TestStorageAtoi(t *testing.T) {
	w := newTestWorld(t)
	w.mustCast(t, `
		assert(doCreatureSetStorage(cid, -1, "  +4294967297tail"))
		assert(getCreatureStorage(cid, 4294967295) == 1)
		assert(doCreatureSetStorage(cid, 2, "4294967296"))
		assert(getCreatureStorage(cid, 2) == "4294967296")
		assert(doCreatureSetStorage(cid, 3, "0"))
		assert(getCreatureStorage(cid, 3) == 0)
		assert(doCreatureSetStorage(cid, 4, "00"))
		assert(getCreatureStorage(cid, 4) == "00")
		assert(getCreatureStorage(cid, 5) == -1)
	`)
}

func TestLuaStorageKeyIdentityAndValidation(t *testing.T) {
	w := newTestWorld(t)
	w.run(t, `
		local cid = 0x10000001
		assert(doCreatureSetStorage(cid, "1", "numeric"))
		assert(doCreatureSetStorage(cid, "01", "padded"))
		assert(doCreatureSetStorage(cid, "-1", "literal"))
		assert(doCreatureSetStorage(cid, -1.75, "wrapped"))
		assert(getCreatureStorage(cid, 1) == "numeric")
		assert(getCreatureStorage(cid, "01") == "padded")
		assert(getCreatureStorage(cid, "-1") == "literal")
		assert(getCreatureStorage(cid, 4294967295) == "wrapped")
		assert(doCreatureSetStorage(cid, "01"))
		assert(getCreatureStorage(cid, "01") == -1)
		assert(getCreatureStorage(cid, 1) == "numeric")
		assert(doCreatureSetStorage(cid, 1000, "quest"))
		assert(getCreatureStorage(cid, "1000") == "quest")
		assert(doCreatureSetStorage(cid, 1000, nil))
		assert(getCreatureStorage(cid, "1000") == -1)
		assert(doSetStorage(0, "zero"))
		assert(doCreatureSetStorage(cid, 0, "zero"))
		for _, key in ipairs({false, {}, "", "a" .. string.char(0), string.char(255),
			string.rep("a", 33), math.huge, -math.huge, 0/0, 2^63}) do
			assert(getStorage(key) == false and doSetStorage(key, "invalid") == false)
			assert(getCreatureStorage(cid, key) == false and doCreatureSetStorage(cid, key, "invalid") == false)
		end
		assert(getStorage() == false and doSetStorage(nil, 1) == false)
		assert(getCreatureStorage(cid) == false and doCreatureSetStorage(cid, nil, 1) == false)
		assert(getStorage(0) == "zero" and getCreatureStorage(cid, 0) == "zero")
	`)
}

func TestLuaStorageDisabledByScope(t *testing.T) {
	w := newTestWorld(t)
	monster := w.host.add(&fakeUnit{id: 0x40000001, name: "Rat", monster: true})
	w.d.PlayerTextStorageDisabled = true
	w.d.GlobalTextStorageDisabled = true
	w.run(t, `
		local player, monster = 0x10000001, 0x40000001
		assert(doSetStorage("text", "value") == false and doSetStorage("text", nil) == false)
		assert(doCreatureSetStorage(player, "text", "value") == false)
		assert(doCreatureSetStorage(player, "text") == false)
		assert(getStorage("text") == -1 and getCreatureStorage(player, "text") == -1)
		assert(doSetStorage("7", "value") and doCreatureSetStorage(player, "7", "value"))
		assert(getStorage(7) == "value" and getCreatureStorage(player, 7) == "value")
		assert(doCreatureSetStorage(monster, "text", "value"))
		assert(getCreatureStorage(monster, "text") == "value")
	`)
	if value, ok := monster.StorageByKey("text"); !ok || value != "value" {
		t.Fatalf("monster storage = %q, %t", value, ok)
	}
}

func TestLuaCreatureStorageCString(t *testing.T) {
	w := newTestWorld(t)
	w.p.SetStorageByKey("1", "abc\x00tail")
	w.p.SetStorageByKey("2", "0\x00tail")
	w.p.SetStorageByKey("3", "12\x0034")
	w.mustCast(t, `
		assert(getCreatureStorage(cid, 1) == "abc")
		assert(getCreatureStorage(cid, 2) == "0")
		assert(getCreatureStorage(cid, 3) == 12)
	`)
}

func TestLuaStorage(t *testing.T) {
	w := newTestWorld(t)
	cid := "0x10000001"
	w.run(t, `
		_a = getCreatureStorage(`+cid+`, 5)
		_b = doCreatureSetStorage(`+cid+`, 5, "42")
		_c = getCreatureStorage(`+cid+`, 5)
		doCreatureSetStorage(`+cid+`, 5, "abc")
		_d = getCreatureStorage(`+cid+`, 5)
		doCreatureSetStorage(`+cid+`, 5, "0")
		_e = getCreatureStorage(`+cid+`, 5)
		doCreatureSetStorage(`+cid+`, 5, "007x")
		_f = getCreatureStorage(`+cid+`, 5)
		doCreatureSetStorage(`+cid+`, 6, 99)
		_g = getCreatureStorage(`+cid+`, 6)
		_h = doCreatureSetStorage(`+cid+`, 5, nil)
		_i = getCreatureStorage(`+cid+`, 5)
		doCreatureSetStorage(`+cid+`, 6)
		_j = getCreatureStorage(`+cid+`, 6)
		_k = getCreatureStorage(`+cid+`, "text")
	`)
	want := map[string]string{"_a": "-1", "_b": "true", "_c": "42", "_d": "abc", "_e": "0", "_f": "7", "_g": "99", "_h": "true", "_i": "-1", "_j": "-1", "_k": "-1"}
	for k, v := range want {
		got := w.globalStr(k)
		if k == "_b" || k == "_h" {
			got = map[bool]string{true: "true", false: "false"}[w.m.CreatureEvents.Interface().GlobalBool(k, false)]
		}
		if got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	if len(w.p.storage) != 0 {
		t.Errorf("storage = %v", w.p.storage)
	}

	got := w.run(t, `
		_a = getCreatureStorage(0x10000099, 1)
		_b = doCreatureSetStorage(0x10000099, 1, "x")
		_c = registerCreatureEvent(0x10000099, "Idle")
	`)
	for _, f := range []string{"luaGetCreatureStorage", "luaDoCreatureSetStorage", "luaRegisterCreatureEvent"} {
		if !strings.Contains(got, "("+f+") Creature not found\n") {
			t.Errorf("log missing the error for %s:\n%s", f, got)
		}
	}
	if w.m.CreatureEvents.Interface().GlobalBool("_a", true) {
		t.Error("nonexistent creature should return false")
	}
}

type onlinePlayersHost struct {
	*fakeHost
	players []Player
}

func TestPlayersByIP(t *testing.T) {
	w := newTestWorld(t)
	w.p.ip = 0xF32A00C0
	sameIP := w.host.add(newFakePlayer(0x10000004, "SameIP", testPos))
	otherSubnet := w.host.add(newFakePlayer(0x10000003, "OtherSubnet", testPos))
	sameSubnet := w.host.add(newFakePlayer(0x10000002, "SameSubnet", testPos))
	sameIP.ip, otherSubnet.ip, sameSubnet.ip = w.p.ip, 0xF32B00C0, 0xA62A00C0
	setTestPorts(w.d, onlinePlayersHost{w.host, []Player{sameIP, otherSubnet, sameSubnet, w.p}})

	w.mustCast(t, `
		local function check(got, ...)
			local want = {...}
			assert(type(got) == "table" and got[0] == nil and #got == #want)
			for i = 1, #want do
				assert(got[i] == want[i])
			end
		end

		local ip = 0xF32A00C0
		check(getPlayersByIp(ip), cid, 0x10000004)
		check(getPlayersByIp(ip + 0x100000000, -1), cid, 0x10000004)
		check(getPlayersByIp(ip, 0x00FFFFFF), cid, 0x10000002, 0x10000004)
		check(getPlayersByIp(ip, 0), cid, 0x10000002, 0x10000003, 0x10000004)
		check(getPlayersByIp(ip, nil), cid, 0x10000002, 0x10000003, 0x10000004)
		check(getPlayersByIp(0x012A00C0))
	`)

	sameIP.removed = true
	w.mustCast(t, `
		local exact = getPlayersByIp(0xF32A00C0)
		assert(#exact == 1 and exact[1] == cid)
		local all = getPlayersByIp(0xF32A00C0, 0)
		assert(#all == 3 and all[1] == cid and all[2] == 0x10000002 and all[3] == 0x10000003)
	`)
}

func TestPlayerTimeWidths(t *testing.T) {
	w := newTestWorld(t)
	w.mustCast(t, `
		assert(doPlayerSetIdleTime(cid, 4294967373.875))
		assert(getPlayerIdleTime(cid) == 77)
		assert(doPlayerSetIdleTime(cid, -1.875))
		assert(getPlayerIdleTime(cid) == 4294967295)
		assert(doPlayerSetSkullEnd(cid, "4294967303.875", 4))
		assert(getPlayerSkullEnd(cid) == 4294967303)
		assert(doPlayerSetSkullEnd(cid, -1.875, 4))
		assert(getPlayerSkullEnd(cid) == 0)
	`)
}

func TestLuaPlayerInfo(t *testing.T) {
	w := newTestWorld(t)
	w.p.accountManager, w.p.lastLogin, w.p.idleTime, w.p.skullEnd, w.p.sex = 3, 1700000000, 1234, 99, 1
	w.run(t, `
		_am = getPlayerAccountManager(0x10000001)
		_ll = getPlayerLastLogin(0x10000001)
		_it = getPlayerIdleTime(0x10000001)
		_se = getPlayerSkullEnd(0x10000001)
		_sx = getPlayerSex(0x10000001)
		_sf = getPlayerSex(0x10000001, 1)
		_ow = doPlayerSendOutfitWindow(0x10000001)
		_si = doPlayerSetIdleTime(0x10000001, 77)
		_ss = doPlayerSetSkullEnd(0x10000001, -5, 4)
		_l1 = doPlayerSetLossPercent(0x10000001, 4, 12)
		_l2 = doPlayerSetLossPercent(0x10000001, 5, 12)
		_tm = doPlayerSendTextMessage(0x10000001, 21, "hi")
	`)
	in := w.m.CreatureEvents.Interface()
	for k, v := range map[string]float64{"_am": 3, "_ll": 1700000000, "_it": 1234, "_se": 99, "_sx": 1, "_sf": 1} {
		if got := in.GlobalDouble(k, -1); got != v {
			t.Errorf("%s = %v, want %v", k, got, v)
		}
	}
	if w.p.outfits != 1 || w.p.idleTime != 77 {
		t.Errorf("outfits=%d idle=%d", w.p.outfits, w.p.idleTime)
	}
	if len(w.p.skullEndSet) != 1 || w.p.skullEndSet[0] != (skullSet{0, enums.SKULL_RED}) {
		t.Errorf("skullEnd = %+v", w.p.skullEndSet)
	}
	if w.p.loss[enums.LOSS_ITEMS] != 12 || len(w.p.loss) != 1 {
		t.Errorf("loss = %v", w.p.loss)
	}
	if in.GlobalBool("_l2", true) || !in.GlobalBool("_l1", false) {
		t.Error("doPlayerSetLossPercent should accept 4 and return false for 5")
	}
	if got := w.textsOf(w.p); len(got) != 1 || got[0] != "21 hi" {
		t.Errorf("text = %q", got)
	}

	got := w.run(t, `_x = getPlayerAccountManager(0x10000099) _y = getPlayerIdleTime(1) _z = doPlayerSendTextMessage(1, 1, "x")`)
	for _, line := range []string{
		"(internalGetPlayerInfo) Player not found when requesting player info #37\n",
		"(internalGetPlayerInfo) Player not found when requesting player info #33\n",
		"(luaDoPlayerSendTextMessage) Player not found\n",
	} {
		if !strings.Contains(got, line) {
			t.Errorf("log missing %q:\n%s", line, got)
		}
	}
}

func TestLuaFlagsAndConditions(t *testing.T) {
	w := newTestWorld(t)
	w.p.flags[enums.PlayerFlags(7)] = true
	w.p.customFlags[enums.PlayerCustomFlags(2)] = true
	w.p.conds[[2]uint32{8, 3}] = true
	w.p.skull = enums.SKULL_GREEN
	w.p.noMove = true
	other := w.host.add(newFakePlayer(0x10000002, "Other", testPos))
	other.skull = enums.SKULL_BLACK
	got := w.run(t, `
		_f1 = getPlayerFlagValue(0x10000001, 7)
		_f2 = getPlayerFlagValue(0x10000001, 8)
		_f3 = getPlayerFlagValue(0x10000001, 48)
		_c1 = getPlayerCustomFlagValue(0x10000001, 2)
		_c2 = getPlayerCustomFlagValue(0x10000001, 26)
		_k1 = getCreatureCondition(0x10000001, 8, 3)
		_k2 = getCreatureCondition(0x10000001, 8)
		_s1 = getCreatureSkullType(0x10000001)
		_s2 = getCreatureSkullType(0x10000001, 0x10000002)
		_s3 = getCreatureSkullType(0x10000001, 0x10000099)
		_nm = getCreatureNoMove(0x10000001)
		_ic = isCreature(0x10000002)
		_in = isCreature(0x10000099)
	`)
	in := w.m.CreatureEvents.Interface()
	for k, v := range map[string]bool{"_f1": true, "_f2": false, "_f3": false, "_c1": true, "_c2": false, "_k1": true, "_k2": false, "_nm": true, "_ic": true, "_in": false} {
		if in.GlobalBool(k, !v) != v {
			t.Errorf("%s = %v, want %v", k, !v, v)
		}
	}
	if w.globalStr("_s1") != "2" || w.globalStr("_s2") != "5" || in.GlobalBool("_s3", true) {
		t.Errorf("skulls %s %s %v", w.globalStr("_s1"), w.globalStr("_s2"), in.GlobalBool("_s3", true))
	}
	for _, line := range []string{"(luaGetPlayerFlagValue) No valid flag index - 48\n", "(luaGetPlayerCustomFlagValue) No valid flag index - 26\n", "(luaGetCreatureSkullType) Creature not found\n"} {
		if !strings.Contains(got, line) {
			t.Errorf("log missing %q:\n%s", line, got)
		}
	}
}

func TestLuaCreatureLookupHidesPlayerWhileLoggingOut(t *testing.T) {
	w := newTestWorld(t)
	leaving := w.host.add(newFakePlayer(0x10000002, "Leaving", testPos))
	lookup := func() map[string]string {
		w.run(t, `
			_leaving = tostring(isCreature(0x10000002))
			_other = tostring(isCreature(0x10000001))
		`)
		return map[string]string{"_leaving": w.globalStr("_leaving"), "_other": w.globalStr("_other")}
	}
	for _, tc := range []struct {
		name       string
		loggingOut bool
		want       map[string]string
	}{
		{"before the logout", false, map[string]string{"_leaving": "true", "_other": "true"}},
		{"while logging out", true, map[string]string{"_leaving": "false", "_other": "true"}},
		{"after a failed logout", false, map[string]string{"_leaving": "true", "_other": "true"}},
	} {
		leaving.loggingOut = tc.loggingOut
		if got := lookup(); !maps.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestLuaListsAndNameLookupsTreatLoggingOutPlayerAsAbsent(t *testing.T) {
	w := newTestWorld(t)
	leaving := w.host.add(newFakePlayer(0x10000002, "Leaving", testPos))
	w.host.byName = map[string]Creature{"Leaving": leaving}
	w.host.wildcard = func(string) (Player, enums.ReturnValue) { return leaving, enums.RET_NOERROR }
	w.host.spectators = []Creature{w.p, leaving}
	w.host.channelUsers = map[uint16][]Player{1: {w.p, leaving}}
	const code = `
		local online = getPlayersOnline()
		local spectators = getSpectators({x = 100, y = 100, z = 7}, 3, 3, false)
		local users = getChannelUsers(1)
		_online = #online
		_zero = 0
		for _, list in ipairs({online, spectators, users}) do
			for _, uid in ipairs(list) do
				if uid == 0 then _zero = _zero + 1 end
			end
		end
		_spectators = #spectators
		_users = #users
		_byGUID = tostring(getPlayerByGUID(2))
		_byName = tostring(getCreatureByName("Leaving"))
		_wild = tostring(getPlayerByNameWildcard("Leav"))
		_wildRet = tostring(getPlayerByNameWildcard("Leav", true))
	`
	for _, tc := range []struct {
		name       string
		loggingOut bool
		want       map[string]string
	}{
		{"online", false, map[string]string{"_online": "2", "_zero": "0", "_spectators": "2", "_users": "2",
			"_byGUID": "268435458", "_byName": "268435458", "_wild": "268435458", "_wildRet": "268435458"}},
		{"logging out", true, map[string]string{"_online": "1", "_zero": "0", "_spectators": "1", "_users": "1",
			"_byGUID": "nil", "_byName": "nil", "_wild": "nil", "_wildRet": strconv.Itoa(int(enums.RET_PLAYERWITHTHISNAMEISNOTONLINE))}},
	} {
		leaving.loggingOut = tc.loggingOut
		w.run(t, code)
		got := map[string]string{}
		for name := range tc.want {
			got[name] = w.globalStr(name)
		}
		if !maps.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestConvFeedSayRelocate(t *testing.T) {
	w, _ := moveWorld(t)
	w.host.sayResult = true
	w.mustCast(t, `
		assert(doPlayerFeed(cid, 4294967296 + 5) and doPlayerFeed(cid, 2147483648))   -- int32_t: 5 and -2147483648
		assert(doCreatureSay(cid, "x", 4294967296 + 1))                               -- int32_t class: SPEAK_SAY
		assert(doRelocate({x = 101, y = 100, z = 7}, {x = 102, y = 100, z = 7}, 0.5, 2))
	`)
	if !slices.Equal(w.p.feeds, []int32{5, -2147483648}) {
		t.Errorf("Feed = %v", w.p.feeds)
	}
	if len(w.host.spoken4) != 1 || w.host.spoken4[0].class != enums.SPEAK_SAY {
		t.Errorf("SayAt = %+v", w.host.spoken4)
	}
	if want := []relocation{{moveFrom, moveTo, false, true}}; !slices.Equal(w.host.relocations, want) {
		t.Errorf("Relocate = %+v", w.host.relocations)
	}
}

func TestDoCreatureSayValidatesAndForwardsSpeech(t *testing.T) {
	w := newTestWorld(t)
	w.host.sayResult = true
	rat := w.host.add(&fakeUnit{id: 0x40000001, name: "Rat", pos: moveFrom, monster: true})
	_ = rat
	w.mustCast(t, `
		assert(doCreatureSay(cid, "Hello"))
		assert(doCreatureSay(cid, "grito", TALKTYPE_YELL))
		assert(doCreatureSay(cid, "so ele", TALKTYPE_PRIVATE_NP, true, 0x40000001))
		assert(doCreatureSay(cid, "ali", TALKTYPE_ORANGE_1, false, 0, {x = 105, y = 106, z = 7}))
	`)
	pos := position.Position{X: 105, Y: 106, Z: 7}
	want := []sayCall{
		{0x10000001, enums.SPEAK_SAY, "Hello", false, 0, nil},
		{0x10000001, enums.SPEAK_YELL, "grito", false, 0, nil},
		{0x10000001, enums.SPEAK_PRIVATE_NP, "so ele", true, 0x40000001, nil},
		{0x10000001, enums.SPEAK_MONSTER_SAY, "ali", false, 0, &pos},
	}
	if len(w.host.spoken4) != 4 {
		t.Fatalf("SayAt: %+v", w.host.spoken4)
	}
	for i := range want {
		g, e := w.host.spoken4[i], want[i]
		if g.cid != e.cid || g.class != e.class || g.text != e.text || g.ghost != e.ghost || g.targetID != e.targetID ||
			(g.pos == nil) != (e.pos == nil) || (e.pos != nil && *g.pos != *e.pos) {
			t.Errorf("SayAt[%d] = %+v, want %+v", i, g, e)
		}
	}

	w.host.spoken4 = nil
	if got := w.castBody(t, `
		assert(not doCreatureSay(cid, "x", 1, false, 0, {x = 0, y = 5, z = 7}))   -- Invalid position
		assert(not doCreatureSay(0x10000099, "x"))                               -- Unknown speaker
		assert(not doCreatureSay(cid, "x", 1, false, 0x10000099))                -- Unknown recipient
	`); got != enums.RET_NOERROR || len(w.host.spoken4) != 0 ||
		strings.Count(w.log.String(), "Invalid position specified.") != 1 || strings.Count(w.log.String(), "Creature not found") != 2 {
		t.Fatalf("errors: %v, SayAt %+v, log: %s", got, w.host.spoken4, w.log.String())
	}
	w.host.sayResult = false
	w.mustCast(t, `assert(doCreatureSay(cid, "x") == false)`)
}

func TestPlayerInfoAndCreatureNameLookups(t *testing.T) {
	w := newTestWorld(t)
	w.p.food, w.p.level, w.p.vocation, w.p.town, w.p.groupID, w.p.guid = 540, 77, 4, 3, 2, 1234
	w.mustCast(t, `
		assert(getPlayerFood(cid) == 540 and getPlayerLevel(cid) == 77 and getPlayerVocation(cid) == 4)
		assert(getPlayerTown(cid) == 3 and getPlayerGroupId(cid) == 2 and getPlayerGUID(cid) == 1234)
		assert(getCreatureName(cid) == "Tester")
	`)
	if got := w.castBody(t, `
		assert(getPlayerFood(0x10000099) == false and getPlayerLevel(0x10000099) == false)
		assert(getPlayerVocation(0x10000099) == false and getPlayerTown(0x10000099) == false)
		assert(getPlayerGroupId(0x10000099) == false and getPlayerGUID(0x10000099) == false)
		assert(getCreatureName(0x10000099) == false)
	`); got != enums.RET_NOERROR {
		t.Fatalf("missing: %v", got)
	}
	for _, n := range []string{"0", "3", "6", "7", "17", "18"} {
		if want := "Player not found when requesting player info #" + n; strings.Count(w.log.String(), want) != 1 {
			t.Errorf("log missing %q: %s", want, w.log.String())
		}
	}
	if strings.Count(w.log.String(), "Creature not found") != 1 {
		t.Errorf("missing getCreatureName: %s", w.log.String())
	}
}

func TestDoPlayerFeedUsesSignedDuration(t *testing.T) {
	w := newTestWorld(t)
	w.mustCast(t, `assert(doPlayerFeed(cid, 180)) assert(doPlayerFeed(cid, -20))`)
	if !slices.Equal(w.p.feeds, []int32{180, -20}) {
		t.Errorf("Feed = %v", w.p.feeds)
	}
	if got := w.castBody(t, `assert(doPlayerFeed(0x10000099, 5) == false)`); got != enums.RET_NOERROR || strings.Count(w.log.String(), "Player not found") != 1 {
		t.Errorf("missing: %v %s", got, w.log.String())
	}
}

func TestFoodScriptFeedsUntilFull(t *testing.T) {
	w := newTestWorld(t)
	w.host.sayResult = true
	w.p.food = 1020
	meat := w.host.CreateItem(2666, 1)
	w.host.Tile(testPos).InternalAddItem(meat)
	if !w.hooks.UseItem(nil, meat, position.FromPosition(testPos, 1), 0) || w.log.Len() != 0 {
		t.Fatalf("item use: %s", w.log.String())
	}
	if !slices.Equal(w.p.feeds, []int32{180}) || len(w.p.cancels) != 0 {
		t.Errorf("Feed = %v, cancels %v", w.p.feeds, w.p.cancels)
	}
	if len(w.host.spoken4) != 1 || w.host.spoken4[0].class != enums.SPEAK_MONSTER_SAY || w.host.spoken4[0].text != "Munch." || w.host.spoken4[0].cid != w.p.id {
		t.Errorf("speech: %+v", w.host.spoken4)
	}

	w.p.feeds, w.p.food, w.host.spoken4 = nil, 1021, nil
	meat2 := w.host.CreateItem(2666, 1)
	w.host.Tile(testPos).InternalAddItem(meat2)
	if !w.hooks.UseItem(nil, meat2, position.FromPosition(testPos, 1), 0) || w.log.Len() != 0 {
		t.Fatalf("item use with a full stack: %s", w.log.String())
	}
	if len(w.p.feeds) != 0 || !slices.Equal(w.p.cancels, []string{"You are full."}) || len(w.host.spoken4) != 0 {
		t.Errorf("full stack: feeds %v cancels %v speech %+v", w.p.feeds, w.p.cancels, w.host.spoken4)
	}
}

func TestLuaRemoveCreatureAndPlayersOnline(t *testing.T) {
	w := newTestWorld(t)
	w.host.add(newFakePlayer(0x10000003, "Third", testPos))
	monster := w.host.add(&fakeUnit{id: 0x40000001, name: "Rat", conds: map[[2]uint32]bool{}})
	w.run(t, `
		_a = doRemoveCreature(0x10000001)
		_b = doRemoveCreature(0x10000001, 0)
		_c = doRemoveCreature(0x40000001)
		_d = doRemoveCreature(0x10000099)
		_t = getPlayersOnline()
		_n = #_t
		_first, _second = _t[1], _t[2]
	`)
	if len(w.p.kicks) != 2 || !w.p.kicks[0] || w.p.kicks[1] {
		t.Errorf("kicks = %v", w.p.kicks)
	}
	if len(w.host.removed) != 1 || w.host.removed[0] != monster.id {
		t.Errorf("removed = %v", w.host.removed)
	}
	in := w.m.CreatureEvents.Interface()
	if in.GlobalDouble("_n", 0) != 2 || in.GlobalDouble("_first", 0) != 0x10000001 || in.GlobalDouble("_second", 0) != 0x10000003 {
		t.Errorf("getPlayersOnline: n=%v %v %v", in.GlobalDouble("_n", 0), in.GlobalDouble("_first", 0), in.GlobalDouble("_second", 0))
	}
	if !strings.Contains(w.log.String(), "(luaDoRemoveCreature) Creature not found\n") {
		t.Errorf("log = %q", w.log.String())
	}
}

func TestCaseFoldIsByteWise(t *testing.T) {
	w := newTestWorld(t)
	w.loadTalk(t, `<talkactions><talkaction words="!cafx" sensitive="no" event="buffer"><![CDATA[ doPlayerSendTextMessage(cid, 24, "ok") ]]></talkaction></talkactions>`, "")
	ta := w.m.TalkActions.talksMap["!cafx"]
	delete(w.m.TalkActions.talksMap, "!cafx")
	ta.words = "!caf\xe9"
	w.m.TalkActions.talksMap[ta.words] = ta
	for words, want := range map[string]bool{"!caf\xe9": true, "!CAF\xe9": true, "!caf\xc9": false, "!caf\xff": false} {
		w.p.texts = nil
		if got := w.hooks.OnTalkAction(nil, 1, words, false) && len(w.p.texts) == 1; got != want {
			t.Errorf("talk action %q: matched=%v, want %v", words, got, want)
		}
	}

	w.loadXML(t, `<spells><instant name="A" words="exurx" lvl="1" mana="1" event="buffer"><![CDATA[ return true ]]></instant></spells>`,
		w.m.Spells.clear, func(n *tools.XMLNode) { w.m.Spells.ParseEventNode(n, "", false) })
	is := w.m.Spells.instants["exurx"]
	delete(w.m.Spells.instants, "exurx")
	is.words = "exur\xe1"
	w.m.Spells.instants[is.words] = is
	w.m.Spells.instantOrder = nil
	for words, want := range map[string]bool{"exur\xe1": true, "EXUR\xe1": true, "EXUR\xc1": false} {
		if got := w.m.Spells.getInstantSpell(words) != nil; got != want {
			t.Errorf("spell %q: found=%v, want %v", words, got, want)
		}
	}
}
