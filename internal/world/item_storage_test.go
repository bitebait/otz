// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
)

func TestItemPersistDiscardedDepotUIDs(t *testing.T) {
	s := newScenario(t, "")
	hooks := &loginUIDHooks{recScripts: s.scripts, items: make(map[int32]*Item)}
	const depotUID, orphanUID = 5000, 5001
	uidAttrs := func(uid uint16) []byte {
		return []byte{byte(ATTR_UNIQUE_ID), byte(uid), byte(uid >> 8), byte(ATTR_END)}
	}
	rec := s.record(1, pos(110, 105, 7))
	rec.Depots = []persist.ItemRecord{
		{Slot: 1, ID: s.ids.depot, Items: []persist.ItemRecord{{ID: s.ids.plain, Attrs: uidAttrs(depotUID)}}},
		{Slot: 1, ID: s.ids.container, Attrs: uidAttrs(orphanUID),
			Items: []persist.ItemRecord{{ID: s.ids.plain, Attrs: uidAttrs(depotUID)}}},
	}
	s.store.add("Alice", rec)
	s.must(func() { s.g.Scripts = hooks })
	s.login("Alice", 10)
	s.must(func() {
		locker := s.pl("Alice").depots[1].locker
		if locker == nil || len(locker.Contents()) != 1 || hooks.items[depotUID] != locker.Contents()[0] {
			t.Error("invalid depot row took precedence over the valid locker or its UID")
		}
		if hooks.items[orphanUID] != nil {
			t.Error("discarded depot root published its UID")
		}
	})
}

func TestItemPersistRemoveDuplicateUID(t *testing.T) {
	s := newScenario(t, "")
	s.must(func() {
		g := s.g
		hooks := &loginUIDHooks{recScripts: s.scripts, items: make(map[int32]*Item)}
		g.Scripts = hooks
		first := placeItem(t, g, pos(110, 105, 7), s.ids.plain)
		duplicate := placeItem(t, g, pos(111, 105, 7), s.ids.plain)
		const uid = 5000
		first.SetUniqueID(uid)
		duplicate.SetUniqueID(uid)
		if result := g.internalRemoveItem(duplicate, -1); result != enums.RET_NOERROR || hooks.items[uid] != first {
			t.Errorf("removing a duplicate cleared its owner's UID, result = %v", result)
		}
		if result := g.internalRemoveItem(first, -1); result != enums.RET_NOERROR || hooks.items[uid] != nil {
			t.Errorf("removing the current owner left its UID, result = %v", result)
		}
	})
}

func TestItemPersistTransformRaidReference(t *testing.T) {
	s := newScenario(t, "")
	s.must(func() {
		g := s.g
		old := placeItem(t, g, pos(110, 105, 7), s.ids.plain)
		target := g.Items.Get(int32(s.ids.magicField))
		if old.Type().Type == target.Type || old.Type().AlwaysOnTop != target.AlwaysOnTop {
			t.Fatal("fixture does not exercise the cross-type replacement")
		}
		run := &raidRun{def: &datapack.Raid{}, refs: 1}
		g.raidState.running = run
		old.ensureExt().raid = run
		replacement := g.transformItem(old, s.ids.magicField, -1)
		if replacement == nil || replacement == old || !old.IsRemoved() || replacement.raidRun() != nil {
			t.Fatal("transform did not replace the old instance")
		}
		if old.raidRun() != nil || run.refs != 0 || g.raidState.running != nil {
			t.Error("discarded item still blocks the raid")
		}
	})
}
