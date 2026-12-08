// SPDX-License-Identifier: GPL-3.0-or-later

package testclient_test

import (
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/protogame"
	"github.com/bitebait/otz/internal/protologin"
	"github.com/bitebait/otz/internal/protostatus"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/world"
)

const waitTime = 5 * time.Second

type fixture struct {
	db        db.Source
	queue     *dispatch.Queue
	afterTask atomic.Value // func()
	game      *world.Game
	status    *world.StatusBoard
	catalog   *items.Catalog
	loginAddr string
	gameAddr  string
}

func requireOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// fixtureConfig turns the daily global save off. An omitted key defaults to
// enabled at 08:00, and Start closes the world during the five minutes before
// that time, which drops the login connection.
func fixtureConfig(gamePort uint16) string {
	return fmt.Sprintf(`
serverName = "Scenario"
motd = "M2"
accountManager = false
maxMessageBuffer = 0
statusTimeout = 0
encryptionType = "plain"
globalSaveEnabled = false
gamePort = %d
`, gamePort)
}

func loadFixtureConfig(t *testing.T, gamePort uint16) *config.Config {
	t.Helper()
	file := filepath.Join(t.TempDir(), "config.lua")
	requireOK(t, os.WriteFile(file, []byte(fixtureConfig(gamePort)), 0600))
	cfg, err := config.Load(file)
	requireOK(t, err)
	return cfg
}

func TestFixtureConfigKeepsWorldOpenAtDailySave(t *testing.T) {
	cfg := loadFixtureConfig(t, 7172)
	if cfg.Bool(config.GlobalsaveEnabled) {
		t.Fatal("daily global save is enabled")
	}
	const minutesPerDay = 24 * 60
	save := (cfg.Number(config.GlobalsaveH)*60 + cfg.Number(config.GlobalsaveM)) % minutesPerDay
	for before := int32(0); before <= 5; before++ {
		clock := (save - before + minutesPerDay) % minutesPerDay
		t.Run(fmt.Sprintf("%02d:%02d", clock/60, clock%60), func(t *testing.T) {
			g := world.NewGame(nil, nil)
			g.Config = cfg
			g.Status = world.NewStatusBoard()
			g.Status.SetState(world.GAMESTATE_NORMAL)
			at := time.Date(2026, 12, 3, int(clock/60), int(clock%60), 30, 0, time.Local)
			g.Now = func() int64 { return at.UnixMilli() }
			g.Start()
			if g.GameState() != world.GAMESTATE_NORMAL {
				t.Fatalf("state = %v", g.GameState())
			}
		})
	}
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{db: dbtest.NewPureSchema(t)}
	root := filepath.Join("..", "..", "reference", "3777", "data")
	otb := filepath.Join(root, "items", "items.otb")
	if _, err := os.Stat(otb); err != nil {
		t.Skip("reference/3777 absent")
	}
	var err error
	f.catalog, _, err = items.Load(otb, filepath.Join(root, "items", "items.xml"), items.Options{})
	requireOK(t, err)
	f.game = world.NewGame(f.catalog, nil)
	f.game.Groups, _, err = datapack.LoadGroups(filepath.Join(root, "XML", "groups.xml"))
	requireOK(t, err)
	f.game.Vocations, _, err = datapack.LoadVocations(filepath.Join(root, "XML", "vocations.xml"))
	requireOK(t, err)
	f.status = world.NewStatusBoard(time.Now())
	f.status.SetState(world.GAMESTATE_NORMAL)
	f.game.Status = f.status

	listen := func() *net.TCPListener {
		l, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
		requireOK(t, err)
		t.Cleanup(func() { _ = l.Close() })
		return l
	}
	login, game := listen(), listen()
	loginPort, gamePort := uint16(login.Addr().(*net.TCPAddr).Port), uint16(game.Addr().(*net.TCPAddr).Port)
	f.loginAddr, f.gameAddr = login.Addr().String(), game.Addr().String()

	cfg := loadFixtureConfig(t, gamePort)
	rsa := netmsg.DefaultRSA()
	store := persist.New(f.db, persist.Config{})
	f.game.SetPersistence(store)
	requireOK(t, db.EnsureWorldSaveSchema(f.db))
	f.game.SetWorldSaveWriter(persist.NewWorldSaveWriter(f.db.(db.ContextSource), persist.Config{}), nil)
	f.game.Config = cfg

	var protocol *protogame.Server
	f.queue = dispatch.New(dispatch.Options{AfterTask: func() {
		protocol.EndFrame()
		if fn, _ := f.afterTask.Load().(func()); fn != nil {
			fn()
		}
	}})
	f.game.Attach(f.queue)
	protocol = protogame.New(protogame.Deps{
		Queue: f.queue, Cmds: f.game, Game: f.game, Status: f.status, Store: store, Config: config.NewHolder(cfg), RSA: rsa,
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.queue.Run()
	}()
	t.Cleanup(func() {
		f.queue.Shutdown()
		<-done
	})

	var ground uint16
	f.catalog.ForEach(func(it *items.ItemType) {
		if ground == 0 && it.IsGroundTile() && it.Speed > 0 && !it.BlockSolid {
			ground = it.ID
		}
	})
	if ground == 0 {
		t.Fatal("catalog without walkable ground")
	}
	var mapErr error
	f.onQueue(t, func() {
		f.game.AddTown(1, "Scenario", position.New(110, 105, 7))
		for z := uint16(6); z <= 7; z++ {
			for x := uint16(101); x <= 131; x++ {
				for y := uint16(98); y <= 113; y++ {
					if err := f.game.LoadTile(position.New(x, y, z), 0, 0, []otbm.ItemData{{ID: ground}}); err != nil {
						mapErr = err
						return
					}
				}
			}
		}
		f.game.Map.TileAt(position.New(113, 105, 7)).SetFlag(world.TILESTATE_FLOORCHANGE | world.TILESTATE_FLOORCHANGE_NORTH)
		f.game.Start()
	})
	requireOK(t, mapErr)

	mgr := server.NewManager(server.Options{
		PoisonRecv: true,
		Listen: func(a netip.AddrPort) (net.Listener, error) {
			switch a.Port() {
			case loginPort:
				return login, nil
			case gamePort:
				return game, nil
			default:
				return nil, fmt.Errorf("unexpected port: %s", a)
			}
		},
	})
	t.Cleanup(func() { mgr.Stop(); mgr.Wait() })
	loop := []netip.Addr{netip.MustParseAddr("127.0.0.1")}
	requireOK(t, mgr.Add(protostatus.New(protostatus.Deps{Config: config.NewHolder(cfg), Status: f.status}).Service(), loginPort, loop))
	requireOK(t, mgr.Add(protologin.NewService(protologin.Deps{
		Store: store, Status: f.status, Config: config.NewHolder(cfg), RSA: rsa,
		ServerIPs: []protologin.IPMask{{IP: 0x0100007F, Mask: 0xFFFFFFFF}},
	}), loginPort, loop))
	requireOK(t, mgr.Add(protocol.Service(), gamePort, loop))
	return f
}

func (f *fixture) onQueue(t *testing.T, fn func()) {
	t.Helper()
	done := make(chan struct{})
	if !f.queue.Post(func() { defer close(done); fn() }) {
		t.Fatal("queue refused the task")
	}
	select {
	case <-done:
	case <-time.After(waitTime):
		t.Fatal("task of the queue did not finish")
	}
}

func (f *fixture) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	_, err := f.db.Exec(q, args...)
	requireOK(t, err)
}

func (f *fixture) addPlayer(t *testing.T, id uint32, name string, p position.Position) {
	t.Helper()
	dbtest.AddAccount(t, f.db, dbtest.Account{ID: id, Name: name, Password: "pw"})
	dbtest.AddPlayer(t, f.db, dbtest.Player{ID: id, AccountID: id, Name: name, Level: 20, Vocation: 4,
		PosX: int(p.X), PosY: int(p.Y), PosZ: int(p.Z)})
}

func (f *fixture) dial(t *testing.T, addr, name, password string) *testclient.Game {
	t.Helper()
	g, err := testclient.DialGame(addr, testclient.GameParams{Account: name, Character: name, Password: password,
		Items: func(cid uint16) testclient.ItemKind {
			if it := f.catalog.ByClientID(int32(cid)); it != nil {
				return testclient.ItemKind{HasCount: it.Stackable || it.IsSplash() || it.IsFluidContainer(),
					Ground: it.IsGroundTile(), OnTop: it.AlwaysOnTop}
			}
			return testclient.ItemKind{}
		}})
	requireOK(t, err)
	t.Cleanup(func() { _ = g.Close() })
	return g
}

func wait(t *testing.T, g *testclient.Game, op byte, pred func(testclient.Event) bool) testclient.Event {
	t.Helper()
	e, err := g.Wait(func(e testclient.Event) bool { return e.Op == op && pred(e) }, waitTime)
	if err != nil {
		t.Fatalf("waiting for 0x%02X at position %v: %v", op, g.V.Pos, err)
	}
	return e
}

func enter(t *testing.T, g *testclient.Game, p position.Position) {
	t.Helper()
	e, err := g.WaitOp(0xA1, waitTime)
	requireOK(t, err)
	if e.Skills == nil || g.V.Self == 0 || g.V.Pos != p {
		t.Fatalf("entry: player %d, position %v, expected %v", g.V.Self, g.V.Pos, p)
	}
}

func look(t *testing.T, g *testclient.Game) {
	t.Helper()
	requireOK(t, g.Look(g.V.Pos, 0, 1))
	e, err := g.WaitOp(0xB4, waitTime)
	requireOK(t, err)
	if e.Class != byte(enums.MSG_INFO_DESCR) || !strings.HasPrefix(e.Text, "You see yourself.") {
		t.Fatalf("look: class %#x, text %q", e.Class, e.Text)
	}
}

func TestScenario860(t *testing.T) {
	f := newFixture(t)
	start := position.New(110, 105, 7)
	edge := position.New(118, 111, 7)
	f.addPlayer(t, 10, "Alice", start)
	f.addPlayer(t, 11, "Bob", edge)
	f.addPlayer(t, 12, "Dan", position.New(128, 105, 7))
	f.addPlayer(t, 13, "Eve", position.New(129, 105, 7))
	f.exec(t, "INSERT INTO player_items VALUES (10, 101, 5, 2148, 42, X'')")
	f.exec(t, "UPDATE player_skills SET value=48, count=5 WHERE player_id=10 AND skillid=2")
	f.exec(t, "INSERT INTO player_storage VALUES (10, 30001, '1')")

	rep, err := testclient.Login(f.loginAddr, testclient.LoginParams{Account: "Alice", Password: "pw"})
	requireOK(t, err)
	if rep.Refusal != nil || !rep.ClosedBy || rep.Motd != "M2" || len(rep.Chars) != 1 {
		t.Fatalf("login list: %+v", rep)
	}
	ch := rep.Chars[0]
	addr := net.JoinHostPort(net.IPv4(byte(ch.IP), byte(ch.IP>>8), byte(ch.IP>>16), byte(ch.IP>>24)).String(), strconv.Itoa(int(ch.Port)))
	if ch.Name != "Alice" || ch.World != "Scenario" || addr != f.gameAddr {
		t.Fatalf("character of the list: %+v, address %s", ch, addr)
	}

	bob := f.dial(t, addr, "Bob", "pw")
	enter(t, bob, edge)
	dan := f.dial(t, addr, "Dan", "pw")
	enter(t, dan, position.New(128, 105, 7))
	eve := f.dial(t, addr, "Eve", "pw")
	enter(t, eve, position.New(129, 105, 7))
	alice := f.dial(t, addr, ch.Name, "pw")
	enter(t, alice, start)
	wait(t, bob, 0x6A, func(e testclient.Event) bool { return e.Thing != nil && e.Thing.Creature == alice.V.Self })
	if c := bob.V.Creatures[alice.V.Self]; c == nil || c.Name != "Alice" {
		t.Fatalf("Bob did not identify Alice: %+v", c)
	}

	info, err := testclient.StatusQuery(f.loginAddr, testclient.ReqPlayersInfo|testclient.ReqPlayerStatusInfo, "Alice", waitTime)
	requireOK(t, err)
	if info.PlayersOnline != 4 || !info.PlayerOnline {
		t.Fatalf("status: %+v", info)
	}
	xml, err := testclient.StatusXML(f.loginAddr, false, waitTime)
	requireOK(t, err)
	if !strings.Contains(xml, `<players online="4"`) {
		t.Fatalf("status XML: %q", xml)
	}
	look(t, alice)
	for _, speech := range []struct {
		class         enums.SpeakClasses
		send, receive string
	}{
		{enums.SPEAK_SAY, "hello", "hello"},
		{enums.SPEAK_WHISPER, "quietly", "quietly"},
		{enums.SPEAK_YELL, "over here", "OVER HERE"},
	} {
		requireOK(t, alice.Say(speech.class, speech.send))
		matches := func(e testclient.Event) bool {
			return e.Name == "Alice" && e.Text == speech.receive && e.Class == byte(speech.class) && e.Pos == start
		}
		wait(t, bob, 0xAA, matches)
		if speech.class == enums.SPEAK_YELL {
			wait(t, dan, 0xAA, matches)
		}
	}
	// The writer queues the look reply after speech for each observer.
	for _, observer := range []*testclient.Game{dan, eve} {
		look(t, observer)
		for _, e := range observer.Hist {
			if e.Op == 0xAA && e.Name == "Alice" && (observer == eve || e.Class != byte(enums.SPEAK_YELL)) {
				t.Fatalf("speech outside of the range in %v: %+v", observer.V.Pos, e)
			}
		}
	}

	for _, step := range []struct {
		dir position.Direction
		pos position.Position
		row byte
	}{
		{position.NORTH, position.New(110, 104, 7), 0x65},
		{position.EAST, position.New(111, 104, 7), 0x66},
		{position.SOUTH, position.New(111, 105, 7), 0x67},
		{position.WEST, start, 0x68},
	} {
		requireOK(t, alice.Move(step.dir))
		_, err = alice.WaitOp(step.row, waitTime)
		requireOK(t, err)
		if alice.V.Pos != step.pos {
			t.Fatalf("step %d: %v, expected %v", step.dir, alice.V.Pos, step.pos)
		}
	}

	wait(t, bob, 0x6D, func(e testclient.Event) bool {
		return e.Old == position.New(111, 105, 7) && e.Pos == start
	})
	if got := bob.V.CreaturePos[alice.V.Self]; got != start {
		t.Fatalf("Bob saw Alice in %v, expected %v", got, start)
	}

	saved := position.New(113, 104, 6)
	requireOK(t, alice.AutoWalk([]position.Direction{position.EAST, position.EAST, position.EAST}))
	for x := uint16(111); x <= 113; x++ {
		dest := position.New(x, 105, 7)
		wait(t, alice, 0x6D, func(e testclient.Event) bool { return e.Pos == dest })
	}
	wait(t, alice, 0x64, func(e testclient.Event) bool { return e.Pos == saved })
	inv := alice.V.Inventory[world.SLOT_RIGHT]
	skills := alice.V.Skills
	if inv == nil || inv.ClientID != uint16(f.catalog.Get(2148).ClientID) || inv.Count != 42 || skills[enums.SKILL_SWORD][0] != 48 {
		t.Fatalf("initial items/skills: %+v, %v", inv, skills)
	}
	// Use a separate database handle to observe committed state with the one-connection pool.
	dbList, err := f.db.StoreQuery("PRAGMA database_list")
	requireOK(t, err)
	if dbList == nil {
		t.Fatal("fixture SQLite without a file")
	}
	dbFile := dbList.String("file")
	dbList.Close()
	reader, err := db.Open(db.Options{Type: "sqlite", File: dbFile})
	requireOK(t, err)
	t.Cleanup(func() { _ = reader.Close() })

	requireOK(t, alice.Logout())
	requireOK(t, alice.ExpectClosed(waitTime))
	row, err := reader.StoreQuery("SELECT posx,posy,posz,online,lastlogout FROM players WHERE id=10")
	requireOK(t, err)
	if row == nil {
		t.Fatal("Missing Alice of the SQLite after EOF")
	}
	pos := position.New(uint16(row.Int("posx")), uint16(row.Int("posy")), uint16(row.Int("posz")))
	online, lastLogout := row.Int("online"), row.Int("lastlogout")
	row.Close()
	if pos != saved || online != 0 || lastLogout <= 0 {
		t.Fatalf("SQLite soon after EOF: position %v (expected %v), online=%d, lastlogout=%d", pos, saved, online, lastLogout)
	}
	if n := dbtest.Count(t, reader, "SELECT COUNT(*) AS n FROM player_storage WHERE player_id=10 AND key=30001 AND value='1'"); n != 1 {
		t.Fatal("storage did not survive to the logout")
	}

	// Use another character to test removal because Bob may have lost sight of Alice.
	requireOK(t, eve.Logout())
	requireOK(t, eve.ExpectClosed(waitTime))
	wait(t, dan, 0x6C, func(e testclient.Event) bool { return e.ID == eve.V.Self })

	firstID := alice.V.Self
	alice = f.dial(t, addr, "Alice", "pw")
	enter(t, alice, saved)
	if got := alice.V.Inventory[world.SLOT_RIGHT]; got == nil || *got != *inv || alice.V.Skills != skills || alice.V.Self == firstID {
		t.Fatalf("relogin after logout: item %+v, skills %v, id %d (previous %d)", got, alice.V.Skills, alice.V.Self, firstID)
	}
	var storage string
	f.onQueue(t, func() { storage, _ = f.game.PlayerByID(alice.V.Self).Storage(30001) })
	if storage != "1" {
		t.Fatalf("storage after relogin: %q", storage)
	}

	// A disconnected player stays online and can reclaim the same ID.
	// Release runs on the queue; the following task publishes it. waitTime only fails the test.
	detached := make(chan struct{}, 1)
	f.afterTask.Store(func() {
		p := f.game.PlayerByID(alice.V.Self)
		if p != nil && !p.HasClient() {
			select {
			case detached <- struct{}{}:
			default:
			}
		}
	})
	requireOK(t, alice.Close())
	select {
	case <-detached:
	case <-time.After(waitTime):
		t.Fatal("crash did not leave the online player without client")
	}
	reconnected := f.dial(t, addr, "Alice", "pw")
	enter(t, reconnected, saved)
	if reconnected.V.Self != alice.V.Self {
		t.Fatal("reconnect after crash did not resume the player")
	}
	requireOK(t, reconnected.Logout())
	requireOK(t, reconnected.ExpectClosed(waitTime))
}

func TestScenario860Refusals(t *testing.T) {
	f := newFixture(t)
	f.addPlayer(t, 10, "Alice", position.New(110, 105, 7))

	loginRefuses := func(password, want string) {
		t.Helper()
		rep, err := testclient.Login(f.loginAddr, testclient.LoginParams{Account: "Alice", Password: password})
		requireOK(t, err)
		if rep.Refusal == nil || rep.Refusal.Code != 0x0A || rep.Refusal.Text != want || !rep.ClosedBy {
			t.Fatalf("refusal of the login: %+v, expected %q", rep, want)
		}
	}
	gameRefuses := func(password, want string) {
		t.Helper()
		g := f.dial(t, f.gameAddr, "Alice", password)
		e, err := g.WaitOp(0x14, waitTime)
		requireOK(t, err)
		if e.Text != want {
			t.Fatalf("refusal of the game: %q, expected %q", e.Text, want)
		}
		requireOK(t, g.ExpectClosed(waitTime))
	}

	loginRefuses("wrong", "Invalid password.")
	gameRefuses("wrong", "Invalid password.")
	added := time.Date(2020, time.May, 2, 12, 30, 10, 0, time.Local)
	expires := time.Date(2037, time.June, 3, 13, 31, 11, 0, time.Local)
	f.exec(t, "INSERT INTO bans (type,value,expires,added,comment,reason,action) VALUES (?,?,?,?,?,?,?)",
		persist.BanAccount, 10, expires.Unix(), added.Unix(), "Fixture", 5, enums.ACTION_BANISHMENT)
	const ban = "Your account has been banished at:\n02 May 2020, 12:30:10 by: Automatic banishment,\n" +
		"for the following reason:\nSpamming.\nThe action taken was:\nBanishment.\nThe comment given was:\n" +
		"Fixture.\nYour banishment will be lifted at:\n03 Jun 2037, 13:31:11."
	loginRefuses("pw", ban)
	gameRefuses("pw", ban)
	f.exec(t, "UPDATE bans SET active=0 WHERE value=10")
	f.onQueue(t, func() { f.status.SetState(world.GAMESTATE_CLOSED) })
	gameRefuses("pw", "Gameworld is currently closed, please come back later.")
}
