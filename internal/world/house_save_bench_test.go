// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/persist"
)

func newHouseSaveFixture(t testing.TB, count int) (*Game, []*Item) {
	t.Helper()
	itemDir := filepath.Join("testdata", "house-save")
	catalog, _, err := items.Load(filepath.Join(itemDir, "items.otb"), filepath.Join(itemDir, "items.xml"), items.Options{})
	if err != nil {
		t.Fatal(err)
	}
	g := NewGame(catalog, slog.New(slog.NewTextHandler(io.Discard, nil)))
	g.Config = testConfig(t, "useHouseDataStorage = false\n")
	g.HouseRecords = &houseStore{}
	coins := make([]*Item, count)
	for i := range coins {
		h := g.Houses.Get(uint32(i+1), true)
		tile := newTile(pos(uint16(100+i), 100, 7), true, h)
		h.AddTile(tile)
		coin := g.CreateItem(goldCoin, 1)
		if coin == nil {
			t.Fatal("could not create the house item")
		}
		tile.InternalAddItem(coin)
		coins[i] = coin
	}
	return g, coins
}

type houseSaveSQLSource struct {
	db.ContextSource
	meta, items int
}

type houseSaveSQLTx struct {
	db.Tx
	source *houseSaveSQLSource
}

func (s *houseSaveSQLSource) BeginContext(ctx context.Context) (db.Tx, error) {
	tx, err := s.ContextSource.BeginContext(ctx)
	if err != nil {
		return nil, err
	}
	return houseSaveSQLTx{Tx: tx, source: s}, nil
}

func (tx houseSaveSQLTx) Exec(query string, args ...any) (db.ExecResult, error) {
	tx.count(query)
	return tx.Tx.Exec(query, args...)
}

func (tx houseSaveSQLTx) StoreQuery(query string, args ...any) (db.Result, error) {
	tx.count(query)
	return tx.Tx.StoreQuery(query, args...)
}

func (tx houseSaveSQLTx) count(query string) {
	if strings.Contains(query, "`houses`") || strings.Contains(query, "`house_lists`") {
		tx.source.meta++
	}
	if strings.Contains(query, "`tiles`") || strings.Contains(query, "`tile_items`") ||
		strings.Contains(query, "`house_data`") || strings.Contains(query, "`tile_store`") {
		tx.source.items++
	}
}

func BenchmarkWorldSaveHouses(b *testing.B) {
	const houses = 16
	for _, dirty := range []int{0, 1, houses} {
		b.Run(fmt.Sprintf("changed_%d_of_%d", dirty, houses), func(b *testing.B) {
			g, coins := newHouseSaveFixture(b, houses)
			d := dbtest.NewPureSchemaLogged(b, g.log)
			if err := db.EnsureWorldSaveSchema(d); err != nil {
				b.Fatal(err)
			}
			for id := range houses {
				if _, err := d.Exec("INSERT INTO houses (id, owner, name) VALUES (?, 0, 'House')", id+1); err != nil {
					b.Fatal(err)
				}
			}
			g.SetPersistence(persist.New(d, persist.Config{}))
			source := d.(db.ContextSource)
			spy := &houseSaveSQLSource{ContextSource: source}
			g.SetWorldSaveWriter(persist.NewWorldSaveWriter(spy, persist.Config{}), nil)
			if err := g.saveWorldNow(false); err != nil {
				b.Fatal(err)
			}
			spy.meta, spy.items = 0, 0
			for _, coin := range coins[:dirty] {
				coin.SetItemCount(2)
			}
			if err := g.saveWorldNow(false); err != nil {
				b.Fatal(err)
			}
			g.SetWorldSaveWriter(persist.NewWorldSaveWriter(source, persist.Config{}), nil)
			if err := g.saveWorldNow(false); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			var amount uint16 = 3
			for b.Loop() {
				for _, coin := range coins[:dirty] {
					coin.SetItemCount(amount)
				}
				amount ^= 1
				if err := g.saveWorldNow(false); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(spy.meta), "metaSQL/op")
			b.ReportMetric(float64(spy.items), "itemSQL/op")
		})
	}
}
