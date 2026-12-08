// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"bytes"
	"cmp"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
)

func TestHouseDoorAccessListPersistsByCurrentDoorNumber(t *testing.T) {
	const (
		doorType    = 1209
		movableList = "# lista da porta móvel"
		sisterList  = "# lista da outra porta"
		guestList   = "# convidados da primeira casa"
		otherGuests = "# convidados da segunda casa"
	)
	itemDir := filepath.Join(refRoot(t), "data", "items")
	itemXML := filepath.Join(t.TempDir(), "items.xml")
	const movableDoor = `<items><item id="1209"><attribute key="type" value="door"/><attribute key="moveable" value="1"/></item></items>`
	if err := os.WriteFile(itemXML, []byte(movableDoor), 0o600); err != nil {
		t.Fatal(err)
	}
	catalog, _, err := items.Load(filepath.Join(itemDir, "items.otb"), itemXML, items.Options{
		SkipItemsVersion: true, RandomizationPath: filepath.Join(itemDir, "randomization.xml"),
	})
	if err != nil {
		t.Fatal(err)
	}

	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelError}))
	d := dbtest.NewPureSchemaLogged(t, log)
	dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "Conta da casa"})
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 42, Name: "Dono da casa", AccountID: 10})
	if _, err := d.Exec("INSERT INTO houses (id, world_id, owner, name) VALUES (1, 0, 0, 'Casa 1'), (2, 0, 0, 'Casa 2')"); err != nil {
		t.Fatal(err)
	}
	store := persist.New(d, persist.Config{})
	sisterPos := position.New(100, 100, 7)
	movablePos := position.New(101, 100, 7)
	dest := position.New(102, 100, 7)
	lastPos := position.New(103, 100, 7)

	loadTile := func(g *world.Game, pos position.Position, doorID byte) {
		t.Helper()
		specs := []otbm.ItemData{{ID: 103}}
		if doorID != 0 {
			specs = append(specs, otbm.ItemData{ID: doorType, Props: []byte{14, doorID}})
		}
		if err := g.LoadTile(pos, 0, 1, specs); err != nil {
			t.Fatal(err)
		}
	}
	makeGame := func(movableAt position.Position, doorID byte) *world.Game {
		g := world.NewGame(catalog, slog.New(slog.NewTextHandler(io.Discard, nil)))
		g.SetPersistence(store)
		loadTile(g, sisterPos, 8)
		loadTile(g, movableAt, doorID)
		g.Houses.Get(2, true)
		return g
	}
	checkReload := func(g *world.Game, doorID uint32, guests2 string) {
		t.Helper()
		if !g.LoadHouseState() {
			t.Fatal("LoadHouseState failed.")
		}
		for _, c := range []struct {
			house uint32
			lists []persist.HouseAccessList
		}{
			{1, []persist.HouseAccessList{{ListID: 8, Text: sisterList}, {ListID: doorID, Text: movableList}, {ListID: world.GuestList, Text: guestList}}},
			{2, []persist.HouseAccessList{{ListID: world.GuestList, Text: guests2}}},
		} {
			rows, ok := store.LoadHouseLists(0, c.house)
			slices.SortFunc(rows, func(a, b persist.HouseAccessList) int { return cmp.Compare(a.ListID, b.ListID) })
			if !ok || !slices.Equal(rows, c.lists) {
				t.Fatalf("Box %d: confirmed lists = %v, expected %v", c.house, rows, c.lists)
			}
			h := g.Houses.Get(c.house, false)
			if h.Owner() != 42 {
				t.Errorf("Box %d: reloaded owner = %d, expected 42", c.house, h.Owner())
			}
			for _, want := range c.lists {
				if text, found := h.AccessList(want.ListID); !found || text != want.Text {
					t.Errorf("Box %d, list %d recharged = %q, %t; expected %q", c.house, want.ListID, text, found, want.Text)
				}
			}
		}
	}

	g := makeGame(movablePos, 7)
	loadTile(g, dest, 0)
	h := g.Houses.Get(1, false)
	other := g.Houses.Get(2, false)
	h.ApplyState(persist.HouseState{Owner: 42})
	other.ApplyState(persist.HouseState{Owner: 42})
	h.SetAccessList(world.GuestList, guestList, store)
	h.SetAccessList(7, movableList, store)
	h.SetAccessList(8, sisterList, store)
	other.SetAccessList(world.GuestList, otherGuests, store)

	door := g.Map.TileAt(movablePos).Items()[0]
	door.SetDoorID(17)
	logs.Reset()
	g.SaveServerNow(false)
	if logs.Len() != 0 {
		t.Fatalf("Save with different numbers: %s", &logs)
	}
	checkReload(makeGame(movablePos, 17), 17, otherGuests)

	// Moving the door registers the same object again, so both entries use its current door number when saved.
	if ret := g.TeleportThing(nil, door, dest, false, false); ret != enums.RET_NOERROR || door.Position() != dest {
		t.Fatalf("Move door: return %v, position %v, expected %v", ret, door.Position(), dest)
	}
	door.SetDoorID(19)
	loadTile(g, lastPos, 9)
	const lastList = "# lista após a duplicata"
	h.SetAccessList(9, lastList, store)
	if got, ok := h.AccessList(9); !ok || got != lastList {
		t.Fatalf("sentinel list before save = %q, %t", got, ok)
	}
	if got := h.DoorPositions(); !slices.Equal(got, []position.Position{sisterPos, dest, dest, lastPos}) {
		t.Fatalf("door inscriptions after moving = %v", got)
	}
	const otherGuestsAfter = "# novos convidados da segunda casa"
	other.SetAccessList(world.GuestList, otherGuestsAfter, store)

	logs.Reset()
	g.SaveServerNow(false)
	const duplicate = "UNIQUE constraint failed: house_lists.house_id, house_lists.world_id, house_lists.listid"
	if got := logs.String(); strings.Count(got, "level=ERROR") != 3 || strings.Count(got, duplicate) != 3 {
		t.Fatalf("expected error of UNIQUE by saving attempt: %s", got)
	}
	// Each failed save rolls back the access lists for both houses.
	checkReload(makeGame(movablePos, 17), 17, otherGuests)
}

// The MySQL batching path can run against SQLite's original schema. Both
// engines reject a multi-row INSERT atomically on this UNIQUE constraint.
type houseSaveBatchDB struct{ db.Source }

func (d houseSaveBatchDB) NewScope() db.Scope {
	return houseSaveBatchScope{d.Source.NewScope()}
}

type houseSaveBatchScope struct{ db.Scope }

func (s houseSaveBatchScope) Begin() (db.Tx, error) {
	tx, err := s.Scope.Begin()
	if err != nil {
		return nil, err
	}
	return houseSaveBatchTx{tx}, nil
}

type houseSaveBatchTx struct{ db.Tx }

func (houseSaveBatchTx) MultiInsert() bool { return true }

func TestHouseDoorAccessListSaves(t *testing.T) {
	const (
		doorType = 1209
		door7    = "# acesso porta sete"
		door8    = "# acesso porta oito"
		guests1  = "# convidados da primeira casa"
		guests2  = "# convidados da segunda casa"
	)
	itemDir := filepath.Join(refRoot(t), "data", "items")
	itemXML := filepath.Join(t.TempDir(), "items.xml")
	const movableDoor = `<items><item id="1209"><attribute key="type" value="door"/><attribute key="moveable" value="1"/></item></items>`
	if err := os.WriteFile(itemXML, []byte(movableDoor), 0o600); err != nil {
		t.Fatal(err)
	}
	cat, _, err := items.Load(filepath.Join(itemDir, "items.otb"), itemXML, items.Options{
		SkipItemsVersion: true, RandomizationPath: filepath.Join(itemDir, "randomization.xml"),
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name       string
		move       bool
		batchBytes int
	}{
		{name: "sqlite_portas_distintas"},
		{name: "sqlite_porta_duplicada", move: true},
		// Door 8 comes first. At 8192 bytes it joins the guest batch; at 8193 it joins
		// the failing batch with both door 7 entries.
		{name: "lote_mysql_8192_bytes", move: true, batchBytes: 8192},
		{name: "lote_mysql_8193_bytes", move: true, batchBytes: 8193},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelError}))
			d := dbtest.NewPureSchemaLogged(t, log)
			dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "Conta da casa"})
			dbtest.AddPlayer(t, d, dbtest.Player{ID: 42, Name: "Dono da casa", AccountID: 10})
			if _, err := d.Exec("INSERT INTO houses (id, world_id, owner, name) VALUES (1, 0, 0, 'Casa 1'), (2, 0, 0, 'Casa 2')"); err != nil {
				t.Fatal(err)
			}
			if tc.batchBytes != 0 {
				d = houseSaveBatchDB{d}
			}
			store := persist.New(d, persist.Config{})
			door8Pos := position.New(100, 100, 7)
			door7Pos := position.New(101, 100, 7)
			dest := position.New(102, 100, 7)
			makeGame := func() *world.Game {
				t.Helper()
				g := world.NewGame(cat, slog.New(slog.NewTextHandler(io.Discard, nil)))
				g.SetPersistence(store)
				for _, tile := range []struct {
					at     position.Position
					doorID byte
				}{{door8Pos, 8}, {door7Pos, 7}, {dest, 0}} {
					data := []otbm.ItemData{{ID: 103}}
					if tile.doorID != 0 {
						data = append(data, otbm.ItemData{ID: doorType, Props: []byte{14, tile.doorID}})
					}
					if err := g.LoadTile(tile.at, 0, 1, data); err != nil {
						t.Fatal(err)
					}
				}
				g.Houses.Get(2, true)
				return g
			}

			g := makeGame()
			h := g.Houses.Get(1, false)
			other := g.Houses.Get(2, false)
			h.ApplyState(persist.HouseState{Owner: 42})
			other.ApplyState(persist.HouseState{Owner: 42})
			h.SetAccessList(world.GuestList, guests1, store)
			h.SetAccessList(7, door7, store)
			h.SetAccessList(8, door8, store)
			other.SetAccessList(world.GuestList, guests2, store)
			if tc.move {
				g.SaveServerNow(false)
				if logs.Len() != 0 {
					t.Fatalf("initial save of separate doors: %s", &logs)
				}
				guests := "# novos convidados da primeira casa"
				if tc.batchBytes != 0 {
					// Include the SQL tuple delimiters and fixed values when sizing the guest list for the batch boundary.
					guests = "#" + strings.Repeat("x", tc.batchBytes-len("(1, 0, 256, '#')"))
				}
				h.SetAccessList(world.GuestList, guests, store)
				h.SetAccessList(8, "# novo acesso porta oito", store)
				other.SetAccessList(world.GuestList, "# novos convidados da segunda casa", store)
				door := g.Map.TileAt(door7Pos).Items()[0]
				if ret := g.TeleportThing(nil, door, dest, false, false); ret != enums.RET_NOERROR || door.Position() != dest {
					t.Fatalf("Move the door to %v: return %v, position %v", dest, ret, door.Position())
				}
				if got := h.DoorPositions(); !slices.Equal(got, []position.Position{door8Pos, dest, dest}) {
					t.Fatalf("positions recorded in the house after moving the door = %v", got)
				}
			}

			logs.Reset()
			g.SaveServerNow(false)
			const duplicate = "UNIQUE constraint failed: house_lists.house_id, house_lists.world_id, house_lists.listid"
			if tc.move {
				if got := logs.String(); strings.Count(got, duplicate) != 3 || strings.Count(got, "level=ERROR") != 3 {
					t.Fatalf("expected error of UNIQUE in house_lists by saving attempt: %s", got)
				}
			} else if logs.Len() != 0 {
				t.Fatalf("the separate door save should not fail: %s", &logs)
			}

			// Check the committed contents and World reload.
			want1 := map[uint32]string{world.GuestList: guests1, 7: door7, 8: door8}
			reloaded := makeGame()
			if !reloaded.LoadHouseState() {
				t.Fatal("LoadHouseState failed.")
			}
			for id, want := range map[uint32]map[uint32]string{1: want1, 2: {world.GuestList: guests2}} {
				rows, ok := store.LoadHouseLists(0, id)
				got := make(map[uint32]string, len(rows))
				for _, row := range rows {
					got[row.ListID] = row.Text
				}
				if !ok || len(rows) != len(got) || !maps.Equal(got, want) {
					t.Fatalf("Box %d: Recorded IDs = %v, expected %v (including the text of each list)", id, slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(want)))
				}
				loaded := reloaded.Houses.Get(id, false)
				if loaded.Owner() != 42 {
					t.Errorf("Box %d: reloaded owner = %d, expected 42", id, loaded.Owner())
				}
				ids := []uint32{world.GuestList}
				if id == 1 {
					ids = append(ids, 7, 8)
				}
				for _, listID := range ids {
					raw, _ := loaded.AccessList(listID)
					if raw != want[listID] {
						t.Errorf("Box %d: Reloaded text from list %d differs (has %d bytes, expected %d)", id, listID, len(raw), len(want[listID]))
					}
				}
			}
		})
	}
}
