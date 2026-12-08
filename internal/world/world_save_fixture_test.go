// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"context"
	"errors"
	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/persist"
)

func transferResult(id uint64, committed bool) persist.WorldSaveResult {
	outcome := persist.WorldSaveRolledBack
	if committed {
		outcome = persist.WorldSaveCommitted
	}
	return persist.WorldSaveResult{ID: id, Outcome: outcome}
}

func (f *fakeStore) Transfer(_ context.Context, batch persist.TransferBatch) persist.WorldSaveResult {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(batch.Players) > 0 && f.failSaves > 0 {
		f.failSaves--
		return transferResult(batch.ID, false)
	}
	for _, player := range batch.Players {
		rec := player.Record
		if player.PreSave && rec.Health <= 0 {
			rec.Health, rec.Mana = rec.HealthMax, rec.ManaMax
		}
		f.players[rec.GUID] = rec
		f.saves++
	}
	return transferResult(batch.ID, true)
}

func (s *houseStore) Transfer(ctx context.Context, batch persist.TransferBatch) persist.WorldSaveResult {
	for _, h := range batch.Houses {
		if h.Record != nil && s.saveHouseFail {
			s.SaveHouse(*h.Record)
			return transferResult(batch.ID, false)
		}
	}
	result := s.fakeStore.Transfer(ctx, batch)
	if result.Outcome == persist.WorldSaveCommitted {
		s.hmu.Lock()
		s.settled = append(s.settled, batch.SettledAuctions...)
		s.hmu.Unlock()
	}
	for _, h := range batch.Houses {
		if h.Record != nil && result.Outcome == persist.WorldSaveCommitted {
			s.SaveHouse(*h.Record)
		}
	}
	return result
}

func fixtureTransfer(d db.Source, tileBased, loseCommit bool) worldTransferWriter {
	sql := d.(db.ContextSource)
	if loseCommit {
		sql = lostTransferCommit{sql}
	}
	return persist.NewWorldSaveWriter(sql, persist.Config{TileBasedHouseStorage: tileBased})
}

type lostTransferCommit struct{ db.ContextSource }
type lostTransferCommitTx struct{ db.Tx }

func (s lostTransferCommit) BeginContext(ctx context.Context) (db.Tx, error) {
	tx, err := s.ContextSource.BeginContext(ctx)
	if err != nil {
		return nil, err
	}
	return lostTransferCommitTx{tx}, nil
}

func (tx lostTransferCommitTx) Commit() error {
	if err := tx.Tx.Commit(); err != nil {
		return err
	}
	return errors.New("injected loss of commit result")
}

func seedHouseTiles(g *Game, h *House) bool {
	items := g.transferHouseItems(h)
	store := g.HouseRecords.(persist.HouseTileWriter)
	if items.Format == persist.HouseItemsBinary {
		return store.SaveHouseTileBlobs(g.houseWorldID(), h.id, items.HouseBlobs)
	}
	return store.SaveHouseTiles(g.houseWorldID(), h.id, items.Tiles, items.TileItems)
}
