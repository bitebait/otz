// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
)

func TestRotateTruncatedDestination(t *testing.T) {
	for _, tc := range []struct {
		rotates int32
		wantID  uint16
		idle    uint32
	}{{1476, 1476, 0}, {65536, 1442, 0}, {0, 1442, 2500}} {
		t.Run(fmt.Sprint(tc.rotates), func(t *testing.T) {
			s, cl := moveScenario(t)
			var override *items.Catalog
			if tc.rotates != 1476 {
				xml := filepath.Join(t.TempDir(), "items.xml")
				data := fmt.Sprintf(`<items><item id="1442"><attribute key="rotateTo" value="%d"/></item></items>`, tc.rotates)
				if err := os.WriteFile(xml, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
				var err error
				override, _, err = items.Load(filepath.Join(dataRoot, "items", "items.otb"), xml, items.Options{RandomizationPath: filepath.Join(dataRoot, "items", "randomization.xml")})
				if err != nil {
					t.Fatal(err)
				}
			}
			s.must(func() {
				g, p := s.g, s.pl("Alice")
				if override != nil {
					g.Items = override
				}
				at := pos(111, 105, 7)
				item := placeItem(t, g, at, 1442)
				typ := item.Type()
				if !typ.Rotable || typ.RotateTo != tc.rotates {
					t.Errorf("type: Rotable=%v RotateTo=%d", typ.Rotable, typ.RotateTo)
					return
				}
				p.idleTime = 2500
				index := item.indexInParent()
				mark := len(cl["Alice"].events())
				g.PlayerRotateItem(p.id, at, typ.ClientID, int16(index))
				rotated, _ := g.Map.TileAt(at).GetThing(uint32(index))
				if rotated != item || item.ID != tc.wantID || p.idleTime != tc.idle {
					t.Errorf("item=%v (ID %d), inactivity=%d, expected ID %d and %d ms", rotated, item.ID, p.idleTime, tc.wantID, tc.idle)
				}
				if got := since(cl["Alice"], mark); tc.rotates == 65536 && len(got) != 0 {
					t.Errorf("rotation narrowed to zero sent %v", got)
				}
			})
		})
	}
}

func TestMissingQuestStorage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "quests.xml")
	const xml = `<quests>
	<quest id="11" name="Zero" startstorageid="100" startstoragevalue="0"/>
	<quest id="12" name="Negativa" startstorageid="101" startstoragevalue="-1">
		<mission name="Texto" storageid="102" startvalue="-1" endvalue="0" state="Texto |STATE|"/>
		<mission name="Indice" storageid="103" startvalue="-1" endvalue="0">
			<missionstate id="0" description="Inicial |STATE|"/>
			<missionstate id="1" description="Final |STATE|"/>
		</mission>
		<mission name="Zero" storageid="104" startvalue="0" endvalue="0" state="Zero |STATE|"/>
	</quest>
</quests>`
	if err := os.WriteFile(path, []byte(xml), 0600); err != nil {
		t.Fatal(err)
	}
	quests, _, err := datapack.LoadQuests(path)
	if err != nil {
		t.Fatal(err)
	}
	s, clients := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1})
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		g.Quests = quests
		client := &questLogCaptureClient{recClient: clients["Alice"]}
		alice.client = client
		g.PlayerQuestLog(alice.id)
		g.PlayerQuestLine(alice.id, 12)
		wantLog := []QuestEntry{{ID: 12, Name: "Negativa"}}
		wantLine := []QuestMission{{"Texto", "Texto -1"}, {"Indice", "Inicial -1"}}
		if !slices.Equal(client.quests, wantLog) || !slices.Equal(client.missions, wantLine) {
			t.Errorf("Storage missing: log=%+v; missions=%+v", client.quests, client.missions)
		}

		alice.SetStorage(100, "0")
		alice.SetStorage(102, "")
		alice.SetStorage(103, "0")
		alice.SetStorage(104, "0")
		g.PlayerQuestLog(alice.id)
		g.PlayerQuestLine(alice.id, 12)
		wantLog = []QuestEntry{{11, "Zero", true}, {12, "Negativa", true}}
		wantLine = []QuestMission{{"Texto (completed)", "Texto "}, {"Indice (completed)", "Final 0"}, {"Zero (completed)", "Zero 0"}}
		if !slices.Equal(client.quests, wantLog) || !slices.Equal(client.missions, wantLine) {
			t.Errorf("Storage present: log=%+v; missions=%+v", client.quests, client.missions)
		}
	})
}

type questLogCaptureClient struct {
	*recClient
	quests   []QuestEntry
	missions []QuestMission
}

func (c *questLogCaptureClient) SendQuestLog(quests []QuestEntry) { c.quests = quests }
func (c *questLogCaptureClient) SendQuestLine(_ uint16, missions []QuestMission) {
	c.missions = missions
}

type vipLookupStore struct{ *fakeStore }

func (s vipLookupStore) GetGUIDByNameEx(name string) (uint32, string, uint32, bool) {
	guid, canonical, ok := s.GetGUIDByName(name, false)
	return guid, canonical, 1, ok
}

func TestVIPAdditionBoundaries(t *testing.T) {
	s, clients := combatScenario(t, "vipListDefaultLimit = 2\n", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s.store.add("Cid", s.record(3, pos(110, 104, 7)))
	s.store.add("Dan", s.record(4, pos(110, 104, 7)))
	long := strings.Repeat("a", 33)
	s.store.add(long, s.record(5, pos(110, 104, 7)))
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		g.SetPersistence(vipLookupStore{s.store})
		alice.group = nil
		for _, name := range []string{"Alice", "Unknown", long} {
			g.PlayerAddVIP(alice.id, name)
		}
		if len(alice.vipList) != 0 {
			t.Errorf("invalid VIP names admitted: %v", alice.vipList)
		}
		for _, name := range []string{"Bob", "Bob", "Cid"} {
			g.PlayerAddVIP(alice.id, name)
		}
		client := clients["Alice"]
		mark := len(client.events())
		g.PlayerAddVIP(alice.id, "Dan")
		if !slices.Equal(alice.vipList, []uint32{bob.guid, 3}) {
			t.Errorf("VIP list = %v, want Bob and Cid only", alice.vipList)
		}
		wantEvents(t, "VIP limit", only(since(client, mark), "text:"),
			[]string{fmt.Sprintf("text:%#x:You cannot add more buddies.", enums.MSG_STATUS_SMALL)})
	})
}
