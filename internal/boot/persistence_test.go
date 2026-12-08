// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/server/servertest"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
	"github.com/go-sql-driver/mysql"
)

func TestBankBalancePersistsAcrossRelogSQLite860(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		t.Run(fmt.Sprintf("bankSystem=%t", enabled), func(t *testing.T) {
			alice := levelEightKnight
			alice.items = [][3]int{{int(world.SLOT_BACKPACK), 1988, 1}}
			w := startObservedGame(t, observedGameConfig{
				config: fmt.Sprintf("\nbankSystem = %t\n", enabled),
				place:  placeObservedGameCharacters(alice, levelEightKnight, nil, nil),
				login:  []string{"Alice"},
				seed: func(t *testing.T, d *sql.DB) {
					execFixtureSQL(t, d, `UPDATE players SET balance=1000 WHERE id=11`,
						`INSERT INTO player_items (player_id,sid,pid,itemtype,count,attributes)
						VALUES (11,300,101,2152,1,X''),(11,301,101,2148,50,X'')`)
				},
			})
			c := w.clients["Alice"]
			playerID := c.V.Self
			check := func(luaCode string, wantBalance, wantMoney uint64) {
				t.Helper()
				var err error
				var balance, money uint64
				w.onQueue(func(g *world.Game) {
					p := g.PlayerByID(playerID)
					if p == nil {
						err = fmt.Errorf("player %d absent", playerID)
						return
					}
					if luaCode != "" {
						vm := w.s.Scripts.TalkActions.Interface()
						if !vm.ReserveEnv() {
							err = fmt.Errorf("environment Lua unavailable")
							return
						}
						defer vm.ReleaseEnv()
						err = vm.State().DoString(fmt.Sprintf("local cid=%d; %s", playerID, luaCode))
					}
					balance, money = p.Balance(), p.Money()
				})
				if err != nil {
					t.Fatal(err)
				}
				if balance != wantBalance || money != wantMoney {
					t.Fatalf("balance and coins = %d/%d, expected %d/%d", balance, money, wantBalance, wantMoney)
				}
			}
			logout := func() {
				t.Helper()
				if err := c.Logout(); err != nil {
					t.Fatal(err)
				}
				if err := c.ExpectClosed(5 * time.Second); err != nil {
					t.Fatal(err)
				}
			}

			var wantBalance, wantMoney uint64 = 1000, 150
			check("", wantBalance, wantMoney)
			if enabled {
				check(`assert(doPlayerDepositMoney(cid, 120) == true)`, 1120, 30)
				check(`assert(doPlayerWithdrawMoney(cid, 70) == true)`, 1050, 100)
				wantBalance, wantMoney = 1050, 100
				check(`assert(doPlayerDepositMoney(cid, 101) == false)
					assert(doPlayerWithdrawMoney(cid, 1051) == false)`, wantBalance, wantMoney)
			} else {
				check(`assert(getPlayerBalance(cid) == 0)
					assert(doPlayerDepositMoney(cid, 20) == false)
					assert(doPlayerWithdrawMoney(cid, 20) == false)`, wantBalance, wantMoney)
			}
			logout()
			w.onQueue(func(*world.Game) {}) // Wait for the save on the logout task.

			var balance, money uint64
			if err := w.db.QueryRow(`SELECT balance, (SELECT COALESCE(SUM(CASE itemtype
				WHEN 2148 THEN count WHEN 2152 THEN 100*count WHEN 2160 THEN 10000*count
				ELSE 0 END), 0) FROM player_items WHERE player_id=players.id)
				FROM players WHERE id=11`).Scan(&balance, &money); err != nil {
				t.Fatal(err)
			}
			if balance != wantBalance || money != wantMoney {
				t.Fatalf("SQLite: balance and coins = %d/%d, expected %d/%d", balance, money, wantBalance, wantMoney)
			}
			c = w.login("Alice")
			playerID = c.V.Self
			check("", wantBalance, wantMoney)
			logout()
		})
	}
}

func TestLogoutCommitsSaveWhenOnlineUpdateFails(t *testing.T) {
	s, env := removedStart(t)
	d, err := sql.Open("sqlite", env.dbFile)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })

	client := dialAlice(t, s, env.ports[1])
	var lastLogout int64
	var online int
	if err := d.QueryRow(`SELECT lastlogout, online FROM players WHERE id = 11`).Scan(&lastLogout, &online); err != nil {
		t.Fatal(err)
	}
	if lastLogout != 0 || online != 1 {
		t.Fatalf("before the logout: lastlogout=%d, online=%d", lastLogout, online)
	}

	const storageKey = 30002
	const storageValue = "73"
	if !removedOnQueue(t, s, func() bool {
		p := s.Game.PlayerByName("Alice")
		return p != nil && p.HasClient() && p.SetStorage(storageKey, storageValue)
	}) {
		t.Fatal("did not save storage in memory")
	}

	// The trigger rejects Alice's offline transition but permits the save UPDATE.
	if _, err := d.Exec(`CREATE TRIGGER reject_online_offline BEFORE UPDATE OF online ON players
		WHEN OLD.id = 11 AND OLD.online = 1 AND NEW.online = 0
		BEGIN SELECT RAISE(ABORT, 'offline update rejected'); END`); err != nil {
		t.Fatal(err)
	}
	if err := client.Logout(); err != nil {
		t.Fatal(err)
	}
	if err := client.ExpectClosed(5 * time.Second); err != nil {
		t.Fatalf("logout did not close the session: %v", err)
	}
	if removedOnQueue(t, s, func() bool { return s.Game.PlayerByName("Alice") != nil }) ||
		s.Status.IsOnline("Alice") {
		t.Error("Alice continued in the world after the logout")
	}

	var stored string
	err = d.QueryRow(`SELECT p.lastlogout, p.online,
		(SELECT value FROM player_storage WHERE player_id = p.id AND "key" = ?)
		FROM players AS p WHERE p.id = 11`, storageKey).Scan(&lastLogout, &online, &stored)
	if err != nil {
		t.Fatal(err)
	}
	if lastLogout <= 0 || online != 1 || stored != storageValue {
		t.Errorf("after logout: lastlogout=%d, online=%d, storage=%q", lastLogout, online, stored)
	}
	env.out.waitFor(t, 0, "Failed to update player online status player=Alice online=false", servertest.FailureWait(t))
	requireInOrder(t, env.out.String(),
		"offline update rejected",
		"Failed to update player online status player=Alice online=false",
	)
}

const secondLockerItemsSQL = " FROM player_depotitems item" +
	" JOIN player_depotitems locker ON item.player_id=locker.player_id AND item.pid=locker.sid" +
	" WHERE item.player_id=11 AND locker.pid=2 AND locker.itemtype=2589"

type mysqlTestDatabase struct {
	db     *sql.DB
	config string
	dsn    string
}

func openMySQLTestDatabase(t *testing.T, envKey, fixtureName string) mysqlTestDatabase {
	t.Helper()
	spec := os.Getenv(envKey)
	if spec == "" {
		t.Skipf("%s not defined", envKey)
	}
	mc, err := mysql.ParseDSN(spec)
	if err != nil {
		t.Fatalf("%s contains an invalid DSN", envKey)
	}
	host, portText, err := net.SplitHostPort(mc.Addr)
	if err != nil || mc.Net != "tcp" || !net.ParseIP(host).IsLoopback() || mc.DBName != fixtureName {
		t.Fatalf("%s requires TCP loopback and database %s", envKey, fixtureName)
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		t.Fatalf("%s contains an invalid port", envKey)
	}

	raw, err := os.ReadFile(filepath.Join("..", "..", "reference", "3777", "schemas", "mysql.sql"))
	if os.IsNotExist(err) {
		raw, err = os.ReadFile(filepath.Join("..", "..", "schemas", "mysql.sql"))
	}
	if err != nil {
		t.Fatal(err)
	}

	mc.DBName = ""
	admin, err := sql.Open("mysql", mc.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	schema := "tfs_boot_test_" + strings.ToLower(rand.Text())
	execFixtureSQL(t, admin, "CREATE DATABASE "+schema)
	t.Cleanup(func() {
		if _, err := admin.Exec("DROP DATABASE IF EXISTS " + schema); err != nil {
			t.Errorf("drop test database %s: %v", schema, err)
		}
	})

	mc.DBName = schema
	dsn := mc.FormatDSN()
	d, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })

	// Trigger bodies use semicolons before the script restores the default delimiter.
	tables, triggers, ok := strings.Cut(string(raw), "DELIMITER |")
	if !ok {
		t.Fatal("mysql.sql missing trigger delimiter")
	}
	triggers, seeds, ok := strings.Cut(triggers, "DELIMITER ;")
	if !ok {
		t.Fatal("mysql.sql missing default delimiter after triggers")
	}
	for _, block := range []struct{ text, delim string }{{tables, ";"}, {triggers, "|"}, {seeds, ";"}} {
		for stmt := range strings.SplitSeq(block.text, block.delim) {
			if stmt = strings.TrimSpace(stmt); stmt != "" {
				execFixtureSQL(t, d, stmt)
			}
		}
	}

	config := fmt.Sprintf("\nsqlType = 'mysql'\nsqlHost = %q\nsqlPort = %d\nsqlUser = %q\nsqlPass = %q\nsqlDatabase = %q\n",
		host, port, mc.User, mc.Passwd, schema)
	return mysqlTestDatabase{db: d, config: config, dsn: dsn}
}

func openDepotTestMariaDB(t *testing.T) (*sql.DB, string) {
	t.Helper()
	fixture := openMySQLTestDatabase(t, "TFS3777_WAR_MYSQL", "tfs_war_fixture")
	var version string
	if err := fixture.db.QueryRow("SELECT VERSION()").Scan(&version); err != nil || !strings.Contains(version, "MariaDB") {
		t.Fatalf("server version: %q (%v), expected MariaDB", version, err)
	}
	t.Logf("MariaDB %s", version)
	seedAlice(t, fixture.db)
	return fixture.db, fixture.config
}

func TestMySQLFixturesIsolateSeededAccounts(t *testing.T) {
	first := openMySQLTestDatabase(t, "TFS3777_WAR_MYSQL", "tfs_war_fixture")
	seedAlice(t, first.db)
	execFixtureSQL(t, first.db, "UPDATE accounts SET name='renamed' WHERE id=10")

	second := openMySQLTestDatabase(t, "TFS3777_WAR_MYSQL", "tfs_war_fixture")
	seedAlice(t, second.db)
	var name string
	if err := first.db.QueryRow("SELECT name FROM accounts WHERE id=10").Scan(&name); err != nil || name != "renamed" {
		t.Fatalf("first fixture account = %q (%v), want renamed", name, err)
	}
}

func startDepotPersistenceServer(t *testing.T, d *sql.DB, config string) *observedGameFixture {
	t.Helper()
	env := newReservedEnv(t, combatTestConfig+config)
	s, done := startRun(t, env)
	var once sync.Once
	stop := func() {
		once.Do(func() {
			s.handleSignal(syscall.SIGQUIT)
			select {
			case err := <-done:
				if err != nil {
					t.Error(err)
				}
			case <-time.After(10 * time.Second):
				t.Error("server did not stop after SIGQUIT")
			}
		})
	}
	t.Cleanup(stop)
	if s.DB.Engine() != db.EngineMySQL {
		t.Fatal("Boot did not open MariaDB")
	}
	return &observedGameFixture{
		t:       t,
		players: make(map[string]gameTestCharacter),
		gameSessionFixture: &gameSessionFixture{
			s: s, db: d, port: env.ports[1], clients: make(map[string]*testclient.Game), stop: stop,
		},
	}
}

// The spy records each call; the real SQLite store saves and rolls back.
type logoutSaveFailureStore struct {
	persist.PlayerRecords
	attempts []logoutSaveAttempt
}

func (s *logoutSaveFailureStore) SavePlayer(rec *persist.PlayerRecord, preSave, shallow bool) bool {
	ok := s.PlayerRecords.SavePlayer(rec, preSave, shallow)
	s.attempts = append(s.attempts, logoutSaveAttempt{preSave: preSave, saved: ok})
	return ok
}

// Record each logout save as a one-player transfer.
type logoutSaveFailureWriter struct {
	persist.WorldSaveWriter
	store *logoutSaveFailureStore
}

func (w logoutSaveFailureWriter) Transfer(ctx context.Context, batch persist.TransferBatch) persist.WorldSaveResult {
	result := w.WorldSaveWriter.Transfer(ctx, batch)
	if len(batch.Players) == 1 && len(batch.Houses) == 0 {
		w.store.attempts = append(w.store.attempts, logoutSaveAttempt{preSave: batch.Players[0].PreSave, saved: result.Outcome == persist.WorldSaveCommitted})
	}
	return result
}

func armLogoutSaveFailure(t *testing.T, s *Server, env *testEnv, store *logoutSaveFailureStore) *sql.DB {
	t.Helper()
	if !removedOnQueue(t, s, func() bool {
		p := s.Game.PlayerByName("Alice")
		if p == nil || !p.HasClient() || !p.SetStorage(logoutSaveStorageKey, logoutSaveStorageValue) {
			return false
		}
		store.PlayerRecords = s.Game.Players
		s.Game.Players = store
		s.Game.WrapWorldSaveWriter(func(w persist.WorldSaveWriter) persist.WorldSaveWriter { return logoutSaveFailureWriter{w, store} })
		return true
	}) {
		t.Fatal("Alice was not active with storage in memory")
	}
	d, err := sql.Open("sqlite", env.dbFile)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	// Fail during storage writes after the players UPDATE.
	if _, err := d.Exec(`CREATE TRIGGER reject_logout_storage_save BEFORE INSERT ON player_storage
		WHEN NEW.player_id = 11 AND NEW."key" = 30002
		BEGIN SELECT RAISE(ABORT, '` + logoutSaveRejectedMessage + `'); END`); err != nil {
		t.Fatal(err)
	}
	return d
}

type logoutSavedPlayerRow struct {
	lastLogout int64
	online     int
	storage    sql.NullString
}

func readLogoutSavedPlayer(d *sql.DB) (logoutSavedPlayerRow, error) {
	var row logoutSavedPlayerRow
	err := d.QueryRow(`SELECT p.lastlogout, p.online,
		(SELECT value FROM player_storage WHERE player_id = p.id AND "key" = ?)
		FROM players AS p WHERE p.id = 11`, logoutSaveStorageKey).Scan(&row.lastLogout, &row.online, &row.storage)
	return row, err
}

func TestLogoutKeepsPlayerOnlineWhenSaveFails(t *testing.T) {
	s, env := removedStart(t)
	client := dialAlice(t, s, env.ports[1])
	store := &logoutSaveFailureStore{}
	d := armLogoutSaveFailure(t, s, env, store)
	player := removedOnQueue(t, s, func() *world.Player { return s.Game.PlayerByName("Alice") })
	if err := client.Logout(); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Wait(func(e testclient.Event) bool {
		return e.Op == 0xB4 && e.Text == "Sorry, not possible."
	}, 5*time.Second); err != nil {
		t.Fatalf("logout 0x14 did not receive cancel message: %v", err)
	}
	kept := removedOnQueue(t, s, func() bool {
		p := s.Game.PlayerByName("Alice")
		if p == nil || p != player {
			return false
		}
		value, ok := p.Storage(logoutSaveStorageKey)
		return p.HasClient() && p.LastLogout() == 0 && ok && value == logoutSaveStorageValue
	})
	if !kept || !s.Status.IsOnline("Alice") {
		t.Error("logout failed changed the player, session or presence")
	}
	if row, err := readLogoutSavedPlayer(d); err != nil || row != (logoutSavedPlayerRow{online: 1}) {
		t.Errorf("logout rollback: %+v (%v)", row, err)
	}
	env.out.waitForCount(t, "World persistence failed", 3)
	if n := strings.Count(env.out.String(), "World persistence failed"); n != 3 {
		t.Errorf("logout made %d commits, expected 3", n)
	}

	if _, err := d.Exec("DROP TRIGGER reject_logout_storage_save"); err != nil {
		t.Fatal(err)
	}
	if err := client.Logout(); err != nil {
		t.Fatal(err)
	}
	if err := client.ExpectClosed(5 * time.Second); err != nil {
		t.Fatalf("new attempt on the same socket: %v", err)
	}
	attempts := removedOnQueue(t, s, func() []logoutSaveAttempt { return slices.Clone(store.attempts) })
	want := []logoutSaveAttempt{{preSave: true}, {preSave: true}, {preSave: true}, {preSave: true, saved: true}}
	if !slices.Equal(attempts, want) || s.Status.IsOnline("Alice") {
		t.Errorf("attempts after recovery: %v, expected %v; online=%t", attempts, want, s.Status.IsOnline("Alice"))
	}
	if row, err := readLogoutSavedPlayer(d); err != nil || row.lastLogout <= 0 || row.online != 0 ||
		row.storage != (sql.NullString{String: logoutSaveStorageValue, Valid: true}) {
		t.Errorf("line after the new logout: %+v (%v)", row, err)
	}
}

func TestKickKeepsPlayerOnlineWhenSaveFails(t *testing.T) {
	for _, tc := range []struct {
		name     string
		attached bool
	}{{"with a session", true}, {"without a session", false}} {
		t.Run(tc.name, func(t *testing.T) {
			s, env := removedStart(t)
			var client *testclient.Game
			var detached *evClient
			if tc.attached {
				client = dialAlice(t, s, env.ports[1])
			} else {
				detached = &evClient{admission: make(chan struct{})}
				removedOnQueue(t, s, func() bool {
					s.Game.Login(world.LoginRequest{
						Name: "Alice", AccountID: 10, OS: enums.CLIENTOS_WINDOWS, Version: 860, IP: 0x0100007F,
					}, detached)
					return true
				})
				detached.waitAdmission(t)
			}
			store := &logoutSaveFailureStore{}
			d := armLogoutSaveFailure(t, s, env, store)

			var player *world.Player
			if !removedOnQueue(t, s, func() bool {
				player = s.Game.PlayerByName("Alice")
				if player != nil && detached != nil {
					s.Game.ClientDetached(player.ID(), detached)
				}
				if player == nil || player.HasClient() != tc.attached {
					return false
				}
				s.Game.KickPlayer(player.ID(), true)
				return true
			}) {
				t.Fatal("Alice was not online with the expected session")
			}
			removedSessionWritesSettled(t, s)
			kept := removedOnQueue(t, s, func() bool {
				value, ok := player.Storage(logoutSaveStorageKey)
				return s.Game.PlayerByName("Alice") == player && player.HasClient() == tc.attached &&
					ok && value == logoutSaveStorageValue && player.LastLogout() == 0
			})
			if !kept || !s.Status.IsOnline("Alice") {
				t.Error("kick changed player, session or presence after failure")
			}
			want := []logoutSaveAttempt{{preSave: true}, {preSave: true}, {preSave: true}}
			if !slices.Equal(store.attempts, want) {
				t.Errorf("Save attempts on kick: %v, expected %v", store.attempts, want)
			}
			if row, err := readLogoutSavedPlayer(d); err != nil || row != (logoutSavedPlayerRow{online: 1}) {
				t.Errorf("line after kick failed: %+v (%v)", row, err)
			}
			env.out.waitForCount(t, "World persistence failed", 3)
			if n := strings.Count(env.out.String(), "World persistence failed"); n != 3 {
				t.Errorf("kick made %d commits, expected 3", n)
			}

			if tc.attached {
				if _, err := client.Wait(func(e testclient.Event) bool {
					return e.Op == 0xB4 && e.Text == "Sorry, not possible."
				}, 5*time.Second); err != nil {
					t.Fatalf("session ran out of kick failure: %v", err)
				}
				if !removedOnQueue(t, s, func() bool {
					p := s.Game.PlayerByName("Alice")
					if p == nil || !p.HasClient() {
						return false
					}
					p.SendCancel("Alice ainda conectada")
					return true
				}) {
					t.Fatal("kick session is no longer active")
				}
				if _, err := client.Wait(func(e testclient.Event) bool {
					return e.Op == 0xB4 && e.Text == "Alice ainda conectada"
				}, 5*time.Second); err != nil {
					t.Fatalf("session did not respond after kick: %v", err)
				}
			}
			// Let cleanup shutdown save the player.
			if _, err := d.Exec("DROP TRIGGER reject_logout_storage_save"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// House 1 in forgotten-house.xml:3 is Rhyves Flats 14, floor 6. Remove door 1212
// at (167,359,6) on the queue before login to leave bare ground. The street to
// the south is (167,360,6); thrown items start at (166,360,6).
var (
	tradeTestHouseTile  = position.Position{X: 167, Y: 359, Z: 6}
	tradeTestStreetTile = position.Position{X: 167, Y: 360, Z: 6}
	tradeTestItemPile   = position.Position{X: 166, Y: 360, Z: 6}
)

// Check that the house and street match the fixture before replacing the door and placing items.
func populateHouseTradeFixture(s *Server, pile ...uint16) bool {
	g := s.Game
	ht, st, pt := g.Map.TileAt(tradeTestHouseTile), g.Map.TileAt(tradeTestStreetTile), g.Map.TileAt(tradeTestItemPile)
	if ht == nil || st == nil || pt == nil || ht.House() == nil || ht.House().ID() != 1 || st.IsHouseTile() || pt.IsHouseTile() ||
		len(st.Items()) != 0 || len(pt.Items()) != 0 {
		return false
	}
	for _, it := range append([]*world.Item(nil), ht.Items()...) {
		if g.RemoveItem(it, -1) != enums.RET_NOERROR {
			return false
		}
	}
	for _, id := range pile {
		pt.InternalAddItem(g.CreateItem(id, 1))
	}
	return len(ht.Items()) == 0
}

func execFixtureSQL(t *testing.T, d *sql.DB, qs ...string) {
	t.Helper()
	for _, q := range qs {
		if _, err := d.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}

// Use the same ID for each fixture player and its account.
func seedHouseTradeCharacters(t *testing.T, d *sql.DB, names map[int]string) {
	t.Helper()
	today := time.Now().Unix() / 86400
	for id := 100; id < 110; id++ {
		name, ok := names[id]
		if !ok {
			continue
		}
		if _, err := d.Exec(`INSERT INTO accounts (id, name, password, premdays, lastday, group_id) VALUES (?, ?, 'pw', 30, ?, 1)`, id, fmt.Sprintf("acc%d", id), today); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Exec(`INSERT INTO players (id, name, world_id, group_id, account_id, level, vocation, health, healthmax, experience,
			looktype, town_id, posx, posy, posz, conditions, cap, sex, rank_id, mana, manamax, maglevel)
			VALUES (?, ?, 0, 1, ?, 8, 4, 400, 400, 4200, 128, 1, 0, 0, 0, X'', 400, 1, 0, 50, 50, 0)`, id, name, id); err != nil {
			t.Fatal(err)
		}
	}
}

// Keep the creature loop on the live queue while advancing the ban kick explicitly.
type banKickClock struct{ *gameEventClock }

func (c banKickClock) AddEvent(delay time.Duration, task dispatch.Task) dispatch.EventID {
	if delay == time.Second {
		return c.gameEventClock.AddEvent(delay, task)
	}
	return c.Queue.AddEvent(delay, task)
}

func (c banKickClock) StopEvent(id dispatch.EventID) bool {
	return c.gameEventClock.StopEvent(id) || c.Queue.StopEvent(id)
}

// With black skulls disabled, the sixth unjustified daily kill reaches the account-ban threshold for this fixture.
func TestDeathPenaltySchedulesBanDisconnect860(t *testing.T) {
	checkDeathPenaltyBanDisconnect860(t, false)
}

func checkDeathPenaltyBanDisconnect860(t *testing.T, wallClock bool) {
	now := time.Now().Unix()
	w, dice := startObservedDuel(t, "useBlackSkull = false\n", nil, func(t *testing.T, d *sql.DB) {
		execFixtureSQL(t, d, fmt.Sprintf(`UPDATE players SET skull=%d, skulltime=%d WHERE id=11`, int(enums.SKULL_RED), now+30*86400))
		for i := 1; i <= 5; i++ {
			execFixtureSQL(t, d,
				fmt.Sprintf(`INSERT INTO player_deaths (id, player_id, date, level) VALUES (%d, 21, %d, 20)`, i, now-int64(600*i)),
				fmt.Sprintf(`INSERT INTO killers (id, death_id, final_hit, unjustified, war) VALUES (%d, %d, 1, 1, 0)`, i, i),
				fmt.Sprintf(`INSERT INTO player_killers (kill_id, player_id) VALUES (%d, 11)`, i))
		}
	}, map[combatRollKey][]int32{
		{1, 100, tools.DistroUniform}: {100}, {0, 22, tools.DistroNormal}: {20}, {0, 100, tools.DistroUniform}: {100},
	})
	k, o := w.clients["Alice"], w.clients["Carol"]
	kPos := k.V.Pos
	if cr := o.V.Creatures[k.V.Self]; cr == nil || cr.Skull != uint8(enums.SKULL_RED) {
		t.Fatalf("K without red skull: %+v", cr)
	}
	clock := &gameEventClock{Queue: w.s.Queue, next: 1 << 31}
	if !wallClock {
		w.onQueue(func(g *world.Game) { g.SetEventScheduler(banKickClock{clock}) })
	}
	startK, startO := len(k.Hist), len(o.Hist)
	strikeAt := w.strikeDuelOpponent(dice)
	banned := matchesGameText(enums.MSG_INFO_DESCR, "You have been banished.")
	if firstMatchingGameEvent(k.Hist[startK:], banned) < 0 {
		if _, err := k.Wait(banned, 3*time.Second); err != nil {
			t.Fatalf("without \"You have been banished.\": %v\n%s", err, formatGameEventHistory(k.Hist[startK:]))
		}
	}
	bannedAt := time.Now()
	requireGameEventSequence(t, "K", k.Hist[startK:], matchesGameText(enums.MSG_STATUS_WARNING, "Warning! The murder of Bob was not justified."), banned, matchesCombatImpactAt(kPos, 14))
	if _, err := o.Wait(matchesCombatImpactAt(kPos, 14), 2*time.Second); err != nil && firstMatchingGameEvent(o.Hist[startO:], matchesCombatImpactAt(kPos, 14)) < 0 {
		t.Fatalf("Observer did not receive the ban effect: %v", err)
	}
	// Check one account ban row before any ban output.
	var typ, value, param, expires, added, admin, reason, action int64
	var comment, statement string
	if err := w.db.QueryRow(`SELECT type, value, param, expires, added, admin_id, reason, action, comment, statement FROM bans`).Scan(
		&typ, &value, &param, &expires, &added, &admin, &reason, &action, &comment, &statement); err != nil {
		t.Fatalf("Read ban row: %v", err)
	}
	if typ != 3 || value != 10 || param != 11 || expires-added != 604800 || admin != 0 || reason != 20 ||
		action != int64(enums.ACTION_BANISHMENT) || comment != "Unjustified player killing." || statement != "" ||
		added < strikeAt.Unix() || added > bannedAt.Unix() {
		t.Fatalf("ban: type %d value %d param %d expires−added %d admin %d reason %d action %d %q %q added %d",
			typ, value, param, expires-added, admin, reason, action, comment, statement, added)
	}
	// K remains connected before the ban deadline and disconnects on the tick.
	if wallClock {
		if _, err := k.Drain(time.Until(bannedAt.Add(700 * time.Millisecond))); err != nil || k.Closed {
			t.Fatalf("K disconnected before deadline: %v", err)
		}
	} else {
		w.onQueue(func(*world.Game) { clock.advance(999) })
		w.syncClient(k)
		w.onQueue(func(*world.Game) { clock.advance(1) })
	}
	if err := k.ExpectClosed(3 * time.Second); err != nil {
		t.Fatalf("K disconnect: %v", err)
	}
	if el := time.Since(strikeAt); wallClock && el < 999*time.Millisecond {
		t.Fatalf("kick at %v, before 1000 ms", el)
	}
	delete(w.clients, "Alice")
}
