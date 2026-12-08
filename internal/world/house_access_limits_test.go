// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/persist"
)

type houseListLookupProbe struct {
	players, guilds         map[string]uint32
	ranks                   map[string]uint32
	playerCalls, guildCalls []string
}

func (q *houseListLookupProbe) GetGUIDByName(name string, _ bool) (uint32, string, bool) {
	q.playerCalls = append(q.playerCalls, name)
	id, ok := q.players[name]
	return id, name, ok
}

func (q *houseListLookupProbe) GetGuildIDByName(name string) (uint32, bool) {
	q.guildCalls = append(q.guildCalls, name)
	id, ok := q.guilds[name]
	return id, ok
}

func (q *houseListLookupProbe) GetRankIDByName(_ uint32, name string) uint32 {
	return q.ranks[name]
}

func numberedHouseList(format string, n int) string {
	var raw strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&raw, format, i)
		raw.WriteByte('\n')
	}
	return raw.String()
}

func TestHouseListClockStepBack(t *testing.T) {
	s, clients, _, house, _ := newHouseScenario(t, "")
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		now := clockAt(g, 3_600_000)
		house.setOwner(alice.guid)
		update := func(text string) {
			g.openHouseList(alice, house, GuestList)
			_, window, _ := alice.getEditHouse()
			g.PlayerUpdateHouseWindow(alice.id, 0, window, text)
		}
		client := clients["Alice"]
		update("Bob")
		if house.guestList.raw != "Bob" || house.nextListUpdate != *now+2000 {
			t.Fatalf("first edit raw=%q deadline=%d now=%d", house.guestList.raw, house.nextListUpdate, *now)
		}
		*now += 500
		mark := len(client.events())
		update("kept")
		if house.guestList.raw != "Bob" {
			t.Fatalf("in-window edit applied %q", house.guestList.raw)
		}
		wantEvents(t, "still inside the window", only(since(client, mark), "cancel:"), []string{"cancel:You are exhausted."})
		*now -= 3600 * 1000
		update("Carl")
		if house.guestList.raw != "Carl" || house.nextListUpdate != *now+2000 {
			t.Fatalf("step-back raw=%q deadline=%d now=%d", house.guestList.raw, house.nextListUpdate, *now)
		}
		mark = len(client.events())
		update("Dana")
		if house.guestList.raw != "Carl" {
			t.Fatalf("restarted cooldown applied %q", house.guestList.raw)
		}
		wantEvents(t, "cooldown restarts at the new clock", only(since(client, mark), "cancel:"), []string{"cancel:You are exhausted."})
	})
}

type houseListBootStore struct{ *houseStore }

func (s *houseListBootStore) ReadHouseState(uint32) ([]persist.HouseState, error) {
	return s.houseRows, nil
}

func (s *houseListBootStore) ReadAllHouseLists(uint32) (map[uint32][]persist.HouseAccessList, error) {
	return s.houseLists, nil
}
