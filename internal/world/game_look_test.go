// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
)

func TestLookResolvesContainerItemsAndSpriteID(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	fluidID := find(t, e.s.g, "fluid container", func(it *items.ItemType) bool {
		return it.IsFluidContainer() && it.ClientID > 0
	})
	e.s.must(func() {
		g, alice := e.s.g, e.s.pl("Alice")
		first, second := mustItem(t, g, fluidID, 1), mustItem(t, g, fluidID, 1)
		first.SetSubType(uint16(reverseFluidMap[1]))
		second.SetSubType(uint16(reverseFluidMap[2]))
		bag := giveBackpackWithItems(t, g, alice, first, second)
		alice.addContainer(5, bag)
		seen := 0
		e.h.look = func(p *Player, th Thing, at position.Position, index int16, distance int32) bool {
			seen++
			if p != alice || th.Item != second || at != alice.Position() || distance != 0 || index != 2 {
				t.Errorf("look item/position/index/distance incorrect: %v %v #%d d%d", th.Item, at, index, distance)
			}
			return true
		}
		slot := uint16(second.indexInParent())
		g.PlayerLookAt(alice.id, pos(0xFFFF, 0x45, slot), 0, 2)
		g.PlayerLookAt(alice.id, pos(0xFFFF, 0, 0), uint16(second.Type().ClientID), 2)
		if got := len(only(e.cl["Alice"].events(), "text:0x19:You see ")); seen != 2 || got != 2 {
			t.Errorf("expected two descriptions and the same thing in both events: descriptions=%d events=%d", got, seen)
		}
		g.PlayerCloseContainer(alice.id, 5)
		g.PlayerLookAt(alice.id, pos(0xFFFF, 0x45, slot), 0, 2)
		if seen != 2 || !e.cl["Alice"].has("cancel:Sorry, not possible.") {
			t.Error("closed window should cancel the look")
		}
	})
}

func TestLookProtection(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, alice := e.s.g, e.s.pl("Alice")
		elven, glacier := mustItem(t, g, 2198, 0), mustItem(t, g, 7888, 0)
		bag := giveBackpackWithItems(t, g, alice, elven, glacier)
		alice.addContainer(5, bag)
		client := e.cl["Alice"]
		mark := len(client.events())
		for _, item := range []*Item{elven, glacier} {
			g.PlayerLookAt(alice.id, pos(0xFFFF, 0x45, uint16(item.indexInParent())), 0, 0)
		}
		wantEvents(t, "look", only(since(client, mark), "text:"), []string{
			"text:0x19:You see an elven amulet (protection all +5%) that has 50 charges left.\nIt weighs 2.70 oz.",
			"text:0x19:You see a glacier amulet (protection energy -10%, ice +20%) that has 200 charges left.\nIt weighs 5.00 oz.",
		})
	})
}

func TestLookProtectionAllWithOverrides(t *testing.T) {
	requireReference(t)
	xml := filepath.Join(t.TempDir(), "items.xml")
	if err := os.WriteFile(xml, []byte(`<items><item id="2198" name="test amulet">
		<attribute key="showattributes" value="1"/>
		<attribute key="absorbPercentAll" value="5"/>
		<attribute key="absorbPercentPhysical" value="-8"/>
		<attribute key="absorbPercentEnergy" value="-5"/>
	</item></items>`), 0600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(dataRoot, "items")
	catalog, _, err := items.Load(filepath.Join(dir, "items.otb"), xml, items.Options{
		RandomizationPath: filepath.Join(dir, "randomization.xml"),
	})
	if err != nil {
		t.Fatal(err)
	}
	g := NewGame(catalog, nil)
	got := g.itemDescription(catalog.Get(2198), 0, nil, 1, false)
	want := "test amulet (protection physical -3%, earth +5%, fire +5%, undefined +5%, life drain +5%, " +
		"mana drain +5%, healing +5%, drown +5%, ice +5%, holy +5%, death +5%)."
	if got != want {
		t.Errorf("mixed description: %q, expected %q", got, want)
	}
}

func TestLookReflection(t *testing.T) {
	requireReference(t)
	cases := []struct {
		attrs string
		want  string
	}{
		{"chanceAll=10 percentAll=25", "reflect: 10% for small damage"},
		{"chanceAll=10 percentAll=25 percentPhysical=25", "reflect: 10% for mixed damage"},
		{"chanceAll=10", "reflect: 10% for mixed damage"},
		{"chancePhysical=6 percentPhysical=24 chanceEnergy=7 percentEnergy=25 chanceEarth=8 percentEarth=50 chanceFire=9 percentFire=75 chanceIce=10 percentIce=99 chanceHoly=11 percentHoly=100", "reflect: 6% for tinyphysical, 7% for smallenergy, 8% for mediumearth, 9% for hugefire, 10% for hugeice, 11% for wholeholy damage"},
		{"chanceAll=10 chancePhysical=5 percentAll=25 percentEnergy=-25",
			"reflect: 15% for smallphysical, 10% for smallearth, 10% for smallfire, 10% for smallundefined, " +
				"10% for smalllife drain, 10% for smallmana drain, 10% for smallhealing, 10% for smalldrown, " +
				"10% for smallice, 10% for smallholy, 10% for smalldeath damage"},
		{"chancePhysical=10 percentEnergy=25", ""},
	}
	var xml strings.Builder
	xml.WriteString("<items>")
	for i, tc := range cases {
		fmt.Fprintf(&xml, "<item id=%q name=%q><attribute key=\"showattributes\" value=\"1\"/>", fmt.Sprint(2190+i), fmt.Sprintf("reflection %d", i))
		for _, attr := range strings.Fields(tc.attrs) {
			key, value, _ := strings.Cut(attr, "=")
			fmt.Fprintf(&xml, "<attribute key=%q value=%q/>", "reflect"+key, value)
		}
		xml.WriteString("</item>")
	}
	xml.WriteString("</items>")
	path := filepath.Join(t.TempDir(), "items.xml")
	if err := os.WriteFile(path, []byte(xml.String()), 0600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(dataRoot, "items")
	catalog, _, err := items.Load(filepath.Join(dir, "items.otb"), path, items.Options{
		RandomizationPath: filepath.Join(dir, "randomization.xml"),
	})
	if err != nil {
		t.Fatal(err)
	}
	g := NewGame(catalog, nil)
	for i, tc := range cases {
		it := catalog.Get(int32(2190 + i))
		got := g.itemDescription(it, 2, nil, 1, false)
		if tc.want == "" {
			if strings.Contains(got, "reflect: ") {
				t.Errorf("%s should be hidden: %q", tc.attrs, got)
			}
			continue
		}
		if !strings.Contains(got, tc.want+")") {
			t.Errorf("%s: %q, expected substring %q", tc.attrs, got, tc.want)
		}
	}
}

func TestPlayerDescriptionGroupAndHiddenLevel(t *testing.T) {
	s := newScenario(t, "")
	alicePos, beaPos := pos(110, 105, 7), pos(112, 105, 7)
	s.store.add("Alice", s.record(1, alicePos))
	rec := s.record(2, beaPos)
	rec.Sex, rec.Vocation = 0, 1
	s.store.add("Bea", rec)
	alice, bea := s.login("Alice", 10), s.login("Bea", 20)
	s.must(func() {
		g, p := s.g, s.pl("Bea")
		p.group = &datapack.Group{Name: "a tutor", Flags: 1 << enums.PlayerFlag_ShowGroupNameInsteadOfVocation,
			CustomFlags: 1 << enums.PlayerCustomFlag_HideLevel}
		p.SetSpecialDescription(" from the academy")
		observerMark, selfMark := mark(alice), mark(bea)
		g.PlayerLookAt(s.pl("Alice").id, beaPos, 0, 1)
		g.PlayerLookAt(p.id, beaPos, 0, 1)
		wantEvents(t, "looking at another player", since(alice, observerMark), []string{"text:0x19:You see Bea. She is a tutor from the academy."})
		wantEvents(t, "look of its own", since(bea, selfMark), []string{"text:0x19:You see yourself. You are a tutor."})
	})
}

func TestPlayerDescriptionUsesLiveGuild(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, alice := e.s.g, e.s.pl("Alice")
		alice.rec.GuildID, alice.rec.GuildName, alice.rec.RankName, alice.rec.GuildNick = 7, "Old", "Member", "stale"
		for _, tc := range []struct {
			name           string
			id             uint32
			guild, rank, n string
			far, self      string
		}{
			{"entrou numa guilda", 9, "New", "Vice-Leader", "ali",
				"Vice-Leader of the New (ali).", "Vice-Leader of the New (ali)."},
			{"no rank or nickname", 9, "New", "", "", "a member of the New.", "a member of the New."},
			{"saiu da guilda", 0, "", "", "", "", ""},
		} {
			alice.guildID = tc.id
			alice.guild.name, alice.guild.rankName, alice.guild.nick = tc.guild, tc.rank, tc.n
			far, self := g.creatureDescription(&alice.Creature, 1), g.creatureDescription(&alice.Creature, -1)
			for _, d := range []struct{ got, want, who string }{{far, " He is " + tc.far, "another player looking"}, {self, " You are " + tc.self, "player looking at themself"}} {
				if tc.id == 0 {
					if strings.Contains(d.got, "Old") || strings.Contains(d.got, " of the ") {
						t.Errorf("%s, %s: without guild the description does not cite guild: %q", tc.name, d.who, d.got)
					}
				} else if !strings.HasSuffix(d.got, d.want) {
					t.Errorf("%s, %s: %q does not end in %q", tc.name, d.who, d.got, d.want)
				}
			}
		}
	})
}

func TestSpecialDescriptionInLook(t *testing.T) {
	s := newScenario(t, "")
	alicePos, beaPos := pos(110, 105, 7), pos(112, 105, 7)
	s.store.add("Alice", s.record(1, alicePos))
	rec := s.record(2, beaPos)
	rec.Sex, rec.Vocation, rec.Marriage = 0, 1, 1
	rec.Description = ", the mage"
	s.store.add("Bea", rec)
	aliceClient, beaClient := s.login("Alice", 10), s.login("Bea", 20)

	s.must(func() {
		g, alice, bea := s.g, s.pl("Alice"), s.pl("Bea")
		mustEq(t, "initial special description", bea.SpecialDescription(), "")
		bea.SetSpecialDescription(" discarded")
		bea.SetSpecialDescription(" of the academy")
		mustEq(t, "new description replaces the old", bea.SpecialDescription(), " of the academy")
		mustEq(t, "name description", bea.NameDescription(), "Bea, the mage")
		mustEq(t, "description persisted", bea.toRecord().Description, ", the mage")

		aliceMark, beaMark := mark(aliceClient), mark(beaClient)
		g.PlayerLookAt(alice.ID(), beaPos, 0, 1)
		g.PlayerLookAt(bea.ID(), beaPos, 0, 1)
		wantEvents(t, "look of others, suffix before marriage", since(aliceClient, aliceMark),
			[]string{"text:0x19:You see Bea, the mage (Level 20). She is a sorcerer of the academy, wife of Alice."})
		wantEvents(t, "look of its own", since(beaClient, beaMark),
			[]string{"text:0x19:You see yourself. You are a sorcerer, wife of Alice."})

		bea.SetSpecialDescription("")
		aliceMark = mark(aliceClient)
		g.PlayerLookAt(alice.ID(), beaPos, 0, 1)
		wantEvents(t, "look of others after cleaning the suffix", since(aliceClient, aliceMark),
			[]string{"text:0x19:You see Bea, the mage (Level 20). She is a sorcerer, wife of Alice."})
	})
}
