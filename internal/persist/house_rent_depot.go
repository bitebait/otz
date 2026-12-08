// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/bitebait/otz/internal/db"
)

// HouseRentDepot describes a depot slot's expected contents and replacement for a rent transaction.
type HouseRentDepot struct {
	Slot          int32
	Before, After []ItemRecord
}

// LoadHouseRentDepot reads the item tree for one player's depot slot in a consistent snapshot.
func (w *worldSaveWriter) LoadHouseRentDepot(ctx context.Context, guid uint32, slot int32) ([]ItemRecord, error) {
	if slot < 0 || slot >= 100 {
		return nil, fmt.Errorf("invalid depot slot %d", slot)
	}
	tx, err := db.BeginReadSnapshotContext(ctx, w.db.NewScope())
	if err != nil {
		return nil, fmt.Errorf("begin rent depot snapshot: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := readRentDepot(tx, guid, slot, false)
	if err != nil {
		return nil, fmt.Errorf("read player %d depot %d: %w", guid, slot, err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("close rent depot snapshot: %w", err)
	}
	return rows.records, nil
}

type rentDepotRows struct {
	records  []ItemRecord
	sids     []any
	reserved []int32
}

func readRentDepot(d db.DB, guid uint32, slot int32, lock bool) (rentDepotRows, error) {
	const query = "SELECT `sid`, `pid`, `itemtype`, `count`, `attributes` FROM `player_depotitems` WHERE `player_id` = ? ORDER BY `sid`"
	r, err := d.StoreQuery(query+rentReadLock(d, lock), guid)
	if err != nil || r == nil {
		return rentDepotRows{}, err
	}
	var rows rentDepotRows
	var roots []*treeNode
	children := make(map[int32][]*treeNode)
	ids := make(map[*treeNode]int64)
	seen := make(map[int32]bool)
	var duplicate bool
	forEach(r, func(r db.Result) {
		sid, pid := r.Int("sid"), int32(r.Int("pid"))
		duplicate = duplicate || seen[int32(sid)]
		seen[int32(sid)] = true
		rows.reserved = append(rows.reserved, int32(sid), pid)
		if pid == slot || pid < 0 || pid >= 100 {
			n := &treeNode{rec: ItemRecord{
				Slot: int32(sid), ID: uint16(r.Int("itemtype")), Count: uint16(r.Int("count")), Attrs: r.Blob("attributes"),
			}}
			ids[n] = sid
			if pid == slot {
				n.rec.Slot = slot
				roots = append(roots, n)
			} else {
				children[pid] = append(children[pid], n)
			}
		}
	})
	if duplicate {
		return rentDepotRows{}, errors.New("duplicate depot SID after int32 conversion")
	}
	bySID := func(a, b *treeNode) int { return cmp.Compare(int32(ids[a]), int32(ids[b])) }
	slices.SortFunc(roots, bySID)
	queue := slices.Clone(roots)
	for len(queue) != 0 {
		n := queue[0]
		queue = queue[1:]
		id := ids[n]
		rows.sids = append(rows.sids, id)
		n.kids = children[int32(id)]
		slices.SortFunc(n.kids, bySID)
		delete(children, int32(id))
		queue = append(queue, n.kids...)
	}
	rows.records = itemRecords(roots)
	return rows, nil
}

func sameRentDepot(before, current []ItemRecord) bool {
	type pair struct{ a, b []ItemRecord }
	stack := []pair{{before, current}}
	for len(stack) != 0 {
		p := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if len(p.a) != len(p.b) {
			return false
		}
		for i, a := range p.a {
			b := p.b[i]
			if a.ID != b.ID || a.Count != b.Count || !bytes.Equal(a.Attrs, b.Attrs) {
				return false
			}
			if len(a.Items) != 0 || len(b.Items) != 0 {
				stack = append(stack, pair{a.Items, b.Items})
			}
		}
	}
	return true
}

func writeRentDepot(tx db.Tx, guid uint32, rows rentDepotRows, roots []ItemRecord) error {
	var count int64
	queue := [][]ItemRecord{roots}
	for len(queue) != 0 {
		items := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		count += int64(len(items))
		for _, it := range items {
			if len(it.Items) != 0 {
				queue = append(queue, it.Items)
			}
		}
	}
	start, err := freeRentDepotSIDs(rows.reserved, count)
	if err != nil {
		return err
	}
	for chunk := range slices.Chunk(rows.sids, rentOwnerBatchSize) {
		if _, err := tx.Exec("DELETE FROM `player_depotitems` WHERE `player_id` = ? AND `sid` IN ("+placeholders(len(chunk))+")",
			append([]any{guid}, chunk...)...); err != nil {
			return err
		}
	}
	return saveItemsFrom(tx, "INSERT INTO `player_depotitems` (`player_id`, `pid`, `sid`, `itemtype`, `count`, `attributes`) VALUES ",
		int64(guid), roots, start)
}

// firstRentDepotSID is where a rewritten depot slot starts looking for free SIDs.
const firstRentDepotSID = firstItemSID

// A free range keeps unrelated SIDs and dangling PIDs untouched.
func freeRentDepotSIDs(reserved []int32, count int64) (int64, error) {
	start := int64(firstRentDepotSID)
	if count == 0 {
		return start, nil
	}
	slices.Sort(reserved)
	for _, id := range reserved {
		end := int64(id)
		if end-start >= count {
			return start, nil
		}
		start = max(start, end+1)
	}
	if start+count-1 > math.MaxInt32 {
		return 0, errors.New("rent depot SID exceeds int32 range")
	}
	return start, nil
}
