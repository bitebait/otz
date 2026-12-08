// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
)

func TestMRWorld2Channels(t *testing.T) {
	s, clients := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(111, 105, 7), 1})
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		chat := g.cs()
		chat.normal[8] = g.newChatChannel(8, "Staff", 0)
		chat.normal[8].level, chat.normal[8].access = 30, 2
		chat.normal[5] = g.newChatChannel(5, "Game", chatStaticFlags)
		chat.normal[channelRVRID] = g.newChatChannel(channelRVRID, "Reports", chatStaticFlags)
		chat.private[100] = g.newChatChannel(100, "Private", chatStaticFlags)
		want := []ChannelInfo{
			{ID: 5, Name: "Game", Flags: chatStaticFlags, Level: 1},
			{ID: 8, Name: "Staff", Level: 30, Access: 2},
		}
		if got := g.ChannelList(); !slices.Equal(got, want) {
			t.Errorf("ChannelList = %+v, want %+v", got, want)
		}
		am := mark(clients["Alice"])
		if !g.OpenChannel(alice.id, 5) || g.OpenChannel(alice.id, 5) || g.OpenChannel(alice.id, 8) || g.OpenChannel(0, 5) {
			t.Error("OpenChannel returned an unexpected result for a join, duplicate or denied channel")
		}
		wantEvents(t, "OpenChannel", chatEv(clients["Alice"], am, "chan:"), []string{"chan:5:Game"})

		speaker := g.newMonster(&datapack.MonsterType{Name: "Rat"})
		if !g.placeNewMonster(speaker, pos(112, 105, 7), false, false, true) {
			t.Error("could not place the speaker")
			return
		}
		am, bm := mark(clients["Alice"]), mark(clients["Bob"])
		const channelID = 0x1234
		class := uint8(enums.SPEAK_CHANNEL_Y)
		if !g.CreatureChannelSay(alice.id, speaker.id, "Hello", class, channelID) ||
			g.CreatureChannelSay(speaker.id, alice.id, "Bad recipient", class, channelID) ||
			g.CreatureChannelSay(alice.id, 0, "Bad speaker", class, channelID) {
			t.Error("CreatureChannelSay did not validate the speaker and recipient")
		}
		wantEvents(t, "recipient", chatEv(clients["Alice"], am, "tochan:"),
			[]string{fmt.Sprintf("tochan:%d:%d:Rat:Hello:0", channelID, class)})
		wantEvents(t, "bystander", chatEv(clients["Bob"], bm, "tochan:"), nil)
	})
}

func TestMRWorld2Items(t *testing.T) {
	s := newScenario(t, "")
	s.must(func() {
		g := s.g
		outer, inner := g.CreateItem(1988, 1), g.CreateItem(1988, 1)
		outer.SetVirtualParent()
		coin := g.CreateItem(2148, 1)
		if got, ok := g.ContainerItems(outer); len(got) != 0 || !ok {
			t.Errorf("empty container = %v, %t", got, ok)
		}
		inner.internalAddThing(g.CreateItem(2148, 1))
		outer.internalAddThing(coin)
		outer.internalAddThing(inner)
		got, ok := g.ContainerItems(outer)
		if !ok || !slices.Equal(got, []*Item{inner, coin}) {
			t.Error("ContainerItems did not return the direct children in slot order")
		} else {
			got[0] = nil
			if outer.Contents()[0] != inner {
				t.Error("ContainerItems exposed the backing slice")
			}
		}
		if _, ok := g.ContainerItems(coin); ok {
			t.Error("ContainerItems accepted a non-container")
		}
		if !g.IsItemDoor(1213) || g.IsItemDoor(2148) || g.IsItemDoor(65535) {
			t.Error("IsItemDoor classified the server item IDs incorrectly")
		}
	})
}

func TestMRWorld2TradeLimit(t *testing.T) {
	s, clients := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(111, 105, 7), 1})
	for _, tc := range []struct {
		setting string
		limit   int
	}{
		{"", 100}, {"tradeLimit = 0", 100}, {"tradeLimit = -5", 100}, {"tradeLimit = 3", 3},
		{`tradeLimit = "3.5"`, 3}, {"tradeLimit = 300", 255},
	} {
		cfg := testConfig(t, tc.setting)
		s.must(func() {
			g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
			g.Config = cfg
			at := pos(110, 106, 7)
			bag := placeItem(t, g, at, 1988)
			for range tc.limit - 1 {
				bag.internalAddThing(g.CreateItem(2148, 1))
			}
			request := func() { g.PlayerRequestTrade(alice.id, at, 0, bob.id, bag.Type().ClientID) }
			request()
			if alice.trade.item != bag {
				t.Errorf("%q rejected an offer of %d items", tc.setting, tc.limit)
			} else {
				g.PlayerCloseTrade(alice.id)
			}
			bag.internalAddThing(g.CreateItem(2148, 1))
			from := mark(clients["Alice"])
			request()
			if alice.trade.phase != tradeNone {
				t.Errorf("%q accepted %d items", tc.setting, tc.limit+1)
				g.PlayerCloseTrade(alice.id)
			}
			wantEvents(t, tc.setting, only(since(clients["Alice"], from), "text:"),
				[]string{fmt.Sprintf("text:%#x:You cannot trade more than %d items.", enums.MSG_INFO_DESCR, tc.limit)})
			g.internalRemoveItem(bag, 1)
		})
	}
}

func TestCreatureChannelSayReachesCastViewer(t *testing.T) {
	s, clients := combatScenario(t, "", cfx{name: "Alice", at: pos(110, 105, 7)})
	s.must(func() {
		g, owner := s.g, s.pl("Alice")
		owner.SetCasting(true)
		viewer := &recClient{}
		ticket, failure := g.AuthenticateCast(owner.name, "")
		if failure != "" {
			t.Error(failure)
			return
		}
		g.Login(LoginRequest{Mode: LoginViewer, Cast: ticket}, viewer)
		ownerMark, viewerMark := mark(clients["Alice"]), mark(viewer)
		const channelID = 0x1234
		class := uint8(enums.SPEAK_CHANNEL_Y)
		if !g.CreatureChannelSay(owner.id, owner.id, "hello", class, channelID) {
			t.Error("could not send channel statement")
		}
		want := []string{fmt.Sprintf("tochan:%d:%d:Alice:hello:0", channelID, class)}
		wantEvents(t, "owner", chatEv(clients["Alice"], ownerMark, "tochan:"), want)
		wantEvents(t, "viewer", chatEv(viewer, viewerMark, "tochan:"), want)
	})
}
