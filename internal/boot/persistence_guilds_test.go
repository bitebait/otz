// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

// The original SQLite schema's checkdata rejects guild INSERT.
// If SQLite rejects the insert, report failure and leave both in-memory and stored guild state unchanged.
func TestGuildCreationPersistsSQLite860(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{place: placeChatTestCharacters(chatTestMage)})
	a := w.clients["Alice"]
	start := len(a.Hist)
	sendGameSpeech(t, a, "!createguild Clan")
	if _, err := a.Wait(func(e testclient.Event) bool {
		return e.Op == 0xB4 && e.Text == "Sorry, not possible."
	}, 3*time.Second); err != nil {
		t.Fatalf("refusal of guild creation: %v; events: %s", err, formatGameEventHistory(a.Hist))
	}
	w.settle()
	rejectMatchingGameEvents(t, "without undue announcement of creation", a.Hist[start:], func(e testclient.Event) bool {
		return e.Op == 0xB4 && e.Text == `You have formed guild "Clan"!`
	})
	var count int
	if err := w.db.QueryRow(`SELECT COUNT(*) FROM guilds WHERE name = 'Clan'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Errorf("guilds Clan no SQLite = %d, want 0", count)
	}
	var id uint32
	var name string
	w.onQueue(func(g *world.Game) {
		p := g.PlayerByName("Alice")
		id, name = p.GuildID(), p.GuildName()
	})
	if id != 0 || name != "" {
		t.Errorf("guild in memory = (%d, %q), want (0, \"\")", id, name)
	}
}

func TestGuildLifecycleMariaDB860(t *testing.T) {
	fixture := openMySQLTestDatabase(t, "TFS3777_K6_MYSQL", "tfs_k6_fixture")
	db := fixture.db
	var mode string
	if err := db.QueryRow("SELECT @@GLOBAL.sql_mode").Scan(&mode); err != nil {
		t.Fatal(err)
	}
	t.Logf("sql_mode=%q", mode)
	seedAlice(t, db)
	env := newReservedEnv(t, combatTestConfig+fixture.config)
	s, done := startRun(t, env)
	t.Cleanup(func() {
		s.Shutdown()
		select {
		case e := <-done:
			if e != nil {
				t.Error(e)
			}
		case <-time.After(10 * time.Second):
			t.Error("server did not stop")
		}
	})
	w := &observedGameFixture{t: t, players: map[string]gameTestCharacter{}}
	w.gameSessionFixture = &gameSessionFixture{s: s, db: db, port: env.ports[1], clients: map[string]*testclient.Game{}}
	var players []gameTestCharacter
	w.onQueue(func(g *world.Game) {
		g.Now = func() int64 { return 1700000000000 }
		players = placeChatTestCharacters(chatTestMage, chatTestNovice)(s)
	})
	if len(players) != 2 {
		t.Fatal("no position for fixture")
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("UPDATE players SET level=10,posx=?,posy=?,posz=? WHERE id=11", players[0].pos.X, players[0].pos.Y, players[0].pos.Z)
	exec("INSERT INTO accounts (id,name,password,premdays,lastday,group_id) VALUES (21,'tester21','pw',30,?,1)", time.Now().Unix()/86400)
	exec("INSERT INTO players (id,name,world_id,group_id,account_id,level,vocation,health,healthmax,experience,looktype,town_id,posx,posy,posz,conditions,cap,sex,rank_id,mana,manamax,maglevel) VALUES (21,'Bob',0,1,21,8,4,400,400,5000,128,1,?,?,?,X'',500,1,0,50,50,0)", players[1].pos.X, players[1].pos.Y, players[1].pos.Z)
	w.players["Alice"], w.players["Bob"] = players[0], players[1]
	a := w.login("Alice")
	w.settle()
	sendGameSpeech(t, a, "!createguild Clan")
	if _, err := a.Wait(func(e testclient.Event) bool { return e.Op == 0xB4 && e.Text == `You have formed guild "Clan"!` }, 3*time.Second); err != nil {
		t.Fatalf("Creation: %v; %s", err, formatGameEventHistory(a.Hist))
	}
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM guilds WHERE name='Clan'").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("sql_mode=%q: %d guilds, want 1", mode, count)
	}
	var id, ranks, level int
	if err := db.QueryRow("SELECT id FROM guilds WHERE name='Clan'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT COUNT(*) FROM guild_ranks WHERE guild_id=?", id).Scan(&ranks); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT r.level FROM players p JOIN guild_ranks r ON p.rank_id=r.id WHERE p.id=11 AND r.guild_id=?", id).Scan(&level); err != nil {
		t.Fatal(err)
	}
	if ranks != 3 || level != 3 {
		t.Fatalf("positions=%d leader=%d", ranks, level)
	}
	if err := a.RequestChannels(); err != nil {
		t.Fatal(err)
	}
	if _, err := a.WaitOp(0xAB, 3*time.Second); err != nil {
		t.Fatalf("channel list: %v", err)
	}
	if err := a.OpenChannel(0); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Wait(func(e testclient.Event) bool { return e.Op == 0xAC && e.Channel == 0 }, 3*time.Second); err != nil {
		t.Fatalf("channel: %v %s", err, formatGameEventHistory(a.Hist))
	}
	if err := a.SayChannel(0, "!invite Bob"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Wait(func(e testclient.Event) bool { return strings.Contains(e.Text, "has invited Bob to the guild") }, 3*time.Second); err != nil {
		t.Fatalf("invitation: %v %s", err, formatGameEventHistory(a.Hist))
	}
	if err := db.QueryRow("SELECT COUNT(*) FROM guild_invites WHERE player_id=21 AND guild_id=?", id).Scan(&count); err != nil || count != 1 {
		t.Fatalf("invitation SQL=%d error=%v", count, err)
	}
	b := w.login("Bob")
	w.settle()
	start := len(a.Hist)
	sendGameSpeech(t, b, "!joinguild Clan")
	if _, err := b.Wait(func(e testclient.Event) bool { return e.Op == 0xB4 && e.Text == "You have joined the guild." }, 3*time.Second); err != nil {
		t.Fatalf("entry: %v %s", err, formatGameEventHistory(b.Hist))
	}
	w.settle()
	rejectMatchingGameEvents(t, "no channel ad", a.Hist[start:], func(e testclient.Event) bool { return strings.Contains(e.Text, "has joined the guild.") })
	if err := db.QueryRow("SELECT r.level FROM players p JOIN guild_ranks r ON p.rank_id=r.id WHERE p.id=21 AND r.guild_id=?", id).Scan(&level); err != nil || level != 1 {
		t.Fatalf("post of Bob=%d error=%v", level, err)
	}
	exec("INSERT INTO guilds (name,ownerid,creationdata,checkdata,motd) VALUES ('Enemy',21,0,0,'')")
	var enemy int
	if err := db.QueryRow("SELECT id FROM guilds WHERE name='Enemy'").Scan(&enemy); err != nil {
		t.Fatal(err)
	}
	exec("UPDATE guilds SET balance=1000 WHERE id=?", id)
	exec("INSERT INTO guild_wars (guild_id,enemy_id,payment,status) VALUES (?,?,200,0)", enemy, id)
	if err := a.SayChannel(0, "/war accept, Enemy"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Wait(func(e testclient.Event) bool { return strings.Contains(e.Text, "accepted Enemy invitation to war.") }, 3*time.Second); err != nil {
		t.Fatalf("war: %v %s", err, formatGameEventHistory(a.Hist))
	}
	var balance, status int
	if err := db.QueryRow("SELECT balance FROM guilds WHERE id=?", id).Scan(&balance); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT status FROM guild_wars WHERE guild_id=? AND enemy_id=?", enemy, id).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if balance != 800 || status != 1 {
		t.Fatalf("war: balance=%d status=%d", balance, status)
	}
}

func TestGuildWarSetupSQLite860(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{place: placeChatTestCharacters(chatTestMage, chatTestNovice), login: []string{"Alice"}, seed: func(t *testing.T, d *sql.DB) {
		execFixtureSQL(t, d, `INSERT INTO guilds (id,name,ownerid,creationdata,checkdata,motd) VALUES (1,'Clan',11,0,0,''),(2,'Enemy',21,0,0,'')`,
			`UPDATE players SET rank_id=(SELECT id FROM guild_ranks WHERE guild_id=1 AND level=3) WHERE id=11`,
			`INSERT INTO guild_wars (guild_id,enemy_id,payment,status) VALUES (2,1,200,0)`)
	}})
	a := w.clients["Alice"]
	if err := a.RequestChannels(); err != nil {
		t.Fatal(err)
	}
	if _, err := a.WaitOp(0xAB, 3*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := a.OpenChannel(0); err != nil {
		t.Fatal(err)
	}
	if _, err := a.WaitOp(0xAC, 3*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := a.SayChannel(0, "/war accept, Enemy"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Wait(func(e testclient.Event) bool {
		return e.Op == 0xAA && e.Channel == 0 && e.Class == 8 && e.Text == "Your guild balance is too low to accept this invitation."
	}, 3*time.Second); err != nil {
		t.Fatalf("SQLite war: %v %s", err, formatGameEventHistory(a.Hist))
	}
	var status int
	if err := w.db.QueryRow("SELECT status FROM guild_wars WHERE guild_id=2 AND enemy_id=1").Scan(&status); err != nil || status != 0 {
		t.Fatalf("status=%d error=%v", status, err)
	}
}

func seedGuildWarFixture(t *testing.T, d *sql.DB, active bool) {
	t.Helper()
	execFixtureSQL(t, d, `INSERT INTO guilds (id,name,ownerid,creationdata,checkdata,motd) VALUES (1,'Alpha',11,0,0,''),(2,'Beta',21,0,0,'')`,
		`UPDATE players SET rank_id=(SELECT id FROM guild_ranks WHERE guild_id=1 AND level=3) WHERE id=11`,
		`UPDATE players SET rank_id=(SELECT id FROM guild_ranks WHERE guild_id=2 AND level=3) WHERE id=21`)
	if active {
		execFixtureSQL(t, d, `INSERT INTO guild_wars (id,guild_id,enemy_id,frags,guild_kills,payment,status) VALUES (7,1,2,2,1,100,1)`)
	}
}

func checkGuildWarEmblemsAndZeroFragLimit(t *testing.T, w *observedGameFixture) {
	a, b, c := w.clients["Alice"], w.clients["Bob"], w.clients["Carl"]
	aid, bid := a.V.Self, b.V.Self
	for name, cl := range map[string]*testclient.Game{"Bob": b, "Carl": c} {
		if cl.V.Creatures[aid] == nil {
			t.Fatalf("%s doesn't know Alice", name)
		}
	}
	if c.V.Creatures[bid] == nil {
		t.Fatal("Carl doesn't know Bob")
	}
	add := func(code string) {
		t.Helper()
		var e error
		w.onQueue(func(*world.Game) { e = w.s.Scripts.TalkActions.Interface().State().DoString(code) })
		if e != nil {
			t.Fatal(e)
		}
		w.settle()
	}
	check := func(cl *testclient.Game, start int, id uint32, emblem uint8) {
		t.Helper()
		h := cl.Hist[start:]
		requireGameEventSequence(t, "update", h, func(e testclient.Event) bool { return e.Op == 0x6C && e.ID == id }, func(e testclient.Event) bool { return e.Op == 0x6A && e.Thing != nil && e.Thing.Creature == id })
		if cr := cl.V.Creatures[id]; cr == nil || cr.Emblem != emblem {
			t.Errorf("Creature %d emblem=%+v want %d", id, cr, emblem)
		}
	}
	sb, sc := len(b.Hist), len(c.Hist)
	add(`assert(doGuildAddEnemy(1,2,7,0)==1)`)
	check(b, sb, aid, uint8(enums.EMBLEM_RED))
	check(c, sc, aid, uint8(enums.EMBLEM_BLUE))
	rejectMatchingGameEvents(t, "Bob does not change", c.Hist[sc:], func(e testclient.Event) bool { return e.Op == 0x6A && e.Thing != nil && e.Thing.Creature == bid })
	sa, sc := len(a.Hist), len(c.Hist)
	add(`assert(doGuildAddEnemy(2,1,7,1)==1)`)
	check(a, sa, bid, uint8(enums.EMBLEM_RED))
	check(c, sc, bid, uint8(enums.EMBLEM_BLUE))
}

func TestGuildWarEndsOnDecidingFragSQLite(t *testing.T) {
	w, dice := startObservedDuel(t, "useFragHandler = true\n", nil, func(t *testing.T, d *sql.DB) { seedGuildWarFixture(t, d, true) }, map[combatRollKey][]int32{{1, 100, tools.DistroUniform}: {100}, {0, 22, tools.DistroNormal}: {20}, {0, 100, tools.DistroUniform}: {100}})
	a, b, c := w.clients["Alice"], w.clients["Bob"], w.clients["Carol"]
	for _, cl := range []*testclient.Game{a, b} {
		if err := cl.RequestChannels(); err != nil {
			t.Fatal(err)
		}
		if _, err := cl.WaitOp(0xAB, 3*time.Second); err != nil {
			t.Fatal(err)
		}
		if err := cl.OpenChannel(0); err != nil {
			t.Fatal(err)
		}
		if _, err := cl.WaitOp(0xAC, 3*time.Second); err != nil {
			t.Fatal(err)
		}
	}
	w.settle()
	startC := len(c.Hist)
	aid := a.V.Self
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("Alice: %s; rolls: %v", formatGameEventHistory(a.Hist), dice.seen())
		}
	})
	w.strikeDuelOpponent(dice)
	w.settle()
	var locked bool
	var skull enums.Skulls
	w.onQueue(func(g *world.Game) { p := g.PlayerByName("Alice"); locked = p.IsPzLocked(); skull = p.Skull() })
	if !locked || skull != enums.SKULL_NONE {
		t.Errorf("attacker locked=%v skull=%d", locked, skull)
	}
	rejectMatchingGameEvents(t, "no skull update for the observer", c.Hist[startC:], func(e testclient.Event) bool { return e.Op == 0x90 && e.ID == aid })
	requireGameEventSequence(t, "victory broadcast", c.Hist[startC:], func(e testclient.Event) bool {
		return e.Op == 0xB4 && e.Text == "Alpha has just won the war against Beta."
	})
	for _, check := range []struct {
		query string
		want  int
	}{
		{"SELECT status FROM guild_wars WHERE id=7", 5},
		{"SELECT balance FROM guilds WHERE id=1", 200},
		{"SELECT COUNT(*) FROM player_deaths WHERE player_id=21", 1},
		{"SELECT COUNT(*) FROM killers WHERE war=7", 1},
		{"SELECT COUNT(*) FROM guild_kills", 0},
	} {
		var got int
		if err := w.db.QueryRow(check.query).Scan(&got); err != nil {
			t.Fatalf("%s: %v", check.query, err)
		}
		if got != check.want {
			t.Errorf("%s = %d, want %d", check.query, got, check.want)
		}
	}
}

// Seed the isolated database before starting either client session.
func startGuildWarMySQLFixture(t *testing.T, active bool) (*observedGameFixture, *scriptedCombatRolls) {
	fixture := openMySQLTestDatabase(t, "TFS3777_WAR_MYSQL", "tfs_war_fixture")
	db := fixture.db
	seedAlice(t, db)
	env := newReservedEnv(t, combatTestConfig+fixture.config+"useFragHandler = true\n")
	s, done := startRun(t, env)
	t.Cleanup(func() {
		s.Shutdown()
		select {
		case e := <-done:
			if e != nil {
				t.Error(e)
			}
		case <-time.After(10 * time.Second):
			t.Error("server did not stop")
		}
	})
	w := &observedGameFixture{t: t, players: map[string]gameTestCharacter{}}
	w.gameSessionFixture = &gameSessionFixture{s: s, db: db, port: env.ports[1], clients: map[string]*testclient.Game{}}
	var players []gameTestCharacter
	clockStart := time.Now()
	w.onQueue(func(g *world.Game) {
		g.Now = func() int64 { return 1700000000000 + time.Since(clockStart).Milliseconds() }
		players = placeChatTestCharacters(chatTestMage, chatTestNovice, chatTestNovice)(s)
	})
	if len(players) != 3 {
		t.Fatal("no tiles for scenery")
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, e := db.Exec(q, args...); e != nil {
			t.Fatal(e)
		}
	}
	exec("UPDATE players SET vocation=4,level=20,mana=50,manamax=50,posx=?,posy=?,posz=? WHERE id=11", players[0].pos.X, players[0].pos.Y, players[0].pos.Z)
	for i, name := range []string{"Bob", "Carl"} {
		id := 21 + i
		p := players[i+1]
		exec("INSERT INTO accounts (id,name,password,premdays,lastday,group_id) VALUES (?,?,'pw',30,?,1)", id, fmt.Sprintf("tester%d", id), time.Now().Unix()/86400)
		hp := 400
		if active && i == 0 {
			hp = 10
		}
		exec("INSERT INTO players (id,name,world_id,group_id,account_id,level,vocation,health,healthmax,experience,looktype,town_id,posx,posy,posz,conditions,cap,sex,rank_id,mana,manamax,maglevel) VALUES (?,?,0,1,?,20,4,?,400,98800,128,1,?,?,?,X'',600,1,0,90,90,2)", id, name, id, hp, p.pos.X, p.pos.Y, p.pos.Z)
	}
	exec("INSERT INTO player_storage (player_id,`key`,value) VALUES (11,30001,'1'),(21,30001,'1'),(22,30001,'1')")
	if active {
		exec("INSERT INTO player_items (player_id,sid,pid,itemtype,count,attributes) VALUES (11,101,?,2376,1,X'')", int(world.SLOT_RIGHT))
		exec("UPDATE player_skills SET count=25 WHERE player_id=21 AND skillid=2")
	}
	seedGuildWarFixture(t, db, active)
	if active && os.Getenv("TFS3777_WAR_CONTINUES") == "1" {
		exec("UPDATE guild_wars SET frags=3 WHERE id=7")
	}
	if active {
		exec("UPDATE guilds SET balance=1000 WHERE id=1")
	}
	for i, name := range []string{"Alice", "Bob", "Carl"} {
		w.players[name] = players[i]
		w.login(name)
	}
	w.settle()
	dice := &scriptedCombatRolls{want: map[combatRollKey][]int32{{1, 100, tools.DistroUniform}: {100}, {0, 22, tools.DistroNormal}: {20}, {0, 100, tools.DistroUniform}: {100}}}
	w.onQueue(func(g *world.Game) { g.CombatRandom = dice.roll })
	return w, dice
}

func TestGuildWarEndsOnDecidingFragMariaDB860(t *testing.T) {
	w, dice := startGuildWarMySQLFixture(t, true)
	a, b, c := w.clients["Alice"], w.clients["Bob"], w.clients["Carl"]
	for _, cl := range []*testclient.Game{a, b} {
		if err := cl.RequestChannels(); err != nil {
			t.Fatal(err)
		}
		if _, err := cl.WaitOp(0xAB, 3*time.Second); err != nil {
			t.Fatal(err)
		}
		if err := cl.OpenChannel(0); err != nil {
			t.Fatal(err)
		}
		if _, err := cl.WaitOp(0xAC, 3*time.Second); err != nil {
			t.Fatal(err)
		}
	}
	w.settle()
	startC := len(c.Hist)
	aid := a.V.Self
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("Alice: %s; rolls: %v", formatGameEventHistory(a.Hist), dice.seen())
		}
	})
	w.strikeDuelOpponent(dice)
	w.settle()
	var locked bool
	var skull enums.Skulls
	w.onQueue(func(g *world.Game) { p := g.PlayerByName("Alice"); locked = p.IsPzLocked(); skull = p.Skull() })
	if !locked || skull != enums.SKULL_NONE {
		t.Errorf("locked=%v skull=%d", locked, skull)
	}
	rejectMatchingGameEvents(t, "without 0x90 to Alice", c.Hist[startC:], func(e testclient.Event) bool { return e.Op == 0x90 && e.ID == aid })
	if os.Getenv("TFS3777_WAR_CONTINUES") != "1" {
		requireGameEventSequence(t, "victory", c.Hist[startC:], func(e testclient.Event) bool {
			return e.Op == 0xB4 && e.Text == "Alpha has just won the war against Beta."
		})
	}
	var deaths, killers, frags int
	for _, q := range []struct {
		dst *int
		sql string
	}{{&deaths, "SELECT COUNT(*) FROM player_deaths"}, {&killers, "SELECT COUNT(*) FROM killers WHERE war=7"}, {&frags, "SELECT COUNT(*) FROM guild_kills"}} {
		if err := w.db.QueryRow(q.sql).Scan(q.dst); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("deaths=%d killers.war7=%d guild_kills=%d", deaths, killers, frags)
	var status, balance int
	for _, q := range []struct {
		dest *int
		sql  string
	}{{&status, "SELECT status FROM guild_wars WHERE id=7"}, {&balance, "SELECT balance FROM guilds WHERE id=1"}} {
		if err := w.db.QueryRow(q.sql).Scan(q.dest); err != nil {
			t.Fatal(err)
		}
	}
	if deaths != 1 || killers != 1 {
		t.Errorf("deaths=%d killers.war7=%d", deaths, killers)
	}
	if os.Getenv("TFS3777_WAR_CONTINUES") == "1" {
		var n int
		if err := w.db.QueryRow("SELECT COUNT(*) FROM guild_kills g JOIN player_deaths d ON d.id=g.death_id WHERE g.guild_id=1 AND g.war_id=7 AND d.player_id=21").Scan(&n); err != nil {
			t.Fatal(err)
		}
		if status != 1 || balance != 1000 || frags != 1 || n != 1 {
			t.Errorf("continues: status=%d balance=%d fragments=%d linked=%d", status, balance, frags, n)
		}
	} else if status != 5 || balance != 1200 || frags != 0 {
		t.Errorf("closed: status=%d balance=%d guild_kills=%d", status, balance, frags)
	}
}
