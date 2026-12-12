// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/world"
	lua "github.com/yuin/gopher-lua"
)

func TestContainedUIDInvalidFromRemovalThroughDecay(t *testing.T) {
	d, log := realDeps(t)
	host := newFakeHost(d.Items.(*items.Catalog))
	setTestPorts(d, host)
	NewScriptRuntime(d)

	synctest.Test(t, func(t *testing.T) {
		g := host.g
		q := dispatch.New(dispatch.Options{})
		g.Attach(q)
		defer q.Shutdown()
		in := d.newInterface("Script environment")
		in.SetOwnerCheck(q.OnQueue)
		defer func() {
			in.SetOwnerCheck(nil)
			d.Stack.Release()
			in.Close()
		}()

		q.Initialize(func() {
			if !in.InitState() || !in.LoadBuffer(`
				local uid
				function findChild(bag)
					local child = getContainerItem(bag, 0)
					uid = child.uid
					local found = getThing(uid)
					return uid >= 70000 and child.itemid == 2051 and found.uid == uid and found.itemid == 2051
				end
				function childMissing()
					local found = getThing(uid)
					return found.uid == 0 and found.itemid == 0 and found.type == 0 and found.actionid == 0
				end
			`) {
				t.Fatalf("failed to load the Lua probe: %s", log)
			}
			if err := g.LoadTile(testPos, 0, 0, []otbm.ItemData{{ID: 103}}); err != nil {
				t.Fatal(err)
			}
			bag, child := g.CreateItem(1987, 1), g.CreateItem(2051, 1)
			if bag == nil || child == nil {
				t.Fatal("bag or torch missing from the catalog")
			}
			if rv, placed := g.TileAddItem(testPos, bag); rv != enums.RET_NOERROR || !placed {
				t.Fatalf("bag placement: %v, %t", rv, placed)
			}
			if rv, placed := g.AddContainerItem(bag, child); rv != enums.RET_NOERROR || !placed {
				t.Fatalf("torch placement: %v, %t", rv, placed)
			}
			child.SetDuration(500)
			g.StartDecay(child)
			if child.UniqueID() != 0 || child.Tile() != g.Map.TileAt(testPos) || child.Decaying() != world.DECAYING_TRUE {
				t.Fatal("the probe requires a dynamic torch inside the bag and retained by decay")
			}
			if !d.Stack.Reserve() {
				t.Fatal("reserving the Lua environment")
			}
			d.Stack.Env().SetScriptID(luavm.EventIDLoading, in)
			bagUID := d.currentEnv().addThing(itemThing(bag))
			L := in.State()
			L.Push(L.GetGlobal("findChild"))
			L.Push(lua.LNumber(bagUID))
			if !in.CallFunction(1) {
				t.Fatalf("dynamic UID should resolve before removal: %s", log)
			}
			checkUID := func(when string) {
				t.Helper()
				log.Reset()
				L.Push(L.GetGlobal("childMissing"))
				if !in.CallFunction(0) {
					t.Errorf("%s: getThing should return an empty thing: %s", when, log)
				}
			}

			// Start waits one 500 ms think before checkCreatures, then cleans up every 50 ms.
			// Removal sits after that first tick and before the next cleanup. Decay still starts at 1 s.
			g.Start()
			q.AddEvent(525*time.Millisecond, func() {
				if rv := g.RemoveItem(bag, -1); rv != enums.RET_NOERROR {
					t.Errorf("bag removal: %v", rv)
				}
				if !child.HasParent() || !child.IsRemoved() || len(bag.Contents()) != 1 ||
					bag.Contents()[0] != child || child.Decaying() != world.DECAYING_TRUE || len(g.ToDecayItems()) != 0 {
					t.Error("before cleanup, the torch removed with its ancestor should still belong to the bag and remain in the decay bucket")
				}
				checkUID("immediately after removing the bag")
			})
			q.AddEvent(575*time.Millisecond, func() {
				if child.HasParent() || !child.IsRemoved() || len(bag.Contents()) != 0 ||
					child.Decaying() != world.DECAYING_TRUE || child.Duration() != 500 {
					t.Error("after cleanup, the torch should have no parent and still be retained by decay")
				}
				checkUID("after cleanup")
			})
			q.AddEvent(1250*time.Millisecond, func() {
				defer q.Shutdown()
				if child.HasParent() || !child.IsRemoved() || child.Decaying() != world.DECAYING_FALSE ||
					child.Duration() != 0 || child.ID != 2051 {
					t.Error("the decay bucket should release the torch without transforming it")
				}
				checkUID("after the decay bucket is processed")
			})
		})
		q.Run()
	})
}

func TestScriptEnvInsertRemoveThing(t *testing.T) {
	w := newTestWorld(t)
	_, _, sword, field := w.itemTiles(t)
	env := newScriptEnv(w.d)
	env.insertThing(70001, itemThing(sword))
	w.log.Reset()
	env.insertThing(70001, itemThing(field))
	if !strings.Contains(w.log.String(), "[Error - ScriptEnvironment::insertThing] Thing uid already taken") || env.local[70001].item != sword {
		t.Errorf("insertThing with an occupied UID: %q", w.log.String())
	}
	w.d.runtime().globalMap[5000] = sword
	env.local[5000] = itemThing(sword)
	sword.SetUniqueID(5000)
	env.removeThing(5000, sword)
	if _, ok := env.local[5000]; ok || w.d.runtime().globalMap[5000] != nil {
		t.Error("removeThing should clear the local and global uniqueid entries")
	}
}

func TestMissingThingReservesUID(t *testing.T) {
	w, _ := moveWorld(t)
	env := newScriptEnv(w.d)
	if _, ok := env.getThingByUID(firstLocalUID); ok {
		t.Fatal("resolved a missing UID")
	}
	item := w.host.CreateItem(2160, 1)
	env.addVirtual(item)
	if uid := env.addThing(itemThing(item)); uid != firstLocalUID+1 {
		t.Fatalf("uid = %d (luascript.cpp:254–276)", uid)
	}
}
