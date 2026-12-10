// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
)

func TestNPCThinkWhilePlayerIsDeparting(t *testing.T) {
	f := newFixture(t)
	library, err := os.ReadFile("testdata/npc_departure.lua")
	if err != nil {
		t.Fatal(err)
	}
	f.write("data/npc/lib/npc.lua", "")
	f.write("data/npc/lib/npcsystem/main.lua", string(library))
	host := newFakeHost(nil)
	setTestPorts(f.d, host)
	p := host.add(newFakePlayer(0x10000001, "Tester", testPos))
	q := host.add(newFakePlayer(0x10000002, "Other", testPos))
	player, other := new(world.Player), new(world.Player)
	host.wrapped = map[*world.Creature]*fakeUnit{&player.Creature: p, &other.Creature: q}
	m := NewScriptRuntime(f.d)
	hooks := NewHooks(m)
	t.Cleanup(hooks.ResetNPCVM)
	npc := new(world.NPC)
	def := npcProbeDefinition(t, `
		local handler = setmetatable({focuses = {}, talkRadius = 4}, {__index = NpcHandler})
		function onCreatureSay(cid) handler.focuses[cid] = true end
		function onThink() handler:onThink() end
		function onCreatureDisappear(cid) handler:onCreatureDisappear(cid) end
	`)
	if !hooks.LoadNPC(npc, def) {
		t.Fatal(f.takeLog())
	}
	hooks.OnNPCSay(npc, &player.Creature, enums.SPEAK_SAY, "hi")
	hooks.OnNPCSay(npc, &other.Creature, enums.SPEAK_SAY, "hi")
	in := hooks.sharedNPCInterface()
	p.loggingOut = true
	if !in.LoadBuffer(`assert(not isCreature(0x10000001) and not doCreatureAddHealth(0x10000001, 1))`) ||
		len(host.healthChanges) != 0 {
		t.Fatal(f.takeLog())
	}
	f.takeLog()
	hooks.OnNPCThink(npc)
	if in.GlobalString("events", "") != "Other;" || f.log.Len() != 0 {
		t.Fatalf("active focus did not run cleanly during departure: %q\n%s", in.GlobalString("events", ""), f.takeLog())
	}

	p.loggingOut = false
	hooks.OnNPCDisappear(npc, &player.Creature)
	p.removed = true
	q.pos.X += 10
	hooks.OnNPCThink(npc)
	hooks.OnNPCThink(npc)
	if got, want := in.GlobalString("events", ""), "Other;leave:Tester;walk:Other;"; got != want || f.log.Len() != 0 {
		t.Fatalf("events = %q, want %q\n%s", got, want, f.takeLog())
	}
}

func TestNPCResponse(t *testing.T) {
	w, _, npc, _, p, _ := newNPCFixture(t)
	def := npcProbeDefinition(t, `function answer() _state.topic = 7; return false end`)
	if !w.hooks.LoadNPC(npc, def) {
		t.Fatal(w.log.String())
	}
	var calls []AuditCall
	w.m.SetAuditObserver(func(call AuditCall) { calls = append(calls, call) })
	state, ok := w.hooks.RunNPCAction(npc, p, world.NPCActionContext{Code: "answer"})
	if !ok || state.Topic != 7 || len(calls) != 2 || calls[0].Phase != AuditEnter || calls[1].Phase != AuditExit ||
		calls[0].ID != calls[1].ID || calls[1].Result != false || calls[1].Error != "" ||
		calls[1].Registration.Selector != (AuditSelector{Kind: "response", Name: "answer"}) ||
		!strings.HasSuffix(calls[1].Registration.ScriptFile, "/probe.lua") {
		t.Fatalf("response %v, state %+v, observation %+v", ok, state, calls)
	}
	calls = nil
	_, ok = w.hooks.RunNPCAction(npc, p, world.NPCActionContext{Temporary: true, Code: `error("npc failure")`})
	if ok || len(calls) != 2 || calls[0].Phase != AuditEnter || calls[1].Phase != AuditExit ||
		calls[0].ID != calls[1].ID || calls[1].Result != false || !strings.Contains(calls[1].Error, "npc failure") ||
		calls[1].Registration.Selector.Kind != "response-buffer" || len(calls[1].Registration.Selector.Name) != 64 ||
		calls[1].Registration.Mode != AuditBuffer || calls[1].Registration.ScriptFile != "" {
		t.Fatalf("buffer response %v, observation %+v", ok, calls)
	}
}

func (h *npcMoveHost) NPCMove(_ *world.NPC, _ position.Direction) { h.onMove() }

type npcServiceTestHost struct {
	*npcTestHost
	defs     map[*world.NPC]*datapack.NpcType
	blessing uint32
	promoted uint32
	addons   uint32
}

func (h *npcServiceTestHost) NPCParameter(npc *world.NPC, key string) (string, bool) {
	if def := h.defs[npc]; def != nil {
		return def.Param(key)
	}
	return "", false
}

func (h *npcServiceTestHost) HasBlessing(_ Player, number uint32) bool {
	return number != 0 && number == h.blessing
}

func (h *npcServiceTestHost) AddBlessing(p Player, number uint32) bool {
	if number == 0 || h.HasBlessing(p, number) {
		return false
	}
	h.blessing = number
	return true
}

func (h *npcServiceTestHost) PromotionLevel(Player) uint32 { return h.promoted }

func (h *npcServiceTestHost) SetPromotionLevel(_ Player, level uint32) {
	h.promoted = level
}

func (h *npcServiceTestHost) SetVocation(p Player, id uint32) {
	p.(*fakeUnit).vocation = id
}

func (h *npcServiceTestHost) SetTown(p Player, id uint32) bool {
	if id != 1 {
		return false
	}
	p.(*fakeUnit).town = id
	return true
}

func (h *npcServiceTestHost) CanWearOutfit(_ Player, id, addons uint32) bool {
	return id == 10 && (h.addons&addons) == addons
}

func (h *npcServiceTestHost) CanWearOutfitByLookType(p Player, lookType, addons uint32) bool {
	return lookType == 149 && h.CanWearOutfit(p, 10, addons)
}

func (h *npcServiceTestHost) AddOutfit(_ Player, id, addons uint32) bool {
	if id != 10 {
		return false
	}
	h.addons |= addons
	return true
}

func (h *npcServiceTestHost) AddOutfitByLookType(p Player, lookType, addons uint32) bool {
	return lookType == 149 && h.AddOutfit(p, 10, addons)
}

type npcTestShop struct {
	npc       *world.NPC
	buy, sell world.ShopRef
	offers    []world.ShopOffer
}

type npcTestSpeech struct {
	text  string
	class enums.SpeakClasses
	pid   uint32
}

type npcTestRemove struct {
	id    uint16
	count uint32
	sub   int32
	equip bool
}

type npcTestHost struct {
	testNPCHost
	hooks      *Hooks
	focus      []uint32
	follow     []uint32
	speech     []npcTestSpeech
	move, turn position.Direction
	to         []position.Position
	states     map[uint32]world.NPCState
	shops      map[uint32]npcTestShop
	reject     bool
	onClose    func(*world.NPC, uint32)
	remove     []npcTestRemove
	created    []struct {
		name string
		pos  position.Position
	}
}

func (h *npcTestHost) CreateNPC(name string, pos position.Position) (uint32, bool) {
	h.created = append(h.created, struct {
		name string
		pos  position.Position
	}{name, pos})
	if name != "Probe" {
		return 0, false
	}
	if pos.X == 0 {
		return 0, true
	}
	return 0x80000001, true
}

func (h *npcTestHost) NPCFocus(_ *world.NPC, pid uint32) { h.focus = append(h.focus, pid) }

func (h *npcTestHost) NPCSay(_ *world.NPC, text string, class enums.SpeakClasses, pid uint32) {
	h.speech = append(h.speech, npcTestSpeech{text, class, pid})
}

func (h *npcTestHost) NPCTurn(_ *world.NPC, d position.Direction) { h.turn = d }

func (h *npcTestHost) NPCMove(_ *world.NPC, d position.Direction) { h.move = d }

func (h *npcTestHost) NPCMoveTo(_ *world.NPC, p position.Position) { h.to = append(h.to, p) }

func (h *npcTestHost) NPCFollow(_ *world.NPC, pid uint32) bool {
	h.follow = append(h.follow, pid)
	return true
}

func (h *npcTestHost) NPCParameter(_ *world.NPC, key string) (string, bool) {
	return "value", key == "example"
}

func (h *npcTestHost) NPCState(_ *world.NPC, pid uint32) world.NPCState {
	return h.states[pid]
}

func (h *npcTestHost) SetNPCState(_ *world.NPC, pid uint32, state world.NPCState) {
	h.states[pid] = state
}

func (h *npcTestHost) OpenShop(npc *world.NPC, pid uint32, offers []world.ShopOffer, buy, sell world.ShopRef) bool {
	if h.reject {
		return false
	}
	if old, ok := h.shops[pid]; ok {
		h.CloseShop(old.npc, pid)
	}
	h.shops[pid] = npcTestShop{npc, buy, sell, offers}
	return true
}

func (h *npcTestHost) CloseShop(npc *world.NPC, pid uint32) bool {
	if shop, ok := h.shops[pid]; ok && shop.npc == npc {
		h.hooks.ReleaseShopRefs(npc, shop.buy, shop.sell)
		delete(h.shops, pid)
		if h.onClose != nil {
			h.onClose(npc, pid)
		}
	}
	return true
}

func (h *npcTestHost) RemoveItemOfType(_ Player, id uint16, count uint32, sub int32, equip bool) bool {
	h.remove = append(h.remove, npcTestRemove{id, count, sub, equip})
	return true
}

func newNPCFixture(t *testing.T) (*testWorld, *npcTestHost, *world.NPC, *world.NPC, *world.Player, *world.Player) {
	t.Helper()
	w := newTestWorld(t)
	t.Cleanup(w.hooks.ResetNPCVM)
	host := &npcTestHost{
		hooks: w.hooks, states: make(map[uint32]world.NPCState), shops: make(map[uint32]npcTestShop),
	}
	w.host.testNPCHost = host
	a, b := new(world.NPC), new(world.NPC)
	p, q := new(world.Player), new(world.Player)
	other := w.host.add(newFakePlayer(0x10000002, "Other", position.Position{X: 3, Y: 5}))
	w.host.players = map[*world.Player]*fakeUnit{p: w.p, q: other}
	w.host.wrapped = map[*world.Creature]*fakeUnit{
		&a.Creature: w.host.add(&fakeUnit{id: 0x80000001, name: "Probe"}),
		&b.Creature: w.host.add(&fakeUnit{id: 0x80000002, name: "Another"}),
		&p.Creature: w.p, &q.Creature: other,
	}
	return w, host, a, b, p, q
}

func npcProbeDefinition(t *testing.T, source string) *datapack.NpcType {
	t.Helper()
	root := t.TempDir()
	scripts := filepath.Join(root, "npc", "scripts")
	if err := os.MkdirAll(scripts, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "npc", "probe.xml"), []byte(`<npc name="Probe" script="probe.lua"/>`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scripts, "probe.lua"), []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	def, _, err := datapack.LoadNpcByName("probe", datapack.NpcOptions{DataDir: root})
	if err != nil {
		t.Fatal(err)
	}
	return def
}

func runNPCProbe(t *testing.T, w *testWorld, npc *world.NPC, source string) {
	t.Helper()
	if !w.hooks.sharedNPCInterface().LoadBufferWith(source, func(env *luavm.Env) {
		w.hooks.npcContext(env, npc)
	}) {
		t.Fatalf("Lua NPC: %s", w.log.String())
	}
}
