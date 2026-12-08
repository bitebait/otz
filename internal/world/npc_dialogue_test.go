// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

type npcThinkHooks struct {
	*recScripts
	run func(*Player)
}

func (h npcThinkHooks) RunNPCAction(_ *NPC, p *Player, ctx NPCActionContext) (NPCState, bool) {
	h.run(p)
	return ctx.State, true
}

func TestNPCDialogueCompactsInOrder(t *testing.T) {
	s, _ := moveScenario(t)
	def := loadCommerceNPC(t)
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		n := placeShopNPC(t, g, def)
		if n == nil {
			return
		}
		clear(n.states)
		n.stateOrder = nil
		for i := range uint32(8) {
			n.interaction(i)
			switch i {
			case 1:
				n.interaction(bob.id)
			case 4:
				n.interaction(alice.id)
			}
		}
		old := n.states[0]
		var calls []uint32
		g.Scripts = npcThinkHooks{s.scripts, func(p *Player) {
			calls = append(calls, p.id)
			if p == bob {
				n.interaction(0)
			} else {
				n.interaction(9)
			}
		}}
		n.responses = []datapack.NpcResponse{{
			Event: true, Inputs: []string{"onthink"}, Focus: -1, Topic: -1, StorageID: -1,
			Function: true, Output: "think",
		}}
		g.npcThink(n)
		if !slices.Equal(calls, []uint32{bob.id, alice.id}) ||
			!slices.Equal(n.stateOrder, []uint32{bob.id, alice.id, 0, 9}) ||
			len(n.states) != 4 || n.states[0] == old || n.states[0] == nil || n.states[9] == nil {
			t.Errorf("callbacks %v, states %v, order %v", calls, n.states, n.stateOrder)
		}
		n.responses = nil
		g.npcThink(n)
		if len(n.states) != 2 || !slices.Equal(n.stateOrder, []uint32{bob.id, alice.id}) {
			t.Errorf("next tick retained stale states %v or order %v", n.states, n.stateOrder)
		}
	})
}

func TestNPCRollsIsolatedFromCombat(t *testing.T) {
	s := newScenario(t, "")
	def := loadCommerceNPC(t)
	s.store.add("Alice", s.record(1, position.New(105, 105, 7)))
	client := s.login("Alice", 10)
	s.do(func() {
		g, p := s.g, s.g.PlayerByName("Alice")
		g.NPCLoader = func(string, string) (*datapack.NpcType, error) { return def, nil }
		id, _ := g.CreateNPC(def.Key(), position.New(107, 105, 7))
		if id == 0 {
			t.Error("NPC creation")
			return
		}
		n := g.CreatureByID(id).npc
		state := n.interaction(p.id)
		n.voices = []datapack.NpcVoice{{Text: "Voz do NPC", Interval: 1, RandomSpectator: true, Type: enums.SPEAK_SAY}}
		n.responses = []datapack.NpcResponse{
			{Event: true, Inputs: []string{"onidle"}, Topic: -1},
			{Event: true, Inputs: []string{"onidle"}, Topic: -1},
		}

		defer expectRolls(t, g, rs(-8, -10, tools.DistroNormal, -9))()
		want := []struct{ lo, hi, ret int32 }{
			{0, 10000000, 0},
			{0, 1, 0},
			{0, 10000000, 0},
			{0, 1, 1},
			{0, 3, 2},
		}
		calls := 0
		g.npcRandom = func(lo, hi int32) int32 {
			i := calls
			calls++
			if i >= len(want) || lo != want[i].lo || hi != want[i].hi {
				t.Errorf("NPC # %d unexpected: [ %d, %d ]", i, lo, hi)
				return lo
			}
			return want[i].ret
		}
		g.npcThink(n)
		if !client.has("Voz do NPC") || state.last != &n.responses[1] {
			t.Error("the voice and the idle response did not use the NPC draw")
		}
		if _, ok := g.npcWalkStep(n); !ok {
			t.Error("NPC didn't find random step")
		}
		if got := g.npcRoll(3, 3); got != 3 || calls != len(want) {
			t.Errorf("equal limits=%d, NPC draws=%d, expected %d", got, calls, len(want))
		}

		g.npcRandom = nil
		g.npcThink(n) // NPC randomness still uses random_range with the combat RNG installed.
		if got := g.roll(-8, -10, tools.DistroNormal); got != -9 {
			t.Errorf("Battle draw after NPC cycle=%d, expected -9", got)
		}
	})
}

func TestNPCWalkShufflesBeforeIndex(t *testing.T) {
	s := newScenario(t, "")
	def := loadCommerceNPC(t)
	s.do(func() {
		g := s.g
		center := position.New(200, 200, 7)
		s.tile(center.X, center.Y, center.Z, s.ids.ground)
		g.NPCLoader = func(string, string) (*datapack.NpcType, error) { return def, nil }
		id, _ := g.CreateNPC(def.Key(), center)
		if id == 0 {
			t.Error("NPC creation")
			return
		}
		n := g.CreatureByID(id).npc
		newRand := func() *rand.Rand { return rand.New(rand.NewPCG(37, 77)) }
		g.rnd = newRand()
		g.ShuffleRandom = func(n int) []int {
			t.Error("the NPC used the weapon-shuffle hook")
			return newRand().Perm(n)
		}
		g.npcRandom = func(lo, _ int32) int32 {
			t.Error("NPC drew index with less than two directions")
			return lo
		}
		if _, ok := g.npcWalkStep(n); ok {
			t.Error("NPC found step without neighbors")
		}
		addNeighbor := func(dir position.Direction) {
			pos := nextPosition(dir, center)
			s.tile(pos.X, pos.Y, pos.Z, s.ids.ground)
		}
		addNeighbor(position.NORTH)
		if dir, ok := g.npcWalkStep(n); !ok || dir != position.NORTH {
			t.Errorf("Only neighbor=%v, %v, expected north", dir, ok)
		}
		if g.rnd.Uint64() != newRand().Uint64() {
			t.Error("zero or a neighbor advanced the shuffle generator")
		}

		dirs := []position.Direction{position.NORTH, position.SOUTH, position.EAST, position.WEST}
		for _, dir := range dirs[1:] {
			addNeighbor(dir)
		}
		permuted := slices.Clone(dirs)
		expectedRNG := newRand()
		expectedRNG.Shuffle(len(permuted), func(i, j int) { permuted[i], permuted[j] = permuted[j], permuted[i] })
		index := 0
		for index < len(dirs) && dirs[index] == permuted[index] {
			index++
		}
		if index == len(dirs) {
			t.Error("the test seed needs to exchange at least two directions")
			return
		}
		g.rnd = newRand()
		calls := 0
		g.npcRandom = func(lo, hi int32) int32 {
			calls++
			if lo != 0 || hi != 3 {
				t.Errorf("index limits=[ %d, %d ], expected [ 0, 3 ]", lo, hi)
			}
			if g.rnd.Uint64() != expectedRNG.Uint64() {
				t.Error("the index draw occurred before completing the shuffle")
			}
			return int32(index)
		}
		if dir, ok := g.npcWalkStep(n); !ok || dir != permuted[index] || calls != 1 {
			t.Errorf("%d index gave direction %v, okay=%v and %d draws; expected %v, true and a draw", index, dir, ok, calls, permuted[index])
		}
	})
}

func TestNPCSpellFlagsAndExactUnlearn(t *testing.T) {
	g, _ := newTestGame(t)
	const cannot = 1 << enums.PlayerFlag_CannotUseSpells
	const ignore = 1 << enums.PlayerFlag_IgnoreSpellCheck
	p := barePlayer(g, "Alice", 1, 0, 0)
	p.rec = &persist.PlayerRecord{Spells: []string{"Exura", "exura", "Utani Hur", "exura"}}
	n := &NPC{def: loadCommerceNPC(t)}
	s := &npcInteraction{NPCState: NPCState{SpellName: "exura"}}
	conditions := datapack.NpcResponse{KnowSpell: "|SPELL|", Focus: -1, Topic: -1, StorageID: -1}
	check := func(want bool) {
		if _, ok := g.npcResponseConditions(&conditions, p, s); ok != want {
			t.Errorf("know spell %q with %x flags=%t", s.SpellName, p.group.Flags, ok)
		}
	}
	teach := func(kind datapack.NpcActionKind) {
		r := &datapack.NpcResponse{Actions: []datapack.NpcAction{{Kind: kind, StrValue: "|SPELL|"}}}
		g.npcRespond(n, p, s, r, -1)
	}

	p.group.Flags = cannot | ignore
	check(false)
	teach(datapack.NpcActionUnteachSpell)
	teach(datapack.NpcActionTeachSpell)
	if !slices.Equal(p.rec.Spells, []string{"Exura", "exura", "Utani Hur", "exura", "exura"}) {
		t.Errorf("CannotUseSpells: %q", p.rec.Spells)
	}
	p.group.Flags = ignore
	s.SpellName = "unknown spell"
	check(true)
	teach(datapack.NpcActionTeachSpell)
	if len(p.rec.Spells) != 5 {
		t.Errorf("IgnoreSpellCheck: %q", p.rec.Spells)
	}
	p.group.Flags = 0
	s.SpellName = "EXURA"
	check(true)
	teach(datapack.NpcActionUnteachSpell)
	if len(p.rec.Spells) != 5 {
		t.Errorf("removed different box name: %q", p.rec.Spells)
	}
	s.SpellName = "exura"
	teach(datapack.NpcActionUnteachSpell)
	if !slices.Equal(p.rec.Spells, []string{"Exura", "Utani Hur", "exura", "exura"}) {
		t.Errorf("unlearned beyond the first exact occurrence: %q", p.rec.Spells)
	}
}

func TestSignedNPCItemAmounts(t *testing.T) {
	s := newScenario(t, "")
	s.store.add("Alice", s.record(1, position.New(105, 105, 7)))
	s.login("Alice", 10)
	s.do(func() {
		g, p := s.g, s.g.PlayerByName("Alice")
		const arrow = 2544
		g.addThing(nil, cyl{p: p}, int32(SLOT_BACKPACK), g.CreateItem(1988, 1))
		g.addThing(nil, cyl{p: p}, int32(SLOT_AMMO), g.CreateItem(arrow, 5))
		for _, count := range []uint32{0, 1 << 31, ^uint32(0)} {
			want := count == 0
			if g.RemoveItemOfType(p, arrow, count, -1, false) != want || p.itemTypeCount(arrow, -1) != 5 {
				t.Errorf("doPlayerRemoveItem (%d) must return %t without removing", count, want)
			}
		}
		if g.RemoveItemOfType(p, arrow, 6, -1, false) || p.itemTypeCount(arrow, -1) != 5 {
			t.Error("removal with insufficient stock")
		}
		if !g.RemoveItemOfType(p, arrow, 1, -1, false) || p.itemTypeCount(arrow, -1) != 4 {
			t.Error("Positive removal did not lower stock")
		}

		a := datapack.NpcAction{Kind: datapack.NpcActionSellItem, IntValue: 17}
		state := &npcInteraction{NPCState: NPCState{ItemID: arrow, SubType: -1}}
		for _, tc := range []struct {
			amount int32
			items  uint32
			money  uint64
		}{
			{5, 4, 0}, {0, 4, 0}, {-1, 4, 0}, {1, 3, 17},
		} {
			state.Amount = tc.amount
			g.npcItemAction(nil, p, state, a)
			if count, money := p.itemTypeCount(arrow, -1), g.getMoney(cyl{p: p}); count != tc.items || money != tc.money {
				t.Errorf("sale %d left %d items and %d gold; expected %d, %d", tc.amount, count, money, tc.items, tc.money)
			}
		}
	})
}

func TestMerchantXMLTalkRadiusAndState(t *testing.T) {
	s := newScenario(t, "")
	at := position.New(105, 105, 7)
	s.store.add("Alice", s.record(1, position.New(106, 105, 7)))
	s.store.add("Beto", s.record(2, position.New(105, 106, 7)))
	alice, beto := s.login("Alice", 10), s.login("Beto", 20)
	s.do(func() {
		g, a := s.g, s.g.PlayerByName("Alice")
		g.NPCLoader = func(name, liveName string) (*datapack.NpcType, error) {
			def, _, err := datapack.LoadNpcByName(name, datapack.NpcOptions{DataDir: dataRoot, LiveName: liveName})
			return def, err
		}
		id, loaded := g.CreateNPC("merchant glut", at)
		if !loaded || id == 0 {
			t.Error("Merchant Glut didn't carry")
			return
		}
		n := g.CreatureByID(id).npc
		g.PlayerSay(a.id, 0, enums.SPEAK_PRIVATE_PN, "", "hello")
		g.npcThink(n)
		const greeting = "Hello. How may I help you Alice?"
		if !alice.has(greeting) || beto.has(greeting) {
			t.Error("XML greeting didn't just stay with Alice")
		}
		const job = "I am a merchant, my job is to serve you!"
		g.internalTeleport(&a.Creature, nil, position.New(108, 105, 7), false, 0, false)
		g.PlayerSay(a.id, 0, enums.SPEAK_PRIVATE_PN, "", "job")
		g.npcThink(n)
		if alice.has(job) {
			t.Error("the range attribute changed the XML talk radius")
		}
		g.internalTeleport(&a.Creature, nil, position.New(106, 105, 7), false, 0, false)
		g.PlayerSay(a.id, 0, enums.SPEAK_PRIVATE_PN, "", "job")
		g.npcThink(n)
		if !alice.has(job) {
			t.Error("The state of the conversation was lost on returning to talkRadius")
		}
	})
}

func TestNativeBuyAmountsAndCharges(t *testing.T) {
	for _, tc := range []struct {
		name             string
		item             uint16
		amount           int32
		balance, charged int64
		want             uint32
		fitCount         uint16
		expression       string
		fixedPrice       int32
	}{
		{"saldo cheio", 2544, 120, 240, 240, 120, 0, "|PRICE|", 0},
		{"saldo insuficiente", 2544, 120, 239, 0, 0, 0, "|PRICE|", 0},
		{"failure on the second stack", 2544, 120, 240, 200, 100, 100, "|PRICE|", 0},
		{"price per unit", 2467, 3, 6, 2, 1, 1, "|PRICE|", 17},
		{"fixed price", 2467, 3, 17, 17, 1, 1, "", 17},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newScenario(t, "")
			s.store.add("Alice", s.record(1, position.New(105, 105, 7)))
			s.login("Alice", 10)
			s.do(func() {
				g, p := s.g, s.g.PlayerByName("Alice")
				g.addThing(nil, cyl{p: p}, int32(SLOT_BACKPACK), g.CreateItem(1988, 1))
				g.addMoney(cyl{p: p}, tc.balance, 0)
				if tc.fitCount != 0 {
					p.updateInventoryWeight()
					p.capacity = p.inventoryWt + g.CreateItem(tc.item, tc.fitCount).Weight() + 0.01
					tile := p.tile
					p.tile = nil // Disable the fallback for items over capacity.
					defer func() { p.tile = tile }()
				}
				state := npcInteraction{NPCState: NPCState{ItemID: int32(tc.item), Amount: tc.amount, Price: 2}}
				g.npcItemAction(nil, p, &state, datapack.NpcAction{
					Kind: datapack.NpcActionBuyItem, IntValue: tc.fixedPrice, StrValue: tc.expression,
				})
				count, money := p.itemTypeCount(tc.item, -1), g.getMoney(cyl{p: p})
				if count != tc.want || money != uint64(tc.balance-tc.charged) || state.Amount != tc.amount {
					t.Errorf("item %d: count=%d, balance=%d, requested amount=%d", tc.item, count, money, state.Amount)
				}
			})
		})
	}
}

func TestWhisperReachesNPC(t *testing.T) {
	s, _ := moveScenario(t)
	def := loadCommerceNPC(t)
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		clockAt(g, 10000)
		type heard struct {
			class enums.SpeakClasses
			text  string
			from  *Creature
		}
		var got []heard
		g.NPCLoader = func(string, string) (*datapack.NpcType, error) { return def, nil }
		g.Scripts = npcSayHooks{commerceHooks: commerceHooks{recScripts: s.scripts},
			say: func(_ *NPC, c *Creature, class enums.SpeakClasses, text string) {
				got = append(got, heard{class, text, c})
			}}
		near, far := pos(111, 105, 7), pos(120, 105, 7)
		nearID, _ := g.CreateNPC(def.Key(), near)
		farID, _ := g.CreateNPC(def.Key(), far)
		if nearID == 0 || farID == 0 {
			t.Fatalf("Uncreated NPCs: %d %d", nearID, farID)
		}
		g.PlayerSay(alice.id, 0, enums.SPEAK_WHISPER, "", "hi")
		if len(got) != 1 || got[0].class != enums.SPEAK_WHISPER || got[0].text != "hi" || got[0].from != &alice.Creature {
			t.Fatalf("The NPC of the window hears the whisper once, the outside one does not: %+v", got)
		}
		if n := g.CreatureByID(nearID).npc; n.interaction(alice.id).pending != "" {
			t.Errorf("whispering does not save text to respond (Only SAY and PRIVATE_PN): %q", n.interaction(alice.id).pending)
		}
		got = nil
		g.PlayerSay(alice.id, 0, enums.SPEAK_SAY, "", "hi")
		if len(got) != 1 || got[0].class != enums.SPEAK_SAY {
			t.Errorf("control: say still arrives once: %+v", got)
		}
	})
}

func TestNPCTeleportUsesFullDestination(t *testing.T) {
	const xml = `<interact keywords="viajar" focus="1"><response text="boa viagem">
		<action name="teleport" value="112;105;8"/>
	</response></interact>`
	runNPCInteractionScenario(t, pos(111, 105, 7), "0", xml, func(g *Game, n *NPC, p *Player) {
		stepAt, landing := pos(112, 105, 8), pos(113, 105, 7)
		step := newTile(stepAt, true, nil)
		step.flags |= TILESTATE_FLOORCHANGE | TILESTATE_FLOORCHANGE_EAST
		g.SetTile(stepAt.X, stepAt.Y, stepAt.Z, step)
		if g.Map.TileAt(landing) == nil || step.queryAddCreature(&p.Creature, 0) != enums.RET_NOTPOSSIBLE ||
			step.queryAddCreature(&p.Creature, FLAG_NOLIMIT) != enums.RET_NOERROR {
			t.Error("fixture requires arrival floor and entry that only accepts FLAG_NOLIMIT")
			return
		}
		g.PlayerSay(p.id, 0, enums.SPEAK_SAY, "", "viajar")
		g.npcThink(n)
		if got := p.Position(); got != landing {
			t.Errorf("arrival of NPC via ladder=%v, expected %v", got, landing)
		}
	})
}

func TestNPCTradeLimits(t *testing.T) {
	_, amount, found := npcMatch([]string{"|amount|"}, []string{"99999999999999999999"}, false)
	if !found || amount != npcMaxItemAmount {
		t.Errorf("quantity limit: quantity=%d, recognized=%t", amount, found)
	}
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		state := npcInteraction{NPCState: NPCState{ItemID: -1, Amount: 2, Price: math.MaxInt32}}
		if _, ok := state.totalPrice(); ok {
			t.Error("Total price above the range was accepted")
		}
		if got := g.formatNPCReply(&NPC{}, p, &state, "|PRICE|"); got != "4294967294" {
			t.Errorf("Formatted price=%q", got)
		}
		if g.RemoveItemOfType(p, 2467, math.MaxInt32+1, -1, false) ||
			!g.RemoveItemOfType(p, 2467, 0, -1, false) {
			t.Error("removal should reject quantity outside the range and accept zero")
		}
		g.addThing(nil, cyl{p: p}, int32(SLOT_BACKPACK), g.CreateItem(1988, 1))
		g.addMoney(cyl{p: p}, 10, 0)
		p.updateInventoryWeight()
		p.capacity = p.inventoryWt + g.CreateItem(2467, 1).Weight() + 0.01
		tile := p.tile
		p.tile = nil
		defer func() { p.tile = tile }()
		state.ItemID, state.Price = 2467, 2
		g.npcItemAction(nil, p, &state, datapack.NpcAction{Kind: datapack.NpcActionBuyItem, StrValue: "|PRICE|"})
		if count, balance := p.itemTypeCount(2467, -1), p.Money(); count != 1 || balance != 8 {
			t.Errorf("Partial purchase: quantity=%d, balance=%d", count, balance)
		}
	})
}

func reserveForDeparture(g *Game, p *Player) {
	g.saves.session.departures = map[uint32][]*Player{p.guid: {p}}
}

func reserveForRentPayment(g *Game, p *Player) {
	g.saves.ordered = &orderedWorldWrites{}
	g.saves.rentRound = &rentRound{commit: &rentCommit{
		job:     &saveJob{done: make(chan struct{})},
		players: map[uint32]string{p.guid: p.name},
	}}
}

func releaseReservations(g *Game) {
	g.saves.session.departures = nil
	g.saves.ordered, g.saves.rentRound = nil, nil
}

// coinChangeRoom leaves room for the coins that come back as change or refund, but less than one item.
const coinChangeRoom = 11

func TestNPCChargeRequiresEffectivePayment(t *testing.T) {
	const arrow, leatherArmor, price = 2544, 2467, 10
	buy := datapack.NpcAction{Kind: datapack.NpcActionBuyItem, StrValue: "|PRICE|"}
	buyFixed := datapack.NpcAction{Kind: datapack.NpcActionBuyItem, IntValue: 3 * price}
	takeThenGive := []datapack.NpcAction{
		{Kind: datapack.NpcActionTakeMoney, StrValue: "|PRICE|"},
		{Kind: datapack.NpcActionGiveItem, IntValue: arrow},
	}
	for _, tc := range []struct {
		name      string
		reserve   func(*Game, *Player)
		item      uint16
		amount    int32
		gold      int64
		noRoom    bool
		room      int32 // Items that fit before the capacity runs out; 0 leaves the capacity alone.
		subtype   bool  // Buys a charged item with a sub-type instead of item.
		actions   []datapack.NpcAction
		refused   bool
		wantItems uint32
		wantGold  int64
	}{
		{"buyitem while departing", reserveForDeparture, arrow, 5, 100, false, 0, false, []datapack.NpcAction{buy}, true, 0, 100},
		{"buyitem during rent payment", reserveForRentPayment, arrow, 5, 100, false, 0, false, []datapack.NpcAction{buy}, true, 0, 100},
		{"unstackable buyitem while departing", reserveForDeparture, leatherArmor, 2, 100, false, 0, false, []datapack.NpcAction{buy}, true, 0, 100},
		{"takemoney then giveitem while departing", reserveForDeparture, arrow, 5, 100, false, 0, false, takeThenGive, true, 0, 100},
		{"takemoney then giveitem during rent payment", reserveForRentPayment, arrow, 5, 100, false, 0, false, takeThenGive, true, 0, 100},
		{"buyitem without enough gold", nil, arrow, 5, 49, false, 0, false, []datapack.NpcAction{buy}, true, 0, 49},
		{"takemoney then giveitem without enough gold", nil, arrow, 5, 49, false, 0, false, takeThenGive, true, 0, 49},
		{"takemoney with negative fixed price", nil, arrow, 5, 100, false, 0, false, []datapack.NpcAction{
			{Kind: datapack.NpcActionTakeMoney, IntValue: -1}, {Kind: datapack.NpcActionGiveItem, IntValue: arrow}}, true, 0, 100},
		{"takemoney with invalid total price", nil, arrow, 0, 100, false, 0, false, takeThenGive, true, 0, 100},
		{"buyitem with invalid total price", nil, arrow, 0, 100, false, 0, false, []datapack.NpcAction{buy}, true, 0, 100},
		{"buyitem with fixed price and no amount", nil, arrow, 0, 100, false, 0, false, []datapack.NpcAction{
			{Kind: datapack.NpcActionBuyItem, IntValue: price}}, true, 0, 100},
		{"buyitem with fixed price and amount over the limit", nil, arrow, npcMaxItemAmount + 1, 100, false, 0, false, []datapack.NpcAction{
			{Kind: datapack.NpcActionBuyItem, IntValue: price}}, true, 0, 100},
		{"sellitem with no amount", nil, arrow, 0, 100, false, 0, false, []datapack.NpcAction{
			{Kind: datapack.NpcActionSellItem, IntValue: price}}, false, 0, 100},
		{"buyitem with no room for any item", nil, leatherArmor, 2, 100, true, 0, false, []datapack.NpcAction{buy}, true, 0, 100},
		{"buyitem with fixed price and no room for any item", nil, leatherArmor, 2, 100, true, 0, false, []datapack.NpcAction{buyFixed}, true, 0, 100},
		{"buyitem with room for part of the items", nil, leatherArmor, 5, 100, false, 3, false, []datapack.NpcAction{buy}, false, 3, 100 - 3*price},
		{"buyitem with fixed price and room for part of the items", nil, leatherArmor, 5, 100, false, 3, false, []datapack.NpcAction{buyFixed}, false, 3, 100 - 3*price},
		{"buyitem with sub-type", nil, 0, 2, 100, false, 0, true, []datapack.NpcAction{buy}, false, 2, 100 - 2*price},
		{"buyitem with sub-type while departing", reserveForDeparture, 0, 2, 100, false, 0, true, []datapack.NpcAction{buy}, true, 0, 100},
		{"buyitem stackable", nil, arrow, 5, 100, false, 0, false, []datapack.NpcAction{buy}, false, 5, 100 - 5*price},
		{"buyitem unstackable", nil, leatherArmor, 2, 100, false, 0, false, []datapack.NpcAction{buy}, false, 2, 100 - 2*price},
		{"takemoney then giveitem", nil, arrow, 5, 100, false, 0, false, takeThenGive, false, 5, 100 - 5*price},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := moveScenario(t)
			s.must(func() {
				g, p := s.g, s.pl("Alice")
				equip(t, g, p, SLOT_BACKPACK, bagID, 1)
				g.addMoney(cyl{p: p}, tc.gold, 0)
				if tc.reserve != nil {
					tc.reserve(g, p)
					defer releaseReservations(g)
				}
				item := tc.item
				if tc.subtype {
					item = pick(t, g).charged
				}
				tile := p.tile
				tileThings := tile.ThingCount()
				if tc.noRoom || tc.room > 0 {
					p.updateInventoryWeight()
					p.capacity = p.inventoryWt + float64(tc.room)*mustItem(t, g, item, 1).Weight() + coinChangeRoom
					p.tile = nil // Disable the fallback for items over capacity.
					defer func() { p.tile = tile }()
				}
				state := &npcInteraction{NPCState: NPCState{ItemID: int32(item), SubType: 1, Amount: tc.amount, Price: price}}
				_, refused := g.applyNPCActions(&NPC{}, p, state, tc.actions, &NPCActionContext{})
				if refused != tc.refused {
					t.Errorf("refused = %t, want %t", refused, tc.refused)
				}
				if got := p.itemTypeCount(item, -1); got != tc.wantItems {
					t.Errorf("player holds %d items, want %d", got, tc.wantItems)
				}
				if tc.subtype {
					if got := p.itemTypeCount(item, 1); got != tc.wantItems {
						t.Errorf("player holds %d items with the requested sub-type, want %d", got, tc.wantItems)
					}
				}
				if got := int64(g.getMoney(cyl{p: p})); got != tc.wantGold {
					t.Errorf("player holds %d gold, want %d", got, tc.wantGold)
				}
				if got := tile.ThingCount(); got != tileThings {
					t.Errorf("tile has %d things, want %d", got, tileThings)
				}
			})
		})
	}
}

func TestNPCFreeBuyIgnoresReservedCoins(t *testing.T) {
	const arrow = 2544
	for _, tc := range []struct {
		name    string
		reserve func(*Game, *Player)
	}{
		{"departing", reserveForDeparture},
		{"rent payment", reserveForRentPayment},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := moveScenario(t)
			s.must(func() {
				g, p := s.g, s.pl("Alice")
				equip(t, g, p, SLOT_BACKPACK, bagID, 1)
				g.addMoney(cyl{p: p}, 100, 0)
				tc.reserve(g, p)
				defer releaseReservations(g)
				tileThings := p.tile.ThingCount()
				state := &npcInteraction{NPCState: NPCState{ItemID: arrow, Amount: 5}}
				if !g.npcItemAction(nil, p, state, datapack.NpcAction{Kind: datapack.NpcActionBuyItem}) {
					t.Error("free purchase was refused")
				}
				if p.itemTypeCount(arrow, -1) == 0 && p.tile.ThingCount() == tileThings {
					t.Error("free purchase delivered nothing")
				}
				if got := int64(g.getMoney(cyl{p: p})); got != 100 {
					t.Errorf("player holds %d gold, want 100", got)
				}
			})
		})
	}
}

func TestNPCBuyKeepsExistingContainerWhenScriptSpendsGold(t *testing.T) {
	const arrow = 2544
	s, _ := moveScenario(t)
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		oldBag := equip(t, g, p, SLOT_BACKPACK, bagID, 1)
		equip(t, g, p, SLOT_WHEREEVER, arrow, 3)
		g.addMoney(cyl{p: p}, 100, 0)
		goldWhenEquipped := int64(-1)
		// A script that spends gold on equip must not make the purchase free or remove an existing container.
		s.scripts.onEquip = func(p *Player, it *Item, _ Slot, _ bool) bool {
			if it.ID != bagID {
				return true
			}
			gold := int64(g.getMoney(cyl{p: p}))
			if goldWhenEquipped < 0 {
				goldWhenEquipped = gold
			}
			g.removeMoney(cyl{p: p}, gold, 0)
			return true
		}
		defer func() { s.scripts.onEquip = nil }()
		state := &npcInteraction{NPCState: NPCState{ItemID: bagID, Amount: 1, Price: 10}}
		if !g.npcItemAction(nil, p, state, datapack.NpcAction{Kind: datapack.NpcActionBuyItem, StrValue: "|PRICE|"}) {
			t.Error("paid purchase was refused")
		}
		if oldBag.IsRemoved() || oldBag.HoldingPlayer() != p {
			t.Error("the player's previous container was removed")
		}
		if got := p.itemTypeCount(arrow, -1); got != 3 {
			t.Errorf("player keeps %d arrows, want 3", got)
		}
		if got := p.itemTypeCount(bagID, -1); got != 2 {
			t.Errorf("player holds %d containers, want 2", got)
		}
		if goldWhenEquipped != 90 {
			t.Errorf("player held %d gold when the item arrived, want 90 after one charge", goldWhenEquipped)
		}
	})
}

func TestNPCBuyRefundIgnoresCapacity(t *testing.T) {
	const leatherArmor, price, bought, room = 2467, 10, 5, 3
	s, _ := moveScenario(t)
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		equip(t, g, p, SLOT_BACKPACK, bagID, 1)
		g.addMoney(cyl{p: p}, 100, 0)
		tile := p.tile
		p.updateInventoryWeight()
		// The change of the charge fits, the refund of the two undelivered items does not.
		p.capacity = p.inventoryWt + room*mustItem(t, g, leatherArmor, 1).Weight() + 5.5
		p.tile = nil // Without a floor the last two items cannot be delivered.
		defer func() { p.tile = tile }()
		state := &npcInteraction{NPCState: NPCState{ItemID: leatherArmor, Amount: bought, Price: price}}
		if !g.npcItemAction(nil, p, state, datapack.NpcAction{Kind: datapack.NpcActionBuyItem, StrValue: "|PRICE|"}) {
			t.Fatal("partial purchase was refused")
		}
		if got := p.itemTypeCount(leatherArmor, -1); got != room {
			t.Errorf("player holds %d items, want %d", got, room)
		}
		if got, want := int64(g.getMoney(cyl{p: p})), int64(100-room*price); got != want {
			t.Errorf("player holds %d gold, want %d: the full refund of the undelivered items", got, want)
		}
	})
}

func TestNPCResponseSkipsReplyWhenChargeIsRefused(t *testing.T) {
	for _, tc := range []struct {
		name     string
		function bool
		reserve  func(*Game, *Player)
		gold     int64
		refused  bool
	}{
		{"text while departing", false, reserveForDeparture, 100, true},
		{"text without enough gold", false, nil, 5, true},
		{"script while departing", true, reserveForDeparture, 100, true},
		{"script during rent payment", true, reserveForRentPayment, 100, true},
		{"paid text", false, nil, 100, false},
		{"paid script", true, nil, 100, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, clients := moveScenario(t)
			def := loadCommerceNPC(t)
			s.must(func() {
				g, p := s.g, s.pl("Alice")
				n := placeShopNPC(t, g, def)
				if n == nil {
					return
				}
				g.addMoney(cyl{p: p}, tc.gold, 0)
				if tc.reserve != nil {
					tc.reserve(g, p)
					defer releaseReservations(g)
				}
				ran := 0
				g.Scripts = npcThinkHooks{s.scripts, func(*Player) { ran++ }}
				r := &datapack.NpcResponse{
					Output: "Here you are", Function: tc.function, Focus: -1, Topic: -1, StorageID: -1,
					Actions: []datapack.NpcAction{{Kind: datapack.NpcActionTakeMoney, IntValue: 10}},
				}
				client := clients["Alice"]
				before := len(client.events())
				g.npcRespond(n, p, n.interaction(p.id), r, -1)
				var spoke, cancelled bool
				for _, e := range client.events()[before:] {
					spoke = spoke || strings.Contains(e, "Here you are")
					cancelled = cancelled || strings.HasPrefix(e, "cancel:")
				}
				replied := spoke || ran > 0
				if cancelled != tc.refused || replied == tc.refused {
					t.Errorf("cancelled = %t, replied = %t, want cancelled = %t, replied = %t", cancelled, replied, tc.refused, !tc.refused)
				}
			})
		})
	}
}
