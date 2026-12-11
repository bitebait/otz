// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
)

type worldSaveSource struct {
	db.ContextSource
	begin       func(context.Context, int) error
	exec        func(int, string, db.Tx) error
	end         func(db.Tx) error
	query       func(string, []any)
	tableExists func(string)
	begun       int
	committed   int
}

func (s *worldSaveSource) BeginContext(ctx context.Context) (db.Tx, error) {
	s.begun++
	if s.begin != nil {
		if err := s.begin(ctx, s.begun); err != nil {
			return nil, err
		}
	}
	tx, err := s.ContextSource.BeginContext(ctx)
	if err != nil {
		return nil, err
	}
	return &worldSaveTx{Tx: tx, src: s, seq: s.begun}, nil
}

func (s *worldSaveSource) NewScope() db.Scope {
	return worldSaveScope{Scope: s.ContextSource.NewScope(), source: s}
}

type worldSaveScope struct {
	db.Scope
	source *worldSaveSource
}

func (s worldSaveScope) Begin() (db.Tx, error) {
	return s.wrap(s.Scope.Begin())
}

func (s worldSaveScope) BeginReadCommitted() (db.Tx, error) {
	return s.wrap(db.BeginReadCommitted(s.Scope))
}

func (s worldSaveScope) wrap(tx db.Tx, err error) (db.Tx, error) {
	if err != nil {
		return nil, err
	}
	s.source.begun++
	return &worldSaveTx{Tx: tx, src: s.source, seq: s.source.begun}, nil
}

type worldSaveTx struct {
	db.Tx
	src *worldSaveSource
	seq int
}

func (t *worldSaveTx) StoreQuery(q string, args ...any) (db.Result, error) {
	if t.src.query != nil {
		t.src.query(q, args)
	}
	return t.Tx.StoreQuery(q, args...)
}

func (t *worldSaveTx) TableExists(name string) bool {
	if t.src.tableExists != nil {
		t.src.tableExists(name)
	}
	return t.Tx.TableExists(name)
}

func (t *worldSaveTx) Exec(q string, args ...any) (db.ExecResult, error) {
	if t.src.exec != nil {
		if err := t.src.exec(t.seq, q, t.Tx); err != nil {
			return nil, err
		}
	}
	return t.Tx.Exec(q, args...)
}

func (t *worldSaveTx) Commit() error {
	t.src.committed++
	if t.src.end != nil {
		return t.src.end(t.Tx)
	}
	return t.Tx.Commit()
}

func worldSaveFixture(t *testing.T, env envFunc) db.ContextSource {
	t.Helper()
	_, d := env(t)
	if err := db.EnsureWorldSaveSchema(d); err != nil {
		t.Fatal(err)
	}
	houseWorld(t, d)
	mustExec(t, d, "INSERT INTO `global_storage` (`key`, `world_id`, `value`) VALUES (10, 1, 'other')")
	mustExec(t, d, "INSERT INTO `house_data` (`house_id`, `world_id`, `data`) VALUES (1, 1, ?)", []byte("other"))
	return d.(db.ContextSource)
}

func worldSaveRecords(updated bool) WorldSaveBatch {
	batch := WorldSaveBatch{ID: 10, GlobalsSaved: true, HouseItems: HouseItemsRelational,
		Options: WorldSaveOptions{StoreDirection: true, VIPListPerPlayer: true},
		Players: []PlayerRecord{
			{GUID: 100, AccountID: 10, Saving: true, RequireItemSave: true, Level: 20, Balance: 10,
				Inventory: []ItemRecord{item(1, 2148, 5, []byte{0, 1})}, Depots: []ItemRecord{item(0, 2148, 2, nil)}},
			{GUID: 101, AccountID: 10, Saving: true, RequireItemSave: true, Level: 30, Balance: 90,
				Inventory: []ItemRecord{item(2, 2148, 3, nil)}},
		},
		Houses: []HouseRecord{{ID: 1, Owner: 100, Lists: []HouseAccessList{{ListID: 256, Text: "old"}}}},
		Tiles:  []TileRow{{ID: 10, HouseID: 1}}, TileItems: []TileItemRow{{TileID: 10, SID: 1, ItemType: 2148, Count: 10}},
		GlobalStorage: map[StorageKey]string{"10": "old", "11": "unchanged", "quest": "old"},
	}
	if updated {
		batch.ID++
		batch.Players[0].Inventory[0].Count = 2
		batch.Players[0].Depots[0].Count = 6
		batch.Players[0].Balance = 30
		batch.Players[1].Inventory[0].Count = 4
		batch.Players[1].Balance = 70
		batch.Houses[0].Owner = 101
		batch.Houses[0].Lists[0].Text = "new"
		batch.TileItems[0].Count = 8
		batch.GlobalStorage["10"] = "new"
		delete(batch.GlobalStorage, "quest")
		batch.GlobalStorage["Quest"] = "new"
	}
	return batch
}

func checkWorldSaveState(t *testing.T, d db.DB, state WorldSaveBatch, operation string) {
	t.Helper()
	for _, p := range state.Players {
		mustEqual := func(got int64, want uint64) {
			t.Helper()
			if uint64(got) != want {
				t.Fatalf("player %d: got %d, want %d", p.GUID, got, want)
			}
		}
		mustEqual(dbtest.Count(t, d, "SELECT `balance` AS n FROM `players` WHERE `id` = "+u(p.GUID)), p.Balance)
		mustEqual(dbtest.Count(t, d, "SELECT SUM(`count`) AS n FROM `player_items` WHERE `player_id` = "+u(p.GUID)), uint64(p.Inventory[0].Count))
	}
	if got := dbtest.Count(t, d, "SELECT SUM(`count`) AS n FROM `player_depotitems` WHERE `player_id` = 100"); got != int64(state.Players[0].Depots[0].Count) {
		t.Fatalf("depot count = %d", got)
	}
	if got := dbtest.Count(t, d, "SELECT SUM(`count`) AS n FROM `tile_items` WHERE `world_id` = 0"); got != int64(state.TileItems[0].Count) {
		t.Fatalf("house item count = %d", got)
	}
	if got := dbtest.Count(t, d, "SELECT `owner` AS n FROM `houses` WHERE `id` = 1 AND `world_id` = 0"); got != int64(state.Houses[0].Owner) {
		t.Fatalf("house owner = %d", got)
	}
	wantRows(t, "house list", rows(t, d, "SELECT `list` FROM `house_lists` WHERE `house_id` = 1 AND `world_id` = 0", "list"), "list="+state.Houses[0].Lists[0].Text)
	wantRows(t, "globals", rows(t, d, "SELECT `world_id`, `value` FROM `global_storage` WHERE `key` = 10 ORDER BY `world_id`", "world_id", "value"),
		"world_id=0|value="+state.GlobalStorage["10"], "world_id=1|value=other")
	literals := rows(t, d, "SELECT CAST(`key` AS CHAR) AS `key`, `value` FROM `otz_global_storage_text` WHERE `world_id` = 0", "key", "value")
	key, value := "quest", state.GlobalStorage["quest"]
	if exact, ok := state.GlobalStorage["Quest"]; ok {
		key, value = "Quest", exact
	}
	wantRows(t, "literal globals", literals, "key="+key+"|value="+value)
	wantRows(t, "marker", rows(t, d, "SELECT `operation_id` FROM `world_save_commits` WHERE `world_id` = 0", "operation_id"), "operation_id="+operation)
}

func textStorageSource(t *testing.T, d db.ContextSource, exec func(string) error) *worldSaveSource {
	t.Helper()
	return &worldSaveSource{ContextSource: d, exec: func(_ int, query string, _ db.Tx) error {
		return exec(query)
	}, query: func(query string, _ []any) {
		if strings.Contains(query, "_storage_text`") && strings.Contains(query, "FOR UPDATE") {
			t.Errorf("locking query on auxiliary: %s", query)
		}
	}}
}

func globalStorageSaveSources(t *testing.T, d db.ContextSource, ctx context.Context, worldWriting, peerReady chan struct{}, distinctWorlds bool) (*worldSaveSource, *worldSaveSource) {
	t.Helper()
	world := textStorageSource(t, d, func(query string) error {
		if strings.HasPrefix(query, "INSERT INTO `otz_global_storage_text`") {
			close(worldWriting)
			return waitTextStorageEvent(ctx, peerReady)
		}
		return ctx.Err()
	})
	peer := textStorageSource(t, d, func(query string) error {
		// InnoDB can block this delete on another world's uncommitted row.
		if distinctWorlds && strings.HasPrefix(query, "DELETE FROM `global_storage`") {
			close(peerReady)
		}
		return ctx.Err()
	})
	return world, peer
}

func TestWorldSaveGlobalStorageDeleteBarrier(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		worldWriting, peerReady := make(chan struct{}), make(chan struct{})
		world, peer := globalStorageSaveSources(t, nil, ctx, worldWriting, peerReady, true)
		worldDone := make(chan error, 1)
		go func() {
			worldDone <- world.exec(1, "INSERT INTO `otz_global_storage_text`", nil)
		}()
		<-worldWriting
		if err := peer.exec(1, "INSERT INTO `world_save_commits`", nil); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		select {
		case <-worldDone:
			t.Fatal("world save resumed before the peer reached global storage")
		default:
		}
		if err := peer.exec(1, "DELETE FROM `global_storage` WHERE `world_id` = ?;", nil); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		select {
		case err := <-worldDone:
			if err != nil {
				t.Fatal(err)
			}
		default:
			t.Fatal("world save still blocked when the peer reached the numeric delete")
		}
	})
}

func checkTextStorageCommits(t *testing.T, sources ...*worldSaveSource) {
	t.Helper()
	for i, source := range sources {
		if source.begun != 1 || source.committed != 1 {
			t.Errorf("operation %d: begins = %d, commits = %d", i+1, source.begun, source.committed)
		}
	}
}

func waitTextStorageEvent(ctx context.Context, event <-chan struct{}) error {
	select {
	case <-event:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
