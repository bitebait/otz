// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"database/sql"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/world"
)

type observedGameConfig struct {
	config          string                              // Additional Lua configuration appended after the baseline.
	want            map[combatRollKey]int32             // Fixed combat rolls.
	preBoot         func(t *testing.T, d *sql.DB)       // fixture data read at boot (houses and lists)
	place           func(s *Server) []gameTestCharacter // on the queue after boot
	seed            func(t *testing.T, d *sql.DB)       // after seeding players, before login
	login           []string                            // players to log in immediately (nil means all)
	noAmbientSpawns bool                                // require no events from actors outside the fixture
	datapackRoot    string                              // parent has already changed directory
	manualTime      bool
	realDatapack    bool
}

type observedGameFixture struct {
	*gameSessionFixture
	t       *testing.T
	players map[string]gameTestCharacter
	offset  atomic.Int64 // ms added to the World clock
	events  *gameEventClock
}

// Set up the database before login and use a controlled world clock.
func startObservedGame(t *testing.T, cfg observedGameConfig) *observedGameFixture {
	t.Helper()
	root := cfg.datapackRoot
	if root == "" {
		root = refRoot(t)
		t.Chdir(root)
	}
	var env *testEnv
	if cfg.realDatapack {
		env = newTestEnv(t, root, combatTestConfig+cfg.config, true)
	} else {
		env = newGameplayTestEnv(t, root, combatTestConfig+cfg.config)
	}
	w := &observedGameFixture{t: t, players: map[string]gameTestCharacter{}}
	var spawnFile string
	if cfg.noAmbientSpawns {
		spawnFile = filepath.Join(env.dir, "spawns.xml")
		if err := os.WriteFile(spawnFile, []byte("<spawns/>"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	env.opts.beforeLoadSpawns = func(s *Server, hdr *otbm.Header) {
		if spawnFile != "" {
			hdr.SpawnFile = spawnFile
		}
		if cfg.manualTime {
			w.events = &gameEventClock{Queue: s.Queue, now: time.Now().UnixMilli()}
			s.Game.Now = func() int64 { return w.events.now }
			s.Game.SetEventScheduler(w.events)
		}
	}
	d, err := sql.Open("sqlite", env.dbFile)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	seedAlice(t, d)
	if cfg.preBoot != nil {
		cfg.preBoot(t, d)
	}

	s, done := startRun(t, env)
	stop := stopTestRun(t, s, done)
	if cfg.noAmbientSpawns {
		count := spawnCount(t, s)
		spawnLoadFailed := strings.Contains(env.out.String(), "Could not load spawn data.")
		if count != 0 || spawnLoadFailed {
			t.Fatal("Boot didn't load the XML empty spans from fixture")
		}
	}

	w.gameSessionFixture = &gameSessionFixture{s: s, db: d, port: env.ports[1], clients: map[string]*testclient.Game{}, dice: &fixedCombatRolls{want: cfg.want}, stop: stop}
	var players []gameTestCharacter
	got := make(chan bool, 1)
	if !s.Queue.Post(func() {
		s.Game.CombatRandom = w.dice.roll
		if w.events == nil {
			s.Game.Now = func() int64 { return time.Now().UnixMilli() + w.offset.Load() }
		}
		players = cfg.place(s)
		got <- players != nil
	}) || !<-got {
		t.Fatal("no free tiles for the scenario")
	}
	exec := func(q string, a ...any) {
		t.Helper()
		if _, err := d.Exec(q, a...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	today := time.Now().Unix() / 86400
	sid := 101
	for i, p := range players {
		if p.hp == 0 {
			p.hp = 400
		}
		var exists int
		if p.id != 0 {
			if err := d.QueryRow(`SELECT COUNT(*) FROM players WHERE id=?`, p.id).Scan(&exists); err != nil {
				t.Fatal(err)
			}
		}
		switch {
		case i == 0 && p.id == 0:
			p.id, p.name = 11, "Alice"
			fallthrough
		case exists > 0: // Alice or a player seeded before boot
			exec(`UPDATE players SET vocation=?, level=?, health=?, healthmax=400, mana=?, manamax=?, maglevel=?, posx=?, posy=?, posz=? WHERE id=?`,
				p.voc, p.level, p.hp, p.mana, p.mana, p.maglevel, p.pos.X, p.pos.Y, p.pos.Z, p.id)
		default:
			acc := 20 + i
			exec(`INSERT INTO accounts (id, name, password, premdays, lastday, group_id) VALUES (?, ?, 'pw', 30, ?, 1)`, acc, fmt.Sprintf("tester%d", acc), today)
			exec(`INSERT INTO players (id, name, world_id, group_id, account_id, level, vocation, health, healthmax, experience,
				looktype, town_id, posx, posy, posz, conditions, cap, sex, rank_id, mana, manamax, maglevel)
				VALUES (?, ?, 0, 1, ?, ?, ?, ?, 400, 5000, 128, 1, ?, ?, ?, X'', 500, 1, 0, ?, ?, ?)`,
				p.id, p.name, acc, p.level, p.voc, p.hp, p.pos.X, p.pos.Y, p.pos.Z, p.mana, p.mana, p.maglevel)
		}
		exec(`INSERT OR IGNORE INTO player_storage (player_id, key, value) VALUES (?, 30001, '1')`, p.id)
		for _, it := range p.items {
			exec(`INSERT INTO player_items (player_id, sid, pid, itemtype, count, attributes) VALUES (?, ?, ?, ?, ?, X'')`,
				p.id, sid, it[0], it[1], it[2])
			sid++
		}
		players[i] = p
		w.players[p.name] = p
	}
	if cfg.seed != nil {
		cfg.seed(t, d)
	}
	names := cfg.login
	if names == nil {
		for _, p := range players {
			names = append(names, p.name)
		}
	}
	for _, name := range names {
		w.login(name)
	}
	if alice := w.clients["Alice"]; alice != nil {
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
	}
	w.settle()
	return w
}

// login connects the player and waits for the map, checking the seeded position.
func (w *observedGameFixture) login(name string) *testclient.Game {
	w.t.Helper()
	return w.loginWithOS(name, 0)
}

func (w *observedGameFixture) loginWithOS(name string, os uint16) *testclient.Game {
	w.t.Helper()
	return w.loginWithParams(name, testclient.GameParams{OS: os})
}

func (w *observedGameFixture) loginWithParams(name string, params testclient.GameParams) *testclient.Game {
	t := w.t
	t.Helper()
	s := w.s
	var account string
	if err := w.db.QueryRow(`SELECT a.name FROM accounts a JOIN players p ON p.account_id=a.id WHERE p.name=?`, name).Scan(&account); err != nil {
		t.Fatalf("account of %s: %v", name, err)
	}
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(w.port))
	params.Account, params.Password, params.Character = account, "pw", name
	if params.Timeout <= 0 {
		params.Timeout = 3 * time.Second
	}
	params.Items = func(cid uint16) testclient.ItemKind {
		it := s.Items.ByClientID(int32(cid))
		return testclient.ItemKind{
			HasCount: it.Stackable || it.IsSplash() || it.IsFluidContainer(),
			Ground:   it.IsGroundTile(), OnTop: it.AlwaysOnTop,
		}
	}
	c, err := testclient.DialGame(addr, params)
	if err != nil {
		t.Fatalf("login for %s: %v", name, err)
	}
	t.Cleanup(func() { _ = c.Close() })
	e, err := c.Wait(func(e testclient.Event) bool { return e.Op == 0x64 || e.Op == 0x14 || e.Op == 0x16 }, params.Timeout)
	if err != nil {
		t.Fatalf("map of %s: %v", name, err)
	}
	if e.Op != 0x64 {
		t.Fatalf("entry %s refused (0x%02X): %s", name, e.Op, e.Text)
	}
	if p, ok := w.players[name]; ok && c.V.Pos != p.pos {
		t.Fatalf("%s in %v, want %v", name, c.V.Pos, p.pos)
	}
	w.clients[name] = c
	return c
}

// settle drains every client until quiet.
func (w *observedGameFixture) settle() {
	w.t.Helper()
	for _, c := range w.clients {
		if c.Closed {
			continue
		}
		if _, err := c.Drain(80 * time.Millisecond); err != nil {
			w.t.Fatal(err)
		}
	}
}

// onQueue runs fn on the game queue and waits.
func (w *observedGameFixture) onQueue(fn func(g *world.Game)) {
	w.t.Helper()
	ran := make(chan struct{})
	if !w.s.Queue.Post(func() { defer close(ran); fn(w.s.Game) }) {
		w.t.Fatal("queue rejected task")
	}
	select {
	case <-ran:
	case <-time.After(5 * time.Second):
		w.t.Fatal("queue task did not run")
	}
}

// syncClient waits for the queue to process earlier packets from this connection.
func (w *observedGameFixture) syncClient(c *testclient.Game) {
	w.t.Helper()
	if err := c.RequestQuests(); err != nil {
		w.t.Fatal(err)
	}
	if _, err := c.WaitOp(0xF0, 3*time.Second); err != nil {
		w.t.Fatalf("Client sync: %v", err)
	}
}

// advance steps the World clock in chunks of at most 30 s, letting clients read
// and answer ping. A single jump could pass the 60 s pong deadline and drop them
// Step the world clock in short increments so clients can answer pings before the pong deadline.
func (w *observedGameFixture) advance(ms int64) {
	step := func(ms int64) {
		if w.events != nil {
			w.onQueue(func(*world.Game) { w.events.advance(ms) })
		} else {
			w.offset.Add(ms)
		}
	}
	for ms > 30000 {
		step(30000)
		ms -= 30000
		for name, c := range w.clients {
			if !c.Closed {
				if _, err := c.WaitOp(0x1E, 3*time.Second); err != nil {
					w.t.Fatalf("Ping %s after jump: %v", name, err)
				}
				if w.events != nil {
					w.syncClient(c)
				}
			}
		}
		w.settle()
	}
	step(ms)
}

type timedGameEvent struct {
	id  dispatch.EventID
	due int64
	run dispatch.Task
}

// World timers and their clock advance together on the game queue. Network I/O uses real time.
type gameEventClock struct {
	*dispatch.Queue
	now    int64
	next   dispatch.EventID
	events []timedGameEvent
}

func (c *gameEventClock) AddEvent(delay time.Duration, task dispatch.Task) dispatch.EventID {
	c.next++
	c.events = append(c.events, timedGameEvent{c.next, c.now + max(delay, dispatch.MinTicks).Milliseconds(), task})
	return c.next
}

func (c *gameEventClock) StopEvent(id dispatch.EventID) bool {
	for i, e := range c.events {
		if e.id == id {
			c.remove(i)
			return true
		}
	}
	return false
}

func (c *gameEventClock) remove(i int) {
	copy(c.events[i:], c.events[i+1:])
	c.events[len(c.events)-1] = timedGameEvent{}
	c.events = c.events[:len(c.events)-1]
}

func (c *gameEventClock) advance(ms int64) {
	end := c.now + ms
	for {
		next := -1
		for i, e := range c.events {
			if e.due <= end && (next < 0 || e.due < c.events[next].due) {
				next = i
			}
		}
		if next < 0 {
			c.now = end
			return
		}
		e := c.events[next]
		c.remove(next)
		c.now = e.due
		e.run()
	}
}

// Match events in predicate order, starting each search after the previous match.
func requireGameEventSequence(t *testing.T, what string, hist []testclient.Event, preds ...func(testclient.Event) bool) []int {
	t.Helper()
	at := make([]int, len(preds))
	from := 0
	for i, p := range preds {
		at[i] = firstGameEventAfter(hist, from, p)
		if at[i] < 0 {
			t.Fatalf("%s: step %d of the missing sequence (found %v)\n%s", what, i, at[:i], formatGameEventHistory(hist))
		}
		from = at[i] + 1
	}
	return at
}

// An optional client view resolves creature names and current state by event ID.
func formatGameEventHistory(hist []testclient.Event, views ...*testclient.View) string {
	var creatures map[uint32]*testclient.Creature
	if len(views) > 0 && views[0] != nil {
		creatures = views[0].Creatures
	}
	var b strings.Builder
	for i, e := range hist {
		switch e.Op {
		case 0x64, 0x65, 0x66, 0x67, 0x68, 0x1E:
			fmt.Fprintf(&b, "%d:%02X ", i, e.Op)
			continue
		}
		fmt.Fprintf(&b, "%d:%02X", i, e.Op)
		switch e.Op {
		case 0x6A, 0x6B, 0x6C, 0x6D:
			fmt.Fprintf(&b, "{%v s%d", e.Pos, e.Stack)
			id := e.ID // 0x6B (turn) and 0x6C (creature removal)
			if e.Thing != nil {
				if item := e.Thing.Item; item != nil {
					fmt.Fprintf(&b, " c%d n%d", item.ClientID, item.Count)
				}
				if e.Thing.Creature != 0 {
					id = e.Thing.Creature
				}
			}
			if id != 0 {
				fmt.Fprintf(&b, " id%X", id)
				if c := creatures[id]; c != nil {
					fmt.Fprintf(&b, " name=%q hp%d%% speed%d", c.Name, c.Health, c.Speed)
				}
				if e.Op == 0x6B && e.ID != 0 {
					fmt.Fprintf(&b, " dir%d", e.Dir)
				}
			}
			b.WriteString("}")
		case 0x78, 0x79:
			fmt.Fprintf(&b, "{slot%d", e.Slot)
			if e.Item != nil {
				fmt.Fprintf(&b, " c%d n%d", e.Item.ClientID, e.Item.Count)
			}
			b.WriteString("}")
		case 0x70, 0x71, 0x72, 0x6E, 0x6F:
			fmt.Fprintf(&b, "{cid%d slot%d", e.CID, e.Slot)
			if e.Item != nil {
				fmt.Fprintf(&b, " c%d n%d", e.Item.ClientID, e.Item.Count)
			}
			b.WriteString("}")
		case 0xA0:
			if e.Stats != nil {
				fmt.Fprintf(&b, "{hp%d/%d mp%d/%d cap%d ml%d/%d%% lv%d exp%d}", e.Stats.Health, e.Stats.MaxHealth, e.Stats.Mana,
					e.Stats.MaxMana, e.Stats.Capacity, e.Stats.MagicLevel, e.Stats.MagicPercent, e.Stats.Level, e.Stats.Experience)
			}
		case 0xA1:
			if e.Skills != nil {
				fmt.Fprintf(&b, "%v", *e.Skills)
			}
		case 0xB4, 0xAA, 0x14, 0x15:
			fmt.Fprintf(&b, "{%02X %q}", e.Class, e.Text)
		case 0x83:
			fmt.Fprintf(&b, "{%v e%d}", e.Pos, e.Value)
		case 0xB5:
			fmt.Fprintf(&b, "{dir%d}", e.Dir)
		default:
			if e.ID != 0 || e.Value != 0 {
				fmt.Fprintf(&b, "{id%X v%d}", e.ID, e.Value)
			}
		}
		b.WriteString(" ")
	}
	return b.String()
}

func TestCreaturePacketTraceFormatsKnownAndUnknownCreatures(t *testing.T) {
	const id = 0x4000002A
	pos := position.Position{X: 86, Y: 121, Z: 7}
	events := []testclient.Event{
		{Op: 0x6A, Pos: pos, Stack: 1, Thing: &testclient.Thing{Creature: id}},
		{Op: 0x6B, Pos: pos, Stack: 1, ID: id, Dir: 2},
		{Op: 0x6C, Pos: pos, Stack: 1, ID: id},
		{Op: 0x6D, Pos: pos, Stack: 1},
		{Op: 0x6A, Pos: pos, Stack: 2, Thing: &testclient.Thing{Item: &testclient.Item{ClientID: 3031, Count: 5}}},
	}
	if got := formatGameEventHistory(events[:1]); !strings.Contains(got, "id4000002A") {
		t.Fatalf("Creature dump without ID: %q", got)
	}
	view := &testclient.View{Creatures: map[uint32]*testclient.Creature{
		id: {ID: id, Name: "Riona", Health: 87, Speed: 220},
	}}
	info := ` id4000002A name="Riona" hp87% speed220`
	want := fmt.Sprintf("0:6A{%v s1%s} 1:6B{%v s1%s dir2} 2:6C{%v s1%s} 3:6D{%v s1} 4:6A{%v s2 c3031 n5} ",
		pos, info, pos, info, pos, info, pos, pos)
	if got := formatGameEventHistory(events, view); got != want {
		t.Fatalf("dump = %q\nwant %q", got, want)
	}
}

func matchesGameOpcode(op byte) func(testclient.Event) bool {
	return func(e testclient.Event) bool { return e.Op == op }
}

func matchesGameText(class enums.MessageClasses, text string) func(testclient.Event) bool {
	return func(e testclient.Event) bool { return e.Op == 0xB4 && e.Class == byte(class) && e.Text == text }
}

func matchesPlayerIcons(v uint32) func(testclient.Event) bool {
	return func(e testclient.Event) bool { return e.Op == 0xA2 && e.Value == v }
}

func matchesTileItemEvent(op byte, pos position.Position, stack int, sprite uint16) func(testclient.Event) bool {
	return func(e testclient.Event) bool {
		if e.Op != op || e.Pos != pos || e.Stack != stack {
			return false
		}
		if op == 0x6C || sprite == 0 {
			return true
		}
		return e.Thing != nil && e.Thing.Item != nil && e.Thing.Item.ClientID == sprite
	}
}

func matchesInventorySlotItem(slot int, sprite uint16, count int) func(testclient.Event) bool {
	return func(e testclient.Event) bool {
		if slot < 0 {
			return false
		}
		if sprite == 0 {
			return e.Op == 0x79 && e.Slot == slot
		}
		return e.Op == 0x78 && e.Slot == slot && e.Item != nil && e.Item.ClientID == sprite && (count < 0 || int(e.Item.Count) == count)
	}
}

func matchesFreeCapacity(cap uint32) func(testclient.Event) bool {
	return func(e testclient.Event) bool { return e.Op == 0xA0 && e.Stats != nil && e.Stats.Capacity == cap }
}

func matchesCreatureSpeed(id, speed uint32) func(testclient.Event) bool {
	return func(e testclient.Event) bool { return e.Op == 0x8F && e.ID == id && e.Value == speed }
}

// Place the observer one tile west of the origin and reserve any extra positions.
func placeObservedGameCharacters(alice, bob gameTestCharacter, extra [][2]int32, setup func(s *Server, x, y, z int32)) func(s *Server) []gameTestCharacter {
	return func(s *Server) []gameTestCharacter {
		clean := unoccupiedCombatTile(s)
		x, y, z, ok := findCombatFixtureTile(s, func(x, y, z int32) bool {
			if !clean(x, y, z) || !clean(x-1, y, z) {
				return false
			}
			for _, d := range extra {
				if !clean(x+d[0], y+d[1], z) {
					return false
				}
			}
			return true
		})
		if !ok {
			return nil
		}
		if setup != nil {
			setup(s, x, y, z)
		}
		alice.pos = gameTestPosition(x, y, z)
		bob.pos, bob.id, bob.name = gameTestPosition(x-1, y, z), 21, "Bob"
		return []gameTestCharacter{alice, bob}
	}
}

func seedCharacterCapacity(cap int) func(t *testing.T, d *sql.DB) {
	return func(t *testing.T, d *sql.DB) {
		if _, err := d.Exec(`UPDATE players SET cap=? WHERE id=11`, cap); err != nil {
			t.Fatal(err)
		}
	}
}

var levelEightKnight = gameTestCharacter{voc: 4, level: 8, mana: 50}

// Wait for the expected reply, then drain each client so its history includes the action.
func (w *observedGameFixture) sendAndObserveGameAction(c *testclient.Game, send func() error, pred func(testclient.Event) bool) map[string][]testclient.Event {
	t := w.t
	t.Helper()
	start := map[string]int{}
	for name, cl := range w.clients {
		start[name] = len(cl.Hist)
	}
	if err := send(); err != nil {
		t.Fatal(err)
	}
	if pred != nil {
		if _, err := c.Wait(pred, 4*time.Second); err != nil {
			from := 0
			for name, cl := range w.clients {
				if cl == c {
					from = start[name]
				}
			}
			t.Fatalf("expected event did not arrive: %v\n%s", err, formatGameEventHistory(c.Hist[from:]))
		}
	}
	w.settle()
	out := map[string][]testclient.Event{}
	for name, cl := range w.clients {
		out[name] = cl.Hist[start[name]:]
	}
	return out
}

// Ignore pings and the asynchronous player-record notice sent at login.
func isBackgroundGameEvent(e testclient.Event) bool {
	return e.Op == 0x1E || (e.Op == 0xB4 && strings.HasPrefix(e.Text, "New record:"))
}

func rejectMatchingGameEvents(t *testing.T, what string, hist []testclient.Event, pred func(testclient.Event) bool) {
	t.Helper()
	if i := firstMatchingGameEvent(hist, func(e testclient.Event) bool { return !isBackgroundGameEvent(e) && pred(e) }); i >= 0 {
		t.Fatalf("%s: forbidden event in %d\n%s", what, i, formatGameEventHistory(hist))
	}
}

func requireOnlyGameOpcodes(t *testing.T, what string, hist []testclient.Event, ops ...byte) {
	t.Helper()
	requireOnlyGameOpcodesWithView(t, what, hist, nil, ops...)
}

func requireOnlyGameOpcodesWithView(t *testing.T, what string, hist []testclient.Event, view *testclient.View, ops ...byte) {
	t.Helper()
	for _, e := range hist {
		if isBackgroundGameEvent(e) {
			continue
		}
		ok := false
		for _, op := range ops {
			ok = ok || e.Op == op
		}
		if !ok {
			t.Fatalf("%s: only %X expected, came 0x%02X\n%s", what, ops, e.Op, formatGameEventHistory(hist, view))
		}
	}
}
