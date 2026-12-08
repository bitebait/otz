// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/world"
)

// A positive group limit overrides the account-based VIP limit. An unknown group falls back to the account limit.
// The stock group data leaves the limit unset for group 1 and sets it to 200 for group 3.
func TestGroupFlags_MaxVipsByGroupAndPremium(t *testing.T) {
	groups, _, err := datapack.LoadGroups(filepath.Join(refRoot(t), "data", "XML", "groups.xml"))
	if err != nil {
		t.Fatal(err)
	}
	var flags groupFlags
	flags.g.Store(groups)
	var lim persist.GroupVIPLimits = &flags
	for _, c := range []struct {
		id      int32
		premium bool
		want    uint32
		known   bool
	}{
		{1, false, 20, true}, // no maxVips: vipListDefaultLimit
		{1, true, 100, true}, // no maxVips, premium: vipListDefaultPremiumLimit
		{3, false, 200, true},
		{3, true, 200, true}, // maxVips applies with or without premium
		{6, false, 500, true},
		{99, false, 20, true}, // Groups::getGroup(99) == &defGroup (maxVips 0)
		{99, true, 100, true},
		{-1, true, 100, true}, // int32 to uint32 as in getGroup(getDataInt): 4294967295 also uses defGroup
	} {
		got, known := lim.MaxVips(c.id, c.premium, 20, 100)
		if got != c.want || known != c.known {
			t.Errorf("MaxVips(%d, premium=%t) = %d, %t; want %d, %t", c.id, c.premium, got, known, c.want, c.known)
		}
	}
	if got, known := (&groupFlags{}).MaxVips(1, false, 20, 100); got != 0 || known { // no group table
		t.Errorf("without groups: %d, %t", got, known)
	}
}

// seedVIPWorld gives each account 25 VIPs from a helper account: Alice (10, regular, group 1),
// Bia (30, premium, group 1), Cris (40, regular, group 3, maxVips 200), Dan (50, premium)
// and Eva (60, regular). Dan and Eva use absent group 99 and fall back to defGroup.
func seedVIPWorld(t *testing.T, d *sql.DB) {
	t.Helper()
	exec := func(q string, a ...any) {
		t.Helper()
		if _, err := d.Exec(q, a...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	// Store the premium checkpoint as Unix seconds so login computes elapsed days from the correct time unit.
	// Storing a day number would make login consume thousands of premium days.
	lastDay := time.Now().Unix()
	const player = `INSERT INTO players (id, name, world_id, group_id, account_id, level, vocation, health, healthmax, experience,
		looktype, town_id, posx, posy, posz, conditions, cap, sex, rank_id, mana, manamax, maglevel)
		VALUES (?, ?, 0, ?, ?, 20, 4, 300, 400, 5000, 128, 1, 0, 0, 0, X'', 500, 1, 0, 50, 60, 2)`
	for _, a := range []struct {
		id   int
		name string
		prem int
	}{{10, "free10", 0}, {30, "prem30", 30}, {40, "free40", 0}, {50, "prem50", 30}, {60, "free60", 0}, {99, "apoio", 0}} {
		exec(`INSERT INTO accounts (id, name, password, premdays, lastday, group_id) VALUES (?, ?, 'pw', ?, ?, 1)`, a.id, a.name, a.prem, lastDay)
	}
	exec(player, 11, "Alice", 1, 10)
	exec(player, 31, "Bia", 1, 30)
	exec(player, 41, "Cris", 3, 40)
	exec(player, 51, "Dan", 99, 50)
	exec(player, 61, "Eva", 99, 60)
	for i := 0; i < 25; i++ {
		id := 1001 + i
		exec(player, id, fmt.Sprintf("Amigo%02d", i), 1, 99)
		for _, acc := range []int{10, 30, 40, 50, 60} {
			exec(`INSERT INTO account_viplist (account_id, world_id, player_id) VALUES (?, 0, ?)`, acc, id)
		}
	}
}

// Disable free premium to distinguish regular and premium limits in the saved VIP lists.
// The regular VIP limit permits a final entry when the list is exactly at the limit, so loading and saving retain 21 entries at a limit of 20.
// Premium accounts and the group limit of 200 retain all 25 entries.
// The fallback group uses the account limit. Enabling free premium would give everyone the premium limit.
func TestBootLimitsVIPEntriesOnLoadAndSave(t *testing.T) {
	env := newReservedEnv(t, "freePremium = false\n")
	d, err := sql.Open("sqlite", env.dbFile)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	seedVIPWorld(t, d)

	s, err := Boot(env.opts)
	if err != nil {
		t.Fatalf("Boot: %v\n%s", err, env.out.String())
	}
	done := make(chan error, 1)
	go func() { done <- s.Run() }()
	defer func() {
		s.Shutdown()
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			t.Error("Run did not return")
		}
	}()
	env.out.waitFor(t, 0, "server Online!", 30*time.Second)
	do := func(f func()) {
		t.Helper()
		ch := make(chan struct{})
		if !s.Queue.Post(func() { defer close(ch); f() }) {
			t.Fatal("queue rejected")
		}
		select {
		case <-ch:
		case <-time.After(20 * time.Second):
			t.Fatal("task not finished")
		}
	}
	for _, c := range []struct {
		name    string
		account uint32
		inList  int // entries in the logged-in player's list
		saved   int // account_viplist rows after logout
	}{
		{"Alice", 10, 21, 21}, // group 1, regular: 20 + 1
		{"Bia", 30, 25, 25},   // group 1, premium: limit 100
		{"Cris", 40, 25, 25},  // group 3: maxVips 200 even without premium
		{"Dan", 50, 25, 25},   // group 99 (defGroup), premium: limit 100
		{"Eva", 60, 21, 21},   // group 99 (defGroup), regular: 20 + 1
	} {
		t.Run(c.name, func(t *testing.T) {
			cl := &evClient{admission: make(chan struct{})}
			do(func() {
				s.Game.Login(world.LoginRequest{Name: c.name, AccountID: c.account, OS: enums.CLIENTOS_WINDOWS, Version: 860, IP: 0x0100007F}, cl)
			})
			cl.waitAdmission(t)
			var id uint32
			var list []uint32
			do(func() {
				p := s.Game.PlayerByName(c.name)
				if p == nil {
					return
				}
				id, list = p.ID(), p.VIPList()
			})
			if id == 0 {
				t.Fatalf("login %s failed: %v", c.name, cl.events())
			}
			if len(list) != c.inList {
				t.Errorf("loaded VIP list: %d entries, want %d", len(list), c.inList)
			}
			do(func() { s.Game.PlayerLogout(id) })
			removedSessionWritesSettled(t, s)
			if !cl.has("disconnect") {
				t.Fatalf("logout did not complete: %v", cl.events())
			}
			var n int
			if err := d.QueryRow(`SELECT COUNT(*) FROM account_viplist WHERE account_id = ? AND world_id = 0`, c.account).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n != c.saved {
				t.Errorf("account_viplist after save: %d lines, want %d", n, c.saved)
			}
		})
	}
}
