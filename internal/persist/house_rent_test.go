// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/position"
)

func TestHouseRentNegativeBalance(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		d := worldSaveFixture(t, env)
		w := NewWorldSaveWriter(d, Config{})
		mustExec(t, d, "UPDATE `players` SET `balance` = -1 WHERE `id` = 100")
		key := HouseRentOwnerKey{ID: 100}
		owners, err := w.LoadHouseRentOwners(t.Context(), 0, []HouseRentOwnerKey{key})
		if err != nil {
			t.Fatal(err)
		}
		house, err := w.LoadHouseRentHouse(t.Context(), 0, 1, HouseItemsDisabled, nil)
		if err != nil {
			t.Fatal(err)
		}
		owner := owners[key]
		paid := int64(1800000000)
		got := w.CommitHouseRent(t.Context(), HouseRentBatch{ID: 1, HouseID: 1, Before: house, Owner: &owner, BankDebit: 25, PaidUntil: &paid})
		if got.Outcome != WorldSaveRolledBack || !errors.Is(got.Err, ErrHouseRentChanged) {
			t.Fatalf("negative balance debit = %+v", got)
		}
		if n := dbtest.Count(t, d, "SELECT `balance` AS n FROM `players` WHERE `id` = 100"); n != -1 {
			t.Fatalf("balance = %d, want -1", n)
		}
		if n := dbtest.Count(t, d, "SELECT `paid` AS n FROM `houses` WHERE `id` = 1 AND `world_id` = 0"); n == paid {
			t.Fatal("paid-until changed by a rejected debit")
		}
	})
}

// rentSQLCount counts the per-tile statements of the positional eviction path.
type rentSQLCount struct {
	db.ContextSource
	selects, deletes int
}

type rentCountTx struct {
	db.Tx
	c *rentSQLCount
}

func (s *rentSQLCount) BeginContext(ctx context.Context) (db.Tx, error) {
	tx, err := s.ContextSource.BeginContext(ctx)
	if err != nil {
		return nil, err
	}
	return &rentCountTx{Tx: tx, c: s}, nil
}

func (t *rentCountTx) StoreQuery(q string, args ...any) (db.Result, error) {
	if strings.Contains(q, "FROM `tiles`") || strings.Contains(q, "FROM `tile_items`") {
		t.c.selects++
	}
	return t.Tx.StoreQuery(q, args...)
}

func (t *rentCountTx) Exec(q string, args ...any) (db.ExecResult, error) {
	if strings.HasPrefix(q, "DELETE FROM `tile_items`") {
		t.c.deletes++
	}
	return t.Tx.Exec(q, args...)
}

func TestHouseRentPositionalBatches(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		type variant struct {
			tiles  int
			legacy bool
		}
		var variants []variant
		for _, tiles := range []int{1, 64, 128, 600} {
			variants = append(variants, variant{tiles, false}, variant{tiles, true})
		}
		for _, v := range variants {
			tiles, legacy := v.tiles, v.legacy
			name := itoa64(int64(tiles))
			if legacy {
				name += "/legacy"
			}
			t.Run(name, func(t *testing.T) {
				d := worldSaveFixture(t, env)
				// Legacy rows are ownerless; relational rows belong to the legacy house 3.
				sourceHouse := 3
				if legacy {
					sourceHouse = 0
				}
				legacyAt := make(map[uint32]position.Position)
				mustExec(t, d, "UPDATE `houses` SET `owner` = 100 WHERE `id` = 2 AND `world_id` = 0")
				mustExec(t, d, "INSERT INTO `houses` (`id`, `world_id`, `owner`, `name`) VALUES (3, 0, 0, 'legacy')")
				if legacy {
					mustExec(t, d, "INSERT INTO `houses` (`id`, `world_id`, `owner`, `name`) VALUES (0, 0, 0, 'Legacy')")
				}
				// IDs descend so that FallbackTiles order differs from both key order and insertion order.
				var fallback []uint32
				var depot []ItemRecord
				for start := 0; start < tiles; start += 100 {
					var tileRows, itemRows []string
					var tileArgs, itemArgs []any
					for i := start; i < min(start+100, tiles); i++ {
						id := uint32(5000 - i)
						fallback = append(fallback, id)
						tileRows = append(tileRows, "(?, 0, ?, ?, 100, 7), (?, 1, 1, ?, 100, 7)")
						tileArgs = append(tileArgs, id, sourceHouse, 100+i, id, 100+i)
						legacyAt[id] = position.New(uint16(100+i), 100, 7)
						itemRows = append(itemRows, "(?, 0, 1, 0, 2148, ?, ?), (?, 0, 2, 0, 2152, ?, ?), (?, 1, 1, 0, 2148, 9, 'other world')")
						itemArgs = append(itemArgs, id, 1+i%90, []byte{byte(i)}, id, 2, []byte{byte(i), 1}, id)
						depot = append(depot, item(7, 2152, 2, []byte{byte(i), 1}), item(7, 2148, uint16(1+i%90), []byte{byte(i)}))
					}
					mustExec(t, d, "INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) VALUES "+strings.Join(tileRows, ", "), tileArgs...)
					mustExec(t, d, "INSERT INTO `tile_items` (`tile_id`, `world_id`, `sid`, `pid`, `itemtype`, `count`, `attributes`) VALUES "+strings.Join(itemRows, ", "), itemArgs...)
				}
				counter := &rentSQLCount{ContextSource: d}
				w := NewWorldSaveWriter(counter, Config{})
				ww := w.(*worldSaveWriter)
				read := func() HouseRentHouse {
					t.Helper()
					tx, err := counter.BeginContext(t.Context())
					if err != nil {
						t.Fatal(err)
					}
					defer func() { _ = tx.Rollback() }()
					house, err := ww.readRentHouse(tx, 0, 2, HouseItemsRelational, fallback, false)
					if err != nil {
						t.Fatal(err)
					}
					return house
				}
				house := read()
				batches := (tiles + houseIDBatchSize - 1) / houseIDBatchSize
				// One associated-tiles query plus a tile and an item query per batch.
				perRead := 1 + 2*batches
				if counter.selects != perRead || len(house.Items.Tiles) != tiles || len(house.Items.TileItems) != 2*tiles {
					t.Fatalf("read: %d selects (want %d), %d tiles, %d items", counter.selects, perRead, len(house.Items.Tiles), len(house.Items.TileItems))
				}
				for i, tile := range house.Items.Tiles {
					if tile.ID != fallback[i] || tile.HouseID != uint32(sourceHouse) || tile.Pos.X != uint16(100+i) {
						t.Fatalf("tile %d = %+v, want id %d in world 0", i, tile, fallback[i])
					}
					if a, b := house.Items.TileItems[2*i], house.Items.TileItems[2*i+1]; a.TileID != tile.ID || b.TileID != tile.ID || a.SID != 2 || b.SID != 1 {
						t.Fatalf("items of tile %d = %+v, %+v", tile.ID, a, b)
					}
				}

				key := HouseRentOwnerKey{ID: 100}
				owners, err := w.LoadHouseRentOwners(t.Context(), 0, []HouseRentOwnerKey{key})
				if err != nil {
					t.Fatal(err)
				}
				owner := owners[key]
				plan := HouseRentBatch{HouseID: 2, Before: house, Owner: &owner,
					Eviction: &TransferHouse{ID: 2, ClearOnly: true, Items: TransferHouseItems{Format: HouseItemsRelational}},
					Depot:    &HouseRentDepot{Slot: 7, After: depot},
				}
				if legacy {
					// A stale position must abort the whole commit before anything is written.
					stale := maps.Clone(legacyAt)
					stale[fallback[tiles-1]] = position.New(9000, 9000, 7)
					bad := plan
					bad.Eviction = &TransferHouse{ID: 2, ClearOnly: true, Items: plan.Eviction.Items, LegacyTileIDs: stale}
					if got := w.CommitHouseRent(t.Context(), bad); got.Outcome != WorldSaveRolledBack || got.Err == nil {
						t.Fatalf("stale position commit = %+v", got)
					}
					if n := dbtest.Count(t, d, "SELECT COUNT(*) AS n FROM `tile_items` WHERE `world_id` = 0 AND `tile_id` >= 5000 - "+itoa64(int64(tiles))); n != int64(2*tiles) {
						t.Fatalf("rollback left %d source items, want %d", n, 2*tiles)
					}
					if n := dbtest.Count(t, d, "SELECT COUNT(*) AS n FROM `tiles` WHERE `world_id` = 0 AND `house_id` = 0 AND `id` >= 5000 - "+itoa64(int64(tiles))); n != int64(tiles) {
						t.Fatalf("rollback left %d source tiles, want %d", n, tiles)
					}
					if n := dbtest.Count(t, d, "SELECT `clear` AS n FROM `houses` WHERE `id` = 2 AND `world_id` = 0"); n != 1 {
						t.Fatal("rollback consumed the clear")
					}
					plan.Eviction.LegacyTileIDs = legacyAt
				}
				counter.selects, counter.deletes = 0, 0
				if got := w.CommitHouseRent(t.Context(), plan); got.Outcome != WorldSaveCommitted || got.Err != nil {
					t.Fatalf("commit = %+v", got)
				}
				// Fixed costs outside the per-tile path: the legacy tile store probe
				// and the orphan tile_items cleanup of the transfer. Legacy rows add
				// one position lookup and one item delete per batch.
				wantSelects, wantDeletes := perRead+1, batches+1
				if legacy {
					wantSelects, wantDeletes = wantSelects+batches, wantDeletes+batches
				}
				if counter.selects != wantSelects || counter.deletes != wantDeletes {
					t.Fatalf("commit: %d selects (want %d), %d deletes (want %d)", counter.selects, wantSelects, counter.deletes, wantDeletes)
				}
				stored, err := w.LoadHouseRentDepot(t.Context(), 100, 7)
				if err != nil || !sameRentDepot(stored, depot) {
					t.Fatalf("depot = %d records, want %d: %v", len(stored), len(depot), err)
				}
				if n := dbtest.Count(t, d, "SELECT COUNT(*) AS n FROM `tile_items` WHERE `world_id` = 0 AND `tile_id` >= 5000 - "+itoa64(int64(tiles))); n != 0 {
					t.Fatalf("%d source items left in world 0", n)
				}
				if legacy {
					if n := dbtest.Count(t, d, "SELECT COUNT(*) AS n FROM `tiles` WHERE `world_id` = 0 AND `id` >= 5000 - "+itoa64(int64(tiles))); n != 0 {
						t.Fatalf("%d legacy source tiles left in world 0", n)
					}
				}
				if n := dbtest.Count(t, d, "SELECT COUNT(*) AS n FROM `tile_items` WHERE `world_id` = 1 AND `tile_id` >= 5000 - "+itoa64(int64(tiles))); n != int64(tiles) {
					t.Fatalf("world 1 holds %d items, want %d", n, tiles)
				}
				if n := dbtest.Count(t, d, "SELECT `clear` AS n FROM `houses` WHERE `id` = 2 AND `world_id` = 0"); n != 0 {
					t.Fatal("clear was not consumed")
				}
				if _, err := ww.readRentHouse(mustRentTx(t, counter), 0, 2, HouseItemsRelational, append(slices.Clone(fallback), 4000000), false); !errors.Is(err, ErrHouseRentChanged) {
					t.Fatalf("missing positional tile = %v", err)
				}
			})
		}
	})
}

func mustRentTx(t *testing.T, s db.ContextSource) db.Tx {
	t.Helper()
	tx, err := s.BeginContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	return tx
}

// fuzzRentReader decodes the fuzz input as a deterministic script; an
// exhausted input yields zeros so every input maps to a valid script.
type fuzzRentReader struct{ data []byte }

func (r *fuzzRentReader) nextByte() byte {
	if len(r.data) == 0 {
		return 0
	}
	b := r.data[0]
	r.data = r.data[1:]
	return b
}

func (r *fuzzRentReader) readChunk() []byte {
	n := int(r.nextByte()) % 17
	n = min(n, len(r.data))
	out := bytes.Clone(r.data[:n])
	r.data = r.data[n:]
	return out
}

// fuzzRentSnapshot captures the house, player and commit rows checked for rollback.
func fuzzRentSnapshot(t *testing.T, d db.DB) string {
	t.Helper()
	var out bytes.Buffer
	for _, table := range []struct{ name, order string }{
		{"houses", "`world_id`, `id`"},
		{"house_lists", "`world_id`, `house_id`, `listid`"},
		{"house_data", "`world_id`, `house_id`"},
		{"tiles", "`id`"},
		{"tile_items", "`world_id`, `tile_id`, `sid`"},
		{"players", "`id`"},
		{"player_depotitems", "`player_id`, `sid`"},
		{"world_save_commits", "`world_id`"},
	} {
		out.WriteString(dbtest.DumpTable(t, d, table.name, table.order))
	}
	return out.String()
}

// fuzzRentOtherWorld captures the rows of world 1, which no world 0 rent
// commit may ever change.
func fuzzRentOtherWorld(t *testing.T, d db.DB) string {
	t.Helper()
	return fmt.Sprint(
		rows(t, d, "SELECT `owner`, `paid`, `warnings` FROM `houses` WHERE `world_id` = 1", "owner", "paid", "warnings"),
		rows(t, d, "SELECT `house_id`, `listid`, `list` FROM `house_lists` WHERE `world_id` = 1 ORDER BY `listid`", "house_id", "listid", "list"),
		rows(t, d, "SELECT `house_id`, `data` FROM `house_data` WHERE `world_id` = 1", "house_id", "data"),
		rows(t, d, "SELECT `id`, `house_id` FROM `tiles` WHERE `world_id` = 1 ORDER BY `id`", "id", "house_id"),
		rows(t, d, "SELECT `tile_id`, `sid` FROM `tile_items` WHERE `world_id` = 1 ORDER BY `tile_id`, `sid`", "tile_id", "sid"),
	)
}

// fuzzRentSeed fills house 1 with fuzz-shaped legacy rows: a house_data blob,
// tiles owned by the house (or unowned positional tiles), and tile items.
// It returns the unowned tile IDs and their positions.
func fuzzRentSeed(t *testing.T, d db.DB, r *fuzzRentReader) (map[uint32]position.Position, []uint32) {
	t.Helper()
	mustExec(t, d, "INSERT INTO `house_data` (`house_id`, `world_id`, `data`) VALUES (1, 0, ?)", r.readChunk())
	mustExec(t, d, "INSERT INTO `house_data` (`house_id`, `world_id`, `data`) VALUES (1, 1, ?)", []byte("other-world"))
	mustExec(t, d, "INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) VALUES (900, 1, 1, 100, 100, 7)")
	mustExec(t, d, "INSERT INTO `tile_items` (`tile_id`, `world_id`, `sid`, `pid`, `itemtype`, `count`, `attributes`) VALUES (900, 1, 1, 0, 2148, 1, ?)", []byte("other-world"))

	owned := r.nextByte()&1 == 0
	legacy := map[uint32]position.Position{}
	var fallback []uint32
	tiles := uint32(r.nextByte() % 5)
	for id := uint32(1); id <= tiles; id++ {
		pos := position.Position{X: 100 + uint16(r.nextByte()%3), Y: 100 + uint16(r.nextByte()%3), Z: 7}
		house := uint32(0)
		if owned {
			house = 1
		} else {
			legacy[id] = pos
			fallback = append(fallback, id)
		}
		mustExec(t, d, "INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) VALUES (?, 0, ?, ?, ?, ?)", id, house, pos.X, pos.Y, pos.Z)
		items := int32(r.nextByte() % 3)
		for sid := int32(1); sid <= items; sid++ {
			mustExec(t, d, "INSERT INTO `tile_items` (`tile_id`, `world_id`, `sid`, `pid`, `itemtype`, `count`, `attributes`) VALUES (?, 0, ?, 0, 2148, 1, ?)",
				id, sid, r.readChunk())
		}
	}
	return legacy, fallback
}

// fuzzRentEviction builds the replacement items for an eviction plan.
func fuzzRentEviction(r *fuzzRentReader, before HouseRentHouse, legacy map[uint32]position.Position) *TransferHouse {
	evict := &TransferHouse{ID: 1, Items: TransferHouseItems{Format: before.Items.Format}}
	switch r.nextByte() % 3 {
	case 0:
		evict.Record = &HouseRecord{ID: 1, Owner: 0, Paid: int64(r.nextByte()), Warnings: uint32(r.nextByte() % 4)}
	case 1:
		evict.ClearOnly = true
	default:
		evict.Record = &HouseRecord{ID: 1, Owner: uint32(r.nextByte() % 3), Lists: []HouseAccessList{{ListID: 256, Text: string(r.readChunk())}}}
	}
	switch before.Items.Format {
	case HouseItemsBinary:
		for range r.nextByte() % 3 {
			evict.Items.HouseBlobs = append(evict.Items.HouseBlobs, HouseBlob{HouseID: 1, Data: r.readChunk()})
		}
	case HouseItemsRelational:
		if len(before.FallbackTiles) != 0 {
			evict.LegacyTileIDs = legacy
		}
		tiles := uint32(r.nextByte() % 4)
		for id := uint32(1); id <= tiles; id++ {
			evict.Items.Tiles = append(evict.Items.Tiles, TileRow{ID: id, HouseID: 1,
				Pos: position.Position{X: 100 + uint16(r.nextByte()%3), Y: 100 + uint16(r.nextByte()%3), Z: 7}})
			if r.nextByte()&1 == 0 {
				evict.Items.TileItems = append(evict.Items.TileItems, TileItemRow{TileID: id, SID: 1, ItemType: 2148, Count: 1, Attrs: r.readChunk()})
			}
		}
	}
	return evict
}

func newFuzzRentWorld(t *testing.T) (db.ContextSource, HouseRentStore) {
	t.Helper()
	_, src := env(t)
	if err := db.EnsureWorldSaveSchema(src); err != nil {
		t.Fatal(err)
	}
	d := src.(db.ContextSource)
	houseWorld(t, d)
	return d, NewWorldSaveWriter(d, Config{})
}

// fuzzRentTileContents compares persisted tiles independently of their assigned IDs.
func fuzzRentTileContents(items TransferHouseItems) []string {
	byTile := make(map[uint32][]string)
	for _, item := range items.TileItems {
		byTile[item.TileID] = append(byTile[item.TileID],
			fmt.Sprintf("%d/%d/%d/%d/%x", item.SID, item.PID, item.ItemType, item.Count, item.Attrs))
	}
	contents := make([]string, 0, len(items.Tiles))
	for _, tile := range items.Tiles {
		rows := byTile[tile.ID]
		slices.Sort(rows)
		contents = append(contents, fmt.Sprintf("%s %v", tile.Pos, rows))
	}
	slices.Sort(contents)
	return contents
}

func checkFuzzRentEviction(t *testing.T, d db.DB, w HouseRentStore, plan HouseRentBatch) {
	t.Helper()
	evict := plan.Eviction
	got, err := w.LoadHouseRentHouse(t.Context(), plan.WorldID, plan.HouseID, evict.Items.Format, nil)
	if err != nil {
		t.Fatalf("step %d: read committed eviction: %v", plan.ID, err)
	}
	wantState, wantLists := plan.Before.State, plan.Before.Lists
	wantState.Clear = false
	if rec := evict.Record; rec != nil {
		wantState = HouseState{ID: rec.ID, Owner: rec.Owner, PaidUntil: rec.Paid,
			Warnings: rec.Warnings, LastWarning: rec.LastWarning}
		// saveHouse writes a list only when its text is non-empty. Cut at the
		// first NUL afterwards: the loader stops there, and a saved NUL still
		// leaves a row whose remaining text is empty.
		wantLists = slices.DeleteFunc(slices.Clone(rec.Lists), func(list HouseAccessList) bool {
			return list.Text == ""
		})
		for i := range wantLists {
			if n := strings.IndexByte(wantLists[i].Text, 0); n >= 0 {
				wantLists[i].Text = wantLists[i].Text[:n]
			}
		}
		slices.SortFunc(wantLists, func(a, b HouseAccessList) int { return cmp.Compare(a.ListID, b.ListID) })
	}
	if got.State != wantState || !slices.Equal(got.Lists, wantLists) {
		t.Fatalf("step %d: eviction state/lists = %+v / %v, want %+v / %v", plan.ID, got.State, got.Lists, wantState, wantLists)
	}
	switch evict.Items.Format {
	case HouseItemsBinary:
		if !sameRentHouseItems(got.Items, evict.Items) {
			t.Fatalf("step %d: house_data = %v, want %v", plan.ID, got.Items.HouseBlobs, evict.Items.HouseBlobs)
		}
	case HouseItemsRelational:
		if actual, want := fuzzRentTileContents(got.Items), fuzzRentTileContents(evict.Items); !slices.Equal(actual, want) {
			t.Fatalf("step %d: tiles/items = %v, want %v", plan.ID, actual, want)
		}
		const ownerless = "SELECT `id` FROM `tiles` WHERE `world_id` = ? AND `house_id` = 0 AND (`id` = ? OR (`x` = ? AND `y` = ? AND `z` = ?))"
		for id, pos := range evict.LegacyTileIDs {
			r, err := d.StoreQuery(ownerless, plan.WorldID, storedTileID(d, id), pos.X, pos.Y, pos.Z)
			if err != nil {
				t.Fatalf("step %d: check consumed legacy tile %d: %v", plan.ID, id, err)
			}
			if r != nil {
				r.Close()
				t.Fatalf("step %d: ownerless tile remains at legacy ID %d or position %s", plan.ID, id, pos)
			}
		}
	}
}

func TestHouseRentAndLegacyTilesEvictions(t *testing.T) {
	for _, tc := range []struct {
		name      string
		format    HouseItemsFormat
		fallback  bool
		conflict  bool
		clearOnly bool
		blobs     []HouseBlob
	}{
		{name: "relational", format: HouseItemsRelational},
		{name: "relational fallback", format: HouseItemsRelational, fallback: true},
		{name: "binary empty clear", format: HouseItemsBinary, clearOnly: true},
		{name: "binary one blob", format: HouseItemsBinary, blobs: []HouseBlob{{HouseID: 1, Data: []byte{0, 0xff, 0x21}}}},
		{name: "relational fallback conflict", format: HouseItemsRelational, fallback: true, conflict: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, w := newFuzzRentWorld(t)
			mustExec(t, d, "UPDATE `houses` SET `clear` = 1 WHERE `id` = 1 AND `world_id` = 0")
			evict := &TransferHouse{ID: 1, ClearOnly: tc.clearOnly, Items: TransferHouseItems{Format: tc.format, HouseBlobs: tc.blobs}}
			if !tc.clearOnly {
				evict.Record = &HouseRecord{ID: 1, Owner: 101, Paid: 1800000000, Warnings: 1, LastWarning: 1790000000,
					Lists: []HouseAccessList{{ListID: 256, Text: "Replacement"}}}
			}
			var fallback []uint32
			if tc.format == HouseItemsRelational {
				var houseID uint32 = 1
				if tc.fallback {
					houseID = 0
					fallback = []uint32{7}
					evict.LegacyTileIDs = map[uint32]position.Position{7: {X: 100, Y: 100, Z: 7}}
				}
				mustExec(t, d, "INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) VALUES (7, 0, ?, 100, 100, 7)", houseID)
				mustExec(t, d, "INSERT INTO `tile_items` (`tile_id`, `world_id`, `sid`, `pid`, `itemtype`, `count`, `attributes`) VALUES (7, 0, 1, 0, 2148, 1, ?)", []byte("old"))
				evict.Items.Tiles = []TileRow{{ID: 99, HouseID: 1, Pos: position.Position{X: 101, Y: 100, Z: 7}}}
				evict.Items.TileItems = []TileItemRow{{TileID: 99, SID: 1, ItemType: 2152, Count: 2, Attrs: []byte("new")}}
			} else {
				mustExec(t, d, "INSERT INTO `house_data` (`house_id`, `world_id`, `data`) VALUES (1, 0, ?)", []byte("old"))
			}
			before, err := w.LoadHouseRentHouse(t.Context(), 0, 1, tc.format, fallback)
			if err != nil {
				t.Fatal(err)
			}
			if tc.fallback && (!slices.Equal(before.FallbackTiles, fallback) || len(before.Items.Tiles) != 1 ||
				before.Items.Tiles[0].ID != 7 || len(before.Items.TileItems) != 1 || before.Items.TileItems[0].ItemType != 2148) {
				t.Fatalf("expected positional tile and item in rent image, got %+v", before)
			}
			key := HouseRentOwnerKey{ID: before.State.Owner}
			owners, err := w.LoadHouseRentOwners(t.Context(), 0, []HouseRentOwnerKey{key})
			if err != nil {
				t.Fatal(err)
			}
			owner := owners[key]
			plan := HouseRentBatch{ID: 1, HouseID: 1, Before: before, Owner: &owner, Eviction: evict}
			var snapshot string
			if tc.conflict {
				mustExec(t, d, "INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) VALUES (8, 0, 2, 100, 100, 7)")
				snapshot = fuzzRentSnapshot(t, d)
			}
			got := w.CommitHouseRent(t.Context(), plan)
			if tc.conflict {
				if got.Outcome != WorldSaveRolledBack || got.Stage != WorldSaveItems ||
					got.Err == nil || !strings.Contains(got.Err.Error(), "no longer matches position") || got.CleanupErr != nil {
					t.Fatalf("expected rollback on positional conflict during item write, got %+v", got)
				}
				if fuzzRentSnapshot(t, d) != snapshot {
					t.Fatal("positional conflict changed durable rows")
				}
				return
			}
			if got.Outcome != WorldSaveCommitted || got.Err != nil {
				t.Fatalf("expected eviction commit, got %+v", got)
			}
			checkFuzzRentEviction(t, d, w, plan)
		})
	}
}

// A saved list is kept when its text is non-empty, then the loader stops at
// the first NUL. An empty write is omitted, so it must not reappear.
func TestHouseRentListTextStopsAtNul(t *testing.T) {
	blob := []byte{0, 0xff, 0x21}
	for _, tc := range []struct {
		name string
		text string
		want []HouseAccessList
	}{
		{name: "nul only stays as an empty list", text: "\x00", want: []HouseAccessList{{ListID: 256, Text: ""}}},
		{name: "text after a nul is dropped", text: "a\x00b", want: []HouseAccessList{{ListID: 256, Text: "a"}}},
		{name: "empty text is not stored", text: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, w := newFuzzRentWorld(t)
			mustExec(t, d, "INSERT INTO `house_data` (`house_id`, `world_id`, `data`) VALUES (1, 0, ?)", []byte("old"))
			evict := &TransferHouse{
				ID: 1,
				Items: TransferHouseItems{Format: HouseItemsBinary,
					HouseBlobs: []HouseBlob{{HouseID: 1, Data: blob}}},
				Record: &HouseRecord{ID: 1, Owner: 101, Paid: 1800000000, Warnings: 1, LastWarning: 1790000000,
					Lists: []HouseAccessList{{ListID: 256, Text: tc.text}}},
			}
			before, err := w.LoadHouseRentHouse(t.Context(), 0, 1, HouseItemsBinary, nil)
			if err != nil {
				t.Fatal(err)
			}
			key := HouseRentOwnerKey{ID: before.State.Owner}
			owners, err := w.LoadHouseRentOwners(t.Context(), 0, []HouseRentOwnerKey{key})
			if err != nil {
				t.Fatal(err)
			}
			owner := owners[key]
			plan := HouseRentBatch{ID: 1, HouseID: 1, Before: before, Owner: &owner, Eviction: evict}
			got := w.CommitHouseRent(t.Context(), plan)
			if got.Outcome != WorldSaveCommitted || got.Err != nil {
				t.Fatalf("expected eviction commit, got %+v", got)
			}
			loaded, err := w.LoadHouseRentHouse(t.Context(), 0, 1, HouseItemsBinary, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(loaded.Lists, tc.want) {
				t.Fatalf("lists = %#v, want %#v", loaded.Lists, tc.want)
			}
			checkFuzzRentEviction(t, d, w, plan)
		})
	}
}

// FuzzHouseRentAndLegacyTiles drives rent payments, warnings and evictions
// across legacy house_data blobs, positional legacy tiles and relational
// tiles, with owner transitions between plan and commit. A rejected or stale
// plan must leave the database untouched, a committed plan must apply exactly
// its change, and world 1 must never move.
func FuzzHouseRentAndLegacyTiles(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{7, 1, 5, 0, 2, 4, 0, 4, 8, 30, 0, 2, 0, 7, 0, 8, 3, 3, 4, 3})
	f.Add([]byte{242, 8, 200, 2, 4, 5, 200, 0, 200, 3, 4, 200, 1, 8, 8, 8, 4, 122, 1, 1})
	f.Add([]byte{0, 7, 1, 8, 5, 4, 200, 248, 4, 5, 0, 5, 5, 8, 8, 200, 4, 0, 5, 2, 2, 7})
	f.Add([]byte{2, 1, 3, 2, 5, 0, 1, 1, 2, 7, 5, 47, 200, 3, 0, 1, 0, 4, 0, 1, 1, 200, 183, 4, 5, 5, 3, 2, 0})
	f.Add(bytes.Repeat([]byte{0xff, 0x01, 0x80}, 40))

	f.Fuzz(runHouseRentAndLegacyTiles)
}

func runHouseRentAndLegacyTiles(t *testing.T, input []byte) {
	d, w := newFuzzRentWorld(t)
	r := &fuzzRentReader{data: input}
	legacy, fallback := fuzzRentSeed(t, d, r)
	formats := []HouseItemsFormat{HouseItemsDisabled, HouseItemsRelational, HouseItemsBinary}
	otherWorld := fuzzRentOtherWorld(t, d)

	for step := uint64(1); step <= 4; step++ {
		state, err := w.LoadHouseRentHouse(t.Context(), 0, 1, HouseItemsDisabled, nil)
		if err != nil {
			t.Fatalf("step %d: read house state: %v", step, err)
		}
		owner := HouseRentOwnerKey{ID: state.State.Owner, Guild: r.nextByte()%5 == 0}
		owners, err := w.LoadHouseRentOwners(t.Context(), 0, []HouseRentOwnerKey{owner})
		if err != nil {
			t.Fatalf("step %d: read rent owner: %v", step, err)
		}
		ownerImage := owners[owner]

		// Only an eviction may replace house items, so the action decides
		// which formats are meaningful; one input in eight keeps a mismatch.
		action := r.nextByte() % 3
		format := HouseItemsDisabled
		if action == 2 {
			format = formats[1+int(r.nextByte())%2]
		}
		if r.nextByte()%8 == 0 {
			format = formats[int(r.nextByte())%len(formats)]
		}
		var fallbackTiles []uint32
		if format == HouseItemsRelational && r.nextByte()&1 == 0 {
			fallbackTiles = fallback
		}
		before, err := w.LoadHouseRentHouse(t.Context(), 0, 1, format, fallbackTiles)
		if err != nil && !errors.Is(err, ErrHouseRentChanged) {
			t.Fatalf("step %d: read rent house: %v", step, err)
		}
		if err != nil {
			continue
		}

		plan := HouseRentBatch{ID: step, HouseID: 1, Before: before, Owner: &ownerImage}
		switch action {
		case 0:
			paid := int64(1800000000) + int64(r.nextByte())
			plan.PaidUntil = &paid
		case 1:
			plan.Warning = &HouseRentWarning{Count: uint32(r.nextByte() % 6), At: 1800000000 + int64(r.nextByte())}
		default:
			plan.Eviction = fuzzRentEviction(r, before, legacy)
		}

		// Owner transition between planning and commit makes the plan stale.
		stale := false
		if r.nextByte()%4 == 0 {
			next := uint32(r.nextByte()%3) + 100
			stale = next != before.State.Owner
			mustExec(t, d, "UPDATE `houses` SET `owner` = ? WHERE `id` = 1 AND `world_id` = 0", next)
		}
		beforeRows := fuzzRentSnapshot(t, d)
		result := w.CommitHouseRent(t.Context(), plan)
		switch result.Outcome {
		case WorldSaveCommitted:
			if stale {
				t.Fatalf("step %d: plan built on a previous owner committed", step)
			}
			if plan.PaidUntil != nil && dbtest.Count(t, d, "SELECT `paid` AS n FROM `houses` WHERE `id` = 1 AND `world_id` = 0") != *plan.PaidUntil {
				t.Fatalf("step %d: paid change lost", step)
			}
			if plan.Warning != nil && (dbtest.Count(t, d, "SELECT `warnings` AS n FROM `houses` WHERE `id` = 1 AND `world_id` = 0") != int64(plan.Warning.Count) ||
				dbtest.Count(t, d, "SELECT `lastwarning` AS n FROM `houses` WHERE `id` = 1 AND `world_id` = 0") != plan.Warning.At) {
				t.Fatalf("step %d: warning change lost", step)
			}
			if plan.Eviction != nil {
				checkFuzzRentEviction(t, d, w, plan)
			}
			wantRows(t, "rent commit marker", rows(t, d, "SELECT `operation_id` FROM `world_save_commits` WHERE `world_id` = 0", "operation_id"), "operation_id="+result.OperationID)
		case WorldSaveRolledBack:
			if result.Err == nil {
				t.Fatalf("step %d: rollback without an error", step)
			}
			if got := fuzzRentSnapshot(t, d); got != beforeRows {
				t.Fatalf("step %d: rolled back plan changed durable state (stage %s, err %v)", step, result.Stage, result.Err)
			}
		default:
			t.Fatalf("step %d: unexpected outcome %q: %v", step, result.Outcome, result.Err)
		}
		if got := fuzzRentOtherWorld(t, d); got != otherWorld {
			t.Fatalf("step %d: world 1 changed", step)
		}
	}
}
