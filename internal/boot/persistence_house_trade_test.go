// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

type houseTradeScriptFixtures struct {
	world.GameScripts
	def *datapack.NpcType
}

func (h *houseTradeScriptFixtures) LoadNPC(n *world.NPC, d *datapack.NpcType) bool {
	if d.Name() == "Lua82Example Merchant" {
		d = h.def
	}
	return h.GameScripts.LoadNPC(n, d)
}

func startGuildHallSQLiteFixture(t *testing.T, hallXML string) *observedGameFixture {
	t.Helper()
	env := newGameplayEnv(t, combatTestConfig+"\nguildHalls = true\nhouseRentPeriod = 'never'\nbuyableAndSellableHouses = true\n")
	env.opts.beforeLoadSpawns = func(_ *Server, hdr *otbm.Header) { hdr.HouseFile = hallXML }
	d, err := sql.Open("sqlite", env.dbFile)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	seedAlice(t, d)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := d.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO accounts (id,name,password,premdays,lastday,group_id) VALUES (21,'tester21','pw',30,?,1)`, time.Now().Unix()/86400)
	exec(`INSERT INTO players (id,name,world_id,group_id,account_id,level,vocation,health,healthmax,experience,looktype,town_id,posx,posy,posz,conditions,cap,sex,rank_id,mana,manamax,maglevel) VALUES (21,'Bob',0,1,21,20,4,400,400,5000,128,1,110,364,5,X'',500,1,0,90,90,2)`)
	exec(`INSERT INTO player_storage (player_id,key,value) VALUES (11,30001,'1'),(21,30001,'1')`)
	exec(`INSERT INTO player_items (player_id,sid,pid,itemtype,count,attributes) VALUES (11,101,3,1988,1,X''),(21,102,3,1988,1,X''),(21,300,102,2148,1,X'')`)
	seedGuildWarFixture(t, d, false)
	exec(`INSERT INTO houses (id,world_id,owner,name) VALUES (30,0,1,'Hilltop Hall')`)
	s, done := startRun(t, env)
	var once sync.Once
	stop := func() {
		once.Do(func() {
			s.Shutdown()
			select {
			case err := <-done:
				if err != nil {
					t.Error(err)
				}
			case <-time.After(10 * time.Second):
				t.Error("server did not stop")
			}
		})
	}
	t.Cleanup(stop)
	w := &observedGameFixture{t: t, players: map[string]gameTestCharacter{}}
	w.gameSessionFixture = &gameSessionFixture{s: s, db: d, port: env.ports[1], clients: map[string]*testclient.Game{}, stop: stop}
	var players []gameTestCharacter
	w.onQueue(func(g *world.Game) {
		players = placeObservedGameCharacters(levelEightKnight, levelEightKnight, nil, nil)(s)
	})
	if len(players) != 2 {
		t.Fatal("without tiles for Alice and Bob")
	}
	for i, id := range []int{11, 21} {
		p := players[i]
		exec(`UPDATE players SET vocation=?,level=?,health=400,healthmax=400,mana=?,manamax=?,maglevel=?,posx=?,posy=?,posz=? WHERE id=?`, p.voc, p.level, p.mana, p.mana, p.maglevel, p.pos.X, p.pos.Y, p.pos.Z, id)
	}
	players[0].name, players[1].name = "Alice", "Bob"
	for _, p := range players {
		w.players[p.name] = p
		w.login(p.name)
	}
	w.settle()
	return w
}

func TestHouseTradeCompletionSQLite860(t *testing.T) { exerciseHouseTradeSQLite(t, false) }

func TestHouseTradeCancellationSQLite860(t *testing.T) { exerciseHouseTradeSQLite(t, true) }

func exerciseHouseTradeSQLite(t *testing.T, cancel bool) {
	alice, beto := levelEightKnight, levelEightKnight
	alice.items = [][3]int{{int(world.SLOT_BACKPACK), 1988, 1}}
	beto.id, beto.name = 21, "Beto"
	beto.items = [][3]int{{int(world.SLOT_BACKPACK), 1988, 1}}
	place := placeObservedGameCharacters(alice, beto, nil, nil)
	w := startObservedGame(t, observedGameConfig{config: "\nhouseRentPeriod = 'never'\nbuyableAndSellableHouses = true\n", place: func(s *Server) []gameTestCharacter {
		ps := place(s)
		if ps != nil {
			ps[1].name = "Beto"
		}
		return ps
	}, preBoot: func(t *testing.T, d *sql.DB) {
		execFixtureSQL(t, d, `INSERT INTO houses (id,world_id,owner,name) VALUES (95,0,11,'Snowcapped Street 2')`)
	}, seed: func(t *testing.T, d *sql.DB) {
		execFixtureSQL(t, d, `INSERT INTO player_items (player_id,sid,pid,itemtype,count,attributes) VALUES (21,300,102,2148,1,X'')`)
	}})

	verifyPersistedHouseTrade(t, w, "Beto", 95, 11, 21, "house", "Snowcapped Street 2", cancel)
	if cancel {
		return
	}
	var seq int
	var dbname, filename string
	if err := w.db.QueryRow(`PRAGMA database_list`).Scan(&seq, &dbname, &filename); err != nil {
		t.Fatal(err)
	}
	w.stop()
	env := newGameplayEnv(t, fmt.Sprintf("\n%s\nsqlFile = %q\nhouseRentPeriod = 'never'\n", combatTestConfig, filename))
	s, done := startRun(t, env)
	t.Cleanup(func() {
		s.Shutdown()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(10 * time.Second):
			t.Error("server did not stop")
		}
	})
	reloaded := &observedGameFixture{t: t, gameSessionFixture: &gameSessionFixture{s: s}}
	var owner uint32
	reloaded.onQueue(func(g *world.Game) { owner = g.HouseByID(95).Owner() })
	if owner != 21 {
		t.Fatalf("owner after recharge=%d", owner)
	}
}

func verifyPersistedHouseTrade(t *testing.T, w *observedGameFixture, buyer string, houseID, oldOwner, newOwner uint32, kind, name string, cancel bool) {
	t.Helper()
	a, b := w.clients["Alice"], w.clients[buyer]
	if err := a.Say(1, "alana grav "+buyer); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Wait(func(e testclient.Event) bool { return e.Op == 0x7D }, 4*time.Second); err != nil {
		t.Fatalf("document: %v; %s", err, formatGameEventHistory(a.Hist))
	}
	bag := gameTestItemSprite(w.gameSessionFixture, 1988)
	coin := gameTestItemSprite(w.gameSessionFixture, 2148)
	if err := b.UseItem(testclient.InventoryPos(3), bag, 0, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Wait(func(e testclient.Event) bool { return e.Op == 0x6E }, 4*time.Second); err != nil {
		t.Fatalf("backpack: %v", err)
	}
	if err := b.RequestTrade(testclient.ContainerPos(3, 0), coin, 0, a.V.Self); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Wait(func(e testclient.Event) bool { return e.Op == 0x7D }, 4*time.Second); err != nil {
		t.Fatalf("Currency: %v; %s", err, formatGameEventHistory(b.Hist))
	}

	if err := b.LookInTrade(true, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Wait(func(e testclient.Event) bool {
		return e.Op == 0xB4 && strings.Contains(e.Text, "It is a "+kind+" transfer document for '"+name+"'.")
	}, 4*time.Second); err != nil {
		t.Fatalf("Document description: %v; %s", err, formatGameEventHistory(b.Hist))
	}
	if err := a.AcceptTrade(); err != nil {
		t.Fatal(err)
	}
	w.settle()
	var owner uint32
	w.onQueue(func(g *world.Game) { owner = g.HouseByID(houseID).Owner() })
	if owner != oldOwner {
		t.Fatalf("first accepted changed owner to %d", owner)
	}

	if cancel {
		startA, startB := len(a.Hist), len(b.Hist)
		if err := b.CloseTrade(); err != nil {
			t.Fatal(err)
		}
		if _, err := b.Wait(func(e testclient.Event) bool { return e.Op == 0x7F }, 4*time.Second); err != nil {
			t.Fatalf("Cancellation: %v", err)
		}
		if _, err := a.WaitOp(0x7F, 4*time.Second); err != nil {
			t.Fatalf("seller's cancellation: %v", err)
		}
		w.settle()
		for name, events := range map[string][]testclient.Event{"Alice": a.Hist[startA:], buyer: b.Hist[startB:]} {
			found := false
			for _, e := range events {
				if e.Op == 0xB4 && e.Text == "Trade cancelled." {
					found = true
				}
			}
			if !found {
				t.Fatalf("%s no cancellation message: %s", name, formatGameEventHistory(events))
			}
		}
		var buyerCoins uint32
		w.onQueue(func(g *world.Game) {
			owner = g.HouseByID(houseID).Owner()
			buyerCoins = g.PlayerByName(buyer).ItemCount(2148, -1)
		})
		if owner != oldOwner || buyerCoins != 1 {
			t.Fatalf("cancellation owner=%d coin buyer=%d", owner, buyerCoins)
		}
		var stored uint32
		if err := w.db.QueryRow(`SELECT owner FROM houses WHERE id=? AND world_id=0`, houseID).Scan(&stored); err != nil || stored != oldOwner {
			t.Fatalf("Cancellation SQL=%d error=%v", stored, err)
		}
		return
	}
	if err := b.AcceptTrade(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Wait(func(e testclient.Event) bool { return e.Op == 0x7F }, 4*time.Second); err != nil {
		t.Fatalf("Conclusion: %v; %s", err, formatGameEventHistory(b.Hist))
	}
	if _, err := a.WaitOp(0x7F, 4*time.Second); err != nil {
		t.Fatalf("Seller's conclusion: %v", err)
	}
	w.settle()
	var coins, buyerDocs uint32
	w.onQueue(func(g *world.Game) {
		owner = g.HouseByID(houseID).Owner()
		coins = g.PlayerByName("Alice").ItemCount(2148, -1)
		buyerDocs = g.PlayerByName(buyer).ItemCount(uint16(enums.ITEM_HOUSE_TRANSFER), -1)
	})
	if owner != newOwner || coins != 1 || buyerDocs != 0 {
		t.Fatalf("Owner=%d coins seller=%d documents buyer=%d", owner, coins, buyerDocs)
	}
	var stored uint32
	if err := w.db.QueryRow(`SELECT owner FROM houses WHERE id=? AND world_id=0`, houseID).Scan(&stored); err != nil || stored != newOwner {
		t.Fatalf("Owner SQL=%d error=%v", stored, err)
	}
}

func TestHouseTradeCompletionMariaDB860(t *testing.T) { exerciseHouseTradeMariaDB(t, false) }

func TestHouseTradeCancellationMariaDB860(t *testing.T) { exerciseHouseTradeMariaDB(t, true) }

func exerciseHouseTradeMariaDB(t *testing.T, cancel bool) {
	w, sqlConfig := startGuildHallMySQLFixture(t, false, "")
	var ok bool
	w.onQueue(func(g *world.Game) {
		ok, _ = g.SetHouseOwner(95, 11, false)
		a, b := g.PlayerByName("Alice"), g.PlayerByName("Bob")
		var buyerBag *world.Item
		for _, p := range []*world.Player{a, b} {
			bag := g.CreateItem(1988, 1)
			if p == b {
				buyerBag = bag
			}
			ret, added := g.AddPlayerItem(p, bag, false, world.SLOT_BACKPACK)
			if ret != enums.RET_NOERROR || !added {
				ok = false
			}
		}
		ret, added := g.AddContainerItem(buyerBag, g.CreateItem(2148, 1))
		if ret != enums.RET_NOERROR || !added {
			ok = false
		}
	})
	if !ok {
		t.Fatal("house mass, backpacks or currency failed")
	}
	w.settle()
	verifyPersistedHouseTrade(t, w, "Bob", 95, 11, 21, "house", "Snowcapped Street 2", cancel)
	if !cancel {
		verifyReloadedHouseOwnerMariaDB(t, w, 95, 21, "", sqlConfig)
	}
}

// Minimal XML overrides only house 30 metadata; use the original map.
func TestGuildHallTradeTransfersOwnershipSQLite860(t *testing.T) {
	file := filepath.Join(t.TempDir(), "hall.xml")
	if err := os.WriteFile(file, []byte(`<houses><house name="Hilltop Hall" houseid="30" entryx="193" entryy="405" entryz="5" rent="0" townid="2" size="158" guildhall="1"/></houses>`), 0600); err != nil {
		t.Fatal(err)
	}
	w := startGuildHallSQLiteFixture(t, file)
	var ok bool
	w.onQueue(func(g *world.Game) {
		ok = g.HouseByID(30).IsGuild() && g.HouseByID(30).Owner() == 1
	})
	if !ok {
		t.Fatal("unenabled hall or owner not sown")
	}
	w.settle()

	verifyPersistedHouseTrade(t, w, "Bob", 30, 1, 2, "guild hall", "Hilltop Hall", false)
	var seq int
	var dbname, filename string
	if err := w.db.QueryRow(`PRAGMA database_list`).Scan(&seq, &dbname, &filename); err != nil {
		t.Fatal(err)
	}
	w.stop()
	env := newGameplayEnv(t, fmt.Sprintf("\n%s\nsqlFile = %q\nguildHalls = true\nhouseRentPeriod = 'never'\n", combatTestConfig, filename))
	env.opts.beforeLoadSpawns = func(_ *Server, hdr *otbm.Header) { hdr.HouseFile = file }
	server, done := startRun(t, env)
	t.Cleanup(func() {
		server.Shutdown()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(10 * time.Second):
			t.Error("server did not stop")
		}
	})
	reloaded := &observedGameFixture{t: t, gameSessionFixture: &gameSessionFixture{s: server}}
	var owner uint32
	var isHall bool
	reloaded.onQueue(func(g *world.Game) {
		owner = g.HouseByID(30).Owner()
		isHall = g.HouseByID(30).IsGuild()
	})
	if owner != 2 || !isHall {
		t.Fatalf("recharge hall: owner=%d hall=%v", owner, isHall)
	}
}

func TestGuildHallTradeTransfersOwnershipMariaDB860(t *testing.T) {
	file := filepath.Join(t.TempDir(), "hall.xml")
	if err := os.WriteFile(file, []byte(`<houses><house name="Hilltop Hall" houseid="30" entryx="193" entryy="405" entryz="5" rent="0" townid="2" size="158" guildhall="1"/></houses>`), 0600); err != nil {
		t.Fatal(err)
	}
	w, sqlConfig := startGuildHallMySQLFixture(t, false, file)
	var ok bool
	w.onQueue(func(g *world.Game) {
		if !g.HouseByID(30).IsGuild() || g.HouseByID(30).Owner() != 1 {
			return
		}
		ok = true
		a, b := g.PlayerByName("Alice"), g.PlayerByName("Bob")
		var buyerBag *world.Item
		for _, p := range []*world.Player{a, b} {
			bag := g.CreateItem(1988, 1)
			if p == b {
				buyerBag = bag
			}
			ret, added := g.AddPlayerItem(p, bag, false, world.SLOT_BACKPACK)
			if ret != enums.RET_NOERROR || !added {
				ok = false
			}
		}
		ret, added := g.AddContainerItem(buyerBag, g.CreateItem(2148, 1))
		if ret != enums.RET_NOERROR || !added {
			ok = false
		}
	})
	if !ok {
		t.Fatal("unenabled hall or invalid mass")
	}
	w.settle()
	verifyPersistedHouseTrade(t, w, "Bob", 30, 1, 2, "guild hall", "Hilltop Hall", false)
	verifyReloadedHouseOwnerMariaDB(t, w, 30, 2, file, sqlConfig)
}

func verifyReloadedHouseOwnerMariaDB(t *testing.T, w *observedGameFixture, houseID, want uint32, hallXML, sqlConfig string) {
	t.Helper()
	w.stop()
	cfg := combatTestConfig + sqlConfig + "guildHalls = true\nhouseRentPeriod = 'never'\n"
	env := newReservedEnv(t, cfg)
	if hallXML != "" {
		env.opts.beforeLoadSpawns = func(_ *Server, hdr *otbm.Header) { hdr.HouseFile = hallXML }
	}
	server, done := startRun(t, env)
	t.Cleanup(func() {
		server.Shutdown()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(10 * time.Second):
			t.Error("server did not stop")
		}
	})
	reloaded := &observedGameFixture{t: t, gameSessionFixture: &gameSessionFixture{s: server}}
	var owner uint32
	var isHall bool
	reloaded.onQueue(func(g *world.Game) {
		owner = g.HouseByID(houseID).Owner()
		isHall = g.HouseByID(houseID).IsGuild()
	})
	if owner != want || (hallXML != "" && !isHall) {
		t.Fatalf("MariaDB charging: owner=%d expected=%d hall=%v", owner, want, isHall)
	}
}

func startGuildHallMySQLFixture(t *testing.T, active bool, hallXML string) (*observedGameFixture, string) {
	t.Helper()
	fixture := openMySQLTestDatabase(t, "TFS3777_WAR_MYSQL", "tfs_war_fixture")
	db := fixture.db
	seedAlice(t, db)
	if hallXML != "" {
		if _, err := db.Exec("INSERT INTO accounts (id,name,password,premdays,lastday,group_id) VALUES (21,'tester21','pw',30,?,1)", time.Now().Unix()/86400); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("INSERT INTO players (id,name,world_id,group_id,account_id,level,vocation,health,healthmax,experience,looktype,town_id,posx,posy,posz,conditions,cap,sex,rank_id,mana,manamax,maglevel) VALUES (21,'Bob',0,1,21,20,4,400,400,98800,128,1,110,364,5,X'',600,1,0,90,90,2)"); err != nil {
			t.Fatal(err)
		}
		seedGuildWarFixture(t, db, false)
		if _, err := db.Exec("INSERT INTO houses (id,world_id,owner,name) VALUES (30,0,1,'Hilltop Hall')"); err != nil {
			t.Fatal(err)
		}
	}
	env := newReservedEnv(t, combatTestConfig+fixture.config+"useFragHandler = true\nguildHalls = true\n")
	if hallXML != "" {
		env.opts.beforeLoadSpawns = func(_ *Server, hdr *otbm.Header) { hdr.HouseFile = hallXML }
	}
	s, done := startRun(t, env)
	var once sync.Once
	stop := func() {
		once.Do(func() {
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
	}
	t.Cleanup(stop)
	w := &observedGameFixture{t: t, players: map[string]gameTestCharacter{}}
	w.gameSessionFixture = &gameSessionFixture{s: s, db: db, port: env.ports[1], clients: map[string]*testclient.Game{}, stop: stop}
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
		hp := 400
		if active && i == 0 {
			hp = 10
		}
		if hallXML != "" && i == 0 {
			exec("UPDATE players SET posx=?,posy=?,posz=? WHERE id=21", p.pos.X, p.pos.Y, p.pos.Z)
		} else {
			exec("INSERT INTO accounts (id,name,password,premdays,lastday,group_id) VALUES (?,?,'pw',30,?,1)", id, fmt.Sprintf("tester%d", id), time.Now().Unix()/86400)
			exec("INSERT INTO players (id,name,world_id,group_id,account_id,level,vocation,health,healthmax,experience,looktype,town_id,posx,posy,posz,conditions,cap,sex,rank_id,mana,manamax,maglevel) VALUES (?,?,0,1,?,20,4,?,400,98800,128,1,?,?,?,X'',600,1,0,90,90,2)", id, name, id, hp, p.pos.X, p.pos.Y, p.pos.Z)
		}
	}
	exec("INSERT INTO player_storage (player_id,`key`,value) VALUES (11,30001,'1'),(21,30001,'1'),(22,30001,'1')")
	if active {
		exec("INSERT INTO player_items (player_id,sid,pid,itemtype,count,attributes) VALUES (11,101,?,2376,1,X'')", int(world.SLOT_RIGHT))
		exec("UPDATE player_skills SET count=25 WHERE player_id=21 AND skillid=2")
	}
	if hallXML == "" {
		seedGuildWarFixture(t, db, active)
	}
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
	return w, fixture.config
}
