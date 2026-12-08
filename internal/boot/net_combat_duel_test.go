// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"database/sql"
	"encoding/binary"
	"fmt"
	"net"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

// The stock Fire Wave damages two players in its area and leaves a third player outside the area unharmed.
// Use fixed combat rolls to check sword damage, arrow consumption, and wand mana.

const combatTestConfig = "loginProtectionPeriod = 0\ncriticalHitChance = 0\nsquareColor = 0\n"

type combatRollKey struct {
	lo, hi int32
	dist   tools.Distribution
}

// Return the fixed roll for the given range and distribution, or the lower bound if no roll was configured.
// while armed; the queue writes and the test reads under the mutex.
type fixedCombatRolls struct {
	mu    sync.Mutex
	armed bool
	want  map[combatRollKey]int32
	calls []combatRollKey
}

func (d *fixedCombatRolls) roll(lo, hi int32, dist tools.Distribution) int32 {
	d.mu.Lock()
	defer d.mu.Unlock()
	k := combatRollKey{lo, hi, dist}
	if d.armed {
		d.calls = append(d.calls, k)
	}
	if v, ok := d.want[k]; ok {
		return v
	}
	return lo
}

func (d *fixedCombatRolls) arm() {
	d.mu.Lock()
	d.armed, d.calls = true, nil
	d.mu.Unlock()
}

func (d *fixedCombatRolls) seen() []combatRollKey {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]combatRollKey(nil), d.calls...)
}

type gameTestCharacter struct {
	id                         int
	name                       string
	voc, level, mana, maglevel int
	hp                         int // 0 means full HP (400).
	pos                        position.Position
	items                      [][3]int // slot, itemtype, count
}

// Give each player a separate account and only the requested equipment, with first-login equipment skipped.
type gameSessionFixture struct {
	s       *Server
	db      *sql.DB
	port    int
	clients map[string]*testclient.Game
	dice    *fixedCombatRolls
	stop    func() // Idempotent shutdown saves online players and waits for Run.
}

// Stop the server to persist online players before checking saved mana spent and skill tries.
func (w *gameSessionFixture) readSavedSkillProgress(t *testing.T, skill enums.Skills) (manaSpent, tries int64) {
	t.Helper()
	w.stop()
	if err := w.db.QueryRow(`SELECT manaspent FROM players WHERE id=11`).Scan(&manaSpent); err != nil {
		t.Fatal(err)
	}
	if err := w.db.QueryRow(`SELECT count FROM player_skills WHERE player_id=11 AND skillid=?`, int(skill)).Scan(&tries); err != nil {
		t.Fatal(err)
	}
	return manaSpent, tries
}

func startGameSessionFixture(t *testing.T, want map[combatRollKey]int32, place func(s *Server) []gameTestCharacter) *gameSessionFixture {
	t.Helper()
	env := newGameplayEnv(t, combatTestConfig)
	d, err := sql.Open("sqlite", env.dbFile)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	seedAlice(t, d)

	s, done := startRun(t, env)
	stop := stopTestRun(t, s, done)

	var players []gameTestCharacter
	got := make(chan bool, 1)
	if !s.Queue.Post(func() { players = place(s); got <- players != nil }) || !<-got {
		t.Fatal("no free tiles for the scenery near the temple")
	}
	exec := func(q string, a ...any) {
		t.Helper()
		if _, err := d.Exec(q, a...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	today := time.Now().Unix() / 86400
	for i, p := range players {
		if p.hp == 0 {
			p.hp = 400
		}
		if i == 0 {
			p.id, p.name = 11, "Alice"
			exec(`UPDATE players SET vocation=?, level=?, health=?, healthmax=400, mana=?, manamax=?, maglevel=?, posx=?, posy=?, posz=? WHERE id=11`,
				p.voc, p.level, p.hp, p.mana, p.mana, p.maglevel, p.pos.X, p.pos.Y, p.pos.Z)
		} else {
			acc := 20 + i
			exec(`INSERT INTO accounts (id, name, password, premdays, lastday, group_id) VALUES (?, ?, 'pw', 30, ?, 1)`, acc, fmt.Sprintf("tester%d", acc), today)
			exec(`INSERT INTO players (id, name, world_id, group_id, account_id, level, vocation, health, healthmax, experience,
				looktype, town_id, posx, posy, posz, conditions, cap, sex, rank_id, mana, manamax, maglevel)
				VALUES (?, ?, 0, 1, ?, ?, ?, ?, 400, 5000, 128, 1, ?, ?, ?, X'', 500, 1, 0, ?, ?, ?)`,
				p.id, p.name, acc, p.level, p.voc, p.hp, p.pos.X, p.pos.Y, p.pos.Z, p.mana, p.mana, p.maglevel)
		}
		exec(`INSERT INTO player_storage (player_id, key, value) VALUES (?, 30001, '1')`, p.id)
		for j, it := range p.items {
			exec(`INSERT INTO player_items (player_id, sid, pid, itemtype, count, attributes) VALUES (?, ?, ?, ?, ?, X'')`,
				p.id, 101+j, it[0], it[1], it[2])
		}
		players[i] = p
	}

	w := &gameSessionFixture{s: s, db: d, port: env.ports[1], clients: map[string]*testclient.Game{}, dice: &fixedCombatRolls{want: want}, stop: stop}
	hooked := make(chan struct{})
	s.Queue.Post(func() { s.Game.CombatRandom = w.dice.roll; close(hooked) })
	<-hooked

	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(w.port))
	for i, p := range players {
		account := "tester"
		if i > 0 {
			account = fmt.Sprintf("tester%d", 20+i)
		}
		c, err := testclient.DialGame(addr, testclient.GameParams{
			Account: account, Password: "pw", Character: p.name, Timeout: 3 * time.Second,
			Items: func(cid uint16) testclient.ItemKind {
				it := s.Items.ByClientID(int32(cid))
				return testclient.ItemKind{
					HasCount: it.Stackable || it.IsSplash() || it.IsFluidContainer(),
					Ground:   it.IsGroundTile(), OnTop: it.AlwaysOnTop,
				}
			},
		})
		if err != nil {
			t.Fatalf("login for %s: %v", p.name, err)
		}
		t.Cleanup(func() { _ = c.Close() })
		if _, err := c.WaitOp(0x64, 3*time.Second); err != nil {
			t.Fatal(err)
		}
		if c.V.Pos != p.pos {
			t.Fatalf("%s in %v, want %v", p.name, c.V.Pos, p.pos)
		}
		w.clients[p.name] = c
	}
	// Alice sees everyone and disables safe mode with 0xA0 (attack, stand, unsafe).
	alice := w.clients["Alice"]
	for name, c := range w.clients {
		if name == "Alice" {
			continue
		}
		id := c.V.Self
		if alice.V.Creatures[id] == nil {
			if _, err := alice.Wait(func(testclient.Event) bool { return alice.V.Creatures[id] != nil }, 3*time.Second); err != nil {
				t.Fatalf("Alice doesn't see %s: %v", name, err)
			}
		}
	}
	if err := alice.Raw(0xA0, 1, 0, 0); err != nil {
		t.Fatal(err)
	}
	for _, c := range w.clients {
		if _, err := c.Drain(80 * time.Millisecond); err != nil {
			t.Fatal(err)
		}
	}
	return w
}

// Require bare ground without zone, movement, stair, teleport, or field flags.
func unoccupiedCombatTile(s *Server) func(x, y, z int32) bool {
	bad := world.TILESTATE_PROTECTIONZONE | world.TILESTATE_OPTIONALZONE | world.TILESTATE_HARDCOREZONE |
		world.TILESTATE_BLOCKSOLID | world.TILESTATE_BLOCKPATH | world.TILESTATE_FLOORCHANGE |
		world.TILESTATE_TELEPORT | world.TILESTATE_MAGICFIELD | world.TILESTATE_HOUSE | world.TILESTATE_NOLOGOUT
	return func(x, y, z int32) bool {
		tl := s.Game.Map.GetTile(x, y, z)
		return tl != nil && tl.Ground() != nil && tl.Flags()&bad == 0 && len(tl.Items()) == 0 && len(tl.Creatures()) == 0
	}
}

// Search outward from the temple in town 1 for the first matching tile.
func findCombatFixtureTile(s *Server, ok func(x, y, z int32) bool) (int32, int32, int32, bool) {
	town := s.Game.Towns.ByID(1)
	if town == nil {
		return 0, 0, 0, false
	}
	tp := town.Position()
	for r := int32(1); r <= 120; r++ {
		for dx := -r; dx <= r; dx++ {
			for dy := -r; dy <= r; dy++ {
				x, y, z := int32(tp.X)+dx, int32(tp.Y)+dy, int32(tp.Z)
				if ok(x, y, z) {
					return x, y, z, true
				}
			}
		}
	}
	return 0, 0, 0, false
}

func gameTestPosition(x, y, z int32) position.Position {
	return position.Position{X: uint16(x), Y: uint16(y), Z: uint16(z)}
}

func healthLossMessage(n int) string {
	return fmt.Sprintf("You lose %d hitpoints due to an attack by Alice.", n)
}

func firstMatchingGameEvent(hist []testclient.Event, pred func(testclient.Event) bool) int {
	for i, e := range hist {
		if pred(e) {
			return i
		}
	}
	return -1
}

func waitForGameText(t *testing.T, c *testclient.Game, text string) {
	t.Helper()
	if firstMatchingGameEvent(c.Hist, func(e testclient.Event) bool { return e.Op == 0xB4 && e.Text == text }) >= 0 {
		return
	}
	if _, err := c.Wait(func(e testclient.Event) bool { return e.Op == 0xB4 && e.Text == text }, 6*time.Second); err != nil {
		t.Fatalf("without %q: %v", text, err)
	}
}

// On the target tile, the health update precedes the splash, impact effect, and damage text.
// then splash, 0x83 effect and 0x84 colored damage (4619-4620). Return the 0x84 index.
func checkCombatHitOrder(t *testing.T, ha []testclient.Event, bobPos position.Position, bobID uint32, effect uint32, color byte, n string) int {
	t.Helper()
	hit := firstMatchingGameEvent(ha, func(e testclient.Event) bool { return e.Op == 0x83 && e.Pos == bobPos && e.Value == effect })
	text := firstMatchingGameEvent(ha, func(e testclient.Event) bool {
		return e.Op == 0x84 && e.Pos == bobPos && e.Color == color && e.Text == n
	})
	health := firstMatchingGameEvent(ha, func(e testclient.Event) bool { return e.Op == 0x8C && e.ID == bobID })
	if health < 0 || hit < health || text < hit {
		t.Fatalf("target: 0x8C in %d, 0x83 %d in %d, 0x84 %d %q in %d", health, effect, hit, color, n, text)
	}
	return text
}

func checkBloodSplashBeforeHit(t *testing.T, ha []testclient.Event, bobPos position.Position, at int) {
	t.Helper()
	splash := firstMatchingGameEvent(ha, func(e testclient.Event) bool { return e.Op == 0x6A && e.Pos == bobPos })
	if splash < 0 || splash > at {
		t.Fatalf("Splash 0x6A on target tile in %d, effect at %d", splash, at)
	}
}

// Return both clients' event histories from the attack through the damage notification.
func runClientCombatDuel(t *testing.T, w *gameSessionFixture, loss int) (ha, hb []testclient.Event) {
	t.Helper()
	alice, bob := w.clients["Alice"], w.clients["Bob"]
	startA, startB := len(alice.Hist), len(bob.Hist)
	w.dice.arm()
	payload := make([]byte, 13)
	payload[0] = 0xA1
	binary.LittleEndian.PutUint32(payload[1:], bob.V.Self)
	if err := alice.Raw(payload...); err != nil {
		t.Fatal(err)
	}
	waitForGameText(t, bob, healthLossMessage(loss))
	waitForGameText(t, alice, fmt.Sprintf("You deal %d damage to Bob.", loss))
	if err := alice.CancelMove(); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.WaitOp(0xA3, 3*time.Second); err != nil {
		t.Fatalf("0xA3 of cancellation: %v", err)
	}
	if _, err := alice.Drain(100 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	return alice.Hist[startA:], bob.Hist[startB:]
}

// Place the players in a straight line at the requested distance.
func placeCombatTestPair(dist int32, alice, bob gameTestCharacter) func(s *Server) []gameTestCharacter {
	return func(s *Server) []gameTestCharacter {
		clean := unoccupiedCombatTile(s)
		x, y, z, ok := findCombatFixtureTile(s, func(x, y, z int32) bool {
			for dx := int32(0); dx <= dist; dx++ {
				if !clean(x+dx, y, z) {
					return false
				}
			}
			return true
		})
		if !ok {
			return nil
		}
		alice.pos, bob.pos = gameTestPosition(x, y, z), gameTestPosition(x+dist, y, z)
		bob.id, bob.name = 21, "Bob"
		return []gameTestCharacter{alice, bob}
	}
}

// A fixed sword roll of 20 against an adjacent player deals 10 PvP damage.
func TestSwordAttackUpdatesTargetHealth860(t *testing.T) {
	w := startGameSessionFixture(t, map[combatRollKey]int32{{0, 22, tools.DistroNormal}: 20}, placeCombatTestPair(1,
		gameTestCharacter{voc: 4, level: 20, mana: 50, items: [][3]int{{int(world.SLOT_RIGHT), 2376, 1}}},
		gameTestCharacter{voc: 4, level: 20, mana: 50}))
	ha, _ := runClientCombatDuel(t, w, 10)
	rolls := w.dice.seen()
	want := []combatRollKey{{1, 100, tools.DistroUniform}, {0, 22, tools.DistroNormal}, {0, 100, tools.DistroUniform}}
	if len(rolls) < 3 || fmt.Sprint(rolls[:3]) != fmt.Sprint(want) {
		t.Fatalf("rolls %v, want to start with %v", rolls, want)
	}
	if firstMatchingGameEvent(ha, func(e testclient.Event) bool { return e.Op == 0x85 }) >= 0 {
		t.Fatal("Sword stroke with projectile 0x85")
	}
	bob := w.clients["Bob"]
	// Blood splash precedes DRAW_BLOOD (wire 0x83 1) and 0x84 color 180 "10".
	text := checkCombatHitOrder(t, ha, bob.V.Pos, bob.V.Self, 0, 180, "10")
	checkBloodSplashBeforeHit(t, ha, bob.V.Pos, firstMatchingGameEvent(ha, func(e testclient.Event) bool { return e.Op == 0x83 && e.Pos == bob.V.Pos }))
	if firstMatchingGameEvent(ha[text:], func(e testclient.Event) bool { return e.Op == 0xA1 }) < 0 {
		t.Fatal("without 0xA1 after the coup")
	}
	if _, tries := w.readSavedSkillProgress(t, enums.SKILL_SWORD); tries != 3 {
		t.Fatalf("Sword tries %d, want 3 (1 × rateSkill 3.0)", tries)
	}
}

// Start with five arrows and a target two tiles away.
// A fixed bow roll of 30 deals 15 PvP damage before the projectile is sent, leaving four arrows.
func TestBowAttackUpdatesTargetHealth860(t *testing.T) {
	w := startGameSessionFixture(t, map[combatRollKey]int32{{2, 36, tools.DistroNormal}: 30}, placeCombatTestPair(2,
		gameTestCharacter{voc: 3, level: 20, mana: 50, items: [][3]int{{int(world.SLOT_RIGHT), 2456, 1}, {int(world.SLOT_AMMO), 2544, 5}}},
		gameTestCharacter{voc: 4, level: 20, mana: 50}))
	ha, _ := runClientCombatDuel(t, w, 15)
	rolls := w.dice.seen()
	want := []combatRollKey{{1, 100, tools.DistroUniform}, {1, 100, tools.DistroUniform}, {2, 36, tools.DistroNormal}, {0, 100, tools.DistroUniform}}
	if len(rolls) < 4 || fmt.Sprint(rolls[:4]) != fmt.Sprint(want) {
		t.Fatalf("rolls %v, want to start with %v", rolls, want)
	}
	bobPos := w.clients["Bob"].V.Pos
	dmg := firstMatchingGameEvent(ha, func(e testclient.Event) bool { return e.Op == 0x84 && e.Pos == bobPos && e.Text == "15" })
	shot := firstMatchingGameEvent(ha, func(e testclient.Event) bool { return e.Op == 0x85 && e.Pos == bobPos && e.Value == 2 })
	if dmg < 0 || shot < dmg {
		t.Fatalf("0x84 damage in %d, 0x85 arrow in %d: the projectile comes after", dmg, shot)
	}
	ammo := firstMatchingGameEvent(ha, func(e testclient.Event) bool {
		return e.Op == 0x78 && e.Slot == int(world.SLOT_AMMO) && e.Item != nil && e.Item.Count == 4
	})
	if ammo < shot {
		t.Fatalf("4 ammo in the arrow slot in %d (projectile %d)", ammo, shot)
	}
	alicePos, bob := w.clients["Alice"].V.Pos, w.clients["Bob"]
	if ha[shot].Old != alicePos {
		t.Fatalf("Origin of 0x85 %v, want Alice in %v", ha[shot].Old, alicePos)
	}
	text := checkCombatHitOrder(t, ha, bobPos, bob.V.Self, 0, 180, "15")
	if firstMatchingGameEvent(ha[text:], func(e testclient.Event) bool { return e.Op == 0xA1 }) < 0 {
		t.Fatal("without 0xA1 after the distance blow")
	}
	checkBloodSplashBeforeHit(t, ha, bobPos, firstMatchingGameEvent(ha, func(e testclient.Event) bool { return e.Op == 0x83 && e.Pos == bobPos }))
	if _, tries := w.readSavedSkillProgress(t, enums.SKILL_DIST); tries != 6 {
		t.Fatalf("distance tries %d, want 6 (2 × rateSkill 3.0)", tries)
	}
}

// Start with 50 mana and a target three tiles away.
// A fixed wand roll of 12 deals 6 PvP damage before the energy projectile, leaving 48 mana.
func TestWandAttackUpdatesTargetHealth860(t *testing.T) {
	w := startGameSessionFixture(t, map[combatRollKey]int32{{-8, -18, tools.DistroNormal}: -12}, placeCombatTestPair(3,
		gameTestCharacter{voc: 1, level: 20, mana: 50, items: [][3]int{{int(world.SLOT_RIGHT), 2190, 1}}},
		gameTestCharacter{voc: 4, level: 20, mana: 50}))
	ha, _ := runClientCombatDuel(t, w, 6)
	rolls := w.dice.seen()
	want := []combatRollKey{{-8, -18, tools.DistroNormal}, {0, 100, tools.DistroUniform}}
	if len(rolls) < 2 || fmt.Sprint(rolls[:2]) != fmt.Sprint(want) {
		t.Fatalf("rolls %v, want to start with %v", rolls, want)
	}
	bobPos := w.clients["Bob"].V.Pos
	dmg := firstMatchingGameEvent(ha, func(e testclient.Event) bool { return e.Op == 0x84 && e.Pos == bobPos && e.Text == "6" })
	shot := firstMatchingGameEvent(ha, func(e testclient.Event) bool { return e.Op == 0x85 && e.Pos == bobPos && e.Value == 4 })
	if dmg < 0 || shot < dmg {
		t.Fatalf("0x84 damage in %d, 0x85 energy in %d: the projectile comes after", dmg, shot)
	}
	mana := firstMatchingGameEvent(ha, func(e testclient.Event) bool { return e.Op == 0xA0 && e.Stats != nil && e.Stats.Mana == 48 })
	if mana < 0 {
		t.Fatal("Mana of Alice did not fall to 48")
	}
	if ha[shot].Old != w.clients["Alice"].V.Pos {
		t.Fatalf("Origin of 0x85 %v", ha[shot].Old)
	}
	// ENERGY_DAMAGE (wire 0x83 12) and 0x84 color 154 "6" without splash.
	checkCombatHitOrder(t, ha, bobPos, w.clients["Bob"].V.Self, 11, 154, "6")
	if firstMatchingGameEvent(ha, func(e testclient.Event) bool { return e.Op == 0x6A && e.Pos == bobPos }) >= 0 {
		t.Fatal("Power blow with splash")
	}
	// WeaponWand::onUsedWeapon grants no skill and sends no attacker 0xA1.
	if firstMatchingGameEvent(ha, func(e testclient.Event) bool { return e.Op == 0xA1 }) >= 0 {
		t.Fatal("wand sent 0xA1")
	}
	// manaSpent += 2 * rateMagic 3.0; no weapon skill.
	if spent, _ := w.readSavedSkillProgress(t, enums.SKILL_FIST); spent != 6 {
		t.Fatalf("Manaspent of Alice %d, want 6", spent)
	}
}

// Exercise item use, targeted spells, switches, and equipment over the client connection.
// Use a controlled clock for decay tests because the stock durations are measured in minutes.

// Allow nonblocking items on reachable tiles free of creatures, zones, and blocking objects.
func walkableCombatTile(s *Server) func(x, y, z int32) bool {
	bad := world.TILESTATE_PROTECTIONZONE | world.TILESTATE_OPTIONALZONE | world.TILESTATE_HARDCOREZONE |
		world.TILESTATE_BLOCKSOLID | world.TILESTATE_BLOCKPATH | world.TILESTATE_FLOORCHANGE |
		world.TILESTATE_TELEPORT | world.TILESTATE_MAGICFIELD | world.TILESTATE_HOUSE | world.TILESTATE_NOLOGOUT |
		world.TILESTATE_IMMOVABLEBLOCKSOLID | world.TILESTATE_IMMOVABLEBLOCKPATH
	return func(x, y, z int32) bool {
		tl := s.Game.Map.GetTile(x, y, z)
		if tl == nil || tl.Ground() == nil || tl.Flags()&bad != 0 || len(tl.Creatures()) != 0 {
			return false
		}
		for _, it := range tl.Items() {
			if it.Type().BlockProjectile {
				return false
			}
		}
		return true
	}
}

func gameTestItemSprite(w *gameSessionFixture, id int32) uint16 { return w.s.Items.Get(id).ClientID }

func firstGameEventAfter(hist []testclient.Event, from int, pred func(testclient.Event) bool) int {
	if from < 0 {
		return -1
	}
	for i := from; i < len(hist); i++ {
		if pred(hist[i]) {
			return i
		}
	}
	return -1
}
