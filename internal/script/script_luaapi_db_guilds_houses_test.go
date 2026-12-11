// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"fmt"
	"maps"
	"testing"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/persist/persisttest"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
)

func (p *fakeUnit) SetBalance(balance uint64) { p.balance = balance }

func (*fakeUnit) TransferMoneyTo(string, uint64) bool { return false }

func (p *bankPlayer) AsPlayer() Player { return p }

func (p *bankPlayer) TransferMoneyTo(name string, amount uint64) bool {
	return p.transfer(name, amount)
}

func (h *bankHost) CreatureByID(id uint32) Creature {
	if id == h.player.ID() {
		return h.player
	}
	return nil
}

func (h *bankHost) AddMoney(_ Player, amount int64) { h.player.money += amount }

func (h *bankHost) RemoveMoney(_ Player, amount int64) bool {
	if amount > h.player.money {
		return false
	}
	h.player.money -= amount
	return true
}

type fakeDB struct {
	queries []string
	fakeDB4b
}

func (d *fakeDB) Query(sql string) error { d.queries = append(d.queries, sql); return nil }

type noLookup struct{}

func (noLookup) GetGUIDByName(string, bool) (uint32, string, bool) { return 0, "", false }

func (noLookup) GetGuildIDByName(string) (uint32, bool) { return 0, false }

func (noLookup) GetRankIDByName(uint32, string) uint32 { return 0 }

func houseWorld(t *testing.T, owner uint32, guests, subOwners string) (*testWorld, *world.Item, position.Position) {
	t.Helper()
	w, sword := moveWorld(t)
	tilePos := position.Position{X: 103, Y: 100, Z: 7}
	if err := w.host.g.LoadTile(tilePos, 0, 1, nil); err != nil {
		t.Fatal(err)
	}
	h := w.host.g.Houses.Get(1, false)
	h.SetStatic(world.HouseStatic{Name: "House One", Entry: tilePos, TownID: 1})
	h.ApplyState(persist.HouseState{ID: 1, Owner: owner})
	h.SetAccessList(0x100, guests, noLookup{})
	h.SetAccessList(0x101, subOwners, noLookup{})
	return w, sword, tilePos
}

func (p *blobProbe) Engine() db.Engine { return db.EngineMySQL }

func (p *blobProbe) EscapeBlob(b []byte) string {
	p.inputs = append(p.inputs, string(b))
	return fmt.Sprintf("'%x'", b)
}

type fakeDB4b struct {
	results    map[string]*fakeResult
	stored     []string
	lastInsert uint64
}

func (d *fakeDB) StoreQuery(sql string, _ ...any) (db.Result, error) {
	d.stored = append(d.stored, sql)
	if r := d.results[sql]; r != nil {
		return r, nil
	}
	return nil, nil
}

func (d *fakeDB) EscapeString(s string) string { return "'" + s + "'" }

func (d *fakeDB) EscapeBlob(b []byte) string { return fmt.Sprintf("x'%x'", b) }

func (d *fakeDB) Engine() db.Engine { return db.EngineSQLite }

func (d *fakeDB) StringComparer() string { return "= " }

func (d *fakeDB) UpdateLimiter() string { return " LIMIT 1;" }

func (d *fakeDB) LastInsertID() uint64 { return d.lastInsert }

type fakeResult struct {
	rows   []map[string]any
	at     int
	closed int
}

func (r *fakeResult) Next() bool {
	if r.at+1 >= len(r.rows) {
		return false
	}
	r.at++
	return true
}

func (r *fakeResult) cell(col string) any { return r.rows[r.at][col] }

func (r *fakeResult) Int(col string) int64 {
	switch v := r.cell(col).(type) {
	case int:
		return int64(v)
	case int64:
		return v
	}
	return 0
}

func (r *fakeResult) String(col string) string {
	if v, ok := r.cell(col).(string); ok {
		return v
	}
	return ""
}

func (r *fakeResult) Blob(col string) []byte {
	switch v := r.cell(col).(type) {
	case []byte:
		return v
	case string:
		return []byte(v)
	}
	return nil
}

func (r *fakeResult) Close() { r.closed++ }

type fakeStore struct {
	persisttest.Stub
	calls                        []string
	ipBan, playerBan, accountBan bool
	banData                      persist.BanRecord
	banDataOK                    bool
	banList                      []persist.BanRecord
	notations                    uint32
}

func (s *fakeStore) rec(format string, a ...any) {
	s.calls = append(s.calls, fmt.Sprintf(format, a...))
}

func (s *fakeStore) IsIPBanished(ip, mask uint32) bool {
	s.rec("IsIPBanished(%d,%d)", ip, mask)
	return s.ipBan
}

func (s *fakeStore) IsPlayerBanished(guid uint32, t persist.PlayerBan) bool {
	s.rec("IsPlayerBanished(%d,%d)", guid, t)
	return s.playerBan
}

func (s *fakeStore) IsPlayerBanishedByName(name string, t persist.PlayerBan) bool {
	s.rec("IsPlayerBanishedByName(%q,%d)", name, t)
	return s.playerBan
}

func (s *fakeStore) IsAccountBanished(a, p uint32) bool {
	s.rec("IsAccountBanished(%d,%d)", a, p)
	return s.accountBan
}

func (s *fakeStore) RemoveIPBanishment(ip, mask uint32) bool {
	s.rec("RemoveIPBanishment(%d,%d)", ip, mask)
	return true
}

func (s *fakeStore) RemovePlayerBanishment(guid uint32, t persist.PlayerBan) bool {
	s.rec("RemovePlayerBanishment(%d,%d)", guid, t)
	return true
}

func (s *fakeStore) RemovePlayerBanishmentByName(name string, t persist.PlayerBan) bool {
	s.rec("RemovePlayerBanishmentByName(%q,%d)", name, t)
	return true
}

func (s *fakeStore) RemoveAccountBanishment(a, p uint32) bool {
	s.rec("RemoveAccountBanishment(%d,%d)", a, p)
	return true
}

func (s *fakeStore) GetBanData(b persist.BanRecord) (persist.BanRecord, bool) {
	s.rec("GetBanData(value=%d,type=%d,param=%d)", b.Value, b.Type, b.Param)
	return s.banData, s.banDataOK
}

func (s *fakeStore) GetBanList(t persist.BanType, value, param uint32) []persist.BanRecord {
	s.rec("GetBanList(%d,%d,%d)", t, value, param)
	return s.banList
}

func (s *fakeStore) GetNotationsCount(a, p uint32) uint32 {
	s.rec("GetNotationsCount(%d,%d)", a, p)
	return s.notations
}

type globalStorageStore struct {
	persisttest.Stub
	rows  map[persist.StorageKey]string
	saves int
	fail  bool
}

func (s *globalStorageStore) LoadGlobalStorage() (map[persist.StorageKey]string, bool) {
	return maps.Clone(s.rows), true
}

func (s *globalStorageStore) SaveGlobalStorage(rows map[persist.StorageKey]string) bool {
	s.saves++
	if s.fail {
		return false
	}
	s.rows = maps.Clone(rows)
	return true
}

func TestGlobalStorageRoundTrip(t *testing.T) {
	store := &globalStorageStore{rows: map[persist.StorageKey]string{
		"3": "9", "5": "old", "7": "text\x00hidden",
	}}
	d, log := realDeps(t)
	enabled := d.Config.(*config.Config)
	disabled, err := enabled.WithBool(config.SaveGlobalStorage, false)
	if err != nil {
		t.Fatal(err)
	}
	d.ConfigHolder = config.NewHolder(disabled)
	d.Accounts, d.Moderation, d.GlobalStorage = store, store, store

	start := func(d *Deps) *ScriptManager {
		m := NewScriptManager(d)
		for _, in := range []*luavm.Interface{
			m.Weapons.Interface(), m.Spells.Interface(), m.Actions.Interface(), m.TalkActions.Interface(),
			m.MoveEvents.Interface(), m.CreatureEvents.Interface(), m.GlobalEvents.Interface(),
		} {
			t.Cleanup(in.Close)
		}
		return m
	}
	run := func(in *luavm.Interface, code string) {
		t.Helper()
		log.Reset()
		if !in.LoadBuffer(code) {
			t.Fatalf("%s\n%s", code, log.String())
		}
	}

	m := start(d)
	h := NewHooks(m)
	run(m.Actions.Interface(), `
		assert(setGlobalStorageValue(3, 1))
		assert(setGlobalStorageValue(4, "local"))
	`)
	if !h.LoadGlobalStorage() {
		t.Fatal("loadGameState should return true")
	}
	run(m.CreatureEvents.Interface(), `
		assert(getGlobalStorageValue(3) == 9, "loading should overwrite the existing key")
		assert(getGlobalStorageValue(4) == "local")
		assert(getGlobalStorageValue(7) == "text")
		assert(setGlobalStorageValue(5, nil))
		assert(setGlobalStorageValue(-1.75, "2147483648suffix"))
		assert(setGlobalStorageValue(6, "0"))
		assert(setGlobalStorageValue(8, "00\000ignored"))
	`)
	if !h.SaveGlobalStorage() || store.saves != 0 {
		t.Fatal("saveGlobalStorage=false should return true without writing")
	}
	d.ConfigHolder.Store(enabled)
	store.fail = true
	if h.SaveGlobalStorage() || store.saves != 1 {
		t.Fatal("the Store failure should reach the caller")
	}
	store.fail = false
	if !h.SaveGlobalStorage() || store.saves != 2 {
		t.Fatal("saveGlobalStorage=true should write and return true")
	}
	want := map[persist.StorageKey]string{"3": "9", "4": "local", "6": "0", "7": "text\x00hidden", "8": "00", "4294967295": "2147483648suffix"}
	if !maps.Equal(store.rows, want) {
		t.Fatalf("saved map = %v, want %v", store.rows, want)
	}

	reloadedDeps := &Deps{DataDir: d.DataDir, Stack: luavm.NewEnvStack(log), Config: enabled, Accounts: store, Moderation: store, GlobalStorage: store}
	reloaded := start(reloadedDeps)
	if !NewHooks(reloaded).LoadGlobalStorage() {
		t.Fatal("loading with a new ScriptManager should return true")
	}
	run(reloaded.Actions.Interface(), `
		assert(getGlobalStorageValue(4) == "local")
		assert(getGlobalStorageValue(5) == -1)
		assert(getGlobalStorageValue(6) == 0)
		assert(getGlobalStorageValue(8) == "00")
		assert(getGlobalStorageValue(4294967295) == -2147483648)
	`)
}
