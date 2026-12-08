// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"testing"
)

type partyInviteClient struct {
	*recClient
	onShield func(*Creature)
}

func (c *partyInviteClient) SendCreatureShield(target *Creature) {
	c.onShield(target)
	c.recClient.SendCreatureShield(target)
}

func TestPlayerRequestsRespectTargetVisibility(t *testing.T) {
	s, clients := combatScenario(t, chatCfg,
		cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4}, cfx{"Carol", pos(125, 105, 7), 4})
	s.must(func() {
		g, alice, gm, distant := s.g, s.pl("Alice"), s.pl("Bob"), s.pl("Carol")
		clockAt(g, 10_000)
		group := *gm.group
		group.GhostAccess = 5
		gm.group = &group
		toggleGhost := func(hidden bool) {
			t.Helper()
			if !g.TalkFunction("ghost", &gm.Creature, "/ghost", "") || gm.IsGhost() != hidden {
				t.Fatalf("/ghost did not set ghost state to %t", hidden)
			}
		}
		toggleGhost(true)
		if !alice.CanSee(gm.Position()) || alice.CanSeeCreature(&gm.Creature) ||
			alice.CanSee(distant.Position()) || !alice.CanSeeCreature(&distant.Creature) {
			t.Fatal("expected a hidden GM nearby and a non-ghost player out of view")
		}

		offer := equip(t, g, alice, SLOT_BACKPACK, 1988, 1)
		g.PlayerCreatePrivateChannel(alice.id)
		channel := g.chatGetPrivateChannel(alice)
		if channel == nil {
			t.Fatal("private channel was not created")
		}
		owner := clients["Alice"]
		assertSilent := func(what string, client *recClient, from int) {
			t.Helper()
			if events := since(client, from); len(events) != 0 {
				t.Errorf("%s: unexpected events %q", what, events)
			}
		}
		for _, target := range []*Player{gm, distant} {
			client := clients[target.name]
			markOwner, markTarget := mark(owner), mark(client)
			g.PlayerInviteToParty(alice.id, target.id)
			assertSilent("denied party invite for "+target.name, owner, markOwner)
			if alice.party != nil || len(target.partyInvitations) != 0 {
				t.Errorf("party invite changed state for %s", target.name)
			}
			g.PlayerRequestTrade(alice.id, slotPos(SLOT_BACKPACK), int16(SLOT_BACKPACK), target.id, offer.Type().ClientID)
			wantEvents(t, "denied trade request for "+target.name, since(owner, markOwner),
				[]string{"text:0x19:Sorry, not possible."})
			assertSilent("denied requests received by "+target.name, client, markTarget)
			if alice.trade.phase != tradeNone || target.trade.phase != tradeNone {
				t.Errorf("trade request changed state for %s", target.name)
			}
		}

		gmClient := clients["Bob"]
		markOwner, markGM := mark(owner), mark(gmClient)
		g.PlayerChannelInvite(alice.id, gm.name)
		assertSilent("hidden GM invite response", owner, markOwner)
		assertSilent("hidden GM channel invite", gmClient, markGM)
		if channel.isInvited(gm) {
			t.Error("hidden GM was invited to the channel")
		}

		markOwner = mark(owner)
		g.PlayerChannelInvite(alice.id, distant.name)
		wantEvents(t, "distant player invite response", since(owner, markOwner), []string{"text:0x19:Carol has been invited."})
		if !channel.isInvited(distant) {
			t.Error("distant non-ghost player could not be invited by name")
		}
		markOwner = mark(owner)
		g.PlayerChannelExclude(alice.id, distant.name)
		wantEvents(t, "distant player exclusion response", since(owner, markOwner), []string{"text:0x19:Carol has been excluded."})
		if channel.isInvited(distant) {
			t.Error("distant non-ghost player could not be excluded by name")
		}

		toggleGhost(false)
		g.PlayerChannelInvite(alice.id, gm.name)
		g.PlayerOpenChannel(gm.id, channel.id)
		toggleGhost(true)
		if channel.users[gm.id] != gm || !channel.isInvited(gm) {
			t.Fatal("GM must still be invited and present in the channel")
		}
		markOwner, markGM = mark(owner), mark(gmClient)
		g.PlayerChannelExclude(alice.id, gm.name)
		assertSilent("hidden GM exclusion response", owner, markOwner)
		assertSilent("hidden GM channel close", gmClient, markGM)
		if channel.users[gm.id] != gm || !channel.isInvited(gm) {
			t.Error("hidden GM was excluded from the channel")
		}
	})
}
