// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"database/sql"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/otb"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/world"
)

func TestMailReachesOfflineRecipientMySQL860(t *testing.T) {
	fixture := openMySQLTestDatabase(t, "TFS3777_MAIL_MYSQL", "tfs_mail_fixture")
	d := fixture.db
	env := newReservedEnv(t, combatTestConfig+fixture.config)
	seedAlice(t, d)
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
	var mailbox, locker position.Position
	var players []gameTestCharacter
	ready := make(chan bool, 1)
	if !s.Queue.Post(func() {
		place := placeObservedGameCharacters(levelEightKnight, levelEightKnight, [][2]int32{{1, 0}, {-1, -1}}, func(s *Server, x, y, z int32) {
			mailbox, locker = gameTestPosition(x+1, y, z), gameTestPosition(x-1, y-1, z)
			s.Game.AddTown(2, "Porto", mailbox)
			s.Game.AddTown(7, "Outra", locker)
			s.Game.Map.TileAt(mailbox).InternalAddItem(s.Game.CreateItem(2593, 1))
			box := s.Game.CreateItem(2589, 1)
			box.Attributes().SetInt("depotid", 2)
			s.Game.Map.TileAt(locker).InternalAddItem(box)
		})
		players = place(s)
		ready <- players != nil
	}) || !<-ready {
		t.Fatal("no tiles for fixture")
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := d.Exec(q, args...); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	today := time.Now().Unix() / 86400
	exec(`UPDATE players SET posx=?,posy=?,posz=? WHERE id=11`, players[0].pos.X, players[0].pos.Y, players[0].pos.Z)
	exec(`INSERT INTO accounts (id,name,password,premdays,lastday,group_id) VALUES (21,'tester21','pw',30,?,1)`, today)
	exec(`INSERT INTO players (id,name,world_id,group_id,account_id,level,vocation,health,healthmax,experience,looktype,town_id,posx,posy,posz,conditions,cap,sex,rank_id,mana,manamax,maglevel) VALUES (21,'Bob',0,1,21,8,4,400,400,5000,128,1,?,?,?,X'',500,1,0,50,50,0)`, players[1].pos.X, players[1].pos.Y, players[1].pos.Z)
	exec("INSERT INTO player_storage (player_id,`key`,value) VALUES (11,30001,'1'),(21,30001,'1')")
	label := s.Game.CreateItem(2599, 1)
	label.Attributes().SetString("text", "Bob\nPorto")
	var attrs otb.PropWriteStream
	label.SerializeAttr(&attrs)
	exec(`INSERT INTO player_items (player_id,sid,pid,itemtype,count,attributes) VALUES (11,101,5,2595,1,X''),(11,200,101,2599,1,?),(11,201,101,1988,1,X''),(11,202,201,2148,37,X''),(21,101,5,2148,19,X'')`, attrs.Bytes())
	exec(`INSERT INTO player_depotitems (player_id,sid,pid,itemtype,count,attributes) VALUES (21,101,7,2589,1,X''),(21,102,101,2594,1,X''),(21,103,102,2148,8,X'')`)
	w := &observedGameFixture{t: t, players: map[string]gameTestCharacter{"Alice": players[0], "Bob": players[1]}}
	w.gameSessionFixture = &gameSessionFixture{s: s, db: d, port: env.ports[1], clients: map[string]*testclient.Game{}}
	a := w.login("Alice")
	w.settle()
	if err := a.ThrowFromSlot(5, mailbox, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Wait(func(e testclient.Event) bool { return e.Op == 0x6C && e.Pos == mailbox }, 3*time.Second); err != nil {
		t.Fatal(err)
	}
	w.onQueue(func(*world.Game) {})
	fresh, err := sql.Open("mysql", fixture.dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	var blob []byte
	if err := fresh.QueryRow(`SELECT l.attributes FROM player_depotitems l JOIN player_depotitems p ON l.pid=p.sid AND l.player_id=p.player_id WHERE l.player_id=21 AND l.itemtype=2599 AND p.itemtype=2596`).Scan(&blob); err != nil {
		t.Fatal(err)
	}
	loaded := s.Game.CreateItem(2599, 1)
	if !loaded.UnserializeAttr(otb.NewPropStream(blob)) {
		t.Fatal("invalid attributes")
	}
	if v, ok := loaded.Attributes().String("text"); !ok || v != "Bob\nPorto" {
		t.Fatalf("text=%q", v)
	}
	for _, q := range []string{
		`SELECT COUNT(*) FROM player_depotitems p JOIN player_depotitems r ON p.pid=r.sid AND p.player_id=r.player_id WHERE p.player_id=21 AND p.itemtype=2596 AND r.pid=2 AND r.itemtype=2589`,
		`SELECT COUNT(*) FROM player_depotitems coin JOIN player_depotitems bag ON coin.pid=bag.sid AND coin.player_id=bag.player_id JOIN player_depotitems p ON bag.pid=p.sid AND bag.player_id=p.player_id WHERE coin.player_id=21 AND coin.itemtype=2148 AND coin.count=37 AND bag.itemtype=1988 AND p.itemtype=2596`,
		`SELECT COUNT(*) FROM player_depotitems coin JOIN player_depotitems chest ON coin.pid=chest.sid AND coin.player_id=chest.player_id JOIN player_depotitems r ON chest.pid=r.sid AND chest.player_id=r.player_id WHERE coin.player_id=21 AND coin.itemtype=2148 AND coin.count=8 AND r.pid=7`,
		`SELECT COUNT(*) FROM player_items WHERE player_id=21 AND pid=5 AND itemtype=2148 AND count=19`,
	} {
		var n int
		if err := fresh.QueryRow(q).Scan(&n); err != nil || n != 1 {
			t.Fatalf("persistence: %s: n=%d err=%v", q, n, err)
		}
	}
	b := w.login("Bob")
	if err := b.UseAt(locker, 3497, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Wait(func(e testclient.Event) bool { return e.Op == 0x6E && e.CID == 3 }, 3*time.Second); err != nil {
		t.Fatal(err)
	}
	c := b.V.Containers[3]
	if c == nil || len(c.Items) != 2 || c.Items[0].ClientID != gameTestItemSprite(w.gameSessionFixture, 2596) || c.Items[1].ClientID != gameTestItemSprite(w.gameSessionFixture, 2594) {
		t.Fatalf("locker: %+v", c)
	}
}

// Deliver a parcel with children to offline Bob. Check persistence before login
// and the window after reload.
func TestMailReachesOfflineRecipientSQLite860(t *testing.T) {
	var mailbox, locker position.Position
	var labelAttrs []byte
	alice := levelEightKnight
	alice.items = [][3]int{{5, 2595, 1}}
	w := startObservedGame(t, observedGameConfig{
		login: []string{"Alice"},
		place: placeObservedGameCharacters(alice, levelEightKnight, [][2]int32{{1, 0}, {-1, -1}}, func(s *Server, x, y, z int32) {
			mailbox, locker = gameTestPosition(x+1, y, z), gameTestPosition(x-1, y-1, z)
			s.Game.AddTown(2, "Porto", mailbox)
			s.Game.AddTown(7, "Outra", locker)
			s.Game.Map.GetTile(x+1, y, z).InternalAddItem(s.Game.CreateItem(2593, 1))
			box := s.Game.CreateItem(2589, 1)
			box.Attributes().SetInt("depotid", 2)
			s.Game.Map.GetTile(x-1, y-1, z).InternalAddItem(box)
			label := s.Game.CreateItem(2599, 1)
			label.Attributes().SetString("text", "Bob\nPorto")
			var attrs otb.PropWriteStream
			label.SerializeAttr(&attrs)
			labelAttrs = attrs.Bytes()
		}),
		seed: func(t *testing.T, db *sql.DB) {
			t.Helper()
			statements := []struct {
				q    string
				args []any
			}{
				{`INSERT INTO player_items (player_id,sid,pid,itemtype,count,attributes) VALUES (11,200,101,2599,1,?)`, []any{labelAttrs}},
				{`INSERT INTO player_items (player_id,sid,pid,itemtype,count,attributes) VALUES (11,201,101,1988,1,X''), (11,202,201,2148,37,X'')`, nil},
				{`INSERT INTO player_items (player_id,sid,pid,itemtype,count,attributes) VALUES (21,101,5,2148,19,X'')`, nil},
				{`INSERT INTO player_depotitems (player_id,sid,pid,itemtype,count,attributes) VALUES (21,101,7,2589,1,X''), (21,102,101,2594,1,X''), (21,103,102,2148,8,X'')`, nil},
			}
			for _, s := range statements {
				if _, err := db.Exec(s.q, s.args...); err != nil {
					t.Fatal(err)
				}
			}
		},
	})
	a := w.clients["Alice"]
	if got := gameTestItemSprite(w.gameSessionFixture, 2595); got != 140 {
		t.Fatalf("sprite parcel = %d", got)
	}
	start := len(a.Hist)
	if err := a.ThrowFromSlot(5, mailbox, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Wait(func(e testclient.Event) bool { return e.Op == 0x6C && e.Pos == mailbox }, 3*time.Second); err != nil {
		t.Fatalf("Tile removal: %v", err)
	}
	w.settle()
	for _, e := range a.Hist[start:] {
		if e.Op == 0xB4 && e.Class == 25 && e.Text == "New mail has arrived." {
			t.Fatal("sender received postal notice")
		}
	}
	// The barrier waits for delivery, including the save.
	w.onQueue(func(*world.Game) {})
	db, err := sql.Open("sqlite", w.s.Config.String(config.SqlFile))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	var labelBlob []byte
	if err := db.QueryRow(`SELECT l.attributes FROM player_depotitems l JOIN player_depotitems p ON l.pid=p.sid AND l.player_id=p.player_id WHERE l.player_id=21 AND l.itemtype=2599 AND p.itemtype=2596`).Scan(&labelBlob); err != nil {
		t.Fatal(err)
	}
	label := w.s.Game.CreateItem(2599, 1)
	if !label.UnserializeAttr(otb.NewPropStream(labelBlob)) {
		t.Fatal("invalid tag attributes")
	}
	if text, ok := label.Attributes().String("text"); !ok || text != "Bob\nPorto" {
		t.Fatalf("Tag text = %q, present=%v", text, ok)
	}
	for _, q := range []string{
		`SELECT COUNT(*) FROM player_depotitems p JOIN player_depotitems r ON p.pid=r.sid AND p.player_id=r.player_id WHERE p.player_id=21 AND p.itemtype=2596 AND r.pid=2 AND r.itemtype=2589`,
		`SELECT COUNT(*) FROM player_depotitems l JOIN player_depotitems p ON l.pid=p.sid AND l.player_id=p.player_id WHERE l.player_id=21 AND l.itemtype=2599 AND p.itemtype=2596`,
		`SELECT COUNT(*) FROM player_depotitems coin JOIN player_depotitems bag ON coin.pid=bag.sid AND coin.player_id=bag.player_id JOIN player_depotitems p ON bag.pid=p.sid AND bag.player_id=p.player_id WHERE coin.player_id=21 AND coin.itemtype=2148 AND coin.count=37 AND bag.itemtype=1988 AND p.itemtype=2596`,
		`SELECT COUNT(*) FROM player_depotitems coin JOIN player_depotitems chest ON coin.pid=chest.sid AND coin.player_id=chest.player_id JOIN player_depotitems r ON chest.pid=r.sid AND chest.player_id=r.player_id WHERE coin.player_id=21 AND coin.itemtype=2148 AND coin.count=8 AND r.pid=7`,
		`SELECT COUNT(*) FROM player_items WHERE player_id=21 AND pid=5 AND itemtype=2148 AND count=19`,
	} {
		if err := db.QueryRow(q).Scan(&n); err != nil || n != 1 {
			t.Fatalf("persistence: %s: n=%d err=%v", q, n, err)
		}
	}
	b := w.login("Bob")
	if err := b.UseAt(locker, 3497, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Wait(func(e testclient.Event) bool { return e.Op == 0x6E && e.CID == 3 }, 3*time.Second); err != nil {
		t.Fatal(err)
	}
	c := b.V.Containers[3]
	if c == nil || len(c.Items) != 2 || c.Items[0].ClientID != gameTestItemSprite(w.gameSessionFixture, 2596) || c.Items[1].ClientID != gameTestItemSprite(w.gameSessionFixture, 2594) {
		t.Fatalf("reloaded locker: %+v", c)
	}
}
