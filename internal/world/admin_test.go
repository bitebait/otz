// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"io"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/tools"
)

func TestAdminCommandPermissionsAndExecution(t *testing.T) {
	e := stateScenario(t, `houseRentPeriod = "daily"`, time.Unix(1700000000, 0))
	e.s.must(func() {
		g := e.s.g
		const text = "Aviso administrativo"
		g.AdminBroadcast(text)
		for _, name := range []string{"Alice", "Bob"} {
			if !e.text(name, enums.MSG_STATUS_WARNING, text) {
				t.Errorf("%s did not receive MSG_STATUS_WARNING", name)
			}
		}

		g.AdminPayHouses()
		if !e.logHas("> Paying houses...") || !e.logHas("Houses paid in") {
			t.Error("payHouses did not execute")
		}

		g.AdminReload(int8(RELOAD_ACTIONS))
		if !slices.Equal(e.h.reloaded, []ReloadKind{RELOAD_ACTIONS, RELOAD_MODS}) {
			t.Errorf("reload synchronous actions: %v", e.h.reloaded)
		}
		e.h.reloaded = nil
		g.AdminReload(-1)
		if !slices.Equal(e.h.reloaded, []ReloadKind{RELOAD_MODS}) || !e.logHas("Reload type not found.") {
			t.Errorf("unknown reload: %v", e.h.reloaded)
		}
		for _, name := range []string{"Alice", "Bob"} {
			if e.cl[name].has("Reloaded successfully.") || e.cl[name].has("Failed to reload.") {
				t.Errorf("reload of pid 0 returned to %s", name)
			}
		}

		e.store.saves = nil
		g.SaveServerNow(false)
		g.SaveServerNow(true)
		var wantSaves []string
		for _, shallow := range []bool{false, true} {
			for _, name := range []string{"Alice", "Bob"} {
				wantSaves = append(wantSaves, fmt.Sprintf("%d:false:%t", g.PlayerByName(name).GUID(), shallow))
			}
		}
		if !slices.Equal(e.store.saves, wantSaves) {
			t.Errorf("full and shallow save: %v, expected %v", e.store.saves, wantSaves)
		}

		if g.AdminKick("Inexistente~") || !g.AdminKick("Bo~") {
			t.Fatal("kick must accept the prefix online and refuse the absence")
		}
		e.vs.advance(49)
		if g.PlayerByName("Bob") == nil {
			t.Fatal("kick occurred before 50 ms")
		}
		e.vs.advance(1)
		if g.PlayerByName("Bob") != nil || g.PlayerByName("Alice") == nil {
			t.Fatal("the kick should remove only Bob after 50 ms")
		}
		if e.cl["Alice"].has("effect:") {
			t.Error("administrative kick shall not give effect")
		}

		g.SetGameStateNow(GAMESTATE_CLOSED)
		if g.GameState() != GAMESTATE_CLOSED || g.PlayerByName("Alice") != nil {
			t.Fatal("CLOSE should CLOSE and withdraw the joint session")
		}
		g.SetGameStateNow(GAMESTATE_NORMAL)
		if g.GameState() != GAMESTATE_NORMAL {
			t.Fatal("OPEN shall return NORMAL to the task itself")
		}
		g.SetGameStateNow(GAMESTATE_SHUTDOWN)
		if g.GameState() != GAMESTATE_SHUTDOWN || !e.vs.stopped {
			t.Fatal("SHUTDOWN must stop the queue")
		}
	})
}

func TestHouseRentCompletionLog(t *testing.T) {
	var logs logBuf
	g := NewGame(nil, slog.New(slog.NewTextHandler(&logs, nil)))
	g.Config = testConfig(t, `houseRentPeriod = "daily"`)
	g.Now = func() int64 { return 1700000000000 }

	g.payHouses()
	g.startRent(nil)

	want := []string{"> Paying houses...", "> Houses paid in 0 seconds.", "> Paying houses...", "> Houses paid in 0 seconds."}
	if got := logs.lines(); !slices.Equal(got, want) {
		t.Errorf("rent logs = %q, want %q", got, want)
	}
}

type adminMailCaptureStore struct {
	*fakeStore
	towns map[string]uint32
}

func (s adminMailCaptureStore) DefaultTownByName(name string) (uint32, bool) {
	id, ok := s.towns[name]
	return id, ok
}

type adminMailHooks struct {
	mailHooks
	unique []*Item
}

func (h *adminMailHooks) AddUniqueThing(item *Item) {
	h.unique = append(h.unique, item)
}

func TestAdminMailDelivery(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		g, bob := s.g, s.pl("Bob")
		g.AddTown(2, "Porto", bob.Position())
		g.AddTown(7, "Vila", bob.Position())
		g.SetPersistence(adminMailCaptureStore{s.store, map[string]uint32{"Carol": 7}})

		offline := s.record(77, bob.Position())
		offline.TownID = 2
		s.store.add("Carol", offline)

		hooks := &adminMailHooks{mailHooks: mailHooks{recScripts: s.scripts}}
		g.Scripts = hooks
		var deliveries []string
		hooks.receive = func(to, from *Player, item *Item, opened bool) bool {
			if from != nil || opened || item.ID != uint16(enums.ITEM_PARCEL_STAMPED) {
				t.Errorf("OnMailReceive: sender=%v open=%v id=%d", from, opened, item.ID)
			}
			deliveries = append(deliveries, to.Name())
			return to != bob
		}
		hooks.send = func(_, _ *Player, _ *Item, _ bool) bool {
			t.Error("admin mail should not call OnMailSend")
			return false
		}

		if parsed, sent := g.AdminSendMail(`<mail to="Bob" town="pOrTo">` +
			`<!-- comentário --><item id="1987"><label/><item id="2148" subType="17" aid="4010" ` +
			`uid="50123" text="moedas" attributes="nota,ok;zero,0"/><item id="0"/><item id="2148"/></item>` +
			`<item id="2597" text="carta"/></mail>`); !parsed || sent {
			t.Fatalf("standard parcel with Receive veto: parsed=%t sent=%t", parsed, sent)
		}
		locker := bob.depot(2)
		if n := len(locker.Contents()); n != 2 {
			t.Fatalf("depot named: %d items, expected parcel and chest", n)
		}
		parcel := locker.Contents()[0]
		if parcel.ID != uint16(enums.ITEM_PARCEL_STAMPED) || len(parcel.Contents()) != 2 {
			t.Fatalf("parcel and children in depot named: id=%d children=%d", parcel.ID, len(parcel.Contents()))
		}
		bag, letter := parcel.Contents()[0], parcel.Contents()[1]
		if bag.ID != 1987 || len(bag.Contents()) != 1 || letter.ID != 2597 || letter.Text() != "carta" {
			t.Fatalf("container order and prefix: bag=%d children=%d letter=%d", bag.ID, len(bag.Contents()), letter.ID)
		}
		gold := bag.Contents()[0]
		note, _ := gold.Attributes().String("nota")
		zero, hasZero := gold.Attributes().Int("zero")
		if gold.ID != 2148 || gold.ItemCount() != 17 || gold.ActionID() != 4010 || gold.UniqueID() != 50123 ||
			gold.Text() != "moedas" || note != "ok" || !hasZero || zero != 0 || !slices.Equal(hooks.unique, []*Item{gold}) {
			t.Errorf("child attributes: id=%d quantity=%d attrs=%v UIDs=%v", gold.ID, gold.ItemCount(), gold.Attributes(), hooks.unique)
		}

		if parsed, sent := g.AdminSendMail(`<mail to="Carol" id="2595"/>`); !parsed || !sent {
			t.Fatalf("offline sending through database city: parsed=%t sent=%t", parsed, sent)
		}
		_, offlineLocker := loadOfflinePlayerDepot(t, s, "Carol", 7)
		if got := offlineLocker.Contents(); len(got) != 2 || got[0].ID != uint16(enums.ITEM_PARCEL_STAMPED) {
			t.Errorf("offline parcel unsaved at depot 7: %v", got)
		}

		for _, xml := range []string{
			`<mail`,
			`<box to="Bob" town="Porto"/>`,
			`<mail to="Bob" town="Inexistente"/>`,
			`<mail to="Bob" town=""/>`,
			`<mail to="Inexistente"/>`,
			`<mail to="Bob" town="Porto" id="inválido"/>`,
			`<mail to="Bob" town="Porto" id="-1"/>`,
			`<mail to="Bob" town="Porto" id="68131"/>`,
			`<mail to="Bob" town="Porto" id="4294969891"/>`,
			`<mail to="Bob" town="Porto"><item id="2148" uid="50123"/><item id="0"/></mail>`,
			`<mail to="Bob" town="Porto"><unexpected/></mail>`,
		} {
			if parsed, sent := g.AdminSendMail(xml); parsed || sent {
				t.Errorf("rejected XML %q: parsed=%t sent=%t", xml, parsed, sent)
			}
		}
		for _, xml := range []string{
			`<mail to="Inexistente" town="Porto"><item id="2148" uid="50124"/></mail>`,
			`<mail town="Porto" id="2597"><unexpected/></mail>`,
		} {
			if parsed, sent := g.AdminSendMail(xml); !parsed || sent {
				t.Errorf("XML analyzed without delivery %q: parsed=%t sent=%t", xml, parsed, sent)
			}
		}
		if !slices.Equal(deliveries, []string{"Bob", "Carol"}) || !slices.Equal(hooks.unique, []*Item{gold}) ||
			len(locker.Contents()) != 2 {
			t.Errorf("failures changed deliveries, items or UIDs: deliveries=%v items=%d UIDs=%d", deliveries, len(locker.Contents()), len(hooks.unique))
		}
	})
}

const (
	parserFixtureContainerID = 1
	parserFixtureItemID      = 2
)

func newItemParserTestGame(t *testing.T) *Game {
	t.Helper()
	catalog := &items.Catalog{}
	for i, xml := range []string{
		`<item name="bag"><attribute key="type" value="container"/></item>`,
		`<item name="letter"/>`,
	} {
		doc, err := tools.ParseXML("test item", []byte(xml))
		if err != nil {
			t.Fatal(err)
		}
		if warnings := catalog.ParseModItem(doc.Root, uint32(20001+i)); len(warnings) != 0 {
			t.Fatalf("test catalog item %d: %v", i+1, warnings)
		}
	}
	g := NewGame(catalog, slog.New(slog.NewTextHandler(io.Discard, nil)))
	g.Now = func() int64 { return 0 }
	return g
}

func TestAdminMailXMLParsingAndDelivery(t *testing.T) {
	g := newItemParserTestGame(t)
	hooks := &fakeScripts{}
	g.Scripts = hooks
	g.AddTown(7, "Porto", pos(10, 10, 7))
	const root = `<mail to="Bob" town="pOrTo" id="1">`
	const valid = root + `<item id="1"><item id="2" text="A &amp; B" uid="19"/></item><item id="2"/></mail>`
	reject := func(t *testing.T, xml string) {
		t.Helper()
		item, name, town, unique := g.createMail(xml)
		if item != nil || name != "" || town != 0 || len(unique) != 0 || len(hooks.added) != 0 {
			t.Fatalf("rejected mail returned item=%v, recipient=%q, town=%d, unique=%v", item, name, town, unique)
		}
	}
	t.Run("all_incomplete_prefixes", func(t *testing.T) {
		for end := range len(valid) {
			t.Run(fmt.Sprint(end), func(t *testing.T) { reject(t, valid[:end]) })
		}
	})
	for _, tc := range []struct {
		name, xml string
	}{
		{"wrong_root", `<item id="1" town="Porto"/>`},
		{"unknown_town", `<mail id="1" town="Other"/>`},
		{"empty_town", `<mail id="1" town=""/>`},
		{"root_id_below_range", `<mail id="-1" town="Porto"/>`},
		{"root_id_above_range", `<mail id="65537" town="Porto"/>`},
		{"child_id_above_range_after_valid_child", root + `<item id="2" uid="19"/><item id="65538"/></mail>`},
		{"mismatched_tags", root + `<item id="1"><item id="2"/></mail></item>`},
	} {
		t.Run(tc.name, func(t *testing.T) { reject(t, tc.xml) })
	}
	for _, tc := range []struct {
		name, xml, text string
		actionID        int32
	}{
		{"nested_and_ordered", valid, "A & B", 0},
		{"overlapping_attributes", root +
			`<item id="1"><item id="2" attributes="text,old;aid,3" text="new" aid="4" actionId="5" uid="19"/></item><item id="2"/></mail>`, "new", 5},
		{"nested_invalid_child_keeps_prefix", root +
			`<item id="1"><item id="2" uid="19"/><item id="0"/><item id="2"/></item><item id="2"/></mail>`, "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item, name, town, unique := g.createMail(tc.xml)
			if item == nil || item.ID != parserFixtureContainerID || !item.isVirtual() || name != "Bob" || town != 7 {
				t.Fatalf("mail root = %v, recipient = %q, town = %d", item, name, town)
			}
			children := item.Contents()
			if len(children) != 2 || children[0].ID != parserFixtureContainerID || children[1].ID != parserFixtureItemID {
				t.Fatalf("mail root children = %v", children)
			}
			nested := children[0].Contents()
			if len(nested) != 1 || !slices.Equal(unique, nested) || len(hooks.added) != 0 {
				t.Fatalf("nested children = %v, deferred unique items = %v, published = %v", nested, unique, hooks.added)
			}
			child := nested[0]
			if child.parentContainer() != children[0] || child.ID != parserFixtureItemID || child.UniqueID() != 19 ||
				child.Text() != tc.text || child.ActionID() != tc.actionID {
				t.Fatalf("mail child = %d, UID = %d, text = %q, action ID = %d", child.ID, child.UniqueID(), child.Text(), child.ActionID())
			}
		})
	}
}
