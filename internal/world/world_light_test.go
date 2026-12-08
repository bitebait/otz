// SPDX-License-Identifier: GPL-3.0-or-later

package world_test

import (
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	dbpkg "github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/protogame"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/world"
)

func TestLightTransition860(t *testing.T) {
	const timeout = 5 * time.Second
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	root := filepath.Join("..", "..", "reference", "3777", "data")
	if _, err := os.Stat(filepath.Join(root, "items", "items.otb")); os.IsNotExist(err) {
		t.Skip("reference/3777 items are not present")
	}
	catalog, _, err := items.Load(filepath.Join(root, "items", "items.otb"), filepath.Join(root, "items", "items.xml"), items.Options{})
	must(err)
	g := world.NewGame(catalog, nil)
	g.Groups, _, err = datapack.LoadGroups(filepath.Join(root, "XML", "groups.xml"))
	must(err)
	g.Vocations, _, err = datapack.LoadVocations(filepath.Join(root, "XML", "vocations.xml"))
	must(err)

	cfgPath := filepath.Join(t.TempDir(), "config.lua")
	must(os.WriteFile(cfgPath, []byte("encryptionType = 'plain'\naccountManager = false\nglobalSaveEnabled = false\n"), 0600))
	cfg, err := config.Load(cfgPath)
	must(err)

	start := position.New(110, 105, 7)
	const name, password = "Alice", "pw"
	db := dbtest.NewPureSchema(t)
	dbtest.AddAccount(t, db, dbtest.Account{ID: 10, Name: name, Password: password})
	dbtest.AddPlayer(t, db, dbtest.Player{ID: 10, AccountID: 10, Name: name, Level: 20, Vocation: 4,
		PosX: int(start.X), PosY: int(start.Y), PosZ: int(start.Z)})
	store := persist.New(db, persist.Config{})
	g.SetPersistence(store)
	must(dbpkg.EnsureWorldSaveSchema(db))
	g.SetWorldSaveWriter(persist.NewWorldSaveWriter(db.(dbpkg.ContextSource), persist.Config{}), nil)
	g.Config = cfg
	g.Status = world.NewStatusBoard(time.Now())
	g.Status.SetState(world.GAMESTATE_NORMAL)

	var protocol *protogame.Server
	queue := dispatch.New(dispatch.Options{AfterTask: func() { protocol.EndFrame() }})
	g.Attach(queue)
	protocol = protogame.New(protogame.Deps{
		Queue: queue, Cmds: g, Game: g, Status: g.Status, Store: store, Config: config.NewHolder(cfg), RSA: netmsg.DefaultRSA(),
	})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		queue.Run()
	}()
	t.Cleanup(func() {
		queue.Shutdown()
		<-stopped
	})
	onQueue := func(task dispatch.Task) {
		t.Helper()
		done := make(chan struct{})
		if !queue.Post(func() { defer close(done); task() }) {
			t.Fatal("queue refused task")
		}
		select {
		case <-done:
		case <-time.After(timeout):
			t.Fatal("Queue task not finished")
		}
	}

	var ground uint16
	catalog.ForEach(func(it *items.ItemType) {
		if ground == 0 && it.IsGroundTile() && it.Speed > 0 && !it.BlockSolid {
			ground = it.ID
		}
	})
	if ground == 0 {
		t.Fatal("catalogue without andable floor")
	}
	var advance func(time.Duration)
	var loadErr error
	onQueue(func() {
		g.AddTown(1, "Scenario", start)
		loadErr = g.LoadTile(start, 0, 0, []otbm.ItemData{{ID: ground}})
		advance = world.InstallWorldLightTestClock(g)
		g.Start()
	})
	must(loadErr)

	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	must(err)
	t.Cleanup(func() { _ = listener.Close() })
	manager := server.NewManager(server.Options{
		Listen: func(netip.AddrPort) (net.Listener, error) { return listener, nil },
	})
	t.Cleanup(func() { manager.Stop(); manager.Wait() })
	must(manager.AddLoopback(protocol.Service(), uint16(listener.Addr().(*net.TCPAddr).Port)))

	client, err := testclient.DialGame(listener.Addr().String(), testclient.GameParams{
		Account: name, Password: password, Character: name, Version: 860, Timeout: timeout,
		Items: func(id uint16) testclient.ItemKind {
			if it := catalog.ByClientID(int32(id)); it != nil {
				return testclient.ItemKind{Ground: it.IsGroundTile(), OnTop: it.AlwaysOnTop,
					HasCount: it.Stackable || it.IsSplash() || it.IsFluidContainer()}
			}
			return testclient.ItemKind{}
		},
	})
	must(err)
	t.Cleanup(func() { _ = client.Close() })
	_, err = client.WaitOp(0xA1, timeout)
	must(err)
	if client.V.Self == 0 || client.V.Pos != start {
		t.Fatalf("entry: player %d in %v position, expected %v", client.V.Self, client.V.Pos, start)
	}

	mark := 0
	expectLights := func(phase string, want ...[2]uint32) {
		t.Helper()
		// The look response confirms that the client read the preceding packets.
		must(client.Look(start, 0, 1))
		_, err := client.Wait(func(e testclient.Event) bool {
			return e.Op == 0xB4 && strings.HasPrefix(e.Text, "You see yourself.")
		}, timeout)
		if err != nil {
			t.Fatalf("%s: look reply: %v", phase, err)
		}
		var got [][2]uint32
		for _, e := range client.Hist[mark:] {
			if e.Op == 0x82 {
				got = append(got, [2]uint32{e.Value, uint32(e.Color)})
			}
		}
		mark = len(client.Hist)
		if !slices.Equal(got, want) {
			t.Fatalf("%s: 0x82 (level, color)=%v, expected %v", phase, got, want)
		}
	}

	expectLights("login", [2]uint32{250, 215})
	// The world light interval is 10000 ms.
	onQueue(func() { advance(10 * time.Second) })
	expectLights("primeiro tique")
	onQueue(func() { advance(10 * time.Second) })
	expectLights("segundo tique", [2]uint32{243, 215})
	onQueue(func() { advance(10 * time.Second) })
	expectLights("terceiro tique", [2]uint32{236, 215})

	must(client.Logout())
	must(client.ExpectClosed(timeout))
}
