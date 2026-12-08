// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/persist"
)

func TestBanishmentQueriesAndRemoval(t *testing.T) {
	w := newTestWorld(t)
	st := &fakeStore{ipBan: true, accountBan: true, notations: 4, banDataOK: true}
	st.banData = persist.BanRecord{ID: 3, Type: persist.BanIP, Value: 0xFFFFFFFF, Param: 0xFFFFFFFF, Added: 1700000000, Expires: 1700003600,
		AdminID: 0x80000000, Reason: 7, Action: enums.ViolationAction(2), Comment: "c", Statement: "s"}
	st.banList = []persist.BanRecord{st.banData, {ID: 4}}
	w.host.store = st
	w.mustCast(t, `
		assert(isIpBanished(16777343) == true and isIpBanished(16777343, 255) == true)
		assert(isPlayerBanished("Bob", 3) == false and isPlayerBanished(5, 3) == false and isPlayerBanished("5", 3) == false)
		assert(isAccountBanished(7) == true and isAccountBanished(7, 9) == true)
		assert(doRemoveIpBanishment(16777343) and doRemoveIpBanishment(16777343, 255))
		assert(doRemovePlayerBanishment("Bob", 1) and doRemovePlayerBanishment(8, 1) and doRemovePlayerBanishment("8", 1))
		assert(doRemoveAccountBanishment(7) and doRemoveAccountBanishment(7, 9))
		assert(getNotationsCount(8) == 4 and getNotationsCount(8, 9) == 4)
		local b = getBanData(5)
		assert(b.id == 3 and b.type == 1 and b.value == -1 and b.param == -1 and b.added == 1700000000 and b.expires == 1700003600)
		assert(b.adminId == -2147483648 and b.reason == 7 and b.action == 2 and b.comment == "c" and b.statement == "s")
		assert(getBanData(5, 2, 6).id == 3)
		local l = getBanList(1, 5, 4294967295)
		assert(#l == 2 and l[1].value == -1 and l[2].id == 4)
		assert(getBanReason(3) == "Excessive Unjustified Player Killing" or type(getBanReason(3)) == "string")
		assert(getBanReason(99) == "Unknown Reason" and getBanAction(2) ~= getBanAction(2, true))
	`)
	want := []string{
		"IsIPBanished(16777343,4294967295)", "IsIPBanished(16777343,255)",
		`IsPlayerBanishedByName("Bob",3)`, "IsPlayerBanished(5,3)", "IsPlayerBanished(5,3)",
		"IsAccountBanished(7,0)", "IsAccountBanished(7,9)",
		"RemoveIPBanishment(16777343,4294967295)", "RemoveIPBanishment(16777343,255)",
		`RemovePlayerBanishmentByName("Bob",1)`, "RemovePlayerBanishment(8,1)", "RemovePlayerBanishment(8,1)",
		"RemoveAccountBanishment(7,0)", "RemoveAccountBanishment(7,9)",
		"GetNotationsCount(8,0)", "GetNotationsCount(8,9)",
		"GetBanData(value=5,type=0,param=0)", "GetBanData(value=5,type=2,param=6)",
		"GetBanList(1,5,4294967295)",
	}
	if !slices.Equal(st.calls, want) {
		t.Errorf("Store = %q\nwant %q", st.calls, want)
	}
	st.banDataOK = false
	w.mustCast(t, `assert(getBanData(1) == false)`)
}

func TestDatabaseResult(t *testing.T) {
	w := newTestWorld(t)
	r0 := &fakeResult{rows: []map[string]any{{"n": int64(1)<<32 + 7, "s": "ab\x00cd", "b": []byte("xyz\x00w"), "big": int64(1) << 40}, {"n": int64(2)}}, at: 0}
	r1 := &fakeResult{rows: []map[string]any{{"n": 9}}}
	r2 := &fakeResult{rows: []map[string]any{{"n": 5}}}
	w.db.results = map[string]*fakeResult{"SELECT 0": r0, "SELECT 1": r1, "SELECT 2": r2}
	w.mustCast(t, `
		local a = db.storeQuery("SELECT 0")
		local b = db.storeQuery("SELECT 1")
		assert(a == 0 and b == 1 and db.storeQuery("SELECT none") == false)
		assert(result.getDataInt(a, "n") == 7 and result.getDataLong(a, "n") == 4294967303 and result.getDataLong(a, "big") == 1099511627776)
		assert(result.getDataString(a, "s") == "ab")
		local data, len = result.getDataStream(a, "b")
		assert(data == "xyz" and len == 5)
		assert(result.next(a) == true and result.getDataInt(a, "n") == 2 and result.next(a) == false)
		assert(result.free(a) == true and result.free(a) == false)
		assert(result.getDataInt(a, "n") == false and result.next(a) == false and result.getDataString(a, "s") == false)
		local c = db.storeQuery("SELECT 2")
		assert(c == 0)                                              -- Lowest free ID
		assert(db.escapeString("o'k") == "'o'k'" and db.stringComparer() == "= " and db.updateLimiter() == " LIMIT 1;")
		assert(db.escapeBlob("abcdef", 3) == "x'616263'" and db.lastInsertId() == 0)
	`)
	if r0.closed != 1 || r1.closed != 1 || r2.closed != 1 {
		t.Errorf("Close: r0=%d (free), r1=%d and r2=%d (environment reset); want 1 each", r0.closed, r1.closed, r2.closed)
	}
	if w.log.Len() != 0 {
		t.Errorf("log: %s", w.log.String())
	}
}

func TestResultGetDataStreamSQLite(t *testing.T) {
	w := newTestWorld(t)
	path := filepath.Join(t.TempDir(), "blob.sqlite")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	sqlite, err := db.Open(db.Options{Type: "sqlite", File: path})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlite.Close() })
	w.d.DB = sqlite
	w.mustCast(t, `
		local row = assert(db.storeQuery("SELECT NULL AS missing, x'' AS empty, x'410042' AS payload"))
		local data, size = result.getDataStream(row, "payload")
		assert(data == "A" and size == 3, "NUL-terminated payload and full size expected")
		data, size = result.getDataStream(row, "missing")
		assert(data == nil and size == 0, "SQL NULL must return nil and zero")
		data, size = result.getDataStream(row, "empty")
		assert(data == "" and size == 0, "empty blob must return an empty string and zero")
		assert(result.free(row))
	`)
}

func TestLuaDBGetResultWrapper(t *testing.T) {
	w := newTestWorld(t)
	row := &fakeResult{rows: []map[string]any{{"id": 42}}}
	w.db.results = map[string]*fakeResult{"SELECT id": row}
	w.mustCast(t, `
		assert(db.getResult(1) == nil)
		assert(db.getResult("SELECT none"):getID() == -1)
		local found = db.getResult("SELECT id")
		assert(found:getID() == 0 and found:getDataInt("id") == 42)
		assert(found:free() and found:getID() == -1)
	`)
	if row.closed != 1 {
		t.Errorf("Close called %d times", row.closed)
	}
}

type blobProbe struct {
	DBQuerier
	inputs []string
}

func TestEscapeBlobBounds(t *testing.T) {
	w := newTestWorld(t)
	path := filepath.Join(t.TempDir(), "blob.sqlite")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	sqlite, err := db.Open(db.Options{Type: "sqlite", File: path})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlite.Close() })
	w.d.DB = sqlite
	w.mustCast(t, `
		assert(db.escapeBlob("", 0) == "x''")
		assert(db.escapeBlob("", 1) == "x'00'")
		assert(db.escapeBlob("A", 1) == "x'41'")
		assert(db.escapeBlob("AB", 1) == "x'41'")
		assert(db.escapeBlob("A", 2) == "x'4100'")
		assert(db.escapeBlob("A\000B", 2) == "x'4100'")
		assert(db.escapeBlob("\195\169", 2) == "x'c3a9'")
		assert(db.escapeBlob("", 2) == false)
		assert(db.escapeBlob("A\000B", 3) == false)
	`)

	probe := &blobProbe{DBQuerier: w.db}
	w.d.DB = probe
	w.mustCast(t, `
		assert(db.escapeBlob("", 0) == "''")
		assert(db.escapeBlob("", 1) == "''")
		assert(db.escapeBlob("\000A", 1) == "''")
		assert(db.escapeBlob("A", 2) == "'4100'")
		assert(db.escapeBlob("A", 3) == false)
	`)
	if !slices.Equal(probe.inputs, []string{"", "", "", "A\x00"}) {
		t.Errorf("MySQL driver inputs: %q", probe.inputs)
	}
}

func TestManagerBootInitialization(t *testing.T) {
	root := t.TempDir() + "/"
	writeFixture(t, root, "lib/01.lua", "order = 'boot'; capturedQuery = db.query; std.clog('manager lib')")
	writeFixture(t, root, "lib/02.lua", "if")
	writeFixture(t, root, "lib/03.lua", "order = 'after error'")
	var log bytes.Buffer
	stack := luavm.NewEnvStack(&log)
	d := &Deps{
		DataDir: root, Stack: stack,
		Binder: NewBinder(BinderOptions{Clog: &log, Stack: stack}),
	}
	setTestPorts(d, newFakeHost(nil))
	m := NewScriptRuntime(d)
	t.Cleanup(m.CloseManager)
	if m.ExecManagerLua("error('too early')") || m.managerVM != nil || log.Len() != 0 || stack.Depth() != 0 {
		t.Fatal("command caused the VM to load early")
	}
	m.InitManager()
	in := m.managerVM
	if m.Weapons != nil || in.GlobalString("order", "") != "boot" {
		t.Fatal("boot should load only the Manager and stop at the first library error")
	}
	startup := log.String()
	warn := "[Warning - LuaInterface::initState] Cannot load " + root + "lib/\n"
	if !strings.HasPrefix(startup, "manager lib\n[Error - LuaInterface::loadFile] ") ||
		!strings.HasSuffix(startup, "/lib/02.lua: syntax error near <eof>\n"+warn) {
		t.Fatalf("load diagnostics: %q", startup)
	}
	m.InitManager()
	if m.managerVM != in || log.String() != startup {
		t.Fatal("InitManager repeated the load")
	}
	log.Reset()
	if !m.ExecManagerLua("local ok, err = pcall(capturedQuery, 'SELECT 1'); "+
		"assert(not ok and string.find(err, 'db.query: lua function not implemented', 1, true))") || log.Len() != 0 {
		t.Fatalf("database call before opening the connection: %s", &log)
	}
	database := new(fakeDB)
	d.DB = database
	m.InitScriptSystems()
	if m.Weapons == nil || m.managerVM != in {
		t.Fatal("loading the script systems should preserve the Manager VM")
	}
	log.Reset()
	if !m.ExecManagerLua("assert(order == 'boot' and capturedQuery('SELECT 1'))") ||
		!slices.Equal(database.queries, []string{"SELECT 1"}) || log.Len() != 0 {
		t.Fatalf("database function captured during boot: %s", &log)
	}
	m.CloseManager()
	if m.ExecManagerLua("error('too late')") || m.managerVM != nil || stack.Depth() != 0 {
		t.Fatal("command recreated the VM after shutdown")
	}
}
