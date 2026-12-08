// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"reflect"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/enums"
)

func TestVIPLists(t *testing.T) {
	for _, perPlayer := range []bool{false, true} {
		s, d := env(t, func(c *Config) { c.VIPListPerPlayer = perPlayer })
		world(t, s, d)
		rec := fullRecord()
		rec.VIP = []uint32{102, 101, 999, 101, 100}
		if !s.SavePlayer(&rec, false, false) {
			t.Fatal("save")
		}
		table, col := "account_viplist", "player_id"
		if perPlayer {
			table, col = "player_viplist", "vip_id"
		}
		if got := dbtest.DumpTable(t, d, table, ""); strings.Count(got, "\n") != 1+3 {
			t.Errorf("%s:\n%s", table, got)
		}

		got, _ := s.LoadPlayer("Heroi", false)
		if !reflect.DeepEqual(got.VIP, []uint32{101, 102}) {
			t.Errorf("perPlayer=%v: VIP = %v (column %s)", perPlayer, got.VIP, col)
		}

		other := "player_viplist"
		if perPlayer {
			other = "account_viplist"
		}
		if n := dbtest.Count(t, d, "SELECT COUNT(*) AS `n` FROM `"+other+"`"); n != 0 {
			t.Errorf("%s has %d rows", other, n)
		}

		rec.VIP = nil
		if !s.SavePlayer(&rec, false, false) {
			t.Fatal("save 2")
		}
		if g, _ := s.LoadPlayer("Heroi", false); g.VIP != nil {
			t.Errorf("VIP = %v", g.VIP)
		}
	}

	s, d := env(t)
	world(t, s, d)
	mustExec(t, d, "INSERT INTO `account_viplist` (`account_id`, `world_id`, `player_id`) VALUES (10, 7, 100)")
	rec := fullRecord()
	if !s.SavePlayer(&rec, false, false) {
		t.Fatal("save")
	}
	if n := dbtest.Count(t, d, "SELECT COUNT(*) AS `n` FROM `account_viplist` WHERE `world_id` = 7"); n != 1 {
		t.Errorf("the list for world 7 was deleted")
	}
}

func vipWorld(t *testing.T, d db.DB, premDays int, groupID int) {
	t.Helper()
	dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "Conta10", Password: "pw", PremDays: premDays})
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 100, Name: "Heroi", AccountID: 10, GroupID: groupID})
	for id := uint32(101); id <= 105; id++ {
		dbtest.AddPlayer(t, d, dbtest.Player{ID: id, Name: "Amigo" + string(rune('0'+id-100)), AccountID: 10})
	}
	for id := int64(100); id <= 105; id++ {
		mustExec(t, d, "INSERT INTO `account_viplist` (`account_id`, `world_id`, `player_id`) VALUES (10, 0, ?)", id)
		mustExec(t, d, "INSERT INTO `player_viplist` (`player_id`, `vip_id`) VALUES (100, ?)", id)
	}
}

// The account-wide VIP list can contain the loading character via a sibling.
func TestLoadPlayerVIPExcludesOwnGUID(t *testing.T) {
	for _, tc := range []struct {
		name      string
		perPlayer bool
		limit     int32
	}{
		{name: "per account"},
		{name: "per player", perPlayer: true},
		{name: "configured limits without a group provider", limit: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			forBackends(t, func(t *testing.T, env envFunc) {
				s, d := env(t, func(c *Config) {
					c.VIPListPerPlayer = tc.perPlayer
					if tc.limit != 0 {
						c.VIPDefaultLimit, c.VIPDefaultPremiumLimit = tc.limit, tc.limit
					}
				})
				vipWorld(t, d, 0, 0)
				rec, ok := s.LoadPlayer("Heroi", false)
				if !ok {
					t.Fatal("LoadPlayer failed")
				}
				if want := []uint32{101, 102, 103, 104, 105}; !reflect.DeepEqual(rec.VIP, want) {
					t.Errorf("VIP = %v, want %v", rec.VIP, want)
				}
			})
		})
	}
}

// Model group overrides and the regular and premium fallback limits.
type vipGroups struct {
	fakeGroups
	max    map[int32]uint32
	always map[int32]bool
}

func (g vipGroups) HasFlag(id int32, f enums.PlayerFlags) bool {
	if f == enums.PlayerFlag_IsAlwaysPremium {
		return g.always[id]
	}
	return g.fakeGroups.HasFlag(id, f)
}

func (g vipGroups) MaxVips(id int32, premium bool, vipDefault, vipDefaultPremium int32) (uint32, bool) {
	v, ok := g.max[id]
	switch {
	case !ok:
		return 0, false
	case v > 0:
		return v, true
	case premium:
		return uint32(vipDefaultPremium), true
	}
	return uint32(vipDefault), true
}

// The strict size > limit check admits limit+1 entries.
func TestLoadPlayerVIPLimit(t *testing.T) {
	base := testConfig()
	cases := []struct {
		name     string
		premDays int
		groupID  int
		groups   vipGroups
		free     bool
		want     []uint32
	}{
		{name: "use the group's MaxVips as configured", groupID: 3, groups: vipGroups{max: map[int32]uint32{3: 2}}, want: []uint32{101, 102, 103}},
		{name: "use the default limit without premium", groupID: 1, groups: vipGroups{max: map[int32]uint32{1: 0}}, want: []uint32{101, 102}},
		{name: "premium days use the premium limit", premDays: 65535, groupID: 1, groups: vipGroups{max: map[int32]uint32{1: 0}}, want: []uint32{101, 102, 103, 104}},
		{name: "FREE_PREMIUM uses the premium limit", free: true, groupID: 1, groups: vipGroups{max: map[int32]uint32{1: 0}}, want: []uint32{101, 102, 103, 104}},
		{name: "IsAlwaysPremium uses the premium limit", groupID: 1, groups: vipGroups{max: map[int32]uint32{1: 0}, always: map[int32]bool{1: true}}, want: []uint32{101, 102, 103, 104}},
		{name: "missing group uses the default limit even with premium", premDays: 65535, groupID: 9, groups: vipGroups{max: map[int32]uint32{1: 0}}, want: []uint32{101, 102}},
	}
	for _, perPlayer := range []bool{false, true} {
		for _, c := range cases {
			name := c.name + "/per account"
			if perPlayer {
				name = c.name + "/per player"
			}
			t.Run(name, func(t *testing.T) {
				forBackends(t, func(t *testing.T, env envFunc) {
					c.groups.fakeGroups = base.Groups.(fakeGroups)
					s, d := env(t, func(cfg *Config) {
						cfg.VIPListPerPlayer, cfg.FreePremium = perPlayer, c.free
						cfg.VIPDefaultLimit, cfg.VIPDefaultPremiumLimit = 1, 3
						cfg.Groups = c.groups
					})
					vipWorld(t, d, c.premDays, c.groupID)
					rec, ok := s.LoadPlayer("Heroi", false)
					if !ok {
						t.Fatal("LoadPlayer failed")
					}
					if !reflect.DeepEqual(rec.VIP, c.want) {
						t.Errorf("VIP = %v, want %v", rec.VIP, c.want)
					}
				})
			})
		}
	}
}

// The original tests self, then capacity, then duplicates.
func TestVIPFilterAddVIP(t *testing.T) {
	f := newVIPFilter(7, 2, true)
	got := []bool{}
	for _, g := range []uint32{7, 5, 5, 9, 3, 8, 4} {
		got = append(got, f.add(g))
	}

	if want := []bool{false, true, false, true, true, false, false}; !reflect.DeepEqual(got, want) {
		t.Errorf("add = %v, want %v", got, want)
	}
	if want := []uint32{5, 9, 3}; !reflect.DeepEqual(f.list, want) {
		t.Errorf("list = %v, want %v in insertion order", f.list, want)
	}

	g := newVIPFilter(1, 0, false)
	for _, v := range []uint32{1, 2, 2, 3} {
		g.add(v)
	}
	if want := []uint32{2, 3}; !reflect.DeepEqual(g.list, want) {
		t.Errorf("result with no limit = %v, want %v", g.list, want)
	}

	h := newVIPFilter(1, 0, true)
	for _, v := range []uint32{2, 3} {
		h.add(v)
	}
	if want := []uint32{2}; !reflect.DeepEqual(h.list, want) {
		t.Errorf("zero limit: %v, want %v", h.list, want)
	}
}
