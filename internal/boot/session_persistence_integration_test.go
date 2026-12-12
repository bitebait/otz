// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"context"
	"database/sql"
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/world"
)

type gatedTransferWriter struct {
	persist.WorldSaveWriter
	started chan struct{}
	release chan struct{}
	saves   chan persist.WorldSaveBatch
}

func (w gatedTransferWriter) Transfer(ctx context.Context, batch persist.TransferBatch) persist.WorldSaveResult {
	select {
	case w.started <- struct{}{}:
	default:
	}
	<-w.release
	return w.WorldSaveWriter.Transfer(ctx, batch)
}

func (w gatedTransferWriter) SaveWorld(ctx context.Context, batch persist.WorldSaveBatch) persist.WorldSaveResult {
	w.saves <- batch
	return w.WorldSaveWriter.SaveWorld(ctx, batch)
}

type gatedAdmissionNames struct {
	admissionStore
	lookup func(uint32, bool) (string, bool)
}

func (s gatedAdmissionNames) GetNameByGUID(id uint32, multiworld bool) (string, bool) {
	return s.lookup(id, multiworld)
}

func TestLoginResolvesColdVIPNamesWithoutBlockingWorld(t *testing.T) {
	const friend = 21
	w := startObservedGame(t, observedGameConfig{
		noAmbientSpawns: true,
		login:           []string{},
		place:           placeChatTestCharacters(chatTestMage),
		seed: func(t *testing.T, d *sql.DB) {
			execFixtureSQL(t, d,
				`INSERT INTO accounts (id, name, password, premdays, group_id) VALUES (21, 'friend', 'pw', 0, 1)`,
				`INSERT INTO players (id, name, world_id, group_id, account_id, town_id, conditions, rank_id) VALUES (21, 'Friend', 0, 1, 21, 1, X'', 0)`,
				`INSERT INTO account_viplist (account_id, player_id, world_id) VALUES (10, 21, 0)`)
		},
	})
	w.onQueue((*world.Game).StopAdmissions)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := w.s.Game.DrainAdmissions(ctx); err != nil {
		t.Fatal(err)
	}
	started, release := make(chan uint32, 1), make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	base := w.s.Store.(admissionStore)
	reader := gatedAdmissionNames{
		admissionStore: base,
		lookup: func(guid uint32, multiworld bool) (string, bool) {
			started <- guid
			<-release
			return w.s.Store.GetNameByGUID(guid, multiworld)
		},
	}
	w.onQueue(func(g *world.Game) {
		g.SetAdmission(world.AdmissionConfig{Reader: reader, Policy: base, Resolve: reader, Workers: 1})
	})
	var account string
	if err := w.db.QueryRow(`SELECT name FROM accounts WHERE id=10`).Scan(&account); err != nil {
		t.Fatal(err)
	}
	client, err := testclient.DialGame(net.JoinHostPort("127.0.0.1", strconv.Itoa(w.port)), testclient.GameParams{
		Account: account, Password: "pw", Character: "Alice",
		Items: func(id uint16) testclient.ItemKind {
			item := w.s.Items.ByClientID(int32(id))
			return testclient.ItemKind{
				HasCount: item.Stackable || item.IsSplash() || item.IsFluidContainer(),
				Ground:   item.IsGroundTile(), OnTop: item.AlwaysOnTop,
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	select {
	case guid := <-started:
		if guid != friend {
			t.Fatalf("VIP name requested for %d, want %d", guid, friend)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("login did not reach the cold VIP lookup")
	}
	w.onQueue(func(g *world.Game) {
		if g.PlayerByName("Alice") != nil {
			t.Error("login was published before the VIP lookup finished")
		}
	})
	close(release)
	if _, err := client.WaitOp(0xD2, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if got := client.V.VIP[friend]; got.Name != "Friend" || got.Online {
		t.Errorf("initial VIP = %+v, want offline Friend", got)
	}
}

func TestShutdownDrainsPendingLogoutBeforeFinalSave(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{
		noAmbientSpawns: true,
		login:           []string{"Alice"},
		place:           placeChatTestCharacters(chatTestMage),
	})
	logout := gatedTransferWriter{
		started: make(chan struct{}, 1),
		release: make(chan struct{}),
		saves:   make(chan persist.WorldSaveBatch, 2),
	}
	defer func() {
		select {
		case <-logout.release:
		default:
			close(logout.release)
		}
	}()
	w.onQueue(func(g *world.Game) {
		g.WrapWorldSaveWriter(func(writer persist.WorldSaveWriter) persist.WorldSaveWriter {
			logout.WorldSaveWriter = writer
			return logout
		})
		g.PlayerLogout(w.clients["Alice"].V.Self)
	})
	select {
	case <-logout.started:
	case <-time.After(5 * time.Second):
		t.Fatal("logout did not reach persistence")
	}
	w.onQueue(func(g *world.Game) {
		if g.PlayerByName("Alice") == nil {
			t.Error("logout published while the transfer was held")
		}
	})
	w.s.Shutdown()
	closing := make(chan struct{})
	if !w.s.Queue.PostCompletion(func() {
		if w.s.Queue.Post(func() {}) {
			t.Error("shutdown still accepts external work")
		}
		close(closing)
	}) {
		t.Fatal("queue rejected completion during shutdown")
	}
	select {
	case <-closing:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown blocked the queue while logout was held")
	}
	select {
	case <-logout.saves:
		t.Fatal("shutdown saved before logout finished")
	default:
	}
	close(logout.release)
	w.stop()

	select {
	case batch := <-logout.saves:
		if batch.Shallow || len(batch.Players) != 0 {
			t.Errorf("final cut contained %d players, shallow=%v", len(batch.Players), batch.Shallow)
		}
	default:
		t.Fatal("shutdown did not save the world")
	}

	var online int
	var lastLogout int64
	if err := w.db.QueryRow("SELECT online, lastlogout FROM players WHERE id = ?", w.players["Alice"].id).Scan(&online, &lastLogout); err != nil {
		t.Fatal(err)
	}
	if online != 0 || lastLogout == 0 {
		t.Errorf("persisted logout online=%d lastlogout=%d", online, lastLogout)
	}
}
