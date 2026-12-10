// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

func (c *recClient) SendToChannel(cr *Creature, t enums.SpeakClasses, text string, ch uint16, rvrTime uint32) {
	name := ""
	if cr != nil {
		name = cr.Name()
	}
	c.rec("tochan:%d:%d:%s:%s:%d", ch, t, name, text, rvrTime)
}
func (c *recClient) SendChannelMessage(author, text string, t enums.SpeakClasses, ch uint16) {
	c.rec("chanmsg:%d:%d:%s:%s", ch, t, author, text)
}
func (c *recClient) SendChannelsDialog(list []ChannelEntry) {
	var parts []string
	for _, e := range list {
		parts = append(parts, fmt.Sprintf("%d=%s", e.ID, e.Name))
	}
	c.rec("chans:%s", strings.Join(parts, ","))
}
func (c *recClient) SendChannel(id uint16, name string)  { c.rec("chan:%d:%s", id, name) }
func (c *recClient) SendOpenPrivateChannel(name string)  { c.rec("openpriv:%s", name) }
func (c *recClient) SendRemoveReport(name string)        { c.rec("rvrremove:%s", name) }
func (c *recClient) SendRuleViolationCancel(name string) { c.rec("rvrcancel:%s", name) }
func (c *recClient) SendLockRuleViolation()              { c.rec("rvrlock") }
func (c *recClient) SendCreatePrivateChannel(id uint16, name string) {
	c.rec("createpriv:%d:%s", id, name)
}
func (c *recClient) SendClosePrivate(id uint16) { c.rec("closepriv:%d", id) }
func (c *recClient) SendRuleViolationsChannel(ch uint16, open []RuleViolationEntry) {
	var parts []string
	for _, e := range open {
		parts = append(parts, fmt.Sprintf("%s:%s:%d", e.Reporter.Name(), e.Text, e.Time))
	}
	c.rec("rvrchan:%d:%s", ch, strings.Join(parts, "|"))
}

func (f *fakeClient) SendToChannel(*Creature, enums.SpeakClasses, string, uint16, uint32) {
	f.rec("SendToChannel")
}
func (f *fakeClient) SendChannelMessage(string, string, enums.SpeakClasses, uint16) {
	f.rec("SendChannelMessage")
}
func (f *fakeClient) SendChannelsDialog([]ChannelEntry) { f.rec("SendChannelsDialog") }
func (f *fakeClient) SendChannel(uint16, string)        { f.rec("SendChannel") }
func (f *fakeClient) SendOpenPrivateChannel(string)     { f.rec("SendOpenPrivateChannel") }
func (f *fakeClient) SendRuleViolationsChannel(uint16, []RuleViolationEntry) {
	f.rec("SendRuleViolationsChannel")
}
func (f *fakeClient) SendRemoveReport(string)                 { f.rec("SendRemoveReport") }
func (f *fakeClient) SendRuleViolationCancel(string)          { f.rec("SendRuleViolationCancel") }
func (f *fakeClient) SendLockRuleViolation()                  { f.rec("SendLockRuleViolation") }
func (f *fakeClient) SendCreatePrivateChannel(uint16, string) { f.rec("SendCreatePrivateChannel") }
func (f *fakeClient) SendClosePrivate(uint16)                 { f.rec("SendClosePrivate") }

func (s *recScripts) OnJoinChannel(*Player, uint16, []*Player)  {}
func (s *recScripts) OnLeaveChannel(*Player, uint16, []*Player) {}

func (f *fakeScripts) OnJoinChannel(*Player, uint16, []*Player)  {}
func (f *fakeScripts) OnLeaveChannel(*Player, uint16, []*Player) {}

const chatCfg = "freePremium = true\n"

func chatScenario(t *testing.T, cfg string, fx ...cfx) (*scenario, map[string]*recClient) {
	t.Helper()
	s, cl := combatScenario(t, chatCfg+cfg, fx...)
	ch := loadChannelsFile(t, s.g, filepath.Join(dataRoot, "XML", "channels.xml"))
	s.must(func() { s.g.InitChat(ch) })
	t.Cleanup(func() {
		done := make(chan struct{})
		if !s.q.PostCompletion(func() {
			defer close(done)
			s.g.CloseChat()
		}) {
			s.g.CloseChat()
			return
		}
		<-done
	})
	return s, cl
}

func loadChannelsFile(t *testing.T, g *Game, path string) *datapack.Channels {
	t.Helper()
	ch, _, err := datapack.LoadChannels(path, g.Vocations)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return ch
}

func loadChannelsXML(t *testing.T, g *Game, body string) *datapack.Channels {
	t.Helper()
	path := filepath.Join(t.TempDir(), "channels.xml")
	if err := os.WriteFile(path, []byte("<?xml version=\"1.0\"?>\n<channels>\n"+body+"\n</channels>\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return loadChannelsFile(t, g, path)
}

func flagBits(fs ...enums.PlayerFlags) uint64 {
	var v uint64
	for _, f := range fs {
		v |= uint64(1) << uint(f)
	}
	return v
}

type chatHooks struct {
	*recScripts
	join, leave func(p *Player, ch uint16, users []*Player)
}

func (h *chatHooks) OnJoinChannel(p *Player, ch uint16, users []*Player) {
	if h.join != nil {
		h.join(p, ch, users)
	}
}
func (h *chatHooks) OnLeaveChannel(p *Player, ch uint16, users []*Player) {
	if h.leave != nil {
		h.leave(p, ch, users)
	}
}

func names(ps []*Player) string {
	var out []string
	for _, p := range ps {
		out = append(out, p.name)
	}
	return strings.Join(out, ",")
}

func chatEv(c *recClient, from int, prefixes ...string) []string {
	return only(since(c, from), prefixes...)
}

func mark(c *recClient) int { return len(c.events()) }

func indexOfPrefix(ev []string, prefix string) int {
	for i, e := range ev {
		if strings.HasPrefix(e, prefix) {
			return i
		}
	}
	return -1
}

type chatObs struct{ log *[]string }

func (o chatObs) AddUser(pid uint32, ch uint16) { *o.log = append(*o.log, fmt.Sprintf("add:%d", ch)) }
func (o chatObs) RemoveUser(pid uint32, ch uint16) {
	*o.log = append(*o.log, fmt.Sprintf("remove:%d", ch))
}
func (o chatObs) Talk(pid uint32, ch uint16, t enums.SpeakClasses, text string) {
	*o.log = append(*o.log, fmt.Sprintf("talk:%d:%s", ch, text))
}

var _ = position.Position{}

func TestStateReportBugExtendedOpcodeAndRegistration(t *testing.T) {
	e := stateScenario(t, "", time.Date(2026, 11, 23, 6, 0, 0, 0, time.UTC))
	s := e.s
	s.must(func() {
		g := s.g
		alice := g.PlayerByName("Alice")
		g.PlayerReportBug(alice.id, "without permission")
		if len(e.h.calls) != 0 {
			t.Errorf("without CanReportBugs 0xE6 does not run events: %v", e.h.calls)
		}
		withFlag(alice, enums.PlayerFlag_CanReportBugs)
		g.PlayerReportBug(alice.id, "achei um bug")
		g.PlayerExtendedOpcode(alice.id, 5, "dados")
		g.PlayerReportBug(987654, "unknown player")
		g.PlayerExtendedOpcode(987654, 1, "unknown player")
		if fmt.Sprint(e.h.calls) != "[bug:Alice:achei um bug ext:Alice:5:dados]" {
			t.Errorf("events: %v", e.h.calls)
		}
	})
	for _, loaded := range []bool{true, false} {
		name := fmt.Sprintf("Otc%t", loaded)
		s.store.add(name, s.record(uint32(30+map[bool]int{true: 1, false: 0}[loaded]), pos(113, 105, 7)))
		s.must(func() { e.h.events = map[string]bool{"ExtendedOpcode": loaded} })
		c := &recClient{name: name}
		s.do(func() {
			s.g.Login(LoginRequest{Name: name, AccountID: 300, OS: enums.CLIENTOS_OTCLIENT_LINUX, Version: 860, IP: 0x0100007F}, c)
		})
		s.must(func() {
			p := s.g.PlayerByName(name)
			if p == nil {
				t.Fatalf("%s login: %v", name, c.events())
			}
			if has := len(p.events) == 1 && p.events[0] == "ExtendedOpcode"; has != loaded {
				t.Errorf("uploaded event=%v: registered=%v (%v)", loaded, has, p.events)
			}
		})
	}
}

func followFixture(t *testing.T, e *stateEnv) (*Game, *Player, *Creature, []position.Position) {
	t.Helper()
	g, alice := e.s.g, e.s.pl("Alice")
	target := monsterOf(t, g, pos(116, 108, 7))
	g.PlayerFollow(alice.id, target.id)
	e.vs.drain()
	if alice.followed != target || len(alice.walkDirs) < 4 || alice.Position() != pos(110, 105, 7) {
		t.Fatalf("fixture: following with several steps pending: followed creature=%v steps=%d at %v", alice.followed == target, len(alice.walkDirs), alice.Position())
	}
	return g, alice, target, walk(alice.Position(), alice.walkDirs)
}

type mailHooks struct {
	*recScripts
	receive, send func(*Player, *Player, *Item, bool) bool
}

func (h *mailHooks) OnMailReceive(receiver, sender *Player, item *Item, open bool) bool {
	return h.receive == nil || h.receive(receiver, sender, item, open)
}

func (h *mailHooks) OnMailSend(sender, receiver *Player, item *Item, open bool) bool {
	return h.send == nil || h.send(sender, receiver, item, open)
}

func mailItem(t *testing.T, g *Game, id uint16, text string) *Item {
	t.Helper()
	it := mustItem(t, g, id, 1)
	it.attrs.SetString("text", text)
	return it
}

func TestMailLockerAndThrow(t *testing.T) {
	s, cl := moveScenario(t)
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		at := pos(111, 105, 7)
		g.AddTown(2, "Porto", at)
		placeItem(t, g, at, 2593)
		physical := placeItem(t, g, pos(112, 106, 7), 2589)
		physical.attrs.SetInt("depotid", 2)
		markBob := len(cl["Bob"].events())
		g.PlayerUseItem(bob.id, physical.Position(), physical.indexInParent(), 3, 3497, false)
		locker := bob.openContainers[3]
		if locker == nil || locker == physical || locker.Tile() != physical.tile ||
			!bob.depots[2].used || len(locker.Contents()) != 1 || locker.Contents()[0].ID != 2594 {
			t.Fatalf("locker pessoal: %v packets=%v", locker, since(cl["Bob"], markBob))
		}
		wantEvents(t, "0x6E", only(since(cl["Bob"], markBob), "container:", "contents:"), []string{"container:3:2589:false", "contents:3:2594"})
		const address = " Bob \n porto \ncontents"
		it := mailItem(t, g, 2597, address)
		g.AddPlayerItem(alice, it, false, SLOT_LEFT)
		var calls []string
		wantOpen := true
		hooks := &mailHooks{recScripts: s.scripts}
		g.Scripts = hooks
		hooks.receive = func(to, from *Player, delivered *Item, open bool) bool {
			if to != bob || from != alice || delivered != it || delivered.ID != 2598 || delivered.text() != address || open != wantOpen {
				t.Errorf("receive: to=%p from=%p id=%d open=%t", to, from, delivered.ID, open)
			}
			calls = append(calls, "receber")
			if open {
				bob.client.SendTextMessage(enums.MessageClasses(25), "New mail has arrived.")
			}
			return false
		}
		hooks.send = func(from, to *Player, delivered *Item, open bool) bool {
			if to != bob || from != alice || delivered != it || delivered.ID != 2598 || open != wantOpen {
				t.Errorf("send: to=%p from=%p id=%d open=%t", to, from, delivered.ID, open)
			}
			calls = append(calls, "enviar")
			return true
		}
		s.scripts.onItemMove = func(actor *Creature, item *Item, tile *Tile, add bool) uint32 {
			if item == it && add && tile.pos == at {
				if item.ID != 2597 || actor != &alice.Creature {
					t.Error("AddItem must take unmarked letter and actor from 0x78")
				}
				calls = append(calls, "add")
			}
			return 1
		}
		cl["Alice"].verbose, cl["Bob"].verbose = true, true
		markBob, markAlice := len(cl["Bob"].events()), len(cl["Alice"].events())
		g.PlayerMoveThing(alice.id, slotPos(SLOT_LEFT), 3505, 0, at, 1)
		wantEvents(t, "AddItem → Receive → Send", calls, []string{"add", "receber", "enviar"})
		wantEvents(t, "window", only(since(cl["Bob"], markBob), "addcont:", "updcont:", "text:"),
			[]string{"addcont:3:2597", "updcont:3:0:2598", "text:0x19:New mail has arrived."})
		aliceEvents := only(since(cl["Alice"], markAlice), "addtile:2597", "remtile", "cancel:", "text:")
		wantEvents(t, "letter on the tile", aliceEvents, []string{"addtile:2597@111,105,7#2", "remtile@111,105,7#2"})
		if it.parentContainer() != locker || locker.Contents()[0] != it {
			t.Fatalf("sending mail should add and remove the letter from the map without sending a cancel: %v", aliceEvents)
		}
		g.setNextActionNow(bob)
		g.PlayerUseItem(bob.id, physical.Position(), physical.indexInParent(), 9, 3497, false)
		if bob.containerID(locker) != -1 {
			t.Fatal("reusing the locker should close it at its open index")
		}
		g.useContainer(bob, 5, locker.Contents()[1])
		wantOpen, calls = false, nil
		it = mailItem(t, g, 2597, address)
		markBob = len(cl["Bob"].events())
		if g.PlayerMail(&alice.Creature, "bOb", 2, it) || it.parentContainer() != locker {
			t.Fatal("receive veto preserves delivery and arrives at the return of the common door")
		}
		wantEvents(t, "callbacks", calls, []string{"receber", "enviar"})
		wantEvents(t, "chest is not the locker", only(since(cl["Bob"], markBob), "addcont:", "updcont:", "text:"), nil)
		g.useContainer(alice, 4, physical)
		if alice.openContainers[4] == locker || len(alice.openContainers[4].Contents()) != 1 || len(physical.Contents()) != 0 {
			t.Fatal("two players must have different lockers, off the map pile")
		}
		g.moveCreatureTile(nil, &bob.Creature, bob.tile, g.Map.TileAt(pos(112, 109, 7)), true)
		if bob.openContainers[5] != nil {
			t.Fatal("depot sub-container must close on exiting range")
		}
	})
}

type caseSensitiveMailStore struct {
	*fakeStore
	canonical string
}

func (s caseSensitiveMailStore) GetGUIDByName(name string, multiworld bool) (uint32, string, bool) {
	if name != s.canonical {
		return 0, "", false
	}
	return s.fakeStore.GetGUIDByName(name, multiworld)
}

func (s caseSensitiveMailStore) LoadPlayer(name string, preLoad bool) (persist.PlayerRecord, bool) {
	if name != s.canonical || preLoad {
		return persist.PlayerRecord{}, false
	}
	return s.fakeStore.LoadPlayer(name, preLoad)
}

func TestMailOfflineRoundTrip(t *testing.T) {
	s, cl := moveScenario(t)
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		at := pos(111, 105, 7)
		g.AddTown(2, "Porto", at)
		g.AddTown(7, "Outro", at)
		box := cyl{c: placeItem(t, g, at, 2593)}
		for _, id := range []uint16{2595, 2597, 2376, 2596, 2598} {
			want := enums.RET_NOTPOSSIBLE
			if id == 2595 || id == 2597 {
				want = enums.RET_NOERROR
			}
			if rv := g.queryAdd(box, 0, mustItem(t, g, id, 1), 1, 0); rv != want {
				t.Fatalf("mailbox queryAdd for %d: %v, expected %v", id, rv, want)
			}
		}
		for _, count := range []uint32{0, 255} {
			if n, rv := g.queryMaxCount(box, 0, nil, count, 0); n != max(1, count) || rv != enums.RET_NOERROR {
				t.Fatalf("mailbox queryMaxCount with %d: %d %v", count, n, rv)
			}
		}
		offline := s.record(77, pos(113, 105, 7))
		offline.TownID = 7
		offline.Depots = []persist.ItemRecord{
			{Slot: 0, ID: 2589},
			{Slot: 7, ID: 2589, Items: []persist.ItemRecord{{ID: 2594}, {ID: 2148, Count: 23}}},
			{Slot: 0, ID: 2589, Items: []persist.ItemRecord{{ID: 2594}}},
			{Slot: 8, ID: bagID},
			{Slot: 100, ID: 2589},
		}
		offline.Inventory = []persist.ItemRecord{{Slot: int32(SLOT_LEFT), ID: 2376}}
		s.store.add("Bia", offline)
		g.SetPersistence(caseSensitiveMailStore{fakeStore: s.store, canonical: "Bia"})
		defer func() { g.SetPersistence(s.store) }()
		var gotSends int
		g.Scripts = &mailHooks{recScripts: s.scripts, send: func(from, to *Player, it *Item, open bool) bool {
			gotSends++
			if from != alice || to.Name() != "Bia" || to.ID() != 0 || to.GUID() != 77 || g.PlayerByName("Bia") != nil || it.ID != 2596 || open || !it.IsRemoved() {
				t.Errorf("virtual delivery: %s ID=%d GUID=%d item=%d open=%v removed=%v", to.Name(), to.ID(), to.GUID(), it.ID, open, it.IsRemoved())
			}
			return false
		}}
		parcel := mailItem(t, g, 2595, "no address")
		label := mailItem(t, g, 2599, "bia\nPorto")
		bag := mustItem(t, g, bagID, 1)
		bag.internalAddThing(mustItem(t, g, 2148, 37))
		parcel.internalAddThing(bag)
		parcel.internalAddThing(label)
		g.AddPlayerItem(alice, parcel, false, SLOT_LEFT)
		markAlice := len(cl["Alice"].events())
		before := len(g.usedAutoIDs)
		g.PlayerMoveThing(alice.id, slotPos(SLOT_LEFT), 140, 0, at, 1)
		if gotSends != 1 || s.store.saves != 2 || s.store.online[77] || len(g.usedAutoIDs) != before || parcel.ID != 2596 {
			t.Fatalf("offline mail delivery: events=%d saves=%d item=%d", gotSends, s.store.saves, parcel.ID)
		}
		wantEvents(t, "no cancel", only(since(cl["Alice"], markAlice), "cancel:", "text:"), nil)
		rec := s.store.get(77)
		if !rec.Saving || !rec.Virtual || len(rec.Depots) != 3 || rec.Depots[0].Slot != 0 ||
			len(rec.Depots[0].Items) != 1 || rec.Depots[1].Slot != 2 || rec.Depots[2].Slot != 7 {
			t.Fatalf("valid roots in order of ID: %+v", rec.Depots)
		}

		g.Scripts = s.scripts
		s.store.failSaves = 1
		if g.PlayerMail(nil, "BIA", 0, mailItem(t, g, 2597, "")) || s.store.failSaves != 0 ||
			s.store.saves != 2 || len(g.usedAutoIDs) != before {
			t.Fatal("the sending must return false, without repeating the recording or retaining the temporary recipient")
		}
		if !g.PlayerMail(nil, "Bia", 0, mailItem(t, g, 2597, "")) || s.store.saves != 3 {
			t.Fatal("direct door should use Town 7")
		}
	})
	client := s.login("Bia", 770)
	s.must(func() {
		g, bia := s.g, s.pl("Bia")
		physical := placeItem(t, g, pos(113, 106, 7), 2589)
		physical.attrs.SetInt("depotid", 2)
		g.PlayerUseItem(bia.id, physical.Position(), physical.indexInParent(), 3, 3497, false)
		if !slices.Contains(client.events(), "contents:3:2596,2594") || bia.inventory[SLOT_LEFT].ID != 2376 {
			t.Fatal("relogin should open the stamped card without changing inventory")
		}
		parcel := bia.openContainers[3].Contents()[0]
		if kids := parcel.Contents(); len(kids) != 2 || kids[0].ID != 2599 || kids[0].text() != "bia\nPorto" ||
			kids[1].ID != bagID || kids[1].Contents()[0].ItemCount() != 37 {
			t.Fatal("content, text and order of the order after relogin")
		}
		if other := bia.depot(7).Contents(); len(other) != 3 || other[0].ID != 2598 || other[1].ID != 2594 ||
			other[2].ID != 2148 || other[2].ItemCount() != 23 {
			t.Fatal("the other depot keeps the sentinel item and receives direct shipment")
		}
	})
}

func TestMailReloadedTownWithNUL(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		at := pos(111, 105, 7)
		g.AddTown(2, "Porto", at)
		placeItem(t, g, at, 2593)
		for _, tc := range []struct {
			address string
			deliver bool
		}{
			{" Bob \n pOrTo\x00suffix \ncontents", true},
			{" Bob \n pOrTosuffix \ncontents", false},
			{" Bob \n pOrTo \x00suffix \ncontents", false},
		} {
			rec := itemToRecord(int32(SLOT_LEFT), mailItem(t, g, 2597, tc.address))
			letter := g.itemFromRecord(rec)
			if letter.text() != tc.address {
				t.Fatalf("text after reload = %q, expected %q", letter.text(), tc.address)
			}
			g.AddPlayerItem(alice, letter, false, SLOT_LEFT)
			g.setNextActionNow(alice)
			g.PlayerMoveThing(alice.id, slotPos(SLOT_LEFT), 3505, 0, at, 1)
			if tc.deliver {
				if letter.ID != 2598 || letter.parentContainer() != bob.depot(2) {
					t.Fatalf("the city ends at NUL: id=%d position=%v", letter.ID, letter.Position())
				}
			} else if letter.ID != 2597 || letter.tile != g.Map.TileAt(at) {
				t.Fatalf("invalid city must be in the unmarked tile: %q id=%d", tc.address, letter.ID)
			}
			if letter.text() != tc.address {
				t.Fatalf("mail changed the text %q to %q", tc.address, letter.text())
			}
		}
	})
}

func TestMailAddressPrecedenceAndLimits(t *testing.T) {
	s, cl := moveScenario(t)
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		at, neutral := pos(111, 105, 7), pos(111, 106, 7)
		g.AddTown(2, "Porto", at)
		placeItem(t, g, at, 2593)
		placeItem(t, g, at, 1777)
		tp := placeItem(t, g, at, s.ids.teleport)
		tp.ext.dest = neutral
		var sends int
		g.Scripts = &mailHooks{recScripts: s.scripts, receive: func(*Player, *Player, *Item, bool) bool {
			sends++
			return true
		}}
		place := func(it *Item) {
			t.Helper()
			start := len(cl["Alice"].events())
			g.AddPlayerItem(alice, it, false, SLOT_LEFT)
			g.setNextActionNow(alice)
			g.PlayerMoveThing(alice.id, slotPos(SLOT_LEFT), it.Type().ClientID, 0, at, 1)
			if alice.inventory[SLOT_LEFT] != nil || len(only(since(cl["Alice"], start), "cancel:", "text:")) != 0 {
				t.Fatalf("the move to the tile must pass: %v", since(cl["Alice"], start))
			}
		}
		letter := func(text string) *Item { return mailItem(t, g, 2597, text) }
		it := letter("Bob\nPorto")
		place(it)
		if it.Position() != neutral || sends != 0 {
			t.Fatal("teleportation takes precedence over trash and mailbox")
		}
		g.internalRemoveItem(tp, -1)
		it = letter("Bob\nPorto")
		place(it)
		if !it.IsRemoved() || sends != 0 {
			t.Fatal("trash takes precedence over mailbox")
		}
		for _, item := range g.Map.TileAt(at).items {
			if item.IsTrashHolder() {
				g.internalRemoveItem(item, -1)
				break
			}
		}
		nested, nestedBag := mailItem(t, g, 2595, ""), mustItem(t, g, bagID, 1)
		nestedBag.internalAddThing(mailItem(t, g, 2599, "Bob\nPorto"))
		nested.internalAddThing(nestedBag)
		invalidFirst := mailItem(t, g, 2595, "Bob\nPorto")
		invalidFirst.internalAddThing(mailItem(t, g, 2599, "Bob\nPorto"))
		invalidFirst.internalAddThing(mailItem(t, g, 2599, "Bob\nInexistente"))
		for _, bad := range []*Item{nested, invalidFirst, letter("Bob"), letter("Bob\nInexistente"),
			letter("Bob\nPorto\r"), letter("Bob\nPorto\t"), letter("\tBob\nPorto"), letter("Desconhecido\nPorto"),
			mailItem(t, g, 2598, "Bob\nPorto"), mustItem(t, g, 2376, 1)} {
			id := bad.ID
			place(bad)
			if bad.Position() != at || bad.ID != id || sends != 0 {
				t.Fatalf("address should remain unchanged in the tile: %d %q", id, bad.text())
			}
			g.internalRemoveItem(bad, -1)
		}
		g.Config = testConfig(t, "mailboxDisabledTowns = '2,7'\n")
		it = letter("Bob\nPorto")
		place(it)
		if it.Position() != at || sends != 0 {
			t.Fatal("city disabled")
		}
		g.AddTown(^uint32(0), "Extremo", at)
		g.Config = testConfig(t, "mailboxDisabledTowns = '-1'\n")
		last := letter("Bob\nExtremo")
		place(last)
		if last.Position() != at || sends != 0 {
			t.Fatal("atoi(-1) must correspond to ID uint32 4294967295")
		}
		g.internalRemoveItem(last, -1)

		bob.group = &datapack.Group{DepotLimitValue: 1}
		if n, ok := g.PlayerDepotItems(bob, 2); !ok || n != 1 {
			t.Fatalf("chest must count an object: %d %t", n, ok)
		}
		locker := bob.depot(2)
		for _, dest := range []*Item{locker, locker.Contents()[0]} {
			if rv, _ := g.internalMoveItem(nil, cyl{t: g.Map.TileAt(at)}, cyl{c: dest}, it, indexWhereever, 1, 0); rv != enums.RET_DEPOTISFULL {
				t.Fatalf("limit must be in the root and child: %v", rv)
			}
		}
		stackDepot := bob.depot(7)
		stackDepot.ext.depotLimit = 2
		coins := mustItem(t, g, 2148, 37)
		stackDepot.internalAddThing(coins)
		chest := stackDepot.Contents()[1]
		if whole, split := containerQueryAdd(chest, indexWhereever, coins, 37, 0),
			containerQueryAdd(chest, indexWhereever, coins, 1, 0); whole != enums.RET_NOERROR || split != enums.RET_DEPOTISFULL {
			t.Fatalf("cell motion in the same depot: integer=%v, fraction=%v", whole, split)
		}
		g.Config = testConfig(t, "mailboxDisabledTowns = '0,2'\n")
		g.internalRemoveItem(it, -1)
		it = letter("Bob\nPorto")
		place(it)
		if n, _ := g.PlayerDepotItems(bob, 2); n != 2 || it.parentContainer() != locker || sends != 1 {
			t.Fatalf("first zero ignores the list and mail ignores limit: %d", n)
		}
		for len(locker.Contents()) < 30 {
			locker.internalAddThing(mustItem(t, g, 2376, 1))
		}
		place(letter("Bob\nPorto"))
		if len(locker.Contents()) != 31 || sends != 2 {
			t.Fatal("FLAG_NOLIMIT should allow delivery to a full locker")
		}
	})
}

func teleportEffects(path []position.Position) []string {
	var events []string
	for _, p := range path {
		events = append(events, fmt.Sprintf("effect:%d@%d,%d,%d", enums.MAGIC_EFFECT_TELEPORT, p.X, p.Y, p.Z))
	}
	return events
}

func TestMailTeleportTrajectories(t *testing.T) {
	s, cl := moveScenario(t)
	s.must(func() {
		g, bob := s.g, s.pl("Bob")
		var path []position.Position
		for i := range 18 {
			x, y := uint16(103+i), uint16(108)
			if i >= 9 {
				x, y = uint16(120-i), 109
			}
			path = append(path, pos(x, y, 7))
		}
		for i := range len(path) - 1 {
			placeItem(t, g, path[i], s.ids.teleport).ext.dest = path[i+1]
		}
		want := teleportEffects(path[:17])
		for i := 17; i > 0; i-- {
			want = append(want, teleportEffects(path[i:i+1])...)
		}
		alice := cl["Alice"]
		start := len(alice.events())
		letter := placeItem(t, g, pos(112, 108, 7), 2597)
		rv := g.TeleportThing(nil, letter, path[0], false, false)
		if rv != enums.RET_NOERROR || letter.Position() != path[17] {
			t.Fatalf("item 17 jump chain: %v %v", rv, letter.Position())
		}
		wantEvents(t, "item effects", only(since(alice, start), "effect:"), want)
		start = len(alice.events())
		g.moveCreatureTile(nil, &bob.Creature, bob.tile, g.Map.TileAt(path[0]), true)
		if bob.Position() != path[17] {
			t.Fatalf("17 jump chain of creature: %v", bob.Position())
		}
		wantEvents(t, "effects of creature", only(since(alice, start), "effect:"), want)

		a, b, c := pos(109, 106, 7), pos(110, 106, 7), pos(111, 106, 7)
		first := placeItem(t, g, a, s.ids.teleport)
		second := placeItem(t, g, b, s.ids.teleport)
		first.ext.dest, second.ext.dest = b, a
		arrivals, changeAt := 0, 0
		s.scripts.onItemMove = func(_ *Creature, it *Item, tile *Tile, add bool) uint32 {
			if add && tile.pos == a && it.ID == 2597 {
				arrivals++
				if arrivals == changeAt {
					first.ext.dest = c
				}
			}
			return 1
		}
		run := func(name string, wantPos position.Position, wantPath []position.Position) {
			t.Helper()
			start := len(alice.events())
			it := placeItem(t, g, c, 2597)
			if rv := g.TeleportThing(nil, it, a, false, false); rv != enums.RET_NOERROR || it.Position() != wantPos {
				t.Fatalf("%s: %v %v", name, rv, it.Position())
			}
			wantEvents(t, name, only(since(alice, start), "effect:"), teleportEffects(wantPath))
			g.internalRemoveItem(it, -1)
		}
		run("fixed cycle", a, []position.Position{a, b, a, b})
		arrivals, changeAt = 0, 3
		run("lua script that would require repeating the same edge", a, []position.Position{a, b, a, b})
		if arrivals != 2 {
			t.Fatalf("the guard must cut the script before the third entry: %d", arrivals)
		}
		arrivals, changeAt = 0, 2
		run("callback changes edge on return", c, []position.Position{a, b, a, c, a, b})
		s.scripts.onItemMove = nil
		first.ext.dest = a
		run("self-target has two effects", a, []position.Position{a, a})
	})
}

func TestMailRedirectUsesCurrentParentAndIndependentTrajectories(t *testing.T) {
	s, cl := moveScenario(t)
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		a, b, c, neutral := pos(109, 106, 7), pos(110, 106, 7), pos(111, 106, 7), pos(112, 106, 7)
		first := placeItem(t, g, a, s.ids.teleport)
		first.ext.dest = b
		second := placeItem(t, g, b, s.ids.teleport)
		second.ext.dest = c

		one := placeItem(t, g, neutral, 2597)
		two := placeItem(t, g, neutral, 2597)
		s.scripts.onItemMove = func(_ *Creature, it *Item, tile *Tile, add bool) uint32 {
			if add && it == one && tile.pos == b {
				if rv := g.TeleportThing(nil, two, a, false, false); rv != enums.RET_NOERROR {
					t.Error(rv)
				}
			}
			return 1
		}
		if rv := g.TeleportThing(nil, one, a, false, false); rv != enums.RET_NOERROR || one.Position() != c || two.Position() != c {
			t.Fatalf("the second item runs through the same active edges with own guard: %v %v %v", rv, one.Position(), two.Position())
		}
		g.internalRemoveItem(second, -1)
		three := placeItem(t, g, c, 2597)
		s.scripts.onItemMove = func(_ *Creature, it *Item, tile *Tile, add bool) uint32 {
			if add && it == three && tile.pos == a {
				if rv := g.TeleportThing(nil, it, neutral, false, false); rv != enums.RET_NOERROR {
					t.Error(rv)
				}
			}
			return 1
		}
		start := len(cl["Alice"].events())
		if rv := g.TeleportThing(nil, three, a, false, false); rv != enums.RET_NOERROR || three.Position() != b {
			t.Fatalf("teleport uses current parent of the object moved in callback: %v %v", rv, three.Position())
		}
		wantEvents(t, "effects of the current position", only(since(cl["Alice"], start), "effect:"), teleportEffects([]position.Position{neutral, b}))
		stored := placeItem(t, g, c, 2597)
		s.scripts.onItemMove = func(_ *Creature, it *Item, tile *Tile, add bool) uint32 {
			if add && it == stored && tile.pos == a {
				rv, _ := g.internalMoveItem(nil, cyl{t: tile}, cyl{p: alice}, it, int32(SLOT_LEFT), 1, 0)
				if rv != enums.RET_NOERROR {
					t.Errorf("callback keeps the card in hand: %v", rv)
				}
			}
			return 1
		}
		start = len(cl["Alice"].events())
		if rv := g.TeleportThing(nil, stored, a, false, false); rv != enums.RET_NOERROR || alice.inventory[SLOT_LEFT] != stored {
			t.Fatalf("the origin of the teleport is the tile and cannot remove the card from the hand: %v", rv)
		}
		wantEvents(t, "effects of the attempt", only(since(cl["Alice"], start), "effect:"), teleportEffects([]position.Position{alice.Position(), b}))

		g.internalRemoveItem(first, -1)
		g.AddTown(2, "Porto", a)
		placeItem(t, g, a, 2593)
		four := mailItem(t, g, 2597, "Bob\nPorto")
		g.Map.TileAt(c).InternalAddItem(four)
		s.scripts.onItemMove = func(_ *Creature, it *Item, tile *Tile, add bool) uint32 {
			if add && it == four && tile.pos == a {
				if rv := g.TeleportThing(nil, it, neutral, false, false); rv != enums.RET_NOERROR {
					t.Error(rv)
				}
			}
			return 1
		}
		if rv := g.TeleportThing(nil, four, a, false, false); rv != enums.RET_NOERROR ||
			four.parentContainer() != bob.depot(2) || four.ID != 2598 {
			t.Fatalf("mailbox uses the current parent of the item moved by callback: %v %v", rv, four.Position())
		}
	})
}

func mailSendLetter(t *testing.T, g *Game, alice *Player, at position.Position, text string) *Item {
	t.Helper()
	letter := g.itemFromRecord(itemToRecord(int32(SLOT_LEFT), mailItem(t, g, 2597, text)))
	if letter.text() != text {
		t.Fatalf("text after reload = %q, expected %q", letter.text(), text)
	}
	g.AddPlayerItem(alice, letter, false, SLOT_LEFT)
	g.setNextActionNow(alice)
	g.PlayerMoveThing(alice.id, slotPos(SLOT_LEFT), 3505, 0, at, 1)
	if letter.text() != text {
		t.Fatalf("mail changed the text %q to %q", text, letter.text())
	}
	return letter
}

func mailWantDelivered(t *testing.T, bob *Player, letter *Item, text string, depotID uint32) {
	t.Helper()
	if letter.ID != 2598 || letter.parentContainer() != bob.depot(depotID) {
		t.Fatalf("%q should go to depot %d: id=%d position=%v", text, depotID, letter.ID, letter.Position())
	}
}

func mailWantStayed(t *testing.T, g *Game, letter *Item, at position.Position, text string) {
	t.Helper()
	if letter.ID != 2597 || letter.tile != g.Map.TileAt(at) {
		t.Fatalf("%q should stay on the tile without a postmark: id=%d position=%v", text, letter.ID, letter.Position())
	}
}

// The mailbox checks whether the town line is empty before trimming whitespace.
func TestMailTownAddresses(t *testing.T) {
	type town struct {
		id   uint32
		name string
	}
	type letter struct {
		text  string
		depot uint32
	}
	type round struct {
		towns   []town
		letters []letter
	}
	deliverBlank := func(depot uint32) []letter {
		return []letter{
			{" Bob \n   ", depot},
			{" Bob \n \x00", depot},
			{"Bob\n  \x00x ", depot},
			{"Bob\n \t", 0},
			{"Bob\n \nPorto", depot},
		}
	}
	refuseBlank := []letter{{"Bob\n   ", 0}, {"Bob\n \x00", 0}, {"Bob\n  \x00x ", 0}, {"Bob\n \x00\n", 0}}
	for _, tc := range []struct {
		name   string
		towns  []town
		rounds []round
	}{
		{
			name:  "missing town line fails before trimming",
			towns: []town{{3, ""}},
			rounds: []round{{letters: []letter{
				{"Bob", 0}, {"Bob\n", 0}, {"Bob\n\nPorto", 0}, {"\n", 0}, {"\n\n", 0}, {"Bob\n\n   ", 0},
			}}},
		},
		{
			// Town names compare up to the first NUL. The lowest ID wins.
			name:  "blank town line matches the first empty town name",
			towns: []town{{4, "\x00Oculta"}},
			rounds: []round{
				{letters: deliverBlank(4)},
				{towns: []town{{3, ""}}, letters: deliverBlank(3)},
			},
		},
		{
			name:  "blank town line requires a nonzero matching depot",
			towns: []town{{6, " "}, {8, "x\x00"}},
			rounds: []round{
				{letters: refuseBlank},
				{towns: []town{{0, ""}}, letters: refuseBlank},
				{towns: []town{{3, ""}}, letters: refuseBlank},
				{letters: []letter{{" Bob \n Porto ", 2}}},
			},
		},
		{
			name:  "town comparison ignores the NUL suffix",
			towns: []town{{5, "Cais\x00mapa"}},
			rounds: []round{{letters: []letter{
				{" Bob \n pOrTo\x00suffix \ncontents", 2},
				{"Bob\nPorto\x00", 2},
				{"Bob\nCAIS", 5},
				{"Bob\ncais\x00outro", 5},
				{"Bob\n  Cais\x00mapa  ", 5},
				{"Bob\nPortos\x00x", 0},
				{"Bob\nPorto \x00suffix", 0},
				{"Bob\n\x00Porto", 0},
			}}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := moveScenario(t)
			s.must(func() {
				g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
				at := pos(111, 105, 7)
				g.AddTown(2, "Porto", at)
				for _, town := range tc.towns {
					g.AddTown(town.id, town.name, at)
				}
				placeItem(t, g, at, 2593)
				for _, round := range tc.rounds {
					for _, town := range round.towns {
						g.AddTown(town.id, town.name, at)
					}
					for _, expected := range round.letters {
						item := mailSendLetter(t, g, alice, at, expected.text)
						if expected.depot == 0 {
							mailWantStayed(t, g, item, at, expected.text)
						} else {
							mailWantDelivered(t, bob, item, expected.text, expected.depot)
						}
					}
				}
			})
		})
	}
}

func TestSayWhisperYellRangeAndOrder(t *testing.T) {
	s := newScenario(t, "maxMessageBuffer = 0\n")
	s.store.add("Alice", s.record(1, position.New(110, 105, 7)))
	s.store.add("Bob", s.record(2, position.New(118, 111, 7)))
	s.store.add("Dan", s.record(3, position.New(119, 105, 7)))
	s.store.add("Carol", s.record(4, position.New(110, 117, 7)))
	rec5 := s.record(5, position.New(111, 105, 7))
	rec5.Level = 1
	rec5.Experience = 0
	s.store.add("Newbie", rec5)
	ca := s.login("Alice", 10)
	cb := s.login("Bob", 20)
	cd := s.login("Dan", 30)
	cc := s.login("Carol", 40)
	cn := s.login("Newbie", 50)
	var id, nid uint32
	s.do(func() { id = s.g.PlayerByName("Alice").ID(); nid = s.g.PlayerByName("Newbie").ID() })

	s.do(func() { s.g.PlayerSay(id, 0, enums.SPEAK_SAY, "", "hello") })
	if !ca.has("say:Alice:1:hello@110,105,7") || !cb.has("say:Alice:1:hello@110,105,7") || cd.has("say:Alice") || cc.has("say:Alice") {
		t.Errorf("say: Alice %v | Bob %v | Dan %v | Carol %v", ca.events(), cb.events(), cd.events(), cc.events())
	}
	mustEq(t, "hook order", s.scripts.order, []string{"talk", "spell"})
	mustEq(t, "talk gets the default channel", s.scripts.talks, []string{"65534:hello"})

	s.do(func() { s.g.PlayerSay(id, 0, enums.SPEAK_WHISPER, "", "psst") })
	if !cb.has("say:Alice:2:psst@nil") || cd.has("psst") {
		t.Errorf("whisper: Bob %v Dan %v", cb.events(), cd.events())
	}
	s.do(func() { s.g.PlayerSay(id, 0, enums.SPEAK_YELL, "", "ola") })
	if !cc.has("say:Alice:3:OLA@110,105,7") || !cd.has("say:Alice:3:OLA@110,105,7") {
		t.Errorf("yell: Carol %v", cc.events())
	}
	s.do(func() { s.g.PlayerSay(id, 0, enums.SPEAK_YELL, "", "de novo") })
	if !ca.has("cancel:You are exhausted.") {
		t.Errorf("yell on cooldown: %v", ca.events())
	}
	s.advance(31_000)
	s.do(func() { s.g.PlayerSay(id, 0, enums.SPEAK_YELL, "", "agora sim") })
	if !cc.has("AGORA SIM") {
		t.Error("yell after 30 s")
	}
	s.do(func() { s.g.PlayerSay(nid, 0, enums.SPEAK_YELL, "", "x") })
	if !cn.has("text:0x1a:You may not yell as long as you are on level 1.") {
		t.Errorf("level 1: %v", cn.events())
	}

	s.do(func() { s.g.PlayerSay(id, 0, enums.SPEAK_SAY, "", "visit my-server.com now") })
	if !ca.has("text:0x1a:You can't send this message, forbidden words.") || cb.has("my-server") {
		t.Errorf("filter: %v", ca.events())
	}

	s.scripts.talkEat = "/command"
	s.scripts.order = nil
	s.do(func() { s.g.PlayerSay(id, 0, enums.SPEAK_SAY, "", "/command") })
	mustEq(t, "only the talkaction", s.scripts.order, []string{"talk"})
	if cb.has("/command") {
		t.Error("a consumed talkaction should not reach the say handler")
	}
	s.scripts.spellRet = map[string]enums.ReturnValue{"exura": enums.RET_NOERROR, "exori": enums.RET_NEEDEXCHANGE}
	s.do(func() { s.g.PlayerSay(id, 0, enums.SPEAK_SAY, "", "exura") })
	if cb.has("exura") {
		t.Error("spill consumed reached the say")
	}
	s.do(func() { s.g.PlayerSay(id, 0, enums.SPEAK_SAY, "", "exori") })
	if cb.has("exori") {
		t.Error("NEEDEXCHANGE has reached the say")
	}
}

func TestMuteBufferSilencesSpammers(t *testing.T) {
	s := newScenario(t, "maxMessageBuffer = 2\n")
	s.store.add("Alice", s.record(1, position.New(110, 105, 7)))
	ca := s.login("Alice", 10)
	var id uint32
	s.do(func() { id = s.g.PlayerByName("Alice").ID() })
	for i := 0; i < 3; i++ {
		s.do(func() { s.g.PlayerSay(id, 0, enums.SPEAK_SAY, "", "spam") })
	}
	if !ca.has("text:0x1a:You are muted for 5 seconds.") {
		t.Fatalf("not quiet: %v", ca.events())
	}
	s.do(func() { s.g.PlayerSay(id, 0, enums.SPEAK_SAY, "", "ainda") })
	if !ca.has("You are still muted for 4 seconds.") && !ca.has("You are still muted for 5 seconds.") {
		t.Errorf("still silent: %v", ca.events())
	}
	s.advance(6000)
	s.do(func() { s.g.PlayerByName("Alice").tickConditions(500) })
	s.do(func() { s.g.PlayerSay(id, 0, enums.SPEAK_SAY, "", "livre") })
	if ca.count("say:Alice:1:livre") != 1 {
		t.Errorf("after silence: %v", ca.events())
	}
}
