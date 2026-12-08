// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/position"
)

func TestMRWiringLuaRollback(t *testing.T) {
	w := newTestWorld(t)
	file := filepath.Join(t.TempDir(), "lua.sqlite")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(db.Options{Type: "sqlite", File: file, AcquireTimeout: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := database.Query("CREATE TABLE probe (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	session := db.NewSession(database)
	t.Cleanup(func() { _ = session.TransRollback() })
	w.d.DB = session
	in := w.m.CreatureEvents.Interface()

	checkRows := func(want int64) {
		t.Helper()
		result, err := database.StoreQuery("SELECT COUNT(*) AS n FROM probe")
		if err != nil {
			t.Fatalf("lookup outside a Lua session: %v", err)
		}
		defer result.Close()
		if got := result.Int("n"); got != want {
			t.Fatalf("lines = %d, want %d", got, want)
		}
	}
	const write = `assert(db.transBegin()); assert(db.query("INSERT INTO probe VALUES (1)")); `
	load := func(code string, want bool) {
		t.Helper()
		if got := in.LoadBuffer(code); got != want {
			t.Fatalf("LoadBuffer = %v, want %v\n%s", got, want, w.log.String())
		}
	}
	load(write, true)
	checkRows(0)
	load(write+`error("abort chunk")`, false)
	checkRows(0)

	load(`function txCallback(abort) `+write+`if abort then error("abort callback") end; return true end`, true)
	event := newEvent(w.d, in)
	event.scripted, event.scriptID = eventScriptTrue, in.GetEvent("txCallback")
	for _, abort := range []bool{false, true} {
		got := event.execEvent("txCallback", position.Position{}, nil, func(L *lua.LState, _ *scriptEnv) int {
			L.Push(lua.LBool(abort))
			return 1
		})
		if got == abort {
			t.Fatalf("callback with abort=%v returned %v\n%s", abort, got, w.log.String())
		}
		checkRows(0)
	}

	w.m.libMap["tx-abort"] = LibBlock{Second: write + `error("abort lib")`}
	w.m.libMap["tx-inherited"] = LibBlock{Second: `assert(not db.transBegin())`}
	load(`assert(not domodlib("tx-abort")); `+write+`assert(db.transRollback())`, true)
	checkRows(0)
	load(write+`assert(domodlib("tx-inherited")); assert(db.transCommit())`, true)
	checkRows(1)
}

type mrInspectableSession struct {
	fakeDB
	active    bool
	rollbacks int
}

func (d *mrInspectableSession) InTransaction() bool { return d.active }

func (d *mrInspectableSession) TransRollback() error {
	d.active = false
	d.rollbacks++
	return nil
}

func TestMRWiringLuaRollbackInspectableSession(t *testing.T) {
	f := newFixture(t)
	session := &mrInspectableSession{}
	f.d.DB = session
	m := NewScriptManager(f.d)
	in := m.Actions.Interface()
	session.active = true
	for _, chunk := range []string{`return 1`, `return 2`} {
		if !in.LoadBuffer(chunk) {
			t.Fatalf("failed to load %q:\n%s", chunk, f.log.String())
		}
		if session.InTransaction() || session.rollbacks != 1 {
			t.Fatalf("session after %q: active=%v, rollbacks=%d", chunk, session.active, session.rollbacks)
		}
	}
}

func TestMRWiringLuaNPCSaleIgnoresEquipped(t *testing.T) {
	w, host, npc, _, p, _ := newNPCFixture(t)
	if !w.hooks.LoadNPC(npc, npcProbeDefinition(t, `function onThink() end`)) {
		t.Fatal(w.log.String())
	}
	runNPCProbe(t, w, npc, `
		local function trade(cid, id, sub, amount)
			assert(doPlayerRemoveItem(cid, id, amount))
			assert(doPlayerRemoveItem(cid, id, amount, sub))
			assert(doPlayerRemoveItem(cid, id, amount, sub, false))
			assert(doPlayerRemoveItem(cid, id, amount, sub, nil))
			assert(doPlayerRemoveItem(cid, id, amount, sub, true))
			if amount == 2 then error("abort sale") end
		end
		assert(openShopWindow(268435457, {}, trade, trade))
	`)
	shop := host.shops[w.p.ID()]
	w.hooks.OnNPCShop(npc, shop.sell, p, 2148, 4, 2, true, false)
	w.hooks.OnNPCShop(npc, shop.sell, p, 2148, 4, 1, false, false)
	w.hooks.OnNPCShop(npc, shop.buy, p, 2148, 4, 1, true, false)
	runNPCProbe(t, w, npc, `assert(doPlayerRemoveItem(268435457, 2148, 1, 4))`)
	want := []npcTestRemove{
		{2148, 2, -1, true}, {2148, 2, 4, true}, {2148, 2, 4, false}, {2148, 2, 4, false}, {2148, 2, 4, true},
		{2148, 1, -1, false}, {2148, 1, 4, false}, {2148, 1, 4, false}, {2148, 1, 4, false}, {2148, 1, 4, true},
		{2148, 1, -1, false}, {2148, 1, 4, false}, {2148, 1, 4, false}, {2148, 1, 4, false}, {2148, 1, 4, true},
		{2148, 1, 4, false},
	}
	if !slices.Equal(host.remove, want) || !strings.Contains(w.log.String(), "abort sale") {
		t.Fatalf("removals = %+v\nwant %+v\n%s", host.remove, want, w.log.String())
	}
}
