// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

func TestHouseAccessListLimits(t *testing.T) {
	t.Run("H333a repeated missing names", func(t *testing.T) {
		h, q := &House{}, &houseListLookupProbe{}
		h.SetAccessListEx(GuestList, strings.Repeat("x\n", 7000), q, false)
		if len(h.guestList.players) != 0 || !slices.Equal(q.playerCalls, []string{"x"}) {
			t.Errorf("players = %v, name lookups = %v", h.guestList.players, q.playerCalls)
		}
	})
	t.Run("H333b entry cap and warning", func(t *testing.T) {
		logs := &logBuf{}
		g := NewGame(nil, slog.New(slog.NewTextHandler(logs, nil)))
		h, q := g.Houses.Get(17, true), &houseListLookupProbe{}
		ignoredLines := "\n # comment\n\t\n" + strings.Repeat("n", 101) + "\n"
		h.SetAccessListEx(GuestList, ignoredLines+numberedHouseList("x%d", 7000)+ignoredLines, q, false)
		if calls := q.playerCalls; len(calls) != 100 || calls[0] != "x1" || calls[99] != "x100" {
			t.Errorf("expected lookups for x1 through x100, got %v", calls)
		}
		want := []string{"[Warning - AccessList::parseList] list of house 17 truncated (6900 entries ignored)"}
		if got := logs.lines(); !slices.Equal(got, want) {
			t.Errorf("warnings = %v, want %v", got, want)
		}
	})
	t.Run("H333c expression cap", func(t *testing.T) {
		g := NewGame(nil, nil)
		h := &House{owner: 1}
		h.SetAccessListEx(GuestList, numberedHouseList("a%d*", 5000), nil, false)
		p := &Player{Creature: Creature{g: g, name: "visitor"}, guid: 2}
		if len(h.guestList.regexes) != 32 || h.AccessLevel(p) != HouseNoInvited {
			t.Errorf("compiled patterns = %d, visitor access = %v", len(h.guestList.regexes), h.AccessLevel(p))
		}
	})
	t.Run("H333d guild cap and deduplication", func(t *testing.T) {
		h, q := &House{}, &houseListLookupProbe{guilds: map[string]uint32{"guild1": 1}}
		raw := "lead@Guild1\nlead@Guild2\n" + numberedHouseList("lead@guild%d", 20)
		h.SetAccessListEx(GuestList, raw, q, false)
		want := strings.Fields(numberedHouseList("guild%d", 16))
		if !slices.Equal(q.guildCalls, want) {
			t.Errorf("guild lookups = %v, want %v", q.guildCalls, want)
		}
	})
	t.Run("H333e normal list precedence and raw text", func(t *testing.T) {
		q := &houseListLookupProbe{
			players: map[string]uint32{"name1": 1, "name2": 2, "name3": 3, "name4": 4, "name5": 5,
				"name6": 6, "name7": 7, "name8": 8, "name9": 9, "name10": 10},
			guilds: map[string]uint32{"crew": 20},
			ranks:  map[string]uint32{"vice": 30, "leader": 31},
		}
		raw := "# guests\n" + numberedHouseList("Name%d", 10) + "\tNAME1 \nVice@Crew\nLeader@Crew\n!Name1\nAl*\n"
		g := NewGame(nil, nil)
		h := &House{owner: 99}
		h.SetAccessListEx(GuestList, raw, q, false)
		if got, _ := h.AccessList(GuestList); got != raw {
			t.Errorf("stored text = %q, want %q", got, raw)
		}
		if want := strings.Fields(numberedHouseList("name%d", 10)); !slices.Equal(q.playerCalls, want) || !slices.Equal(q.guildCalls, []string{"crew"}) {
			t.Errorf("lookups = %v for players, %v for guilds", q.playerCalls, q.guildCalls)
		}
		for _, tc := range []struct {
			name              string
			guid, guild, rank uint32
			want              AccessHouseLevel
		}{
			{name: "Name1", guid: 1, want: HouseNoInvited},
			{name: "Name10", guid: 10, want: HouseGuest},
			{name: "Alice", guid: 11, want: HouseGuest},
			{name: "Vice", guid: 12, guild: 20, rank: 30, want: HouseGuest},
			{name: "Leader", guid: 13, guild: 20, rank: 31, want: HouseGuest},
			{name: "Member", guid: 14, guild: 20, rank: 32, want: HouseNoInvited},
		} {
			p := &Player{Creature: Creature{g: g, name: tc.name}, guid: tc.guid, guildID: tc.guild, rankID: tc.rank}
			if got := h.AccessLevel(p); got != tc.want {
				t.Errorf("%s access = %v, want %v", tc.name, got, tc.want)
			}
		}
	})
}

func TestDoorAccessListByInstance(t *testing.T) {
	const text = "# lista da primeira\nBob"
	s, _, store, h, first := newHouseScenario(t, "")
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		h.ApplyState(persist.HouseState{Owner: alice.guid})
		second := mustItem(t, g, first.ID, 0)
		doorID := first.DoorID()
		second.SetDoorID(doorID)
		g.Map.TileAt(pos(111, 106, 7)).InternalAddItem(second)
		if len(h.doors) != 2 || second.doorHouse() != h {
			t.Error("the two doors need to be linked")
			return
		}

		h.SetAccessList(doorID, text, store)
		if got, ok := h.AccessList(doorID); !ok || got != text {
			t.Errorf("first door text = %q, %v, expected %q", got, ok, text)
		}
		if !h.canUseDoor(first, bob) || h.canUseDoor(second, bob) {
			t.Error("the edition by the house must authorize Bob only at the first door")
		}
		if !h.canUseDoor(first, alice) || !h.canUseDoor(second, alice) {
			t.Error("the owner must open the two doors")
		}

		want := []persist.HouseAccessList{{ListID: doorID, Text: text}}
		if !g.saveHouses() || len(store.saveHouses) != 1 || len(store.saveHouses[0]) != 1 {
			t.Error("saveHouses should save one house")
		} else if got := store.saveHouses[0][0].Lists; !slices.Equal(got, want) {
			t.Errorf("lists prepared for save = %+v, expected %+v", got, want)
		}

		if rv := g.internalRemoveItem(second, -1); rv != enums.RET_NOERROR || len(h.doors) != 1 {
			t.Errorf("removal of the second door = %v, %d doors", rv, len(h.doors))
		}
		if got, ok := h.AccessList(doorID); !ok || got != text || !h.canUseDoor(first, bob) {
			t.Errorf("the removal of the second must preserve text and access to the first received %q (%v)", got, ok)
		}
	})
}

func TestDoorAccessListTransform(t *testing.T) {
	const text = "# texto literal\nBob"
	for _, tc := range []struct {
		name      string
		id        uint16
		changeTop bool
		raw       string
	}{
		{name: "troca_de_pilha", id: 1211, changeTop: true, raw: text},
		{name: "mesma_pilha", id: 1210, raw: text},
		{name: "origem_sem_lista", id: 1211, changeTop: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, store, h, door := newHouseScenario(t, "")
			s.must(func() {
				g, bob := s.g, s.pl("Bob")
				target := g.Items.Get(int32(tc.id))
				if !target.IsDoor() || (door.Type().AlwaysOnTop != target.AlwaysOnTop) != tc.changeTop ||
					door.Type().Type != target.Type || door.ID == tc.id {
					t.Errorf("fixture does not select the order transformation branch, %d and %d IDs", door.ID, tc.id)
					return
				}
				h.ApplyState(persist.HouseState{Owner: s.pl("Alice").guid})
				doorID, tile := door.DoorID(), door.Tile()
				if tc.raw != "" {
					h.SetAccessList(doorID, tc.raw, store)
				}
				door.SetDuration(12345)
				door.SetDecaying(DECAYING_TRUE)

				got := g.transformItem(door, tc.id, -1)
				if got == nil || got.ID != tc.id || got.Tile() != tile || got.doorHouse() != h ||
					got.DoorID() != doorID || (got != door) != tc.changeTop {
					t.Error("the transformation did not leave the expected door with its house association and doorId")
					return
				}
				if tc.changeTop && (!door.IsRemoved() || got.attrs.HasInt("decaying") || got.attrs.HasInt("duration")) {
					t.Error("the replacement should remove the origin and discard decaying and duration in the new door")
				}
				if raw, ok := h.AccessList(doorID); !ok || raw != tc.raw {
					t.Errorf("text after transformation = %q, %v, expected %q", raw, ok, tc.raw)
				}
				if allowed := h.canUseDoor(got, bob); allowed != (tc.raw != "") {
					t.Errorf("Bob access after transformation = %v", allowed)
				}
			})
		})
	}
}

func TestDoorAccessListDirect(t *testing.T) {
	const (
		firstText  = "# primeira\nAlice\nBob"
		secondText = "Alice\nBob\n# segunda"
	)
	s, _, store, h, first := newHouseScenario(t, "")
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		h.ApplyState(persist.HouseState{Owner: alice.guid})
		doorID := first.DoorID()
		wantList := func(door *Item, want string, wantOK bool) {
			t.Helper()
			if got, ok := door.getDoorAccessList(); got != want || ok != wantOK {
				t.Errorf("door list = %q (%v), expected %q (%v)", got, ok, want, wantOK)
			}
		}

		wantList(first, "", true)
		h.SetAccessList(doorID, "# comment only", store)
		wantList(first, "# comment only", true)
		if h.canUseDoor(first, bob) {
			t.Error("comment does not grant access")
		}

		second := mustItem(t, g, first.ID, 0)
		second.SetDoorID(doorID)
		second.setDoorAccessList("", nil)
		wantList(second, "", false)
		second.setDoorAccessList(secondText, store)
		wantList(second, "", false)
		g.Map.TileAt(pos(111, 106, 7)).InternalAddItem(second)
		wantList(second, secondText, true)

		second.setDoorAccessList("", store)
		h.SetAccessList(SubOwnerList, "Bob", store)
		if !h.canUseDoor(first, bob) || !h.canUseDoor(second, bob) {
			t.Error("subdone shall open both doors without listing")
		}
		h.SetAccessList(SubOwnerList, "", store)

		first.setDoorAccessList(firstText, store)
		second.setDoorAccessList(secondText, store)
		wantList(first, firstText, true)
		wantList(second, secondText, true)
		want := []persist.HouseAccessList{{ListID: doorID, Text: firstText}, {ListID: doorID, Text: secondText}}
		if got := h.record().Lists; !slices.Equal(got, want) {
			t.Errorf("save with two separate lists = %+v, expected %+v", got, want)
		}

		if !h.SetOwnerEx(bob.guid, false) {
			t.Error("owner change should record the house")
		}
		wantList(first, "", true)
		wantList(second, "", true)
		if h.canUseDoor(first, alice) || h.canUseDoor(second, alice) {
			t.Error("the former owner is still on a list after the exchange")
		}
		if len(store.saveHouse) != 1 || store.saveHouse[0].Owner != bob.guid || len(store.saveHouse[0].Lists) != 0 {
			t.Errorf("owner swap save must delete empty lists, received %+v", store.saveHouse)
		}
	})
}

func TestDoorListWindowUsesCurrentNumber(t *testing.T) {
	s, clients, store, house, sister := newHouseScenario(t, "")
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		house.owner = alice.guid
		oldID := sister.DoorID()
		sister.setDoorAccessList("# other door's list", store)

		door := mustItem(t, g, sister.ID, 0)
		door.SetDoorID(oldID)
		g.Map.TileAt(pos(112, 106, 7)).InternalAddItem(door)
		door.setDoorAccessList("Bob", store)
		const newID = 17
		door.SetDoorID(newID)

		teleportHouseScenarioPlayer(t, g, alice, pos(111, 106, 7))
		alice.direction = position.EAST
		start := mark(clients["Alice"])
		g.TalkFunction("houseDoorList", &alice.Creature, "aleta grav", "")
		gotHouse, windowID, listID := alice.getEditHouse()
		if gotHouse != house || listID != newID {
			t.Errorf("edit window: correct house=%v, number=%d, expected %d", gotHouse == house, listID, newID)
		}
		wantEvents(t, "0x97 from the door ahead",
			only(since(clients["Alice"], start), "housewin:", "effect:"),
			[]string{fmt.Sprintf("housewin:%d:Bob", windowID), recordedMagicEffect(enums.MAGIC_EFFECT_WRAPS_BLUE, alice.Position())})

		g.PlayerUpdateHouseWindow(alice.id, 0, windowID, "# editada")
		if text, _ := door.getDoorAccessList(); text != "# editada" {
			t.Errorf("renumbered door list = %q", text)
		}
		if text, _ := sister.getDoorAccessList(); text != "# other door's list" {
			t.Errorf("sister door list = %q", text)
		}
	})
}

func TestHouseTransferDocumentClass(t *testing.T) {
	const documentID = uint16(enums.ITEM_HOUSE_TRANSFER)
	for _, name := range []string{"stock", "custom"} {
		t.Run(name, func(t *testing.T) {
			custom := name == "custom"
			s := newScenario(t, "houseRentPeriod = 'never'\nbuyableAndSellableHouses = true")
			catalog := s.g.Items
			if custom {
				xml := filepath.Join(t.TempDir(), "items.xml")
				if err := os.WriteFile(xml, []byte(`<items>
					<item id="1968" article="a" name="deed">
						<attribute key="type" value="depot"/>
						<attribute key="weight" value="4200"/>
						<attribute key="charges" value="7"/>
						<attribute key="duration" value="13"/>
					</item>
					<item id="2589"><attribute key="type" value="depot"/></item>
				</items>`), 0600); err != nil {
					t.Fatal(err)
				}
				var err error
				catalog, _, err = items.Load(filepath.Join(refData, "items.otb"), xml, items.Options{
					SkipItemsVersion: true, RandomizationPath: filepath.Join(refData, "randomization.xml"),
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			s.store.add("Alice", s.record(1, position.New(105, 105, 7)))
			s.store.add("Beto", s.record(2, position.New(106, 105, 7)))
			out := &houseOfferClient{recClient: s.login("Alice", 10)}
			buyerClient := s.login("Beto", 20)
			s.do(func() {
				g, seller, buyer := s.g, s.g.PlayerByName("Alice"), s.g.PlayerByName("Beto")
				seller.client = out
				g.Items = catalog
				h := g.Houses.Get(95, true)
				h.name = "Test House"
				h.setOwner(seller.guid)
				ordinary := mustItem(t, g, documentID, 0)
				if ordinary.IsDepot() != custom || !ordinary.canTransform() {
					t.Error("the 1968 common factory must follow the catalogue")
				}

				var previous *Item
				for attempt := 1; attempt <= 2; attempt++ {
					out.items = nil
					if g.TalkFunction("housesell", &seller.Creature, "alana grav", buyer.name) {
						t.Error("houseSell consumed the chat message")
					}
					doc, locker := seller.trade.item, seller.transferContainer
					if doc == nil || doc == previous || doc.ID != documentID || doc.SubType() != 1 || doc.ItemCount() != 1 {
						t.Errorf("offer %d: expected new transfer document 1968 with subtype and count 1", attempt)
						return
					}
					if doc.kind != kindItem || doc.canTransform() || doc.Type() != ordinary.Type() {
						t.Error("the transfer document must be Item with catalog type and transformation blocked")
					}
					if locker == nil || locker.IsDepot() || !locker.IsContainer() || locker.parentPlayer() != seller || !slices.Equal(locker.Contents(), []*Item{doc}) {
						t.Error("the document should be left alone in the seller's transfer locker")
						return
					}
					if custom && (doc.Weight() != 42 || doc.Duration() != 13000 || !doc.attrs.HasInt("decaying")) {
						t.Error("the custom definition must provide weight and duration to the document")
					}
					if !slices.Equal(out.items, []*Item{doc}) {
						t.Error("the offer should send only the root document")
					}
					mark := len(buyerClient.events())
					g.PlayerLookInTrade(buyer.id, true, 0)
					found := slices.ContainsFunc(buyerClient.events()[mark:], func(event string) bool {
						return strings.Contains(event, "It is a house transfer document for 'Test House'.")
					})
					if !found || g.TransformItem(doc, 1970, -1) != doc || doc.ID != documentID {
						t.Error("Look should show the transfer text, and transform should leave the document intact")
					}
					g.PlayerCloseTrade(buyer.id)
					if h.owner != seller.guid || seller.trade.phase != tradeNone || buyer.trade.phase != tradeNone ||
						locker.parentPlayer() != nil || len(locker.Contents()) != 0 || !doc.IsRemoved() {
						t.Error("cancel must clean the document and exchange without transferring the house")
					}
					previous = doc
				}
			})
		})
	}
}

func TestHouseDefaultsDoorDescriptionAndRemoval(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		g := s.g
		h := g.HouseByID(1)
		if h != nil {
			t.Fatal("test house already exists")
		}
		h = g.Houses.Get(1, true)
		if h.name != "Forgotten headquarter (Flat 1, Area 42)" || h.syncFlags != 63 {
			t.Fatalf("XML-free box: %q, %d flags", h.name, h.syncFlags)
		}
		h.SetStatic(HouseStatic{Name: "Casa", Price: 42})
		p := s.pl("Alice")
		tile := newTile(pos(111, 105, 7), true, h)
		tile.InternalAddItem(mustItem(t, g, s.ids.ground, 0))
		replaceTile(g, tile)
		door := mustItem(t, g, s.ids.door, 0)
		door.SetDoorID(7)
		tile.InternalAddItem(door)
		if text, ok := h.AccessList(7); !ok || text != "" {
			t.Errorf("initial list: %q, %v", text, ok)
		}
		if got := g.itemDescription(door.Type(), 1, door, -1, true); !strings.Contains(got, "It belongs to house 'Casa'. Nobody owns this house. It costs 42 gold coins.") {
			t.Errorf("look at a door with no owner: %q", got)
		}
		h.ApplyState(persist.HouseState{Owner: p.guid})
		if got := door.specialDescription(); got != "It belongs to house 'Casa'. Alice owns this house." {
			t.Errorf("owner description: %q", got)
		}
		if result := g.internalRemoveItem(door, -1); result != enums.RET_NOERROR || len(h.DoorPositions()) != 0 {
			t.Fatalf("removal: %v %v", result, h.DoorPositions())
		}
		if text, ok := h.AccessList(7); ok {
			t.Errorf("access list for the removed door: %q", text)
		}
	})
}

func TestOfflineGuildDoorDescription(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		g := s.g
		g.Config = testConfig(t, "guildHalls = true\n")
		g.SetPersistence(guildNameStore{s.store})
		h := g.Houses.Get(1, true)
		h.SetStatic(HouseStatic{Name: "Casa", Guild: true})
		tile := newTile(pos(111, 105, 7), true, h)
		tile.InternalAddItem(mustItem(t, g, s.ids.ground, 0))
		door := mustItem(t, g, s.ids.door, 0)
		door.SetDoorID(1)
		tile.InternalAddItem(door)

		h.ApplyState(persist.HouseState{Owner: 77})
		if got := door.specialDescription(); got != "It belongs to hall 'Casa'. Clan owns this hall." {
			t.Errorf("description of offline guild: %q", got)
		}
	})
}

func TestHouseAdmission(t *testing.T) {
	const guest = "# Convidados\nExcluido\n!excluido\nmember@clan\nVisitante"
	want := map[string]bool{"Dono": true, "Visitante": true, "Excluido": false, "Membro": true, "Forasteiro": false, "Chefe": false}
	passed, clients, _ := houseTrial(t, "", 100, false, guest, "Visitante", true)
	for _, c := range h11a {
		if passed[c.name] != want[c.name] {
			t.Errorf("%s: passed=%v, expected %v (%v)", c.name, passed[c.name], want[c.name], clients[c.name].events())
		}
		if !want[c.name] {
			got := only(clients[c.name].events(), "cancel:", "cancelwalk")
			wantEvents(t, c.name, got, []string{"cancel:You are not invited.", "cancelwalk"})
		}
	}

	s2 := newScenario(t, "")
	s2.must(func() {
		h := s2.g.Houses.Get(1, true)
		h.SetAccessList(GuestList, guest, s2.g.houseLookup())
		if got, ok := h.AccessList(GuestList); !ok || got != guest {
			t.Errorf("AccessList: %q %v", got, ok)
		}
		if got, ok := h.AccessList(0x999); ok {
			t.Errorf("list missing: %q", got)
		}
	})
}

func TestHouseVariants(t *testing.T) {
	const sub = "Visitante"
	p, _, _ := houseTrial(t, "", 100, false, "Excluido\n!excluido\nchefe@clan\nVisitante", sub, true)
	for name, w := range map[string]bool{"Membro": true, "Chefe": true, "Forasteiro": false, "Excluido": false} {
		if p[name] != w {
			t.Errorf("chefe@clan: %s passed=%v", name, p[name])
		}
	}
	p, _, _ = houseTrial(t, "", 100, false, "?!*@clan", sub, true)
	for _, name := range []string{"Membro", "Forasteiro", "Chefe"} {
		if p[name] {
			t.Errorf("?!*@clan: %s should not pass", name)
		}
	}
	p, _, guildWorld := houseTrial(t, "guildHalls = true\n", 1, true, "member@clan", "Visitante", true)
	guildWorld.must(func() {
		h := guildWorld.g.HouseByID(1)
		for name, want := range map[string]AccessHouseLevel{"Chefe": HouseOwner, "Membro": HouseGuest, "Visitante": HouseSubowner} {
			if got := h.AccessLevel(guildWorld.pl(name)); got != want {
				t.Errorf("guild hall: %s access %d, expected %d", name, got, want)
			}
		}
	})
	for name, w := range map[string]bool{"Chefe": true, "Membro": true, "Visitante": true, "Dono": false} {
		if p[name] != w {
			t.Errorf("guild hall: %s pass=%v, expected %v", name, p[name], w)
		}
	}
	p, _, s := houseTrial(t, "", 0, false, "", "", false)
	for _, c := range h11a {
		if p[c.name] {
			t.Errorf("no owner: %s passed", c.name)
		}
	}
	s.must(func() {
		if got, ok := s.g.Houses.Get(1, false).AccessList(GuestList); !ok || got != "" {
			t.Errorf("0x100 without owner: %q %v", got, ok)
		}
	})
}

func TestHouseAccessLevelsAndPatternMatching(t *testing.T) {
	s := newScenario(t, "")
	for _, c := range h11a {
		rec := s.record(c.guid, pos(100, 100, 7))
		rec.GuildID, rec.RankID, rec.GuildLevel = c.guildID, c.rankID, c.guildLevel
		s.store.add(c.name, rec)
	}
	s.store.guildIDs = map[string]uint32{"clan": 1}
	s.store.rankIDs = map[string]uint32{"1:member": 11}
	s.must(func() {
		g := s.g
		mk := func(c houseCase) *Player {
			p := g.newPlayer(c.name, nil)
			p.guid, p.guildID, p.rankID, p.guildLevel = c.guid, c.guildID, c.rankID, c.guildLevel
			return p
		}
		h := &House{id: 7}
		dono, visit, excl := mk(h11a[0]), mk(h11a[1]), mk(h11a[2])
		if h.AccessLevel(nil) != HouseNoInvited || h.AccessLevel(dono) != HouseNoInvited {
			t.Error("without owner everyone stays out")
		}
		h.ApplyState(persist.HouseState{ID: 7, Owner: 100})
		if h.AccessLevel(dono) != HouseOwner || !h.IsInvited(dono) {
			t.Error("owner")
		}
		gm := mk(h11a[5])
		gm.group = g.Groups.Get(1)
		saved := gm.group.Flags
		gm.group.Flags |= 1 << enums.PlayerFlag_CanEditHouses
		defer func() { gm.group.Flags = saved }()
		if (&House{}).AccessLevel(gm) != HouseOwner {
			t.Error("CanEditHouses")
		}
		h.SetAccessList(GuestList, "Visitante\n!excluido\nex*", g.houseLookup())
		if h.AccessLevel(visit) != HouseGuest || h.AccessLevel(excl) != HouseNoInvited {
			t.Errorf("visitor %d, excluded %d", h.AccessLevel(visit), h.AccessLevel(excl))
		}
		h.SetAccessList(GuestList, "Visitante\n!*", g.houseLookup())
		if h.AccessLevel(visit) != HouseNoInvited {
			t.Error("!* should exclude all")
		}
		h.SetAccessList(GuestList, "#Visitante\nVisitante\r\n", g.houseLookup())
		if h.AccessLevel(visit) != HouseNoInvited {
			t.Error("comment and \\r")
		}
		h.SetAccessList(SubOwnerList, "Visitante", g.houseLookup())
		h.SetAccessList(SubOwnerList, "", g.houseLookup())
		if got, _ := h.AccessList(SubOwnerList); got != "" || h.AccessLevel(visit) != HouseNoInvited {
			t.Error("empty list")
		}
		_ = fmt.Sprint
	})
}

func TestHouseTileItemLimit(t *testing.T) {
	s := newScenario(t, "houseTileLimit = 2\n")
	s.must(func() {
		g := s.g
		h := g.Houses.Get(1, true)
		tl := newTile(pos(101, 100, 7), true, h)
		tl.InternalAddItem(mustItem(t, g, s.ids.ground, 0))
		replaceTile(g, tl)
		h.AddTile(tl)
		it := mustItem(t, g, s.ids.plain, 0)
		d := cyl{t: tl}
		if rv := g.queryAdd(d, indexWhereever, it, 1, 0); rv != enums.RET_NOERROR {
			t.Errorf("ground only: %d", rv)
		}
		tl.InternalAddItem(mustItem(t, g, s.ids.plain, 0))
		if rv := g.queryAdd(d, indexWhereever, it, 1, 0); rv != enums.RET_NOERROR {
			t.Errorf("ground and an object (equality): %d", rv)
		}
		tl.InternalAddItem(mustItem(t, g, s.ids.plain, 0))
		if rv := g.queryAdd(d, indexWhereever, it, 1, 0); rv != enums.RET_TILEISFULL {
			t.Errorf("ground and two objects: %d, expected TILEISFULL", rv)
		}
		npc := &Creature{g: g}
		if rv := tl.queryAddCreature(npc, 0); rv != enums.RET_NOTPOSSIBLE {
			t.Errorf("non-player creature: %d", rv)
		}
	})
}

func TestUpdateHouseDoorAndBedOnLoadAndCreate(t *testing.T) {
	g, _ := newTestGame(t)
	door := find(t, g, "door", func(it *items.ItemType) bool { return it.IsDoor() })
	bed := find(t, g, "bed", func(it *items.ItemType) bool { return it.IsBed() })
	ground := pick(t, g).ground
	doorAt, bedAt, plainAt := pos(100, 100, 7), pos(101, 100, 7), pos(102, 100, 7)
	// See item.go:580-585.
	specs := func(extra ...otbm.ItemData) []otbm.ItemData { return append([]otbm.ItemData{{ID: ground}}, extra...) }
	if err := g.LoadTile(doorAt, 0, 1, specs(otbm.ItemData{ID: door, Props: []byte{14, 7}})); err != nil {
		t.Fatal(err)
	}
	if err := g.LoadTile(bedAt, 0, 1, specs(otbm.ItemData{ID: bed})); err != nil {
		t.Fatal(err)
	}
	if err := g.LoadTile(plainAt, 0, 0, specs(otbm.ItemData{ID: door, Props: []byte{14, 9}}, otbm.ItemData{ID: bed})); err != nil {
		t.Fatal(err)
	}
	h := g.Houses.Get(1, false)
	if h == nil {
		t.Fatal("house 1 should exist")
	}
	if got := fmt.Sprint(h.DoorPositions(), h.BedPositions()); got != fmt.Sprint([]position.Position{doorAt}, []position.Position{bedAt}) {
		t.Errorf("loading doors and beds: %s", got)
	}
	if raw, ok := h.AccessList(7); !ok || raw != "" {
		t.Error("door without defined list")
	}
	h.SetAccessList(7, "# porta\nVisitante", g.houseLookup())
	if got, ok := h.AccessList(7); !ok || got != "# porta\nVisitante" {
		t.Errorf("door list 7: %q %v", got, ok)
	}
	h.SetAccessList(9, "x", g.houseLookup())
	if _, ok := h.AccessList(9); ok {
		t.Error("non-existent door list should be ignored")
	}

	g.CreateItemAt(bed, 1, doorAt)
	g.CreateItemAt(door, 1, doorAt)
	if got := len(h.BedPositions()); got != 2 || len(h.DoorPositions()) != 1 {
		t.Errorf("after doCreateItem: %d beds (expected 2) and %d doors (expected 1)", got, len(h.DoorPositions()))
	}
	if h.BedPositions()[1] != doorAt {
		t.Errorf("the bed created was in %v", h.BedPositions()[1])
	}
}

const houseScenarioEpoch = int64(1_700_000_000)

func newHouseScenario(t *testing.T, extraCfg string) (*scenario, map[string]*recClient, *houseStore, *House, *Item) {
	t.Helper()
	s, cl := moveScenario(t)
	hs := newHouseStore(s.store)
	var h *House
	var door *Item
	s.must(func() {
		g := s.g
		g.Config = testConfig(t, combatCfg+useCfg+extraCfg)
		g.SetPersistence(hs)
		clockAt(g, houseScenarioEpoch*1000)
		g.AddTown(2, "Rhyves", pos(105, 105, 7))
		h = g.Houses.Get(1, true)
		h.SetStatic(HouseStatic{Name: "Rhyves Flats 14", Entry: pos(109, 105, 7), Rent: 100, Price: 4000, TownID: 2, Size: 4, SyncFlags: HouseSyncUpdate - 1})
		for _, p := range []position.Position{pos(111, 105, 7), pos(111, 106, 7), pos(112, 106, 7), pos(113, 106, 7)} {
			tl := newTile(p, true, h)
			tl.InternalAddItem(mustItem(t, g, s.ids.ground, 0))
			replaceTile(g, tl)
			h.AddTile(tl)
		}
		door = mustItem(t, g, s.ids.door, 0)
		door.SetDoorID(1)
		g.Map.TileAt(pos(111, 105, 7)).InternalAddItem(door)
		s.pl("Alice").direction = position.EAST
	})
	return s, cl, hs, h, door
}

func TestHouseIsGuildRequiresEnabledGuildHallsAndHouseFlag(t *testing.T) {
	s, _, _, h, _ := newHouseScenario(t, "guildHalls = false\n")
	s.must(func() {
		h.SetStatic(HouseStatic{Name: "Hall", Guild: true, TownID: 2})
		if h.IsGuild() || !h.GuildFlag() {
			t.Error("XML guildhall without guildHalls in config: not Hall")
		}
		s.g.Config = testConfig(t, "guildHalls = true\n")
		if !h.IsGuild() {
			t.Error("the guildhall should be recognized when guildHalls is enabled")
		}
		h.SetStatic(HouseStatic{Name: "Casa", Guild: false})
		if h.IsGuild() {
			t.Error("guildHalls without guildhall in XML: not Hall")
		}
	})
}

func teleportHouseScenarioPlayer(t *testing.T, g *Game, p *Player, at position.Position) {
	t.Helper()
	if rv := g.internalTeleport(&p.Creature, nil, at, true, 0, true); rv != enums.RET_NOERROR || p.Position() != at {
		t.Fatalf("%s teleport to %v: %v (%v)", p.name, at, rv, p.Position())
	}
}

func TestHouseDoorUseChecksDoorAccessAndEditPermission(t *testing.T) {
	s, _, _, h, door := newHouseScenario(t, "")
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		var used int
		s.scripts.useItem = func(*Player, *Item, position.PositionEx, uint32) bool { used++; return true }
		h.owner = 1
		h.SetAccessList(GuestList, "Bob", g.houseLookup())
		use := func(p *Player) enums.ReturnValue { return g.internalUseItem(p, door.Position(), 0, door, 0) }
		if rv := use(alice); rv != enums.RET_NOERROR || used != 1 {
			t.Errorf("owner opens: %v (%d)", rv, used)
		}
		if rv := use(bob); rv != enums.RET_CANNOTUSETHISOBJECT || used != 1 {
			t.Errorf("guest out of door list: %v (%d)", rv, used)
		}
		h.SetAccessList(1, "Bob", g.houseLookup())
		if rv := use(bob); rv != enums.RET_NOERROR || used != 2 {
			t.Errorf("in door list: %v (%d)", rv, used)
		}
		if l, ok := h.AccessList(1); !ok || l != "Bob" {
			t.Errorf("door list stores raw text: %q %v", l, ok)
		}
		h.owner = 0
		grantHouseEditPermission(t, g, bob)
		if rv := use(bob); rv != enums.RET_NOERROR {
			t.Errorf("CanEditHouses is owner level: %v", rv)
		}
	})
}

func TestHouseDoorMovesBetweenTilesAndHouses(t *testing.T) {
	const doorType = uint16(1209)
	for _, name := range []string{"stock", "custom"} {
		t.Run(name, func(t *testing.T) {
			custom := name == "custom"
			xml := ""
			if custom {
				xml = `<item id="1209"><attribute key="type" value="door"/><attribute key="moveable" value="1"/></item>`
			}
			g := houseDoorGame(t, houseDoorCatalog(t, xml))
			if g.Items.Get(int32(doorType)).Moveable != custom || !g.Items.Get(int32(doorType)).IsDoor() {
				t.Fatalf("the 1209 %s must be door with moveable=%v", name, custom)
			}
			ground := find(t, g, "ground", func(it *items.ItemType) bool { return it.IsGroundTile() && !it.BlockSolid && it.ID != 293 })
			at := func(x uint16, houseID uint32, extra ...otbm.ItemData) position.Position {
				p := position.New(x, 100, 7)
				specs := append([]otbm.ItemData{{ID: ground}}, extra...)
				if err := g.LoadTile(p, 0, houseID, specs); err != nil {
					t.Fatal(err)
				}
				return p
			}
			a := at(100, 1, otbm.ItemData{ID: doorType, Props: []byte{14, 7}})
			b, c, d := at(101, 1), at(102, 2), at(103, 0)
			h1, h2 := g.Houses.Get(1, false), g.Houses.Get(2, false)
			h1.name, h2.name = "Casa Um", "Casa Dois"
			door := g.Map.TileAt(a).Items()[0]
			if door.ID != doorType {
				t.Fatalf("the map door: %d", door.ID)
			}
			if door.doorHouse() != h1 || positionsString(h1.DoorPositions()) != a.String() || len(h2.DoorPositions()) != 0 {
				t.Fatalf("load: association %v, house 1 [%s], house 2 has %d doors", door.doorHouse() == h1, positionsString(h1.DoorPositions()), len(h2.DoorPositions()))
			}
			wantDoorAt := func(h *House, p position.Position, want bool) {
				t.Helper()
				if got := h.doorByPosition(p) != nil; got != want {
					t.Errorf("house %d: door at %s = %v, expected %v (list [%s])", h.id, p, got, want, positionsString(h.DoorPositions()))
				}
			}

			rv := g.internalMoveItemToTile(door, g.Map.TileAt(b), 1)
			if !custom {
				if rv != enums.RET_NOTPOSSIBLE || door.Tile() != g.Map.TileAt(a) {
					t.Fatalf("stock: movement with item 1209 failed (rv=%d)", rv)
				}
				if positionsString(h1.DoorPositions()) != a.String() || door.doorHouse() != h1 || len(h2.DoorPositions()) != 0 {
					t.Errorf("stock: the refusal must leave the door registration intact: [%s]", positionsString(h1.DoorPositions()))
				}
				wantDoorAt(h1, a, true)
				return
			}
			if rv != enums.RET_NOERROR || door.Tile() != g.Map.TileAt(b) {
				t.Fatalf("custom: move to the tile from the same house: rv=%d tile=%v", rv, door.Position())
			}
			if got, want := positionsString(h1.DoorPositions()), b.String()+" "+b.String(); got != want {
				t.Errorf("same box: doors of house 1 [%s], expected [%s] (one entry per entry, current position)", got, want)
			}
			wantDoorAt(h1, a, false)
			wantDoorAt(h1, b, true)
			if door.doorHouse() != h1 {
				t.Error("the original link must continue in house 1")
			}

			if rv = g.internalMoveItemToTile(door, g.Map.TileAt(c), 1); rv != enums.RET_NOERROR || door.Position() != c {
				t.Fatalf("custom: move to the house tile 2: rv=%d in %s", rv, door.Position())
			}
			if door.doorHouse() != h1 {
				t.Error("Door::setHouse keeps the first house only: the door remains linked to house 1")
			}
			if got := positionsString(h2.DoorPositions()); got != c.String() {
				t.Errorf("house 2: doors [%s], expected [%s]", got, c)
			}
			wantDoorAt(h2, c, true)
			wantDoorAt(h2, b, false)
			wantDoorAt(h1, c, true)
			wantDoorAt(h1, b, false)
			if d := door.specialDescription(); !strings.Contains(d, "'Casa Dois'") {
				t.Errorf("door description after entering house 2: %q", d)
			}

			if rv = g.internalMoveItemToTile(door, g.Map.TileAt(d), 1); rv != enums.RET_NOERROR || door.Position() != d {
				t.Fatalf("custom: move to the homeless tile: rv=%d in %s", rv, door.Position())
			}
			if len(h1.DoorPositions()) != 2 || len(h2.DoorPositions()) != 1 {
				t.Errorf("homeless tile does not enter: house 1 %d, house 2 %d", len(h1.DoorPositions()), len(h2.DoorPositions()))
			}
			wantDoorAt(h1, d, true)
			wantDoorAt(h2, d, true)
			wantDoorAt(h2, c, false)

			if rv = g.internalMoveItemToTile(door, g.Map.TileAt(a), 1); rv != enums.RET_NOERROR || door.Position() != a {
				t.Fatalf("custom: return to original tile: rv=%d in %s", rv, door.Position())
			}
			if len(h1.DoorPositions()) != 3 || door.doorHouse() != h1 {
				t.Errorf("back: house 1 with %d inputs (3) and link %v", len(h1.DoorPositions()), door.doorHouse() == h1)
			}
			wantDoorAt(h1, a, true)
		})
	}
}

func TestHouseGroundDoorReplacement(t *testing.T) {
	const groundDoor = uint16(293)
	stock := houseDoorGame(t, realCatalog(t))
	plainDoor := find(t, stock, "common door", func(it *items.ItemType) bool { return it.IsDoor() && !it.IsGroundTile() })
	bed := find(t, stock, "bed", func(it *items.ItemType) bool { return it.IsBed() })
	cat := houseDoorCatalog(t, `<item id="293"><attribute key="type" value="door"/></item>
		<item id="`+strconv.Itoa(int(plainDoor))+`"><attribute key="type" value="door"/></item>
		<item id="`+strconv.Itoa(int(bed))+`"><attribute key="type" value="bed"/></item>`)
	g := houseDoorGame(t, cat)
	if typ := cat.Get(int32(groundDoor)); !typ.IsGroundTile() || !typ.IsDoor() {
		t.Fatalf("the 293 of the scenario must be ground and door: ground=%v door=%v", typ.IsGroundTile(), typ.IsDoor())
	}
	ground := find(t, g, "ground", func(it *items.ItemType) bool {
		return it.IsGroundTile() && !it.BlockSolid && it.ID != groundDoor && !it.IsDoor()
	})

	tiles := map[string]position.Position{}
	for i, name := range []string{"troca", "vazio", "comum", "cama", "semid"} {
		p := position.New(uint16(100+i), 100, 7)
		tiles[name] = p
		specs := []otbm.ItemData{{ID: ground}}
		if name == "vazio" {
			specs = nil
		}
		if err := g.LoadTile(p, 0, 1, specs); err != nil {
			t.Fatal(err)
		}
	}
	h := g.Houses.Get(1, false)
	h.name = "Casa Um"
	add := func(name string, id uint16, doorID uint32) *Item {
		t.Helper()
		it := mustItem(t, g, id, 0)
		if doorID != 0 {
			it.SetDoorID(doorID)
		}
		tile := g.Map.TileAt(tiles[name])
		var remainder uint32
		var stack *Item
		if rv := g.internalAddItem(cyl{t: tile}, it, indexWhereever, FLAG_NOLIMIT, &remainder, &stack); rv != enums.RET_NOERROR {
			t.Fatalf("%s: internalAddItem rv=%d", name, rv)
		}
		return it
	}

	empty := add("vazio", groundDoor, 5)
	common := add("comum", plainDoor, 6)
	add("cama", bed, 0)
	if len(h.BedPositions()) != 1 || h.BedPositions()[0] != tiles["cama"] {
		t.Errorf("bed: %v", h.BedPositions())
	}
	if empty.doorHouse() != h || common.doorHouse() != h {
		t.Fatalf("controls: empty ground bound=%v, common door linked=%v", empty.doorHouse() == h, common.doorHouse() == h)
	}
	if got, want := positionsString(h.DoorPositions()), tiles["vazio"].String()+" "+tiles["comum"].String(); got != want {
		t.Fatalf("controls: doors [%s], expected [%s]", got, want)
	}

	old := g.Map.TileAt(tiles["troca"]).Ground()
	repl := add("troca", groundDoor, 7)
	tile := g.Map.TileAt(tiles["troca"])
	if tile.Ground() != repl || repl.Tile() != tile || old.Tile() != nil {
		t.Fatalf("replacement is ground=%v, replacement tile=%v, previous ground tile=%v", tile.Ground() == repl, repl.Tile() == tile, old.Tile())
	}
	if repl.doorHouse() != h {
		t.Error("the replacement ground door should be linked to the house")
	}
	if got, want := positionsString(h.DoorPositions()), tiles["vazio"].String()+" "+tiles["comum"].String()+" "+tiles["troca"].String(); got != want {
		t.Errorf("doors after exchange [%s], expected [%s]", got, want)
	}
	if h.doorByPosition(tiles["troca"]) == nil {
		t.Error("getDoorByPosition should find the replacement ground door")
	}
	if d := repl.specialDescription(); !strings.Contains(d, "It belongs to house 'Casa Um'.") {
		t.Errorf("ground door description: %q", d)
	}

	before := slices.Clone(h.DoorPositions())
	plain := add("semid", groundDoor, 0)
	if plain.doorHouse() != nil || !slices.Equal(before, h.DoorPositions()) {
		t.Errorf("doorId 0 does not sign up: linked=%v, list [%s]", plain.doorHouse() != nil, positionsString(h.DoorPositions()))
	}
}

func TestHouseDoorGuardUsesFactoryClass(t *testing.T) {
	const container2589, realDoor = uint16(2589), uint16(1209)
	g := houseDoorGame(t, houseDoorCatalog(t, `<item id="2589"><attribute key="type" value="door"/></item>
		<item id="1209"><attribute key="type" value="door"/></item>`))
	if typ := g.Items.Get(int32(container2589)); !typ.IsDoor() || !typ.IsContainer() {
		t.Fatalf("the 2589 of the scenario must be type=door and Container group: door=%v container=%v", typ.IsDoor(), typ.IsContainer())
	}
	ground := find(t, g, "ground", func(it *items.ItemType) bool { return it.IsGroundTile() && !it.BlockSolid })
	for i := range 2 {
		if err := g.LoadTile(position.New(uint16(100+i), 100, 7), 0, 1, []otbm.ItemData{{ID: ground}}); err != nil {
			t.Fatal(err)
		}
	}
	h := g.Houses.Get(1, false)
	h.name = "Casa Um"
	add := func(i int, id uint16) *Item {
		t.Helper()
		it := mustItem(t, g, id, 0)
		it.SetDoorID(7)
		var remainder uint32
		var stack *Item
		tile := g.Map.TileAt(position.New(uint16(100+i), 100, 7))
		if rv := g.internalAddItem(cyl{t: tile}, it, indexWhereever, FLAG_NOLIMIT, &remainder, &stack); rv != enums.RET_NOERROR {
			t.Fatalf("internalAddItem rv=%d", rv)
		}
		return it
	}
	box := add(0, container2589)
	if box.IsDoor() || !box.IsContainer() || box.doorHouse() != nil || len(h.DoorPositions()) != 0 {
		t.Errorf("2589 container with type=door: class door=%v, bound=%v, doors [%s]", box.IsDoor(), box.doorHouse() != nil, positionsString(h.DoorPositions()))
	}
	door := add(1, realDoor)
	if !door.IsDoor() || door.doorHouse() != h || positionsString(h.DoorPositions()) != position.New(101, 100, 7).String() {
		t.Errorf("control: the actual door should be registered: door class=%v, doors [%s]", door.IsDoor(), positionsString(h.DoorPositions()))
	}
}

func TestDoorBinding(t *testing.T) {
	s, _, store, house, door := newHouseScenario(t, "")
	s.must(func() {
		if door.doorHouse() != house || door.doorAccess() == nil || door.doorAccess().raw != "" {
			t.Error("the first entry must link the door and initialize the empty list")
		}

		other := mustItem(t, s.g, door.ID, 0)
		other.SetDoorID(2)
		const text = "# list before registration\nBob"
		other.setDoorAccessList(text, store)
		list := other.doorAccess()
		s.g.Map.TileAt(pos(111, 106, 7)).InternalAddItem(other)
		if other.doorHouse() != house || other.doorAccess() != list || list.raw != text {
			t.Fatal("the entry must preserve the list created before the link")
		}
	})
}

func TestHouseDuplicateAccessExpressions(t *testing.T) {
	const raw = "Ana*\nana*\n!Anabel*\n!anabel*\n?"
	var l accessList
	l.parse(raw, nil)
	if l.raw != raw || len(l.regexes) != 3 {
		t.Errorf("text = %q, total expressions = %d (expected 3)", l.raw, len(l.regexes))
	}
	for name, want := range map[string]bool{"Ana": true, "Anabel": false, "Alice": false, "A": true} {
		if got := l.isInList(&Player{Creature: Creature{name: name}}); got != want {
			t.Errorf("access to %s = %v, expected %v", name, got, want)
		}
	}
	l.parse("ana*", nil)
	if len(l.regexes) != 1 || !l.isInList(&Player{Creature: Creature{name: "Anabel"}}) {
		t.Error("new edition should replace all old rules")
	}
}

// longHouseLine returns a line of exactly n bytes made of fill bytes and a trailing wildcard.
func longHouseLine(prefix, fill string, n int) string {
	return prefix + strings.Repeat(fill, n-len(prefix)-1) + "*"
}

func TestHouseAccessExpressionLengthBoundary(t *testing.T) {
	for _, tc := range []struct {
		name        string
		line        string
		wantRegexes int
		visitor     string
		wantVisitor bool
	}{
		{"99 bytes", longHouseLine("", "a", 99), 1, strings.Repeat("a", 98) + "zz", true},
		{"100 bytes", longHouseLine("", "a", 100), 1, strings.Repeat("a", 99) + "zz", true},
		{"101 bytes", longHouseLine("", "a", 101), 0, strings.Repeat("a", 100) + "zz", false},
		{"100 bytes with edge spaces and tabs", " \t " + longHouseLine("", "a", 100) + " \t ", 1, strings.Repeat("a", 99), true},
		{"101 bytes with edge spaces and tabs", "\t " + longHouseLine("", "a", 101) + " \t", 0, strings.Repeat("a", 100), false},
		{"101 bytes that trim to 100", " " + longHouseLine("", "a", 100) + " ", 1, strings.Repeat("a", 99), true},
		{"Latin-1 100 bytes", longHouseLine("", "\xe9", 100), 1, strings.Repeat("\xe9", 99) + "x", true},
		{"Latin-1 101 bytes", longHouseLine("", "\xe9", 101), 0, strings.Repeat("\xe9", 100) + "x", false},
		{"negated 100 bytes", longHouseLine("!", "b", 100), 1, strings.Repeat("b", 98) + "q", false},
		{"negated 101 bytes", longHouseLine("!", "b", 101), 0, strings.Repeat("b", 99) + "q", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var l accessList
			if ignored := l.parse(tc.line+"\n", nil); ignored != 0 {
				t.Fatalf("ignored entries = %d, want 0 (over-long lines are dropped, not counted)", ignored)
			}
			if len(l.regexes) != tc.wantRegexes {
				t.Fatalf("compiled expressions = %d, want %d", len(l.regexes), tc.wantRegexes)
			}
			if got := l.isInList(&Player{Creature: Creature{name: tc.visitor}}); got != tc.wantVisitor {
				t.Fatalf("access for %q = %t, want %t", tc.visitor, got, tc.wantVisitor)
			}
		})
	}
}

func TestHouseAccessExpressionLatin1Bytes(t *testing.T) {
	for b := 0x80; b <= 0xFF; b++ {
		var l accessList
		l.parse(string([]byte{byte(b), '*'})+"\n", nil)
		hit := &Player{Creature: Creature{name: string([]byte{byte(b), 'x'})}}
		miss := &Player{Creature: Creature{name: "x" + string([]byte{byte(b)})}}
		if len(l.regexes) != 1 || !l.isInList(hit) || l.isInList(miss) {
			t.Fatalf("byte 0x%02X: expressions = %d, hit = %t, miss = %t", b, len(l.regexes), l.isInList(hit), l.isInList(miss))
		}
	}
}

func TestHouseAccessExpressionCapAndPrecedence(t *testing.T) {
	distinct := func(n int) string { return numberedHouseList("e%d*\n", n) }
	tooLong := longHouseLine("", "z", 101) + "\n"
	for _, tc := range []struct {
		name        string
		raw         string
		wantRegexes int
		wantIgnored int
	}{
		{"32 distinct expressions", distinct(32), 32, 0},
		{"33rd distinct expression is ignored", distinct(33), 32, 1},
		{"duplicates never use a slot", distinct(32) + "e1*\nE1*\n" + distinct(1), 32, 0},
		{"negated twin is a separate expression", "a*\n!a*\n", 2, 0},
		{"over-long line is dropped before the cap", distinct(32) + tooLong, 32, 0},
		{"33rd after an over-long line is still counted", distinct(32) + tooLong + "extra*\n", 32, 1},
		{"over-long line does not use an entry slot", numberedHouseList("p%d\n", 99) + tooLong + "last\n", 0, 0},
		{"entry cap counts a valid line after 100 entries", numberedHouseList("p%d\n", 100) + tooLong + "late*\n", 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var l accessList
			if got := l.parse(tc.raw, &houseListLookupProbe{}); got != tc.wantIgnored {
				t.Errorf("ignored entries = %d, want %d", got, tc.wantIgnored)
			}
			if len(l.regexes) != tc.wantRegexes {
				t.Errorf("compiled expressions = %d, want %d", len(l.regexes), tc.wantRegexes)
			}
		})
	}
}

func TestHouseAccessGuildLineLengthBoundary(t *testing.T) {
	for _, tc := range []struct {
		name      string
		line      string
		wantCalls int
	}{
		{"100 bytes", "r@" + strings.Repeat("g", 98), 1},
		{"101 bytes", "r@" + strings.Repeat("g", 99), 0},
		{"100 bytes after trimming", "\t " + "r@" + strings.Repeat("g", 98) + " \t", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var l accessList
			q := &houseListLookupProbe{}
			l.parse(tc.line+"\n", q)
			if len(q.guildCalls) != tc.wantCalls {
				t.Fatalf("guild lookups = %d, want %d", len(q.guildCalls), tc.wantCalls)
			}
		})
	}
}

func TestHousePersistedAccessListKeepsExpressionBoundary(t *testing.T) {
	for _, tc := range []struct {
		name        string
		text        string
		wantRegexes int
		wantGuest   bool
	}{
		{"100 bytes", longHouseLine("", "a", 100) + "\n", 1, true},
		{"101 bytes", longHouseLine("", "a", 101) + "\n", 0, false},
		{"100 bytes with edge whitespace", "\t " + longHouseLine("", "a", 100) + " \t\n", 1, true},
		{"33 expressions", numberedHouseList("a%dx*\n", 33) + longHouseLine("", "a", 100) + "\n", 32, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := NewGame(nil, nil)
			h := g.Houses.Get(17, true)
			rows := []persist.HouseState{{ID: 17, Owner: 99}}
			lists := map[uint32][]persist.HouseAccessList{17: {{ListID: GuestList, Text: tc.text}}}
			g.applyHouseState(0, rows, lists, true, nil)
			if got, _ := h.AccessList(GuestList); got != tc.text {
				t.Fatalf("stored text = %q, want %q", got, tc.text)
			}
			if len(h.guestList.regexes) != tc.wantRegexes {
				t.Fatalf("compiled expressions = %d, want %d", len(h.guestList.regexes), tc.wantRegexes)
			}
			visitor := &Player{Creature: Creature{g: g, name: strings.Repeat("a", 99) + "q"}, guid: 5}
			if got := h.AccessLevel(visitor) == HouseGuest; got != tc.wantGuest {
				t.Fatalf("visitor is a guest = %t, want %t", got, tc.wantGuest)
			}
		})
	}
}
