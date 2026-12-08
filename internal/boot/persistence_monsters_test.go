// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"database/sql"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

func TestMonsterDeathInGuildWarPersistsMariaDB860(t *testing.T) {
	active := true
	fixture := openMySQLTestDatabase(t, "TFS3777_WAR_MYSQL", "tfs_war_fixture")
	db := fixture.db
	seedAlice(t, db)
	env := newReservedEnv(t, combatTestConfig+fixture.config+"useFragHandler = true\ndeathListEnabled=true\ndeathAssistCount=1\ndeathListRequiredTime=60000\nrateMonsterAttack=1\n")
	file := filepath.Join(env.dir, "spawns.xml")
	if err := os.WriteFile(file, []byte("<spawns/>"), 0600); err != nil {
		t.Fatal(err)
	}
	env.opts.beforeLoadSpawns = func(_ *Server, hdr *otbm.Header) { hdr.SpawnFile = file }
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
	var ratTile position.Position
	clockStart := time.Now()
	w.onQueue(func(g *world.Game) {
		g.Now = func() int64 { return 1700000000000 + time.Since(clockStart).Milliseconds() }
		clean := unoccupiedCombatTile(s)
		x, y, z, ok := findCombatFixtureTile(s, func(x, y, z int32) bool {
			return clean(x, y, z) && clean(x+1, y, z) && clean(x+2, y, z) && clean(x, y+1, z)
		})
		if ok {
			ratTile = gameTestPosition(x+2, y, z)
			players = []gameTestCharacter{{voc: 4, level: 20, mana: 50, pos: gameTestPosition(x, y, z)}, {id: 21, name: "Bob", voc: 4, level: 20, mana: 90, hp: 10, pos: gameTestPosition(x+1, y, z)}, {id: 22, name: "Carl", voc: 4, level: 20, mana: 50, pos: gameTestPosition(x, y+1, z)}}
		}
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
	checkGuildWarKillPersistence(t, w, ratTile, true)
}

func TestMonsterDeathInGuildWarPersistsSQLite860(t *testing.T) {
	var ratTile position.Position
	w := startObservedGame(t, observedGameConfig{config: "useFragHandler=true\ndeathListEnabled=true\ndeathAssistCount=1\ndeathListRequiredTime=60000\nrateMonsterAttack=1\n", noAmbientSpawns: true,
		place: func(s *Server) []gameTestCharacter {
			clean := unoccupiedCombatTile(s)
			x, y, z, ok := findCombatFixtureTile(s, func(x, y, z int32) bool {
				return clean(x, y, z) && clean(x+1, y, z) && clean(x+2, y, z) && clean(x, y+1, z)
			})
			if !ok {
				return nil
			}
			ratTile = gameTestPosition(x+2, y, z)
			return []gameTestCharacter{{voc: 4, level: 20, mana: 50, pos: gameTestPosition(x, y, z), items: [][3]int{{int(world.SLOT_RIGHT), 2376, 1}}}, {id: 21, name: "Bob", voc: 4, level: 20, mana: 90, hp: 10, pos: gameTestPosition(x+1, y, z)}, {id: 22, name: "Carol", voc: 4, level: 20, mana: 50, pos: gameTestPosition(x, y+1, z)}}
		}, seed: func(t *testing.T, d *sql.DB) {
			execFixtureSQL(t, d, `UPDATE players SET healthmax=330,manamax=95,cap=600,experience=98800,maglevel=2,sex=1,town_id=1 WHERE id=21`, `UPDATE player_skills SET count=25 WHERE player_id=21 AND skillid=2`)
			seedGuildWarFixture(t, d, true)
		}})
	checkGuildWarKillPersistence(t, w, ratTile, false)
}

func checkGuildWarKillPersistence(t *testing.T, w *observedGameFixture, ratTile position.Position, mysql bool) {
	t.Helper()
	var beforeKills, beforeEnemy, beforeStatus, fk int
	if err := w.db.QueryRow(`SELECT guild_kills,enemy_kills,status FROM guild_wars WHERE id=7`).Scan(&beforeKills, &beforeEnemy, &beforeStatus); err != nil {
		t.Fatal(err)
	}
	fkQuery := `PRAGMA foreign_keys`
	if mysql {
		fkQuery = `SELECT @@SESSION.foreign_key_checks`
	}
	if err := w.db.QueryRow(fkQuery).Scan(&fk); err != nil {
		t.Fatal(err)
	}
	t.Logf("foreign_keys=%d mysql=%v", fk, mysql)
	if mysql {
		var engine string
		if err := w.db.QueryRow(`SELECT ENGINE FROM information_schema.TABLES WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='guild_kills'`).Scan(&engine); err != nil || fk != 1 || engine != "InnoDB" {
			t.Fatalf("foreign keys=%d engine=%q: %v", fk, engine, err)
		}
	}
	dice := &scriptedCombatRolls{armed: true, want: map[combatRollKey][]int32{{0, 22, tools.DistroNormal}: {18, 0}, {1, 100, tools.DistroUniform}: {100}, {0, -10, tools.DistroNormal}: {-10}}}
	w.onQueue(func(g *world.Game) {
		g.CombatRandom = dice.roll
		g.MonsterRandom = func(lo, hi int32) int32 { return lo }
	})
	a, b := w.clients["Alice"], w.clients["Bob"]
	if err := a.Raw(0xA0, 1, 0, 0); err != nil {
		t.Fatal(err)
	}
	pkt := binary.LittleEndian.AppendUint32([]byte{0xA1}, b.V.Self)
	pkt = append(pkt, make([]byte, 8)...)
	if err := a.Raw(pkt...); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Wait(func(e testclient.Event) bool { return e.Op == 0xA0 && e.Stats != nil && e.Stats.Health == 1 }, 6*time.Second); err != nil {
		t.Fatalf("initial hit: %v; %s; RNG %v", err, formatGameEventHistory(b.Hist), dice.seen())
	}
	if err := a.Raw(0xA1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	var uid uint32
	var result world.MonsterCreateResult
	var wild bool
	w.onQueue(func(g *world.Game) {
		uid, result = g.CreateMonster("Rat", ratTile, false, false)
		c := g.CreatureByID(uid)
		wild = c != nil && c.Master() == nil
	})
	if result != world.MonsterPlaced || !wild {
		t.Fatalf("Rat uid=%d result=%v wild=%v", uid, result, wild)
	}
	if _, err := b.Wait(func(e testclient.Event) bool { return e.Op == 0x28 }, 30*time.Second); err != nil {
		t.Fatalf("death: %v; %s; RNG %v", err, formatGameEventHistory(b.Hist), dice.seen())
	}
	if !strings.Contains(formatGameEventHistory(b.Hist), "rat") {
		t.Fatalf("No attack message from the Rat on the wire: %s", formatGameEventHistory(b.Hist))
	}
	if err := b.Raw(0x14); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Wait(func(e testclient.Event) bool { return e.Op == 0x14 }, 3*time.Second); err != nil && !b.Closed {
		t.Logf("postmortem closure: %v", err)
	}
	_ = b.Close()
	p := w.players["Bob"]
	p.pos = testTemplePosition
	w.players["Bob"] = p
	w.login("Bob")
	var deathID int64
	if err := w.db.QueryRow(`SELECT id FROM player_deaths WHERE player_id=21 ORDER BY id DESC LIMIT 1`).Scan(&deathID); err != nil {
		t.Fatal(err)
	}
	rows, err := w.db.Query(`SELECT k.final_hit,k.war,COALESCE(e.name,''),COALESCE(p.player_id,0) FROM killers k LEFT JOIN environment_killers e ON e.kill_id=k.id LEFT JOIN player_killers p ON p.kill_id=k.id WHERE k.death_id=? ORDER BY k.final_hit DESC`, deathID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var final, war, pid int
		var name string
		if err := rows.Scan(&final, &war, &name, &pid); err != nil {
			t.Fatal(err)
		}
		got = append(got, fmt.Sprintf("%d/%d/%s/%d", final, war, name, pid))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(got) != "[1/0/a rat/0 0/7//11]" {
		t.Fatalf("death_id=%d killers=%v", deathID, got)
	}
	var count, gid, wid int
	if err := w.db.QueryRow(`SELECT COUNT(*),COALESCE(MAX(guild_id),0),COALESCE(MAX(war_id),0) FROM guild_kills WHERE death_id=?`, deathID).Scan(&count, &gid, &wid); err != nil {
		t.Fatal(err)
	}
	wantCount := 1
	if mysql {
		wantCount = 0
	}
	if count != wantCount || gid != 0 || wid != 0 {
		t.Fatalf("guild_kills=%d/%d/%d", count, gid, wid)
	}
	var kills, enemy, status int
	if err := w.db.QueryRow(`SELECT guild_kills,enemy_kills,status FROM guild_wars WHERE id=7`).Scan(&kills, &enemy, &status); err != nil {
		t.Fatal(err)
	}
	if kills != beforeKills || enemy != beforeEnemy || status != beforeStatus {
		t.Fatalf("War before %d/%d/%d after %d/%d/%d", beforeKills, beforeEnemy, beforeStatus, kills, enemy, status)
	}
}
