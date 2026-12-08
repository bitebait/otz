// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
	lua "github.com/yuin/gopher-lua"
)

func TestCityguardFollowTimeout(t *testing.T) {
	w, host, npc, _, _, _ := newNPCFixture(t)
	def, _, err := datapack.LoadNpcByName("cityguard", datapack.NpcOptions{DataDir: w.d.DataDir})
	if err != nil {
		t.Fatal(err)
	}
	if !w.hooks.LoadNPC(npc, def) {
		t.Fatalf("loading cityguard.lua: %s", w.log.String())
	}

	L := w.hooks.sharedNPCInterface().State()
	now := lua.LNumber(100)
	L.SetField(L.GetGlobal("os"), "clock", L.NewFunction(func(L *lua.LState) int {
		L.Push(now)
		return 1
	}))

	guard := w.host.wrapped[&npc.Creature]
	home := position.Position{X: testPos.X + 4, Y: testPos.Y, Z: testPos.Z}
	guard.pos = home
	w.p.skull, w.p.pzLocked = enums.SKULL_WHITE, true
	w.host.spectators = []Creature{w.p}
	w.hooks.OnNPCAppear(npc, &npc.Creature)
	w.hooks.OnNPCThink(npc)
	if want := []uint32{0, w.p.ID()}; !slices.Equal(host.follow, want) {
		t.Fatalf("chase started: selfFollow = %v, want %v\n%s", host.follow, want, w.log.String())
	}

	guard.pos.X -= 2
	host.follow, host.speech, w.host.teleports = nil, nil, nil
	for _, now = range []lua.LNumber{109.875, 110} {
		w.hooks.OnNPCThink(npc)
		if len(host.follow) != 0 || len(host.speech) != 0 || len(w.host.teleports) != 0 {
			t.Fatalf("at %.3f s: follow=%v, speech=%v, teleports=%v", now-100, host.follow, host.speech, w.host.teleports)
		}
	}

	now = 110.125
	w.hooks.OnNPCThink(npc)
	wantSpeech := []npcTestSpeech{{text: "You got me this time, but just wait.", class: enums.SPEAK_SAY}}
	wantTeleport := []teleportCall{{creature: guard.ID(), to: home, pushMove: true, fullTeleport: true}}
	if !slices.Equal(host.follow, []uint32{0}) || !slices.Equal(host.speech, wantSpeech) ||
		!slices.Equal(w.host.teleports, wantTeleport) {
		t.Fatalf("at %.3f s: follow=%v, speech=%v, teleports=%v\n%s", now-100, host.follow, host.speech, w.host.teleports, w.log.String())
	}
}

type npcMoveHost struct {
	*npcTestHost
	onMove func()
}

func TestNPCStateReentrantRead(t *testing.T) {
	w, host, npc, _, player, other := newNPCFixture(t)
	pid, otherID := w.host.players[player].ID(), w.host.players[other].ID()
	initial := world.NPCState{Price: 9, Amount: 3, Topic: 4, BuyPrice: 18, B3: true}
	otherState := world.NPCState{Price: 7}
	host.SetNPCState(npc, otherID, otherState)

	source := `
		local function reentrantState(cid)
			local atAmount, atTopic, oldTopic
			return setmetatable({}, { __index = function(_, key)
				if key == "price" then return "51.9" end
				if key == "amount" then
					atAmount = getNpcState(cid).price
					return "-14.8"
				end
				if key == "topic" then
					local current = getNpcState(cid)
					atTopic, oldTopic = current.amount, current.topic
					return current.price
				end
				if key == "s1" then return atAmount .. ":" .. atTopic .. ":" .. oldTopic end
				if key == "s2" then return getNpcState(OTHER).price end
				if key == "b3" then return 0 end
				return ""
			end })
		end
		function reentrantResponse(cid)
			_state = reentrantState(cid)
		end
	`
	source = strings.ReplaceAll(source, "OTHER", strconv.FormatUint(uint64(otherID), 10))
	runNPCProbe(t, w, npc, source)

	check := func(t *testing.T, state world.NPCState) {
		t.Helper()
		if state.Price != 51 || state.Amount != -14 || state.Topic != 51 || state.S1 != "51:-14:4" {
			t.Errorf("reentry: price=%d quantity=%d topic=%d reads=%q, want 51 -14 51 51:-14:4",
				state.Price, state.Amount, state.Topic, state.S1)
		}
		if state.S2 != "7" || state.BuyPrice != 18 || !state.B3 || state.N3 != 1 {
			t.Errorf("other player's state or persistent fields: %+v", state)
		}
	}
	t.Run("function", func(t *testing.T) {
		host.SetNPCState(npc, pid, initial)
		state, ok := w.hooks.RunNPCAction(npc, player, world.NPCActionContext{
			Code: "reentrantResponse", Params: []string{"|PLAYER|"}, State: initial,
		})
		if !ok {
			t.Fatalf("response rejected: %s", w.log.String())
		}
		check(t, state)
	})

	t.Run("buffer_context", func(t *testing.T) {
		host.SetNPCState(npc, pid, initial)
		state, ok := w.hooks.RunNPCAction(npc, player, world.NPCActionContext{
			Temporary: true, State: initial, Code: `
				assert(getNpcState(cid).price == 9)
				_state = setmetatable({ price = 51 }, { __index = function(_, key)
					if key == "topic" then return getNpcState(cid) == nil and 84 or -1 end
					return ""
				end })
			`,
		})
		if !ok || state.Price != 51 || state.Topic != 84 {
			t.Errorf("buffer after loadBuffer: price=%d topic=%d ok=%t, want 51 84 true: %s",
				state.Price, state.Topic, ok, w.log.String())
		}
	})

	t.Run("setNpcState", func(t *testing.T) {
		host.SetNPCState(npc, pid, initial)
		cid := strconv.FormatUint(uint64(pid), 10)
		runNPCProbe(t, w, npc, source+`
			local cid = `+cid+`
			reentrantResponse(cid)
			assert(setNpcState(_state, cid))
			assert(getNpcState(cid).price == 51)
			local failing = setmetatable({ price = 99 }, { __index = function() error("popState") end })
			assert(not pcall(setNpcState, failing, cid))
			priceAfterPCall = getNpcState(cid).price
		`)
		state := host.NPCState(npc, pid)
		seen := w.hooks.sharedNPCInterface().State().GetGlobal("priceAfterPCall").String()
		if state.Price != 99 || seen != "99" {
			t.Errorf("after pcall: price=%d, Lua=%s, want 99 in both", state.Price, seen)
		}
		state.Price = 51
		check(t, state)
	})

	t.Run("nested_pcall", func(t *testing.T) {
		host.SetNPCState(npc, pid, initial)
		cid := strconv.FormatUint(uint64(pid), 10)
		runNPCProbe(t, w, npc, `local cid = `+cid+`
			local state = getNpcState(cid)
			state.price, state.amount = 80, nil
			setmetatable(state, { __index = function(_, key)
				assert(key == "amount")
				local failing = setmetatable({ price = 99 }, { __index = function() error("popState") end })
				assert(not pcall(setNpcState, failing, cid))
				priceAfterNestedPCall = getNpcState(cid).price
				return 6
			end })
			assert(setNpcState(state, cid))
		`)
		state := host.NPCState(npc, pid)
		seen := w.hooks.sharedNPCInterface().State().GetGlobal("priceAfterNestedPCall").String()
		if state.Price != 99 || seen != "99" || state.Amount != 6 {
			t.Errorf("after nested pcall: price=%d, Lua=%s, amount=%d, want 99 99 6", state.Price, seen, state.Amount)
		}
	})

	t.Run("cross_VM", func(t *testing.T) {
		host.SetNPCState(npc, pid, initial)
		if !w.hooks.LoadNPC(npc, npcProbeDefinition(t,
			`function onCreatureMove(cid) priceFromOtherVM = getNpcState(cid).price end`)) {
			t.Fatal(w.log.String())
		}
		w.host.testNPCHost = &npcMoveHost{npcTestHost: host, onMove: func() {
			w.hooks.OnNPCMove(npc, &player.Creature, testPos, position.New(101, 100, 7))
		}}
		t.Cleanup(func() { w.host.testNPCHost = host })
		state, ok := w.hooks.RunNPCAction(npc, player, world.NPCActionContext{
			Temporary: true, State: initial, Code: `
				local state = getNpcState(cid)
				state.price, state.topic = 64, nil
				setmetatable(state, { __index = function(_, key)
					assert(key == "topic")
					selfMove(1)
					return 67
				end })
				assert(setNpcState(state, cid))
				_state = getNpcState(cid)
			`,
		})
		if !ok || state.Price != 64 || state.Topic != 67 {
			t.Fatalf("response across VMs: %+v, ok=%v: %s", state, ok, w.log.String())
		}
		if got := w.hooks.sharedNPCInterface().State().GetGlobal("priceFromOtherVM").String(); got != "64" {
			t.Errorf("read across VMs: price=%s, want 64", got)
		}
	})
}

func TestNPCContextAfterLoadFile(t *testing.T) {
	cases := []struct {
		name, source, diagnostic string
		missing                  bool
		wantCleanLoad            bool
		topic                    int32
	}{
		{name: "missing", missing: true, diagnostic: "[Error - LuaInterface::loadFile]", topic: 1},
		{name: "syntax", source: "local broken =", diagnostic: "[Error - LuaInterface::loadFile]", topic: 1},
		{name: "valid", source: "assert(getNpcId() == nil)", wantCleanLoad: true, topic: 0},
		{name: "runtime", source: "assert(getNpcId() == nil); error('NPC library runtime failure')", diagnostic: "NPC library runtime failure", topic: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, _, old, current, player, _ := newNPCFixture(t)
			seed := npcProbeDefinition(t, `assert(getNpcId() == 0x80000001)`)
			if !w.hooks.LoadNPC(old, seed) || w.d.Stack.Depth() != 0 {
				t.Fatalf("initial NPC load: %s", w.log.String())
			}

			root := t.TempDir()
			if !tc.missing {
				dir := filepath.Join(root, "npc", "lib")
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "npc.lua"), []byte(tc.source), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			w.d.DataDir = root + string(os.PathSeparator)
			w.log.Reset()
			state, ok := w.hooks.RunNPCAction(current, player, world.NPCActionContext{
				Temporary: true,
				Code: `
					assert(getNpcId() == 0x80000002)
					_state = setmetatable({}, {__index = function(_, key)
						if key ~= "topic" then return "" end
						local npc = getNpcId()
						return npc and npc - 0x80000000 or 0
					end})
				`,
			})
			if !ok || state.Topic != tc.topic || w.d.Stack.Depth() != 0 {
				t.Fatalf("NPC after loadFile %s: topic=%d ok=%t depth=%d, want %d: %s",
					tc.name, state.Topic, ok, w.d.Stack.Depth(), tc.topic, w.log.String())
			}
			if tc.diagnostic != "" && !strings.Contains(w.log.String(), tc.diagnostic) {
				t.Fatalf("missing diagnostic %q: %s", tc.diagnostic, w.log.String())
			}
			if tc.wantCleanLoad && strings.Contains(w.log.String(), "[Error -") {
				t.Fatalf("valid load did not see the nil NPC: %s", w.log.String())
			}
		})
	}
}

func TestNPCSlotReuseAndDiscard(t *testing.T) {
	w, _, outerNPC, innerNPC, _, _ := newNPCFixture(t)
	in := w.hooks.sharedNPCInterface()
	defer func() {
		for w.d.Stack.Depth() != 0 {
			in.ReleaseEnv()
		}
	}()
	reserve := func() *scriptEnv {
		t.Helper()
		if !in.ReserveEnv() {
			t.Fatal("failed to reserve an environment")
		}
		return w.d.envOf(in.Env())
	}
	outer := reserve()
	w.hooks.npcContext(in.Env(), outerNPC)
	outer.realPos = testPos
	outer.addThing(creatureThing(w.p))

	if !in.LoadBufferWith(`assert(getNpcId() == 0x80000002)`, func(env *luavm.Env) {
		w.hooks.npcContext(env, innerNPC)
	}) {
		t.Fatal(w.log.String())
	}
	in.ReleaseEnv()

	if reused := reserve(); reused != outer || reused.npc != outerNPC ||
		reused.realPos != (position.Position{}) || len(reused.local) != 0 {
		t.Fatalf("reused outer slot: npc=%p want %p, pos=%v, UIDs=%d", reused.npc, outerNPC, reused.realPos, len(reused.local))
	}
	inner := reserve()
	if inner == outer || inner.npc != innerNPC {
		t.Fatalf("reused inner slot: npc=%p want %p", inner.npc, innerNPC)
	}
	in.ReleaseEnv()

	w.hooks.DiscardNPC(outerNPC)
	if outer.npc != nil || inner.npc != innerNPC {
		t.Fatal("disposal affected the wrong NPC or retained the disposed active NPC")
	}
	if !in.LoadBufferWith(`assert(getNpcId() == nil)`, func(*luavm.Env) {}) || inner.npc != nil {
		t.Fatalf("load without an NPC did not clear the internal slot: %s", w.log.String())
	}

	if !in.LoadBufferWith(`assert(getNpcId() == 0x80000002)`, func(env *luavm.Env) {
		w.hooks.npcContext(env, innerNPC)
	}) {
		t.Fatal(w.log.String())
	}
	w.hooks.DiscardNPC(innerNPC)
	if reused := reserve(); reused.npc != nil {
		t.Fatal("released slot still references a disposed NPC")
	}
}

func TestNPCNamedResponseRestoresSlot(t *testing.T) {
	w, _, previous, responder, player, _ := newNPCFixture(t)
	def := npcProbeDefinition(t, `function response() assert(getNpcId() == 0x80000002); _state.topic = 7 end`)
	if !w.hooks.LoadNPC(responder, def) || !w.hooks.LoadNPC(previous, npcProbeDefinition(t, "")) {
		t.Fatal(w.log.String())
	}
	state, ok := w.hooks.RunNPCAction(responder, player, world.NPCActionContext{Code: "response"})
	if !ok || state.Topic != 7 {
		t.Fatalf("named response: topic=%d ok=%t: %s", state.Topic, ok, w.log.String())
	}
	in := w.hooks.sharedNPCInterface()
	if !in.ReserveEnv() {
		t.Fatal("failed to reserve an environment")
	}
	defer in.ReleaseEnv()
	if got := w.d.envOf(in.Env()).npc; got != previous {
		t.Errorf("NPC before the response: %p, want %p", got, previous)
	}
}

func TestCityguardReturnsHomeOnTargetDisappear(t *testing.T) {
	w, host, npc, _, target, other := newNPCFixture(t)
	def, _, err := datapack.LoadNpcByName("cityguard", datapack.NpcOptions{DataDir: w.d.DataDir})
	if err != nil {
		t.Fatal(err)
	}
	if !w.hooks.LoadNPC(npc, def) {
		t.Fatalf("loading cityguard.lua:\n%s", w.log.String())
	}

	guard := w.host.wrapped[&npc.Creature]
	home := position.Position{X: testPos.X + 4, Y: testPos.Y, Z: testPos.Z}
	guard.pos = home
	w.p.skull, w.p.pzLocked = enums.SKULL_WHITE, true
	w.host.spectators = []Creature{w.p}
	w.hooks.OnNPCAppear(npc, &npc.Creature)
	w.hooks.OnNPCThink(npc)
	if want := []uint32{0, w.p.ID()}; !slices.Equal(host.follow, want) {
		t.Fatalf("onThink: selfFollow = %v, want %v\n%s", host.follow, want, w.log.String())
	}

	guard.pos.X -= 2
	host.follow, w.host.teleports = nil, nil
	w.hooks.OnNPCDisappear(npc, &other.Creature)
	if len(host.follow) != 0 || len(w.host.teleports) != 0 {
		t.Fatalf("other player disappeared: follow = %v, teleports = %+v", host.follow, w.host.teleports)
	}
	w.hooks.OnNPCDisappear(npc, &target.Creature)
	if !slices.Equal(host.follow, []uint32{0}) {
		t.Fatalf("target disappeared: selfFollow = %v, want [0]\n%s", host.follow, w.log.String())
	}
	want := []teleportCall{{creature: guard.ID(), to: home, pushMove: true, fullTeleport: true}}
	if !slices.Equal(w.host.teleports, want) {
		t.Fatalf("target disappeared: teleports = %+v, want %+v\n%s", w.host.teleports, want, w.log.String())
	}

	w.hooks.OnNPCDisappear(npc, &target.Creature)
	if len(host.follow) != 1 || len(w.host.teleports) != 1 {
		t.Fatalf("Lua target persisted: follow = %v, teleports = %+v", host.follow, w.host.teleports)
	}
}

func TestNPCBinderAndConversions(t *testing.T) {
	w, host, a, b, _, _ := newNPCFixture(t)
	host.states[w.p.ID()] = world.NPCState{B3: true, N3: 17, SpellName: "A\x00B"}
	runNPCProbe(t, w, a, `
		local p, q = 268435457, 268435458
		assert(type(NpcSystem.parseParameters) == "function" and type(doNpcSellItem) == "function")
		assert(getNpcId() == 2147483649 and getNpcDistanceTo(q) == 5 and getNpcDistanceTo(p) == -1)
		assert(getNpcDistanceTo(1) == nil and getNpcParameter("example") == "value" and getNpcParameter("x") == nil)
		selfFocus(p)
		selfFocus(1)
		selfSay("public")
		selfSay("private\000tail", p)
		selfSay("explicit", p, 1)
		selfTurn(-1)
		selfMove(4294967297)
		selfMoveTo(65539, 5, 0)
		selfMoveTo({x = 3, y = 5, z = 0})
		assert(selfFollow(p) and selfFollow(0) and not selfFollow(1))
		local s = getNpcState(p)
		assert(s.b3 and s.n3 == 17 and s.spellname == "A")
		s.b3, s.n3, s.ignorecapacity, s.subtype = false, 99, 0, 4294967295
		assert(setNpcState(s, p) and not setNpcState(s, 1) and getNpcState(1) == nil)
		assert(getNpcState(q).n3 == 0)
		assert(openShopWindow(p, {{id = 4294969751, subType = 4294967295, buy = 8, sell = -2, name = "Bow"}}, -1, -1))
		assert(doPlayerRemoveItem(p, 65537, -1, 4294967294, true))
		assert(doPlayerRemoveItem(p, 2148, 2))
		assert(doPlayerRemoveItem(p, 2148, 0))
		assert(doPlayerRemoveItem(p, 2148, 2147483648))
	`)
	runNPCProbe(t, w, b, `assert(closeShopWindow(268435457))`)
	shop := host.shops[w.p.ID()]
	if shop.npc != a || !reflect.DeepEqual(shop.offers, []world.ShopOffer{
		{ItemID: 2455, SubType: -1, BuyPrice: 8, SellPrice: -2, Name: "Bow"},
	}) || shop.buy.ID != -1 || shop.sell.ID != -1 {
		t.Fatalf("shop window or offer conversion: %+v", shop)
	}
	runNPCProbe(t, w, a, `assert(closeShopWindow(268435457))`)
	if len(host.shops) != 0 {
		t.Fatal("the NPC's own shop stayed open")
	}
	if !reflect.DeepEqual(host.focus, []uint32{w.p.ID(), 0}) ||
		!reflect.DeepEqual(host.follow, []uint32{w.p.ID(), 0}) ||
		host.turn != -1 || host.move != 1 ||
		!reflect.DeepEqual(host.to, []position.Position{{X: 3, Y: 5}, {X: 3, Y: 5}}) {
		t.Fatalf("focus and movement: %v %v %v %v %v", host.focus, host.follow, host.turn, host.move, host.to)
	}
	if want := []npcTestSpeech{
		{"public", enums.SPEAK_SAY, 0},
		{"private", enums.SPEAK_PRIVATE_NP, w.p.ID()},
		{"explicit", enums.SPEAK_SAY, w.p.ID()},
	}; !reflect.DeepEqual(host.speech, want) {
		t.Fatalf("speech: %+v, want %+v", host.speech, want)
	}
	if s := host.states[w.p.ID()]; !s.B3 || s.N3 != 0 || !s.Ignore || s.SubType != -1 {
		t.Fatalf("popState: %+v", s)
	}
	if !reflect.DeepEqual(host.remove, []npcTestRemove{
		{1, ^uint32(0), -2, true}, {2148, 2, -1, false}, {2148, 0, -1, false}, {2148, 1 << 31, -1, false},
	}) {
		t.Fatalf("removal: %+v", host.remove)
	}
	if got := w.castBody(t, `
		for _, name in ipairs({"selfFocus", "selfSay", "selfTurn", "selfMove", "selfMoveTo", "selfFollow",
			"getNpcId", "getNpcDistanceTo", "getNpcParameter", "getNpcState", "setNpcState", "openShopWindow", "closeShopWindow"}) do
			assert(_G[name] == nil, name)
		end
		local dest = {x=65537, y=2, z=3}
		assert(doCreateNpc("Probe", dest) == 2147483649)
		assert(doCreateNpc("Probe", {x=0,y=2,z=3}, false) == true)
		assert(doCreateNpc("unknown", dest, false) == false)
		assert(doCreateNpc("Probe", dest, false, true) == false)
	`); got != enums.RET_NOERROR || strings.Count(w.log.String(), "Npc with name '' not found") != 1 {
		t.Fatalf("doCreateNpc in Binder: %v\n%s", got, w.log.String())
	}
	if len(host.created) != 4 || host.created[0].pos != (position.Position{X: 1, Y: 2, Z: 3}) ||
		host.created[3].name != "" || host.created[3].pos != (position.Position{}) {
		t.Fatalf("doCreateNpc: %+v", host.created)
	}
}

func TestNPCShopReferenceOwnership(t *testing.T) {
	w, host, a, b, p, q := newNPCFixture(t)
	def := npcProbeDefinition(t, `function onThink() end`)
	for _, npc := range []*world.NPC{a, b} {
		if !w.hooks.LoadNPC(npc, def) {
			t.Fatal(w.log.String())
		}
	}
	open := `assert(openShopWindow(268435457, {}, function(cid, id, sub, amount, ignore, bp)
		last = {getNpcId(), cid, id, sub, amount, ignore, bp}
		error("probe error")
	end, function() sold = getNpcId() end))`
	runNPCProbe(t, w, a, open)
	first := host.shops[w.p.ID()]
	rt := &w.m.npc
	host.reject = true
	runNPCProbe(t, w, b, `assert(not openShopWindow(268435457, {}, function() end, function() end))`)
	host.reject = false
	if host.shops[w.p.ID()].buy != first.buy || len(rt.shop) != 2 {
		t.Fatal("rejected shop open changed the existing window's references")
	}
	w.hooks.OnNPCShop(b, first.buy, p, 0, 0, 0, false, false)
	runNPCProbe(t, w, a, `assert(last == nil)`)
	w.hooks.OnNPCShop(a, first.buy, p, 65536+2455, 255, 0, false, true)
	runNPCProbe(t, w, a, `assert(last[1] == 2147483649 and last[2] == 268435457 and last[3] == 2455
		and last[4] == 255 and last[5] == 0 and last[6] == false and last[7] == true)`)
	if rt.shopCallback(a, first.buy) == nil || !strings.Contains(w.log.String(), "probe error") {
		t.Fatal("callback error closed the reference or was missing from the log")
	}

	ctx := world.NPCActionContext{Temporary: true, Code: `
		assert(openShopWindow(cid, {}, function() selfSay("temporary") end, function() end))
	`}
	if _, ok := w.hooks.RunNPCAction(a, q, ctx); !ok {
		t.Fatal(w.log.String())
	}
	temp := host.shops[0x10000002]
	if temp.buy.ID != -1 || temp.sell.ID != -1 || len(rt.shop) != 2 {
		t.Fatalf("temporary references were published: %+v", temp)
	}
	w.hooks.OnNPCShop(a, temp.buy, q, 2455, 0, 1, false, false)
	host.CloseShop(a, 0x10000002)
	w.hooks.OnNPCShop(a, first.sell, p, 2455, 0, 1, false, false)
	runNPCProbe(t, w, a, `assert(sold == 2147483649)`)
	if len(host.speech) != 0 {
		t.Fatalf("temporary callback ran: %+v", host.speech)
	}

	runNPCProbe(t, w, b, open)
	second := host.shops[w.p.ID()]
	w.hooks.OnNPCShop(a, first.buy, p, 0, 0, 0, false, false)
	w.hooks.OnNPCShop(b, second.sell, p, 0, 0, 0, false, false)
	runNPCProbe(t, w, b, `assert(sold == 2147483650)`)
	if len(rt.shop) != 2 || rt.shopCallback(a, first.buy) != nil {
		t.Fatal("switching merchants left stale references")
	}
	host.CloseShop(b, w.p.ID())
	w.hooks.ResetNPCVM()
	if !w.hooks.LoadNPC(a, def) {
		t.Fatal(w.log.String())
	}
	runNPCProbe(t, w, a, open)
	third := host.shops[w.p.ID()]
	if first.buy.ID != third.buy.ID || first.buy.Generation == third.buy.Generation {
		t.Fatal("test requires an ID collision between two generations")
	}
	w.hooks.ReleaseShopRefs(a, first.buy, first.sell)
	w.hooks.OnNPCShop(a, first.sell, p, 0, 0, 0, false, false)
	runNPCProbe(t, w, a, `assert(sold == nil)`)
	w.hooks.OnNPCShop(a, third.sell, p, 0, 0, 0, false, false)
	runNPCProbe(t, w, a, `assert(sold == 2147483649)`)
}

func TestNPCReentrantShopRejectReleasesAttempt(t *testing.T) {
	w, host, a, b, p, _ := newNPCFixture(t)
	def := npcProbeDefinition(t, `
		function onPlayerCloseChannel(cid) end
		function onPlayerEndTrade(cid)
			local function stale() selfSay("stale") end
			assert(not openShopWindow(cid, {}, stale, stale))
			attempts = (attempts or 0) + 1
		end
	`)
	for _, npc := range []*world.NPC{a, b} {
		if !w.hooks.LoadNPC(npc, def) {
			t.Fatal(w.log.String())
		}
	}
	pid := w.p.ID()
	rt := &w.m.npc
	host.onClose = func(npc *world.NPC, playerID uint32) {
		if playerID != pid {
			t.Fatalf("closed the shop for player %d, want %d", playerID, pid)
		}
		before := len(rt.shop)
		host.reject = true
		w.hooks.OnNPCEndTrade(npc, p)
		host.reject = false
		if len(rt.shop) != before {
			t.Fatalf("rejected reopen retained references: before %d, after %d", before, len(rt.shop))
		}
	}
	const open = `assert(openShopWindow(268435457, {}, function() end, function() end))`
	runNPCProbe(t, w, a, open)
	old := host.shops[pid]
	runNPCProbe(t, w, b, open)
	current := host.shops[pid]
	if current.npc != b || rt.shopCallback(b, current.buy) == nil || rt.shopCallback(b, current.sell) == nil ||
		rt.shopCallback(a, old.buy) != nil || rt.shopCallback(a, old.sell) != nil || len(rt.shop) != 2 {
		t.Fatal("replacement should retain only the two references for the new shop")
	}

	host.CloseShop(b, pid)
	runNPCProbe(t, w, b, `assert(attempts == 2)`)
	if len(rt.shop) != 0 || len(host.shops) != 0 || w.log.Len() != 0 {
		t.Fatalf("before reset: %d refs, %d shops, log %s", len(rt.shop), len(host.shops), w.log.String())
	}
	w.hooks.ResetNPCVM()
}

func TestNPCDiscardOnlyOwnBindings(t *testing.T) {
	w, host, a, b, p, q := newNPCFixture(t)
	def := npcProbeDefinition(t, `
		function onThink() selfSay("think") end
		function response() _state.topic = 7 end
	`)
	ctx := world.NPCActionContext{Code: "response"}
	for _, pair := range []struct {
		npc    *world.NPC
		player *world.Player
	}{{a, p}, {b, q}} {
		if !w.hooks.LoadNPC(pair.npc, def) {
			t.Fatal(w.log.String())
		}
		if state, ok := w.hooks.RunNPCAction(pair.npc, pair.player, ctx); !ok || state.Topic != 7 {
			t.Fatalf("fixture response: %+v, success = %v", state, ok)
		}
	}
	runNPCProbe(t, w, a, `assert(openShopWindow(268435457, {}, function() selfSay("dead") end, function() end))`)
	runNPCProbe(t, w, b, `assert(openShopWindow(268435458, {}, function() selfSay("live") end, function() end))`)
	dead, live := host.shops[0x10000001], host.shops[0x10000002]
	rt := &w.m.npc
	vm := rt.iface
	deadIDs := []int32{rt.handlers[a][npcThink], rt.responses[a][ctx.Code]}
	for _, id := range deadIDs {
		if id < luavm.EventIDUser || !vm.PushFunction(id) {
			t.Fatalf("A's Lua event is missing before disposal: %d", id)
		}
		vm.State().Pop(1)
	}
	w.hooks.DiscardNPC(a)
	w.hooks.DiscardNPC(a)
	if rt.iface != vm || vm.State() == nil {
		t.Fatal("disposal replaced or closed the shared VM")
	}
	for _, id := range deadIDs {
		if vm.PushFunction(id) {
			vm.State().Pop(1)
			t.Errorf("VM retained A's function: %d", id)
		}
		if got := vm.GetScript(id); got != "(Unknown script file)" {
			t.Errorf("VM retained the file for A's function %d: %s", id, got)
		}
	}
	if _, ok := rt.handlers[a]; ok || rt.responses[a] != nil || rt.shopCallback(a, dead.buy) != nil ||
		rt.shopCallback(a, dead.sell) != nil || len(rt.shop) != 2 || rt.shopCallback(b, live.sell) == nil {
		t.Fatal("disposal retained instance bindings or deleted another NPC's bindings")
	}
	w.hooks.OnNPCThink(a)
	w.hooks.OnNPCShop(a, dead.buy, p, 2455, 1, 1, false, false)
	w.hooks.OnNPCThink(b)
	w.hooks.OnNPCShop(b, live.buy, q, 2455, 1, 1, false, false)
	if want := []npcTestSpeech{{"think", enums.SPEAK_SAY, 0}, {"live", enums.SPEAK_SAY, 0}}; !reflect.DeepEqual(host.speech, want) {
		t.Fatalf("events after disposal: %+v, want %+v", host.speech, want)
	}
	if state, ok := w.hooks.RunNPCAction(b, q, ctx); !ok || state.Topic != 7 || w.log.Len() != 0 {
		t.Fatalf("other NPC's response after disposal: %+v, success = %v, log %s", state, ok, w.log.String())
	}

	host.CloseShop(b, 0x10000002)
	w.hooks.ResetNPCVM()
	fresh := npcProbeDefinition(t, `
		function onThink() selfSay("new think") end
		function response() _state.topic = 8 end
	`)
	if !w.hooks.LoadNPC(b, fresh) || rt.iface == vm || vm.State() != nil {
		t.Fatalf("reload did not replace the VM: %s", w.log.String())
	}
	w.hooks.OnNPCThink(b)
	if got := host.speech[len(host.speech)-1].text; got != "new think" {
		t.Errorf("B's handler after reload: %q", got)
	}
	if state, ok := w.hooks.RunNPCAction(b, q, ctx); !ok || state.Topic != 8 {
		t.Errorf("B's response after reload: %+v, success = %v", state, ok)
	}
}

func TestNPCActionContextAndEvents(t *testing.T) {
	w, _, a, b, p, _ := newNPCFixture(t)
	def := npcProbeDefinition(t, `
		assert(getNpcId() == 2147483649)
		function onCreatureAppear(cid) seen = {cid, getNpcId()} end
		function onCreatureDisappear(cid) gone = cid end
		function onCreatureMove(cid, old, new)
			moved = {cid, old.x, old.stackpos, new.z}
		end
		function onCreatureSay(cid, class, text) heard = {cid, class, text} end
		function onThink() thought = getNpcId() end
		function onPlayerCloseChannel(cid) closed = cid end
		function onPlayerEndTrade(cid) ended = cid end
		function answer(cid, text, extra)
			assert(cid == 268435457 and extra == nil and getNpcId() == 2147483649)
			_state.s1 = text .. (_state.s1 or "")
			_state.topic = _state.topic + 1
			return false
		end
	`)
	if !w.hooks.LoadNPC(a, def) {
		t.Fatal(w.log.String())
	}
	bad := npcProbeDefinition(t, `function onThink() thought = 0 end; error("load failed")`)
	if w.hooks.LoadNPC(b, bad) {
		t.Fatal("loaded a script with a runtime error")
	}
	partial := npcProbeDefinition(t, `function onPlayerEndTrade() ended = 0 end`)
	if !w.hooks.LoadNPC(b, partial) {
		t.Fatal(w.log.String())
	}
	w.hooks.OnNPCAppear(a, &p.Creature)
	w.hooks.OnNPCDisappear(a, &p.Creature)
	w.hooks.OnNPCMove(a, &p.Creature, position.Position{X: 44}, position.Position{Z: 7})
	w.hooks.OnNPCSay(a, &p.Creature, enums.SPEAK_PRIVATE_PN, "msg\x00tail")
	w.hooks.OnNPCThink(a)
	w.hooks.OnNPCThink(b)
	w.hooks.OnNPCCloseChannel(a, p)
	w.hooks.OnNPCEndTrade(a, p)
	w.hooks.OnNPCEndTrade(b, p)
	runNPCProbe(t, w, a, `
		assert(seen[1] == 268435457 and seen[2] == 2147483649 and gone == seen[1])
		assert(moved[1] == seen[1] and moved[2] == 44 and moved[3] == 0 and moved[4] == 7)
		assert(heard[1] == seen[1] and heard[2] == 4 and heard[3] == "msg")
		assert(thought == seen[2] and closed == seen[1] and ended == seen[1])
	`)

	text := "a\"b\\c\xE1\r\n"
	ctx := world.NPCActionContext{
		Temporary: true, Text: text, IdleTime: -7, IdleInterval: 300,
		State: world.NPCState{IsIdle: true, B3: true},
		Items: []world.NPCListItem{{ItemID: 2006, SubType: -1, BuyPrice: 57, SellPrice: -1, Name: "a'b"}},
		Code: `
			assert(cid == 268435457 and name == "Tester" and idletime == -7 and idleinterval == 300)
			assert(_G.cid == nil and _G.text == nil and _G.name == nil and _G.idletime == nil
				and _G.idleinterval == nil and _G.itemlist == nil and select("#", ...) == 0)
			assert(_state.isidle == nil and _state.ignore == 0 and _state.ignoreequipped == nil
				and _state.ignorecapacity == nil and _state.inbackpacks == 0 and _state.b3 == true)
			assert(itemlist[1].id == 2006 and itemlist[1].subType == -1 and itemlist[1].buy == 57
				and itemlist[1].sell == -1 and itemlist[1].name == "a'b")
			_state.s1, _state.n3 = text, 17
		`,
	}
	state, ok := w.hooks.RunNPCAction(a, p, ctx)
	if !ok || state.S1 != text || state.N3 != 1 || !state.B3 || !state.Ignore || !state.InBackpacks || state.IsIdle {
		t.Fatalf("ACTION_SCRIPT: %+v, ok = %v\n%s", state, ok, w.log.String())
	}
	ctx.Code = `_state.n1 = 123; error("runtime")`
	if got, ok := w.hooks.RunNPCAction(a, p, ctx); ok || got != ctx.State {
		t.Fatalf("action published state despite an error: %+v, ok = %v", got, ok)
	}

	ctx = world.NPCActionContext{
		Code: "answer", Text: "R\x00tail", State: world.NPCState{Topic: 3, S1: "1"},
		Params: []string{"|PLAYER|", "|TEXT|", "|BAD|", "|PLAYER|"},
	}
	for range 2 {
		state, ok := w.hooks.RunNPCAction(a, p, ctx)
		if !ok || state.S1 != "R"+ctx.State.S1 || state.Topic != ctx.State.Topic+1 {
			t.Fatalf("shared response: %+v, ok = %v\n%s", state, ok, w.log.String())
		}
		ctx.State = state
	}
	if !strings.Contains(w.log.String(), "Unknown script param: |BAD|") {
		t.Fatal("no warning for an unknown parameter")
	}
}
