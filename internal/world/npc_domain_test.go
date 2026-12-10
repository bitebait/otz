// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

func TestNPCActionXMLLocation(t *testing.T) {
	const file = "npc/lib/test-dialogue.xml"
	hooks := &npcAppearanceHooks{}
	g := &Game{Scripts: hooks}
	n, p := &NPC{}, &Player{}
	s := &npcInteraction{NPCState: NPCState{ItemID: -1}}
	r := &datapack.NpcResponse{
		XMLFile: file,
		Line:    12,
		Actions: []datapack.NpcAction{
			{Kind: datapack.NpcActionScript, Line: 15, StrValue: "return 1"},
		},
	}
	g.npcRespond(n, p, s, r, -1)
	if got := hooks.context; got.XMLFile != file || got.Line != 15 || !got.Temporary || got.Code != "return 1" || got.Action != &r.Actions[0] {
		t.Errorf("inline action context = %+v", got)
	}

	r.Function, r.Output = true, "answer"
	g.npcRespond(n, p, s, r, -1)
	if got := hooks.context; got.XMLFile != file || got.Line != 12 || got.Temporary || got.Code != "answer" || got.Action != nil {
		t.Errorf("response function context = %+v", got)
	}
}

type npcRemovalHooks struct {
	npcLifecycleHooks
	disappear func(*NPC, *Creature)
	response  func(*NPC, *Player, NPCActionContext)
	say       func(*NPC)
}

func (h npcRemovalHooks) OnNPCDisappear(n *NPC, c *Creature) { h.disappear(n, c) }

func (h npcRemovalHooks) RunNPCAction(n *NPC, p *Player, ctx NPCActionContext) (NPCState, bool) {
	h.response(n, p, ctx)
	return ctx.State, true
}

func (h npcRemovalHooks) OnNPCSay(n *NPC, _ *Creature, _ enums.SpeakClasses, _ string) { h.say(n) }

func (c *recClient) SendShop([]ShopOffer)                                              { c.rec("SendShop") }
func (c *recClient) SendGoods(uint32, []ShopGoods)                                     { c.rec("SendGoods") }
func (c *recClient) SendCloseShop()                                                    { c.rec("SendCloseShop") }
func (c *recClient) SendTradeItem(string, []*Item, bool)                               { c.rec("SendTradeItem") }
func (c *recClient) SendCloseTrade()                                                   { c.rec("SendCloseTrade") }
func (c *fakeClient) SendShop([]ShopOffer)                                             { c.rec("SendShop") }
func (c *fakeClient) SendGoods(uint32, []ShopGoods)                                    { c.rec("SendGoods") }
func (c *fakeClient) SendCloseShop()                                                   { c.rec("SendCloseShop") }
func (c *fakeClient) SendTradeItem(string, []*Item, bool)                              { c.rec("SendTradeItem") }
func (c *fakeClient) SendCloseTrade()                                                  { c.rec("SendCloseTrade") }
func (*recScripts) LoadNPC(*NPC, *datapack.NpcType) bool                               { return true }
func (*recScripts) DiscardNPC(*NPC)                                                    {}
func (*recScripts) ResetNPCVM()                                                        {}
func (*recScripts) OnNPCAppear(*NPC, *Creature)                                        {}
func (*recScripts) OnNPCDisappear(*NPC, *Creature)                                     {}
func (*recScripts) OnNPCMove(*NPC, *Creature, position.Position, position.Position)    {}
func (*recScripts) OnNPCSay(*NPC, *Creature, enums.SpeakClasses, string)               {}
func (*recScripts) OnNPCThink(*NPC)                                                    {}
func (*recScripts) OnNPCCloseChannel(*NPC, *Player)                                    {}
func (*recScripts) OnNPCEndTrade(*NPC, *Player)                                        {}
func (*recScripts) OnNPCShop(*NPC, ShopRef, *Player, uint32, uint8, uint8, bool, bool) {}
func (*recScripts) ReleaseShopRefs(*NPC, ShopRef, ShopRef)                             {}
func (*recScripts) RunNPCAction(*NPC, *Player, NPCActionContext) (NPCState, bool) {
	return NPCState{}, false
}
func (*recScripts) OnTradeRequest(*Player, *Player, *Item) bool                         { return true }
func (*recScripts) OnTradeAccept(*Player, *Player, *Item, *Item) bool                   { return true }
func (*fakeScripts) LoadNPC(*NPC, *datapack.NpcType) bool                               { return true }
func (*fakeScripts) DiscardNPC(*NPC)                                                    {}
func (*fakeScripts) ResetNPCVM()                                                        {}
func (*fakeScripts) OnNPCAppear(*NPC, *Creature)                                        {}
func (*fakeScripts) OnNPCDisappear(*NPC, *Creature)                                     {}
func (*fakeScripts) OnNPCMove(*NPC, *Creature, position.Position, position.Position)    {}
func (*fakeScripts) OnNPCSay(*NPC, *Creature, enums.SpeakClasses, string)               {}
func (*fakeScripts) OnNPCThink(*NPC)                                                    {}
func (*fakeScripts) OnNPCCloseChannel(*NPC, *Player)                                    {}
func (*fakeScripts) OnNPCEndTrade(*NPC, *Player)                                        {}
func (*fakeScripts) OnNPCShop(*NPC, ShopRef, *Player, uint32, uint8, uint8, bool, bool) {}
func (*fakeScripts) ReleaseShopRefs(*NPC, ShopRef, ShopRef)                             {}
func (*fakeScripts) RunNPCAction(*NPC, *Player, NPCActionContext) (NPCState, bool) {
	return NPCState{}, false
}
func (*fakeScripts) OnTradeRequest(*Player, *Player, *Item) bool       { return true }
func (*fakeScripts) OnTradeAccept(*Player, *Player, *Item, *Item) bool { return true }

type npcLifecycleHooks struct {
	commerceHooks
	discard func(*NPC)
	reset   func()
}

func (h npcLifecycleHooks) DiscardNPC(n *NPC) {
	if h.discard != nil {
		h.discard(n)
	}
}

func (h npcLifecycleHooks) ResetNPCVM() {
	if h.reset != nil {
		h.reset()
	}
}

type commerceHooks struct {
	*recScripts
	load   func(*NPC) bool
	appear func(*NPC, *Creature)
	close  func(*NPC, ShopRef, ShopRef)
	end    func(*NPC, *Player)
	buy    func(*NPC, ShopRef, uint32, uint8, uint8)
	accept func(*Player, *Player, *Item, *Item) bool
}

func (h commerceHooks) LoadNPC(n *NPC, _ *datapack.NpcType) bool {
	return h.load == nil || h.load(n)
}
func (h commerceHooks) OnNPCAppear(n *NPC, c *Creature) {
	if h.appear != nil {
		h.appear(n, c)
	}
}
func (h commerceHooks) ReleaseShopRefs(n *NPC, buy, sell ShopRef) {
	if h.close != nil {
		h.close(n, buy, sell)
	}
}
func (h commerceHooks) OnNPCEndTrade(n *NPC, p *Player) {
	if h.end != nil {
		h.end(n, p)
	}
}
func (h commerceHooks) OnNPCShop(n *NPC, ref ShopRef, _ *Player, id uint32, sub, amount uint8, _, _ bool) {
	if h.buy != nil {
		h.buy(n, ref, id, sub, amount)
	}
}
func (h commerceHooks) OnTradeAccept(p, partner *Player, it, counter *Item) bool {
	return h.accept == nil || h.accept(p, partner, it, counter)
}

func loadCommerceNPC(t *testing.T) *datapack.NpcType {
	t.Helper()
	def, _, err := datapack.LoadNpcByName("XML82Example", datapack.NpcOptions{DataDir: dataRoot})
	if err != nil {
		t.Fatal(err)
	}
	return def
}

type npcChannelRecorder struct {
	*recScripts
	heard, closed []*NPC
}

func (r *npcChannelRecorder) OnNPCSay(n *NPC, _ *Creature, class enums.SpeakClasses, _ string) {
	if class == enums.SPEAK_PRIVATE_PN {
		r.heard = append(r.heard, n)
	}
}

func (r *npcChannelRecorder) OnNPCCloseChannel(n *NPC, _ *Player) {
	r.closed = append(r.closed, n)
}

type partyShieldEvent struct {
	id     uint32
	shield enums.PartyShields
}

type partyShieldRecorder struct {
	*recClient
	owner  *Player
	events []partyShieldEvent
}

func (r *partyShieldRecorder) SendCreatureShield(c *Creature) {
	if !c.IsRemoved() && r.owner.CanSeeCreature(c) && viewCanSee(r.owner.Position(), c.Position()) {
		r.events = append(r.events, partyShieldEvent{c.id, r.owner.PartyShield(c)})
	}
}

func npcAt(t *testing.T, g *Game, def *datapack.NpcType, at position.Position) *NPC {
	t.Helper()
	g.NPCLoader = func(string, string) (*datapack.NpcType, error) { return def, nil }
	id, ok := g.CreateNPC(def.Key(), at)
	if !ok || id == 0 {
		t.Fatalf("NPC not placed in %v", at)
	}
	return g.CreatureByID(id).npc
}

// npcFollowFixture starts the merchant six tiles west of Alice and makes it follow her.
func npcFollowFixture(t *testing.T, e *stateEnv) (*Game, *NPC, *Player) {
	t.Helper()
	g, alice := e.s.g, e.s.pl("Alice")
	n := npcAt(t, g, loadCommerceNPC(t), pos(104, 105, 7))
	e.vs.drain()
	if !g.NPCFollow(n, alice.id) || n.followed != &alice.Creature || !n.hasFollowPath || !n.updatingFollowPath || len(n.walkDirs) < 4 {
		t.Fatalf("fixture: following route: followed=%v route=%v mark=%v steps=%d", n.followed == &alice.Creature, n.hasFollowPath, n.updatingFollowPath, len(n.walkDirs))
	}
	return g, n, alice
}
