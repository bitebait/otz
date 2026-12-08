// SPDX-License-Identifier: GPL-3.0-or-later

package protogame

import (
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/world"
)

func TestClientReceivesChatAndDialogPacketsInOrder(t *testing.T) {
	pos := position.Position{X: 100, Y: 200, Z: 7}
	e := newEnv(t, envOpts{})
	cat := realCatalog(t)
	ground, _, _ := pickTypes(t, cat)
	game := world.NewGame(cat, nil)
	loadFlat(t, game, ground, 100, 101, 200, 200, pos.Z)
	game.SetPersistence(combatStore{fakeStore: e.store, heroPos: pos})
	e.srv.d.Game = game
	now := time.Unix(1_700_000_100, 0)
	e.srv.d.Now = func() time.Time { return now }
	got := make(chan world.GameClient, 1)
	e.cmds.onLogin = func(req world.LoginRequest, cl world.GameClient) { got <- cl; game.Login(req, cl) }
	g := dialTestclientHero(t, e, catalogItemKind(cat))
	client := <-got
	waitForLoginStats(t, g)
	pid := g.V.Self
	hero := game.PlayerByID(pid)
	post := func(f func()) {
		done := make(chan struct{})
		e.q.Post(func() { f(); close(done) })
		<-done
	}
	post(func() {
		client.SendChannelsDialog([]world.ChannelEntry{{ID: 65535, Name: "Private Chat Channel"}, {ID: 9, Name: "Help"}})
		client.SendChannel(9, "Help")
		client.SendToChannel(&hero.Creature, enums.SPEAK_CHANNEL_Y, "oi", 9, 0)
		client.SendChannelMessage("Guild", "Bem-vindos", enums.SPEAK_CHANNEL_W, 0)
		client.SendOpenPrivateChannel("Bob")
		client.SendRuleViolationsChannel(3, []world.RuleViolationEntry{{Reporter: &hero.Creature, Text: "socorro", Time: 1_700_000_040}})
		client.SendRemoveReport("Bob")
		client.SendRuleViolationCancel("Bob")
		client.SendLockRuleViolation()
		client.SendCreatePrivateChannel(100, "Hero's Channel")
		client.SendClosePrivate(100)
		client.SendTextWindowRaw(9, ground.ID, "commands")
		client.SendHouseWindow(77, "Ana\nBob")
		client.SendCreatureEmblem(&hero.Creature, pos, 1)
		client.SendFYIBox("fim")
	})
	var evs []testclient.Event
	for {
		ev, err := g.Wait(func(testclient.Event) bool { return true }, 3*time.Second)
		if err != nil {
			t.Fatalf("after %d events: %v", len(evs), err)
		}
		if len(evs) == 0 && ev.Op != 0xAB {
			continue
		}
		if ev.Op == 0x1E {
			continue
		}
		evs = append(evs, ev)
		if ev.Op == 0x15 {
			break
		}
	}
	want := []byte{0xAB, 0xAC, 0xAA, 0xAA, 0xAD, 0xAE, 0xAA, 0xAF, 0xB0, 0xB1, 0xB2, 0xB3, 0x96, 0x97, 0x6C, 0x6A, 0x15}
	var ops []byte
	for _, ev := range evs {
		ops = append(ops, ev.Op)
	}
	if string(ops) != string(want) {
		t.Fatalf("order of the events:\n got % x\nwant % x", ops, want)
	}
	if l := evs[0].Channels; len(l) != 2 || l[0].ID != 65535 || l[1].Name != "Help" {
		t.Errorf("0xAB = %+v", l)
	}
	if ev := evs[2]; ev.ID != 1 || ev.Name != "Hero" || ev.Level != uint16(hero.Level()) || ev.Class != 7 || ev.Channel != 9 || ev.Text != "oi" {
		t.Errorf("0xAA of the player = %+v", ev)
	}
	if ev := evs[3]; ev.ID != 0 || ev.Name != "Guild" || ev.Level != 0 || ev.Class != 8 || ev.Channel != 0 || ev.Text != "Bem-vindos" {
		t.Errorf("0xAA without a creature = %+v", ev)
	}
	if ev := evs[5]; ev.Channel != 3 {
		t.Errorf("0xAE = %+v", ev)
	}
	if ev := evs[6]; ev.ID != 2 || ev.Class != 9 || ev.Value != 60 || ev.Text != "socorro" || ev.Name != "Hero" {
		t.Errorf("0xAA type 9 = %+v", ev)
	}
	if ev := evs[12]; ev.ID != 9 || ev.Text != "commands" || ev.Writer != "" || ev.Date != "" || ev.Value != 8 || ev.Item.ClientID != ground.ClientID {
		t.Errorf("0x96 = %+v / %+v", ev, ev.Item)
	}
	if ev := evs[13]; ev.ID != 77 || ev.Text != "Ana\nBob" || ev.Value != 0 {
		t.Errorf("0x97 = %+v", ev)
	}
	if ev := evs[14]; ev.Op != 0x6C || ev.ID != pid {
		t.Errorf("0x6C = %+v", ev)
	}
	if ev := evs[15]; ev.Op != 0x6A || ev.Thing == nil || ev.Thing.Creature != pid {
		t.Errorf("0x6A = %+v", ev)
	}
	if n, ok := g.V.Channels[9]; !ok || n != "Help" {
		t.Errorf("channel 9 = %q %v", n, ok)
	}
	if _, ok := g.V.Channels[100]; ok {
		t.Error("the 0xB3 should have closed the channel 100")
	}
	if _, ok := g.V.Channels[3]; !ok {
		t.Error("the 0xAE should have opened the channel 3")
	}
	if c := g.V.Creatures[pid]; c == nil || c.Name != "Hero" {
		t.Errorf("hero after the 0x61 = %+v", c)
	}
}

func TestClientReceivesTileContainerAndOutfitUpdates(t *testing.T) {
	pos := position.Position{X: 100, Y: 200, Z: 7}
	east := position.Position{X: 101, Y: 200, Z: 7}
	e := newEnv(t, envOpts{})
	cat := realCatalog(t)
	ground, _, down := pickTypes(t, cat)
	game := world.NewGame(cat, nil)
	loadFlat(t, game, ground, 100, 101, 200, 200, pos.Z)
	game.SetPersistence(combatStore{fakeStore: e.store, heroPos: pos})
	e.srv.d.Game = game
	got := make(chan world.GameClient, 1)
	e.cmds.onLogin = func(req world.LoginRequest, cl world.GameClient) { got <- cl; game.Login(req, cl) }
	g := dialTestclientHero(t, e, catalogItemKind(cat))
	client := (<-got).(sessionUpdateSender)
	waitForLoginStats(t, g)
	pid := g.V.Self

	var stackable, bag *items.ItemType
	cat.ForEach(func(it *items.ItemType) {
		switch {
		case stackable == nil && it.Stackable && it.ClientID != 0 && it.ID >= 100:
			stackable = it
		case bag == nil && it.ID >= 100 && it.IsContainer() && it.ClientID != 0 && it.MaxItems >= 8 && it.MaxItems < 200:
			bag = it
		}
	})
	look := enums.Outfit{LookType: 267, LookHead: 10, LookBody: 20, LookLegs: 30, LookFeet: 40, LookAddons: 3}
	post := func(f func()) {
		done := make(chan struct{})
		e.q.Post(func() { f(); close(done) })
		<-done
	}
	post(func() {
		b := game.CreateItem(bag.ID, 1)
		b.AddItem(game.CreateItem(down.ID, 1))
		b.AddItem(game.CreateItem(stackable.ID, 5))
		client.SendUpdateTile(game.Map.TileAt(east), east)
		client.SendContainer(3, b, true)
		client.SendAddContainerItem(3, game.CreateItem(stackable.ID, 7))
		client.SendUpdateContainerItem(3, 1, game.CreateItem(stackable.ID, 9))
		client.SendRemoveContainerItem(3, 0)
		client.SendCreatureOutfit(game.CreatureByID(pid), look)
		client.SendFYIBox("oi")
	})
	var ops []byte
	for {
		ev, err := g.Wait(func(ev testclient.Event) bool {
			switch ev.Op {
			case 0x69, 0x6E, 0x70, 0x71, 0x72, 0x8E, 0x15:
				return true
			}
			return false
		}, 3*time.Second)
		if err != nil {
			t.Fatalf("after %x: %v", ops, err)
		}
		ops = append(ops, ev.Op)
		if ev.Op == 0x15 {
			if ev.Text != "oi" {
				t.Errorf("0x15 = %q", ev.Text)
			}
			break
		}
		switch ev.Op {
		case 0x69:
			if ev.Pos != east || ev.Flag || len(ev.Things) != 1 || ev.Things[0].Item == nil || ev.Things[0].Item.ClientID != ground.ClientID {
				t.Errorf("0x69 = %+v", ev)
			}
		case 0x6E:
			if c := ev.Container; ev.CID != 3 || c == nil || c.ClientID != bag.ClientID || c.Name != bag.Name ||
				c.Capacity != uint8(bag.MaxItems) || !c.HasParent || len(c.Items) != 2 {
				t.Errorf("0x6E = %+v / %+v", ev, c)
			}
		case 0x8E:
			if ev.ID != pid || ev.Current == nil || ev.Current.LookType != 267 || ev.Current.Addons != 3 || ev.Flag {
				t.Errorf("0x8E = %+v / %+v", ev, ev.Current)
			}
		}
	}
	if string(ops) != string([]byte{0x69, 0x6E, 0x70, 0x71, 0x72, 0x8E, 0x15}) {
		t.Errorf("order of the events = % x", ops)
	}
	c := g.V.Containers[3]
	if c == nil || len(c.Items) != 2 || c.Items[0].ClientID != stackable.ClientID || c.Items[0].Count != 9 ||
		c.Items[1].ClientID != stackable.ClientID || c.Items[1].Count != 5 {
		t.Errorf("window 3 = %+v", c)
	}
	if th := g.V.ThingsAt(east); len(th) != 1 || th[0].Item == nil || th[0].Item.ClientID != ground.ClientID {
		t.Errorf("tile %v = %+v", east, th)
	}
	if o := g.V.Creatures[pid].Outfit; o.LookType != 267 || o.Feet != 40 {
		t.Errorf("outfit of the player in the View = %+v", o)
	}

	post(func() {
		client.SendCloseContainer(3)
		client.SendReLoginWindow()
	})
	if _, err := g.WaitOp(0x28, 3*time.Second); err != nil {
		t.Fatal(err)
	}
	if !g.V.Removed || g.V.Containers[3] != nil {
		t.Errorf("after the 0x28: removed=%v, window 3 = %+v", g.V.Removed, g.V.Containers[3])
	}
}

type sessionUpdateSender interface {
	SendCreatureOutfit(c *world.Creature, outfit enums.Outfit)
	SendUpdateTile(t *world.Tile, pos position.Position)
	SendContainer(cid uint8, container *world.Item, hasParent bool)
	SendCloseContainer(cid uint8)
	SendAddContainerItem(cid uint8, it *world.Item)
	SendUpdateContainerItem(cid, slot uint8, it *world.Item)
	SendRemoveContainerItem(cid, slot uint8)
	SendReLoginWindow()
	SendFYIBox(text string)
}
