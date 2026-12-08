// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/tools"
)

type houseWindowStore struct {
	nameTestDirectory
	lists        []persist.HouseAccessList
	guildQueries int
}

func (s *houseWindowStore) GetGuildIDByName(name string) (uint32, bool) {
	s.guildQueries++
	return 1, name == "clan"
}

func (s *houseWindowStore) GetRankIDByName(guildID uint32, name string) uint32 {
	s.guildQueries++
	if guildID == 1 && name == "member" {
		return 11
	}
	return 0
}

func (s *houseWindowStore) ReadHouseState(uint32) ([]persist.HouseState, error) {
	return []persist.HouseState{{ID: 1, Owner: 1}}, nil
}

func (s *houseWindowStore) ReadAllHouseLists(uint32) (map[uint32][]persist.HouseAccessList, error) {
	return map[uint32][]persist.HouseAccessList{1: s.lists}, nil
}

func houseWithDoor(g *Game) (*House, *Item) {
	h := g.Houses.Get(1, true)
	h.g, h.owner = g, 1
	door := &Item{g: g}
	door.SetDoorID(3)
	door.ensureExt().doorHouse = h
	h.doors = []houseDoor{{item: door}}
	return h, door
}

func TestHouseWindowPreservesListedNames(t *testing.T) {
	const rules = "# coment\u00e1rio\r\n rank@guild\n!Guest*\nUnknown\n"
	for _, tc := range []struct {
		name, encoding, input, display string
		source                         tools.NameSource
	}{
		{"projects recognized names", "latin1", "\xC9loi Outra", "\xC9loi Teste", tools.NameSourceLatin1},
		{"keeps raw display bytes", "raw", "\xC9loi Outra", "\u00c9loi Teste", tools.NameSourceRaw},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &houseWindowStore{nameTestDirectory: nameTestDirectory{candidates: []tools.NameCandidate{
				{GUID: 2, Name: "\u00c9loi Teste"}, {GUID: 3, Name: "\u00c9loi Outra"},
			}}}
			g := NewGame(nil, nil)
			g.Config, g.Directory, g.HouseRecords = nameTestConfig(t, tc.encoding), store, store
			h, _ := houseWithDoor(g)
			now := clockAt(g, 10000)
			client := &recClient{}
			owner := nameTestPlayer(g, "Alice", 1, client)
			for _, list := range []uint32{GuestList, SubOwnerList, 3} {
				const original = rules + "  \u00c9loi Teste\t\n"
				h.SetAccessList(list, original, g.houseLookup())
				g.openHouseList(owner, h, list)
				window := owner.houseWindow
				if window == nil || window.sent != rules+"  "+tc.display+"\t\n" {
					t.Fatalf("list %d did not preserve the projected text", list)
				}
				_, id, _ := owner.getEditHouse()
				g.PlayerUpdateHouseWindowFrom(owner.id, 0, id, window.sent, tc.source)
				if got, _ := h.AccessList(list); got != original || h.nextListUpdate > *now {
					t.Fatalf("unchanged list %d became %q", list, got)
				}
				g.openHouseList(owner, h, list)
				_, id, _ = owner.getEditHouse()
				window = owner.houseWindow
				g.PlayerUpdateHouseWindowFrom(owner.id, 0, id, window.sent+tc.input, tc.source)
				want := original + "\u00c9loi Outra"
				got, _ := h.AccessList(list)
				if got != want {
					t.Fatalf("edited list %d became %q, want %q", list, got, want)
				}
				if lines := window.lines["  "+tc.display+"\t\n"]; len(lines) != 1 {
					t.Fatalf("edit consumed projection for list %d", list)
				}
				g.PlayerUpdateHouseWindowFrom(owner.id, 0, id, "Unexpected", tc.source)
				if got, _ := h.AccessList(list); got != want {
					t.Fatalf("replayed list %d replaced %q", list, got)
				}
				store.lists = append(store.lists, persist.HouseAccessList{ListID: list, Text: got})
				*now += 2000
			}

			restarted := NewGame(nil, nil)
			restarted.Directory, restarted.HouseRecords = store, store
			h, door := houseWithDoor(restarted)
			store.calls = 0
			if err := restarted.LoadHouseStateAtBoot(); err != nil {
				t.Fatal(err)
			}
			if store.calls != 3 {
				t.Fatalf("batch load queried names %d times, want 3", store.calls)
			}
			for _, list := range store.lists {
				if got, _ := h.AccessList(list.ListID); got != list.Text {
					t.Fatalf("reloaded list %d changed bytes to %q", list.ListID, got)
				}
			}
			p := nameTestPlayer(restarted, "\u00c9loi Outra", 3, nil)
			if !h.guestList.isInList(p) || !h.subOwnerList.isInList(p) || !door.doorAccess().isInList(p) {
				t.Fatal("reloaded lists did not grant the recorded identity access")
			}
		})
	}
}

func TestHouseWindowPreservesCRLFWithoutGrantingAccess(t *testing.T) {
	const name = "\u00c9loi Teste"
	const original = name + "\r\n"
	g := NewGame(nil, nil)
	g.Config = nameTestConfig(t, "latin1")
	g.Directory = &nameTestDirectory{candidates: []tools.NameCandidate{{GUID: 2, Name: name}}}
	clockAt(g, 10000)
	h, _ := houseWithDoor(g)
	owner := nameTestPlayer(g, "Alice", 1, &recClient{})
	guest := nameTestPlayer(g, name, 2, nil)

	h.SetAccessList(GuestList, original, g.houseLookup())
	g.openHouseList(owner, h, GuestList)
	if window := owner.houseWindow; window == nil || window.sent != original {
		t.Fatal("house window did not preserve the CRLF line")
	}
	if h.IsInvited(guest) {
		t.Fatal("CRLF line granted guest access")
	}

	const edited = " \xC9loi Teste\r\n"
	_, id, _ := owner.getEditHouse()
	g.PlayerUpdateHouseWindowFrom(owner.id, 0, id, edited, tools.NameSourceLatin1)
	if got, _ := h.AccessList(GuestList); got != edited {
		t.Fatalf("edited guest list = %q, want %q", got, edited)
	}
	if h.IsInvited(guest) {
		t.Fatal("edited CRLF line granted guest access")
	}
}

func TestHouseWindowUnchangedSubmissionRechecksOccupants(t *testing.T) {
	const original = "# access rules\r\nmember@clan\nUnlisted"
	for _, tc := range []struct {
		name, encoding string
		list           uint32
		admissionList  uint32
		wantRemoval    bool
	}{
		{"guest list removes former guild member", "latin1", GuestList, GuestList, true},
		{"sub-owner list removes former guild member", "raw", SubOwnerList, SubOwnerList, true},
		{"door list leaves occupants inside", "latin1", 3, GuestList, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := NewGame(nil, nil)
			g.Config = nameTestConfig(t, tc.encoding)
			clockAt(g, 10000)
			store := &houseWindowStore{}
			g.Directory, g.GuildRecords = store, store
			h, _ := houseWithDoor(g)
			owner := nameTestPlayer(g, "Alice", 1, &recClient{})
			visitor := nameTestPlayer(g, "Bob", 2, nil)
			h.entry = pos(109, 105, 7)
			exit := newTile(h.entry, false, nil)
			exit.ground, exit.thingCount = &Item{g: g, tile: exit}, 1
			g.SetTile(exit.pos.X, exit.pos.Y, exit.pos.Z, exit)
			inside := newTile(pos(111, 106, 7), true, h)
			g.SetTile(inside.pos.X, inside.pos.Y, inside.pos.Z, inside)
			h.AddTile(inside)

			visitor.guildID, visitor.rankID = 1, 11
			h.SetAccessList(tc.admissionList, original, g.houseLookup())
			if tc.list != tc.admissionList {
				h.SetAccessList(tc.list, original, g.houseLookup())
			}
			if !h.IsInvited(visitor) {
				t.Fatal("guild member did not have house access")
			}
			inside.addCreature(&visitor.Creature)
			g.openHouseList(owner, h, tc.list)
			if owner.houseWindow == nil {
				t.Fatal("access list window did not open")
			}
			visitor.guildID, visitor.rankID = 0, 0
			if h.IsInvited(visitor) {
				t.Fatal("former guild member still has house access")
			}

			calls, batches, guildQueries := store.calls, store.batches, store.guildQueries
			_, id, _ := owner.getEditHouse()
			g.PlayerUpdateHouseWindow(owner.id, 0, id, owner.houseWindow.sent)

			want := inside.pos
			if tc.wantRemoval {
				want = h.entry
			}
			if got := visitor.Position(); got != want {
				t.Errorf("former guild member ended up at %v, want %v", got, want)
			}
			if got, _ := h.AccessList(tc.list); got != original {
				t.Errorf("unchanged submission changed the list to %q", got)
			}
			if store.calls != calls || store.batches != batches || store.guildQueries != guildQueries {
				t.Errorf("unchanged submission queried %d names, %d batches and %d guild records",
					store.calls-calls, store.batches-batches, store.guildQueries-guildQueries)
			}
		})
	}
}

func TestHouseWindowRejectsUnsafeEdits(t *testing.T) {
	g := NewGame(nil, nil)
	g.Config = nameTestConfig(t, "latin1")
	store := &nameTestDirectory{candidates: []tools.NameCandidate{{GUID: 2, Name: "\u00c9loi Teste"}}}
	g.Directory = store
	h, _ := houseWithDoor(g)
	now := clockAt(g, 10000)
	owner := nameTestPlayer(g, "Alice", 1, &recClient{})
	const original = "\u00c9loi Teste"
	h.SetAccessList(GuestList, original, g.houseLookup())
	g.openHouseList(owner, h, GuestList)
	_, id, _ := owner.getEditHouse()
	g.PlayerUpdateHouseWindowFrom(owner.id, 0, id, "Changed", tools.NameSourceRaw)
	if got, _ := h.AccessList(GuestList); got != original {
		t.Fatalf("wrong source changed ACL to %q", got)
	}
	g.openHouseList(owner, h, GuestList)
	_, id, _ = owner.getEditHouse()
	g.PlayerUpdateHouseWindowFrom(owner.id, 0, id, strings.Repeat("x", netmsg.MaxStringSize+1), tools.NameSourceLatin1)
	if got, _ := h.AccessList(GuestList); got != original {
		t.Fatal("oversized edit changed the ACL")
	}
	store.candidates = append(store.candidates, tools.NameCandidate{GUID: 3, Name: "\xC9loi Teste"})
	*now += houseListCooldown
	g.openHouseList(owner, h, GuestList)
	if owner.houseWindow != nil {
		t.Fatal("ambiguous name opened an editable Latin-1 window")
	}
	batches := store.batches
	g.openHouseList(owner, h, GuestList)
	if owner.houseWindow != nil || store.batches != batches {
		t.Fatalf("reopening an ambiguous list created a window or queried %d additional batches", store.batches-batches)
	}
}

func TestHouseWindowBatchesNameLookups(t *testing.T) {
	g := NewGame(nil, nil)
	g.Config = nameTestConfig(t, "latin1")
	store := &nameTestDirectory{}
	g.Directory = store
	h, _ := houseWithDoor(g)
	now := clockAt(g, 10000)
	owner := nameTestPlayer(g, "Alice", 1, &recClient{})
	var raw, wire strings.Builder
	for i := range accessListMaxEntries {
		canonical := fmt.Sprintf("\u00c9loi %d", i)
		store.candidates = append(store.candidates, tools.NameCandidate{GUID: uint32(i + 2), Name: canonical})
		fmt.Fprintln(&raw, canonical)
		fmt.Fprintf(&wire, "\xC9loi %d\n", i)
	}
	h.SetAccessList(GuestList, raw.String(), g.houseLookup())
	store.calls = 0
	g.openHouseList(owner, h, GuestList)
	if owner.houseWindow == nil || owner.houseWindow.sent != wire.String() {
		t.Fatal("window did not project the full list")
	}
	if store.calls != 0 || store.batches != 2 {
		t.Fatalf("window read %d individual names and %d batches; want 0 and 2", store.calls, store.batches)
	}
	_, firstID, _ := owner.getEditHouse()
	*now += 1000
	g.openHouseList(owner, h, GuestList)
	_, secondID, _ := owner.getEditHouse()
	if secondID == firstID || owner.houseWindow == nil || owner.houseWindow.sent != wire.String() {
		t.Fatal("reopening did not send the projected list with a new window ID")
	}
	if store.calls != 0 || store.batches != 2 {
		t.Fatalf("reopen queried names: %d individual, %d total batches", store.calls, store.batches)
	}
}

func TestHouseWindowRejectedEditConsumesCooldown(t *testing.T) {
	g := NewGame(nil, nil)
	g.Config = nameTestConfig(t, "latin1")
	store := &nameTestDirectory{candidates: []tools.NameCandidate{
		{GUID: 2, Name: "\u00c9loi Teste"}, {GUID: 3, Name: "\xC9loi Teste"},
	}}
	g.Directory = store
	h, _ := houseWithDoor(g)
	now := clockAt(g, 10000)
	client := &recClient{}
	owner := nameTestPlayer(g, "Alice", 1, client)
	const original = "# guests\nAlice"
	const edited = "\xC9loi Teste"
	h.SetAccessList(GuestList, original, g.houseLookup())
	g.openHouseList(owner, h, GuestList)
	_, id, _ := owner.getEditHouse()
	calls := store.calls
	g.PlayerUpdateHouseWindowFrom(owner.id, 0, id, edited, tools.NameSourceLatin1)
	refused, _ := CancelMessage(enums.RET_NOTPOSSIBLE)
	if store.calls <= calls || !client.has("cancel:"+refused) {
		t.Fatal("ambiguous submission was not resolved and refused")
	}

	calls, batches := store.calls, store.batches
	*now += 1000
	g.openHouseList(owner, h, GuestList)
	_, id, _ = owner.getEditHouse()
	g.PlayerUpdateHouseWindowFrom(owner.id, 0, id, edited, tools.NameSourceLatin1)
	exhausted, _ := CancelMessage(enums.RET_YOUAREEXHAUSTED)
	if !client.has("cancel:" + exhausted) {
		t.Fatal("resubmission did not return exhaustion")
	}
	if store.calls != calls || store.batches != batches {
		t.Fatalf("resubmission queried %d names and %d batches", store.calls-calls, store.batches-batches)
	}
	if got, _ := h.AccessList(GuestList); got != original {
		t.Fatalf("refused edit changed the list to %q", got)
	}
}
