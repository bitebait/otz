// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"database/sql"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

// Consume queued rolls by range and distribution, falling back to the lower bound.
type scriptedCombatRolls struct {
	mu    sync.Mutex
	armed bool
	want  map[combatRollKey][]int32
	calls []combatRollKey
}

func (d *scriptedCombatRolls) roll(lo, hi int32, dist tools.Distribution) int32 {
	d.mu.Lock()
	defer d.mu.Unlock()
	k := combatRollKey{lo, hi, dist}
	if !d.armed {
		return lo
	}
	d.calls = append(d.calls, k)
	if q := d.want[k]; len(q) > 0 {
		d.want[k] = q[1:]
		return q[0]
	}
	return lo
}

func (d *scriptedCombatRolls) seen() []combatRollKey {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]combatRollKey(nil), d.calls...)
}

// Set up a sword-equipped attacker, a low-health victim, and an observer outside the protection zone.
// extra adds V's items; seed applies pre-login DB changes.
func startObservedDuel(t *testing.T, config string, vItems [][3]int, seed func(t *testing.T, d *sql.DB), want map[combatRollKey][]int32) (*observedGameFixture, *scriptedCombatRolls) {
	t.Helper()
	w := startObservedGame(t, observedGameConfig{
		config: config,
		place: func(s *Server) []gameTestCharacter {
			clean := unoccupiedCombatTile(s)
			x, y, z, ok := findCombatFixtureTile(s, func(x, y, z int32) bool { return clean(x, y, z) && clean(x+1, y, z) && clean(x, y+1, z) })
			if !ok {
				return nil
			}
			return []gameTestCharacter{
				{voc: 4, level: 20, mana: 50, pos: gameTestPosition(x, y, z), items: [][3]int{{int(world.SLOT_RIGHT), 2376, 1}}},
				{id: 21, name: "Bob", voc: 4, level: 20, mana: 90, hp: 10, pos: gameTestPosition(x+1, y, z), items: vItems},
				{id: 22, name: "Carol", voc: 4, level: 20, mana: 50, pos: gameTestPosition(x, y+1, z)},
			}
		},
		seed: func(t *testing.T, d *sql.DB) {
			execFixtureSQL(t, d,
				`UPDATE players SET healthmax=330, manamax=95, cap=600, experience=98800, maglevel=2, manaspent=0, sex=1, town_id=1 WHERE id=21`,
				`UPDATE player_skills SET count=25 WHERE player_id=21 AND skillid=2`)
			if seed != nil {
				seed(t, d)
			}
		},
	})
	dice := &scriptedCombatRolls{want: want}
	w.onQueue(func(g *world.Game) { g.CombatRandom = dice.roll })
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("rolls: %v", dice.seen())
		}
	})
	return w, dice
}

// Switch the attacker to unsafe mode and wait for the victim's death packet.
func (w *observedGameFixture) strikeDuelOpponent(dice *scriptedCombatRolls) time.Time {
	t := w.t
	t.Helper()
	k, v := w.clients["Alice"], w.clients["Bob"]
	if err := k.Raw(0xA0, 1, 0, 0); err != nil {
		t.Fatal(err)
	}
	w.settle()
	dice.mu.Lock()
	dice.armed = true
	dice.mu.Unlock()
	id := v.V.Self
	var sent time.Time
	w.sendAndObserveGameAction(v, func() error {
		sent = time.Now()
		return k.Raw(0xA1, byte(id), byte(id>>8), byte(id>>16), byte(id>>24), 0, 0, 0, 0, 0, 0, 0, 0)
	}, matchesGameOpcode(0x28))
	return sent
}

// Verify the saved death record and stat losses before relogin, then check that the client sees the restored state.
func TestDuelDeathSequence860(t *testing.T) {
	w, dice := startObservedDuel(t, "", nil, nil, map[combatRollKey][]int32{
		{1, 100, tools.DistroUniform}: {100}, {0, 22, tools.DistroNormal}: {20}, {0, 100, tools.DistroUniform}: {100},
	})
	k, v, o := w.clients["Alice"], w.clients["Bob"], w.clients["Carol"]
	startK, startV, startO := len(k.Hist), len(v.Hist), len(o.Hist)
	vPos, vID, kID := v.V.Pos, v.V.Self, k.V.Self
	w.strikeDuelOpponent(dice)
	hk, hv, ho := k.Hist[startK:], v.Hist[startV:], o.Hist[startO:]
	want := []combatRollKey{{1, 100, tools.DistroUniform}, {0, 22, tools.DistroNormal}, {0, 100, tools.DistroUniform}}
	if got := dice.seen(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("rolls %v, want %v (without loot: empty inventory)", got, want)
	}
	requireGameEventSequence(t, "V hit", hv, func(e testclient.Event) bool { return e.Op == 0x86 && e.ID == kID },
		matchesGameText(enums.MSG_EVENT_DEFAULT, "You lose 10 hitpoints due to an attack by Alice."))
	hit := requireGameEventSequence(t, "K hit", hk, matchesGameText(enums.MSG_STATUS_DEFAULT, "You deal 10 damage to Bob."))
	// K's 0xA1: sword 3 of 50 tries = 6% (1 * rateSkill 3.0).
	requireGameEventSequence(t, "K skill", hk[hit[0]:], func(e testclient.Event) bool { return e.Op == 0xA1 && e.Skills[2][0] == 10 && e.Skills[2][1] == 6 })
	requireGameEventSequence(t, "K frag", hk, matchesGameText(enums.MSG_STATUS_WARNING, "Warning! The murder of Bob was not justified."), matchesGameOpcode(0xA3))
	splash, pool, corpse := gameTestItemSprite(w.gameSessionFixture, 2019), gameTestItemSprite(w.gameSessionFixture, 2016), gameTestItemSprite(w.gameSessionFixture, 3058)
	for name, h := range map[string][]testclient.Event{"O": ho, "K": hk} {
		requireGameEventSequence(t, name+" corpse", h,
			func(e testclient.Event) bool {
				return e.Op == 0x6A && e.Pos == vPos && e.Thing != nil && e.Thing.Item != nil && e.Thing.Item.ClientID == splash
			},
			func(e testclient.Event) bool { return e.Op == 0x6C && e.Pos == vPos }, matchesTileItemEvent(0x6A, vPos, 1, pool), matchesTileItemEvent(0x6A, vPos, 3, corpse),
			func(e testclient.Event) bool { return e.Op == 0x90 && e.ID == vID && e.Value == 0 },
			matchesTileItemEvent(0x6C, vPos, 2, 0))
		rejectMatchingGameEvents(t, name+" without 0x28", h, matchesGameOpcode(0x28))
	}
	// K stays WHITE after the first frag.
	rejectMatchingGameEvents(t, "K continues WHITE", ho, func(e testclient.Event) bool {
		return e.Op == 0x90 && e.ID == kID && e.Value != uint32(enums.SKULL_WHITE)
	})
	requireGameEventSequence(t, "V death", hv, func(e testclient.Event) bool { return e.Op == 0x90 && e.ID == vID && e.Value == 0 }, matchesPlayerIcons(0),
		matchesGameText(enums.MSG_EVENT_ADVANCE, "You were downgraded from Level 20 to Level 19."), matchesPlayerIcons(0),
		func(e testclient.Event) bool {
			return e.Op == 0xA0 && e.Stats.Health == 0 && e.Stats.MaxHealth == 315 && e.Stats.Mana == 90 && e.Stats.MaxMana == 90 &&
				e.Stats.Capacity == 57500 && e.Stats.Level == 19 && e.Stats.Experience == 88920 && e.Stats.MagicLevel == 1 &&
				e.Stats.MagicPercent == 85
		},
		func(e testclient.Event) bool { return e.Op == 0xA1 && e.Skills[2][0] == 10 && e.Skills[2][1] == 50 },
		matchesTileItemEvent(0x6C, vPos, 2, 0), matchesGameOpcode(0x28))
	// Corpse description seen by O.
	w.advance(1000)
	stack, ok := o.V.FindItem(vPos, corpse)
	if !ok {
		t.Fatal("The one who doesn't see the body 3058")
	}
	h := w.sendAndObserveGameAction(o, func() error { return o.Look(vPos, corpse, stack) }, matchesGameOpcode(0xB4))
	if i := firstMatchingGameEvent(h["Carol"], func(e testclient.Event) bool {
		return e.Op == 0xB4 && strings.Contains(e.Text, "You recognize Bob. He was killed by Alice.")
	}); i < 0 {
		t.Fatalf("body description\n%s", formatGameEventHistory(h["Carol"]))
	}

	// The old session sends 0x65, 0x1E and 0x14 after 0x28, then receives EOF without another packet.
	after := len(v.Hist)
	for _, op := range []byte{0x65, 0x1E, 0x14} {
		if err := v.Raw(op); err != nil {
			t.Fatal(err)
		}
	}
	if err := v.ExpectClosed(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	if n := len(v.Hist) - after; n != 0 {
		t.Fatalf("%d packets after 0x28\n%s", n, formatGameEventHistory(v.Hist[after:]))
	}
	delete(w.clients, "Bob")

	// DB: one level 20 death, one final/unjustified/war 0 killer row with player_killers = K, no environment_killers.
	var deaths, level, killers, final, unjust, war, pk, env int
	q := func(dst *int, sqlText string) {
		t.Helper()
		if err := w.db.QueryRow(sqlText).Scan(dst); err != nil {
			t.Fatalf("%s: %v", sqlText, err)
		}
	}
	q(&deaths, `SELECT COUNT(*) FROM player_deaths WHERE player_id=21`)
	q(&level, `SELECT level FROM player_deaths WHERE player_id=21`)
	q(&killers, `SELECT COUNT(*) FROM killers`)
	q(&final, `SELECT final_hit FROM killers`)
	q(&unjust, `SELECT unjustified FROM killers`)
	q(&war, `SELECT war FROM killers`)
	q(&pk, `SELECT player_id FROM player_killers`)
	q(&env, `SELECT COUNT(*) FROM environment_killers`)
	if deaths != 1 || level != 20 || killers != 1 || final != 1 || unjust != 1 || war != 0 || pk != 11 || env != 0 {
		t.Fatalf("historical: deaths %d level %d killers %d final %d unjustified %d war %d player_killers %d environment %d",
			deaths, level, killers, final, unjust, war, pk, env)
	}
	var hp, mana, lvl, ml, spent, exp, sword, tries int
	if err := w.db.QueryRow(`SELECT health, mana, level, maglevel, manaspent, experience FROM players WHERE id=21`).Scan(&hp, &mana, &lvl, &ml, &spent, &exp); err != nil {
		t.Fatal(err)
	}
	if err := w.db.QueryRow(`SELECT value, count FROM player_skills WHERE player_id=21 AND skillid=2`).Scan(&sword, &tries); err != nil {
		t.Fatal(err)
	}
	if hp != 315 || mana != 90 || lvl != 19 || ml != 1 || spent != 4088 || exp != 88920 || sword != 10 || tries != 22 {
		t.Fatalf("Recorded V: HP %d mana %d level %d ML %d/%d exp %d sword %d/%d", hp, mana, lvl, ml, spent, exp, sword, tries)
	}

	// Relogin at Trekolt temple: bag 1987 in slot 3, cap 56700, sword 10/22 (44%).
	var lastLogin int64
	if err := w.db.QueryRow(`SELECT lastlogin FROM players WHERE id=21`).Scan(&lastLogin); err != nil || lastLogin <= 0 {
		t.Fatalf("last logged in: %d, error: %v", lastLogin, err)
	}
	delete(w.players, "Bob")
	v = w.login("Bob")
	if v.V.Pos != testTemplePosition {
		t.Fatalf("V reopened in %v, want %v", v.V.Pos, testTemplePosition)
	}
	w.settle()
	if it := v.V.Inventory[3]; it == nil || it.ClientID != gameTestItemSprite(w.gameSessionFixture, 1987) {
		t.Fatalf("slot 3 %+v, want purse 1987", it)
	}
	st := v.V.Stats
	if st.Capacity != 56700 || st.Health != 315 || st.Mana != 90 || st.Level != 19 || st.Experience != 88920 {
		t.Fatalf("stats after relogin: %+v", st)
	}
	if sk := v.V.Skills[2]; sk[0] != 10 || sk[1] != 44 {
		t.Fatalf("Sword %v, want 10/44%%", sk)
	}
	welcome, _ := w.s.ConfigHolder.Load().Raw("loginMessage").(string)
	if welcome == "" {
		t.Fatal("login message is empty")
	}
	requireGameEventSequence(t, "login.lua", v.Hist, matchesGameText(enums.MSG_STATUS_DEFAULT, welcome),
		matchesGameText(enums.MSG_STATUS_DEFAULT, "Your last visit was on "+time.Unix(lastLogin, 0).Format("Mon Jan 02 15:04:05 2006")+"."),
		matchesCombatImpactAt(testTemplePosition, 10))
}

// the right hand. With no blessing, limits are 100 (container) and 10 (floor((5+100)*100/1000)).
// The first U(1,100) is K's critical roll.
func TestDeathDropsExpectedInventory860(t *testing.T) {
	for _, c := range []struct {
		name        string
		bag, sword  int32
		dropped     int
		keepSlot    int
		bagAtRelog  int
		swordAtSlot bool
	}{
		{"[100,9]", 100, 9, int(world.SLOT_RIGHT), int(world.SLOT_BACKPACK), 1988, false},
		{"[99,10]", 99, 10, int(world.SLOT_BACKPACK), int(world.SLOT_RIGHT), 1987, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			// V with a sword may still block (Creature::blockHit, defense U(2,5)); availability
			// depends on V's think. Give V 5 HP to isolate dropLoot: even max defense leaves
			// 20-5=15, or 7 in PvP, so omit the defense roll from comparison.
			w, dice := startObservedDuel(t, "", [][3]int{{int(world.SLOT_BACKPACK), 1988, 1}, {int(world.SLOT_RIGHT), 2376, 1}},
				func(t *testing.T, d *sql.DB) { execFixtureSQL(t, d, `UPDATE players SET health=5 WHERE id=21`) },
				map[combatRollKey][]int32{
					{1, 100, tools.DistroUniform}: {100, c.bag, c.sword}, {0, 22, tools.DistroNormal}: {20}, {0, 100, tools.DistroUniform}: {100},
				})
			v := w.clients["Bob"]
			start := len(v.Hist)
			w.strikeDuelOpponent(dice)
			hv := v.Hist[start:]
			want := []combatRollKey{{1, 100, tools.DistroUniform}, {0, 22, tools.DistroNormal}, {0, 100, tools.DistroUniform},
				{1, 100, tools.DistroUniform}, {1, 100, tools.DistroUniform}}
			var got []combatRollKey
			for _, r := range dice.seen() {
				if r != (combatRollKey{2, 5, tools.DistroUniform}) {
					got = append(got, r)
				}
			}
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Fatalf("rolls %v, want %v", got, want)
			}
			// The client receives two updates clearing the dropped slot, with a stats update between them.
			requireGameEventSequence(t, "drop", hv, matchesInventorySlotItem(c.dropped, 0, 0), matchesGameOpcode(0xA0), matchesInventorySlotItem(c.dropped, 0, 0), matchesGameOpcode(0x28))
			rejectMatchingGameEvents(t, "fica", hv, matchesInventorySlotItem(c.keepSlot, 0, 0))
			if err := v.Raw(0x14); err != nil {
				t.Fatal(err)
			}
			if err := v.ExpectClosed(5 * time.Second); err != nil {
				t.Fatal(err)
			}
			delete(w.clients, "Bob")
			delete(w.players, "Bob")
			v = w.login("Bob")
			w.settle()
			if it := v.V.Inventory[3]; it == nil || it.ClientID != gameTestItemSprite(w.gameSessionFixture, int32(c.bagAtRelog)) {
				t.Fatalf("slot 3 on relogin %+v, want %d", it, c.bagAtRelog)
			}
			if it := v.V.Inventory[int(world.SLOT_RIGHT)]; (it != nil) != c.swordAtSlot {
				t.Fatalf("sword in hand in the relogin: %v, want %v", it != nil, c.swordAtSlot)
			}
		})
	}
}

// Consume the equipped amulet on death while preserving the victim's skills and experience.
func TestDeathLossProtectionPreservesEquipment860(t *testing.T) {
	w, dice := startObservedDuel(t, "", [][3]int{{int(world.SLOT_NECKLACE), 2173, 1}}, func(t *testing.T, d *sql.DB) {
		execFixtureSQL(t, d, `UPDATE players SET blessings=1 WHERE id=21`)
	}, map[combatRollKey][]int32{
		{1, 100, tools.DistroUniform}: {100}, {0, 22, tools.DistroNormal}: {20}, {0, 100, tools.DistroUniform}: {100},
	})
	// Death reads preventLoss after login. The persisted amulet has one charge.
	w.onQueue(func(g *world.Game) { w.s.Items.Get(2173).Abilities.PreventLoss = true })
	t.Cleanup(func() { w.s.Items.Get(2173).Abilities.PreventLoss = false })
	v := w.clients["Bob"]
	vPos := v.V.Pos
	start := len(v.Hist)
	w.strikeDuelOpponent(dice)
	hv := v.Hist[start:]
	want := []combatRollKey{{1, 100, tools.DistroUniform}, {0, 22, tools.DistroNormal}, {0, 100, tools.DistroUniform}}
	if got := dice.seen(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("rolls %v, want %v (loot PREVENT: zero rolls)", got, want)
	}
	requireGameEventSequence(t, "amuleto", hv, matchesInventorySlotItem(int(world.SLOT_NECKLACE), 0, 0), matchesGameOpcode(0x28))
	removed := 0
	for _, e := range hv {
		if matchesInventorySlotItem(int(world.SLOT_NECKLACE), 0, 0)(e) {
			removed++
		}
	}
	if removed != 1 {
		t.Fatalf("Amule removed %d times\n%s", removed, formatGameEventHistory(hv))
	}
	corpseContents := -1
	w.onQueue(func(g *world.Game) {
		for _, it := range g.Map.TileAt(vPos).Items() {
			if it.ID == 3058 {
				corpseContents = len(it.Contents())
				break
			}
		}
	})
	if corpseContents != 0 {
		t.Fatalf("corpse 3058: %d items, want 0 (-1 indicates missing corpse)", corpseContents)
	}
	rejectMatchingGameEvents(t, "no downgrade", hv, func(e testclient.Event) bool { return e.Op == 0xB4 && strings.Contains(e.Text, "downgraded") })
	rejectMatchingGameEvents(t, "with no final trio", hv, matchesGameOpcode(0xA1))
	if err := v.Raw(0x14); err != nil {
		t.Fatal(err)
	}
	if err := v.ExpectClosed(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	delete(w.clients, "Bob")
	var hp, mana, lvl, ml, spent, exp, sword, tries, bless, deaths, items int
	if err := w.db.QueryRow(`SELECT health, mana, level, maglevel, manaspent, experience, blessings FROM players WHERE id=21`).Scan(&hp, &mana, &lvl, &ml, &spent, &exp, &bless); err != nil {
		t.Fatal(err)
	}
	if err := w.db.QueryRow(`SELECT value, count FROM player_skills WHERE player_id=21 AND skillid=2`).Scan(&sword, &tries); err != nil {
		t.Fatal(err)
	}
	if err := w.db.QueryRow(`SELECT COUNT(*) FROM player_deaths WHERE player_id=21`).Scan(&deaths); err != nil {
		t.Fatal(err)
	}
	if err := w.db.QueryRow(`SELECT COUNT(*) FROM player_items WHERE player_id=21 AND pid IN (2, 3)`).Scan(&items); err != nil {
		t.Fatal(err)
	}
	if hp != 330 || mana != 95 || lvl != 20 || ml != 2 || spent != 0 || exp != 98800 || sword != 10 || tries != 25 || bless != 1 || deaths != 1 || items != 0 {
		t.Fatalf("Recorded V: HP %d mana %d level %d ML %d/%d exp %d word %d/%d blessings %d deaths %d items in slots 2/3 %d",
			hp, mana, lvl, ml, spent, exp, sword, tries, bless, deaths, items)
	}
	delete(w.players, "Bob")
	v = w.login("Bob")
	w.settle()
	if v.V.Pos != testTemplePosition || v.V.Stats.Capacity != 60000 || v.V.Inventory[2] != nil || v.V.Inventory[3] != nil {
		t.Fatalf("relogin at %v, cap %d, slots 2/3 %+v %+v", v.V.Pos, v.V.Stats.Capacity, v.V.Inventory[2], v.V.Inventory[3])
	}
	if sk := v.V.Skills[2]; sk[0] != 10 || sk[1] != 50 || v.V.Stats.Level != 20 || v.V.Stats.Experience != 98800 {
		t.Fatalf("relogin: word %v, level %d, exp %d", sk, v.V.Stats.Level, v.V.Stats.Experience)
	}
}
