// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"bytes"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/otb"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/persist/persisttest"
	"github.com/bitebait/otz/internal/position"
)

const referenceRoot = "../../reference/3777"
const dataRoot = referenceRoot + "/data"
const refData = dataRoot + "/items"

var (
	catalogOnce sync.Once
	catalogVal  *items.Catalog
	catalogErr  error
)

// realCatalog loads the r3777 datapack's items.otb and items.xml once.
func realCatalog(t testing.TB) *items.Catalog {
	t.Helper()
	requireReference(t)
	catalogOnce.Do(func() {
		catalogVal, _, catalogErr = items.Load(filepath.Join(refData, "items.otb"),
			filepath.Join(refData, "items.xml"), items.Options{SkipItemsVersion: true})
	})
	if catalogErr != nil {
		t.Fatal(catalogErr)
	}
	return catalogVal
}

// logBuf captures game log messages, one per record.
type logBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *logBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *logBuf) lines() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for _, ln := range strings.Split(strings.TrimSpace(l.buf.String()), "\n") {
		if ln == "" {
			continue
		}
		// Extract only msg from the TextHandler output.
		if i := strings.Index(ln, `msg=`); i >= 0 {
			m := ln[i+4:]
			if strings.HasPrefix(m, `"`) {
				m = strings.ReplaceAll(m[1:strings.LastIndex(m, `"`)], `\"`, `"`)
			}
			out = append(out, m)
		}
	}
	return out
}

func newTestGame(t testing.TB) (*Game, *logBuf) {
	t.Helper()
	lb := &logBuf{}
	h := slog.NewTextHandler(lb, &slog.HandlerOptions{ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
		if a.Key == slog.TimeKey || a.Key == slog.LevelKey {
			return slog.Attr{}
		}
		return a
	}})
	g := NewGame(realCatalog(t), slog.New(h))
	return g, lb
}

// find returns the lowest catalog ID at or above 100 that matches pred.
func find(t testing.TB, g *Game, what string, pred func(*items.ItemType) bool) uint16 {
	t.Helper()
	var found uint16
	g.Items.ForEach(func(it *items.ItemType) {
		if found == 0 && it.ID >= 100 && pred(it) {
			found = it.ID
		}
	})
	if found == 0 {
		t.Fatalf("catalog has no item: %s", what)
	}
	return found
}

// blob builds little-endian bytes matching PropWriteStream independently
// of the code under test.
type blob struct{ b []byte }

func (w *blob) u8(v ...uint8) *blob { w.b = append(w.b, v...); return w }
func (w *blob) u16(v uint16) *blob  { w.b = append(w.b, byte(v), byte(v>>8)); return w }
func (w *blob) u32(v uint32) *blob {
	w.b = append(w.b, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
	return w
}
func (w *blob) str(s string) *blob     { w.u16(uint16(len(s))); w.b = append(w.b, s...); return w }
func (w *blob) longStr(s string) *blob { w.u32(uint32(len(s))); w.b = append(w.b, s...); return w }
func (w *blob) bytes() []byte          { return w.b }

func ps(b []byte) *otb.PropStream { return otb.NewPropStream(b) }

// fakeScripts counts unique ID registrations.
type fakeScripts struct {
	noopCreatureRaidHooks
	added, removed []*Item
}

func (f *fakeScripts) AddUniqueThing(it *Item)    { f.added = append(f.added, it) }
func (f *fakeScripts) RemoveUniqueThing(it *Item) { f.removed = append(f.removed, it) }

func (f *fakeScripts) OnLogin(*Player) bool                            { return true }
func (f *fakeScripts) OnLogout(*Player, bool) bool                     { return true }
func (f *fakeScripts) OnThink(*Creature, uint32)                       {}
func (f *fakeScripts) OnTalkAction(*Player, uint16, string, bool) bool { return false }
func (f *fakeScripts) OnSpellSay(*Player, string) enums.ReturnValue    { return enums.RET_NOTPOSSIBLE }
func (f *fakeScripts) OnRecord(uint32, uint32, *Player)                {}
func (f *fakeScripts) Weapon(uint16) *WeaponSpec                       { return nil }
func (f *fakeScripts) OnUseWeapon(*Player, *WeaponSpec, *Creature, position.Position) {
}
func (f *fakeScripts) HasEquipEvent(*Item) bool { return false }
func (f *fakeScripts) HasAction(*Item) bool     { return false }
func (f *fakeScripts) CanUseItem(*Player, *Item, position.Position) enums.ReturnValue {
	return enums.RET_NOERROR
}
func (f *fakeScripts) UseItem(*Player, *Item, position.PositionEx, uint32) bool {
	return false
}
func (f *fakeScripts) UseItemEx(*Player, *Item, position.PositionEx, position.PositionEx, bool, uint32) enums.ReturnValue {
	return enums.RET_CANNOTUSETHISOBJECT
}
func (f *fakeScripts) OnPlayerEquip(*Player, *Item, Slot, bool) bool   { return true }
func (f *fakeScripts) OnPlayerDeEquip(*Player, *Item, Slot, bool) bool { return true }
func (f *fakeScripts) OnItemMove(*Creature, *Item, *Tile, bool) uint32 { return 1 }

// testConfig loads a minimal config.lua and keeps the r3777 defaults for unspecified keys.
func testConfig(t testing.TB, lua string) *config.Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.lua")
	if err := os.WriteFile(path, []byte(lua), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func (*fakeScripts) OnCreatureMove(*Creature, *Creature, *Tile, *Tile, bool) uint32 { return 1 }

// Tests compare these recClient event strings.
func (c *recClient) SendCreatureOutfit(cr *Creature, o enums.Outfit) {
	c.rec("outfit:%s:%d", cr.Name(), o.LookType)
}
func (c *recClient) SendUpdateTile(t *Tile, pos position.Position) {
	c.rec("updtile@%d,%d,%d", pos.X, pos.Y, pos.Z)
}
func (c *recClient) SendContainer(cid uint8, it *Item, hasParent bool) {
	c.rec("container:%d:%d:%v", cid, it.ID, hasParent)
	var ids []string
	for _, o := range it.Contents() { // 0x6E sends Container::getItems in front-to-back order.
		ids = append(ids, strconv.Itoa(int(o.ID)))
	}
	c.rec("contents:%d:%s", cid, strings.Join(ids, ","))
}
func (c *recClient) SendCloseContainer(cid uint8)             { c.rec("closecont:%d", cid) }
func (c *recClient) SendAddContainerItem(cid uint8, it *Item) { c.rec("addcont:%d:%d", cid, it.ID) }
func (c *recClient) SendUpdateContainerItem(cid, slot uint8, it *Item) {
	c.rec("updcont:%d:%d:%d", cid, slot, it.ID)
}
func (c *recClient) SendRemoveContainerItem(cid, slot uint8) { c.rec("remcont:%d:%d", cid, slot) }
func (c *recClient) SendReLoginWindow()                      { c.rec("relogin") }
func (c *recClient) SendFYIBox(text string)                  { c.rec("fyi:%s", text) }

func (f *fakeClient) SendCreatureOutfit(*Creature, enums.Outfit)  { f.rec("SendCreatureOutfit") }
func (f *fakeClient) SendUpdateTile(*Tile, position.Position)     { f.rec("SendUpdateTile") }
func (f *fakeClient) SendContainer(uint8, *Item, bool)            { f.rec("SendContainer") }
func (f *fakeClient) SendCloseContainer(uint8)                    { f.rec("SendCloseContainer") }
func (f *fakeClient) SendAddContainerItem(uint8, *Item)           { f.rec("SendAddContainerItem") }
func (f *fakeClient) SendUpdateContainerItem(uint8, uint8, *Item) { f.rec("SendUpdateContainerItem") }
func (f *fakeClient) SendRemoveContainerItem(uint8, uint8)        { f.rec("SendRemoveContainerItem") }
func (f *fakeClient) SendReLoginWindow()                          { f.rec("SendReLoginWindow") }
func (f *fakeClient) SendFYIBox(text string)                      { f.rec(fmt.Sprintf("SendFYIBox:%s", text)) }

func (s *recScripts) OnMoveItem(actor *Creature, it *Item, from, to position.Position) bool {
	return s.onMoveItem == nil || s.onMoveItem(actor, it, from, to)
}
func (s *recScripts) OnPush(actor, target *Creature) bool {
	return s.onPush == nil || s.onPush(actor, target)
}
func (s *recScripts) OnPrepareDeath(v *Creature, killers []DeathEntry) bool {
	return s.onPrepareDeath == nil || s.onPrepareDeath(v, killers)
}
func (s *recScripts) OnKill(killer, victim *Creature, e DeathEntry) bool {
	return s.onKill == nil || s.onKill(killer, victim, e)
}
func (s *recScripts) OnDeath(v *Creature, corpse *Item, killers []DeathEntry) bool {
	return s.onDeath == nil || s.onDeath(v, corpse, killers)
}

func (f *fakeScripts) OnMoveItem(*Creature, *Item, position.Position, position.Position) bool {
	return true
}
func (f *fakeScripts) OnPush(*Creature, *Creature) bool             { return true }
func (f *fakeScripts) OnPrepareDeath(*Creature, []DeathEntry) bool  { return true }
func (f *fakeScripts) OnKill(*Creature, *Creature, DeathEntry) bool { return true }
func (f *fakeScripts) OnDeath(*Creature, *Item, []DeathEntry) bool  { return true }

func (s *recScripts) OnMailReceive(*Player, *Player, *Item, bool) bool  { return true }
func (s *recScripts) OnMailSend(*Player, *Player, *Item, bool) bool     { return true }
func (f *fakeScripts) OnMailReceive(*Player, *Player, *Item, bool) bool { return true }
func (f *fakeScripts) OnMailSend(*Player, *Player, *Item, bool) bool    { return true }

func (f *fakeStore) LoadHouseState(uint32) ([]persist.HouseState, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.houseRows, len(f.houseRows) != 0
}
func (f *fakeStore) LoadHouseLists(_, houseID uint32) ([]persist.HouseAccessList, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	l := f.houseLists[houseID]
	return l, len(l) != 0
}
func (f *fakeStore) GetGUIDByName(name string, _ bool) (uint32, string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	guid, ok := f.byName[strings.ToLower(name)]
	return guid, f.names[guid], ok
}
func (f *fakeStore) PlayerExistsByName(name string, _, _ bool) (string, bool) {
	_, canonical, ok := f.GetGUIDByName(name, false)
	return canonical, ok
}
func (f *fakeStore) GetGuildIDByName(name string) (uint32, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id, ok := f.guildIDs[strings.ToLower(name)]
	return id, ok
}
func (f *fakeStore) GetRankIDByName(guildID uint32, name string) uint32 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.rankIDs[fmt.Sprintf("%d:%s", guildID, strings.ToLower(name))]
}
func (f *fakeStore) GetUnjustifiedDates(guid uint32, _ int64) ([]int64, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d := f.unjustified[guid]
	return d, len(d) != 0
}
func (f *fakeStore) AddAccountBanishment(account uint32, expires int64, reason uint32, action enums.ViolationAction, comment string, admin, guid uint32, statement string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.banRefuse {
		return false
	}
	f.banished = append(f.banished, banishCall{account, reason, admin, guid, expires, action, comment, statement})
	return true
}
func (f *fakeStore) PlayerDeath(guid, level uint32, now int64, killers []persist.DeathKiller, frag *persist.GuildKill) (bool, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deaths = append(f.deaths, deathCall{guid, level, now, append([]persist.DeathKiller(nil), killers...)})
	f.fragCalls = append(f.fragCalls, frag)
	return !f.deathFail, !f.deathFail && frag != nil && f.fragSaved
}

// must runs f on the queue and fails the test on a panic, which the dispatcher otherwise logs and recovers from.
func (s *scenario) must(f func()) {
	s.t.Helper()
	s.do(func() {
		defer func() {
			if r := recover(); r != nil {
				s.t.Errorf("panic in the queue: %v\n%s", r, debug.Stack())
			}
		}()
		f()
	})
}

// fakeClient implements GameClient and records calls.
type fakeClient struct{ calls []string }

func (f *fakeClient) rec(s string) { f.calls = append(f.calls, s) }

func (f *fakeClient) Accept(uint32, bool)                                  { f.rec("Accept") }
func (f *fakeClient) DisconnectClient(uint8, string)                       { f.rec("DisconnectClient") }
func (f *fakeClient) Disconnect()                                          { f.rec("Disconnect") }
func (f *fakeClient) SendAddCreature(*Creature, position.Position, uint32) { f.rec("SendAddCreature") }
func (f *fakeClient) SendRemoveCreature(*Creature, position.Position, uint32) {
	f.rec("SendRemoveCreature")
}
func (f *fakeClient) SendMoveCreature(*Creature, *Tile, position.Position, uint32, *Tile, position.Position, uint32, bool) {
	f.rec("SendMoveCreature")
}
func (f *fakeClient) SendCreatureTurn(*Creature, int16) { f.rec("SendCreatureTurn") }
func (f *fakeClient) SendCreatureSay(*Creature, enums.SpeakClasses, string, *position.Position) {
	f.rec("SendCreatureSay")
}
func (f *fakeClient) SendCreatureLight(*Creature)              { f.rec("SendCreatureLight") }
func (f *fakeClient) SendChangeSpeed(*Creature, uint32)        { f.rec("SendChangeSpeed") }
func (f *fakeClient) SendMagicEffect(position.Position, uint8) { f.rec("SendMagicEffect") }
func (f *fakeClient) SendDistanceShoot(position.Position, position.Position, uint8) {
	f.rec("SendDistanceShoot")
}
func (f *fakeClient) SendWorldLight(enums.LightInfo) { f.rec("SendWorldLight") }
func (f *fakeClient) SendAddTileItem(*Tile, position.Position, uint32, *Item) {
	f.rec("SendAddTileItem")
}
func (f *fakeClient) SendUpdateTileItem(*Tile, position.Position, uint32, *Item) {
	f.rec("SendUpdateTileItem")
}
func (f *fakeClient) SendRemoveTileItem(*Tile, position.Position, uint32) {
	f.rec("SendRemoveTileItem")
}
func (f *fakeClient) SendAddInventoryItem(Slot, *Item)             { f.rec("SendAddInventoryItem") }
func (f *fakeClient) SendUpdateInventoryItem(Slot, *Item)          { f.rec("SendUpdateInventoryItem") }
func (f *fakeClient) SendRemoveInventoryItem(Slot)                 { f.rec("SendRemoveInventoryItem") }
func (f *fakeClient) SendStats()                                   { f.rec("SendStats") }
func (f *fakeClient) SendSkills()                                  { f.rec("SendSkills") }
func (f *fakeClient) SendIcons(int32)                              { f.rec("SendIcons") }
func (f *fakeClient) SendTextMessage(enums.MessageClasses, string) { f.rec("SendTextMessage") }
func (f *fakeClient) SendCancel(text string)                       { f.rec("SendCancel:" + text) }
func (f *fakeClient) SendCancelWalk()                              { f.rec("SendCancelWalk") }
func (f *fakeClient) SendVIP(uint32, string, bool)                 { f.rec("SendVIP") }
func (f *fakeClient) SendPing()                                    { f.rec("SendPing") }
func (f *fakeClient) SendOutfitWindow()                            { f.rec("SendOutfitWindow") }

func (*fakeScripts) OnTarget(*Creature, *Creature) bool { return true }

var (
	_ GameClient  = (*fakeClient)(nil)
	_ GameScripts = (*fakeScripts)(nil)

	_ Status = (*StatusBoard)(nil)
)

// barePlayer sets only the fields read by the getters.
func barePlayer(g *Game, name string, id uint32, flags, custom uint64) *Player {
	p := &Player{}
	p.g, p.player, p.id, p.name = g, p, id, name
	p.group = &datapack.Group{Flags: flags, CustomFlags: custom}
	return p
}

func (f *fakeClient) SendCancelTarget()                                 { f.rec("SendCancelTarget") }
func (f *fakeClient) SendAnimatedText(position.Position, uint8, string) { f.rec("SendAnimatedText") }
func (f *fakeClient) SendCreatureHealth(*Creature)                      { f.rec("SendCreatureHealth") }
func (f *fakeClient) SendCreatureSkull(*Creature)                       { f.rec("SendCreatureSkull") }
func (f *fakeClient) SendCreatureSquare(*Creature, uint8)               { f.rec("SendCreatureSquare") }

type testStore interface {
	persist.AccountAuth
	persist.PlayerDirectory
	persist.PlayerRecords
	persist.WorldMetadata
	persist.Moderation
	persist.HouseRecords
	persist.GuildRecords
}

// fakeStore keeps the last SavePlayer record in memory.
type fakeStore struct {
	persisttest.Stub // Unused methods return zero values.

	mu        sync.Mutex
	byName    map[string]uint32 // Lowercase name to GUID.
	players   map[uint32]persist.PlayerRecord
	names     map[uint32]string
	online    map[uint32]bool
	saves     int
	failSaves int
	bans      map[uint32]persist.BanRecord
	locked    map[uint32]bool
	custom    map[uint32]uint64 // Account ID to the group's CustomFlags bits.
	motdID    int32
	motdText  string
	motdSaved []string
	record    uint32
	noRecord  bool

	// Houses, guilds, frag timestamps, bans and deaths.
	houseRows   []persist.HouseState
	houseLists  map[uint32][]persist.HouseAccessList
	guildIDs    map[string]uint32 // Lowercase name to ID.
	rankIDs     map[string]uint32 // Lowercase "guild:rank" to ID.
	unjustified map[uint32][]int64
	banRefuse   bool
	banished    []banishCall
	deaths      []deathCall
	deathFail   bool
	fragCalls   []*persist.GuildKill // Frag for each PlayerDeath, or nil outside a war.
	fragSaved   bool
}

type banishCall struct {
	account, reason, admin, guid uint32
	expires                      int64
	action                       enums.ViolationAction
	comment, statement           string
}

type deathCall struct {
	guid, level uint32
	now         int64
	killers     []persist.DeathKiller
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		byName: map[string]uint32{}, players: map[uint32]persist.PlayerRecord{}, names: map[uint32]string{},
		online: map[uint32]bool{}, bans: map[uint32]persist.BanRecord{}, locked: map[uint32]bool{}, custom: map[uint32]uint64{},
	}
}

func (f *fakeStore) add(name string, rec persist.PlayerRecord) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.byName[strings.ToLower(name)] = rec.GUID
	f.players[rec.GUID] = rec
	f.names[rec.GUID] = name
}

func (f *fakeStore) get(guid uint32) persist.PlayerRecord {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.players[guid]
}

func (f *fakeStore) GetAccountID(string) (uint32, bool)        { return 0, false }
func (f *fakeStore) LoadAccount(uint32, bool) persist.Account  { return persist.Account{} }
func (f *fakeStore) RemovePremium(persist.Account)             {}
func (f *fakeStore) GetPassword(uint32, string) (string, bool) { return "", false }
func (f *fakeStore) HasFlag(uint32, enums.PlayerFlags) bool    { return false }
func (f *fakeStore) IsIPBanished(uint32, uint32) bool          { return false }
func (f *fakeStore) IsAccountBanished(uint32, uint32) bool     { return false }
func (f *fakeStore) HasCustomFlag(acc uint32, fl enums.PlayerCustomFlags) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.custom[acc]&(1<<uint(fl)) != 0
}

func (f *fakeStore) GetNameByGUID(guid uint32, _ bool) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, ok := f.names[guid]
	return n, ok
}

func (f *fakeStore) LoadPlayer(name string, preLoad bool) (persist.PlayerRecord, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	guid, ok := f.byName[strings.ToLower(name)]
	if !ok {
		return persist.PlayerRecord{}, false
	}
	return f.players[guid], true
}

func (f *fakeStore) SavePlayer(rec *persist.PlayerRecord, preSave, shallow bool) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failSaves > 0 {
		f.failSaves--
		return false
	}
	f.saves++
	if preSave && rec.Health <= 0 {
		rec.Health, rec.Mana = rec.HealthMax, rec.ManaMax
	}
	f.players[rec.GUID] = *rec
	return true
}

func (f *fakeStore) UpdateOnlineStatus(guid uint32, login bool) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.online[guid] = login
	return true
}

func (f *fakeStore) IsPlayerBanished(guid uint32, typ persist.PlayerBan) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return typ == persist.PlayerBanLock && f.locked[guid]
}

func (f *fakeStore) GetBanData(b persist.BanRecord) (persist.BanRecord, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	got, ok := f.bans[b.Value]
	return got, ok
}

func (f *fakeStore) LoadMotd() (int32, string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.motdID, f.motdText, f.motdID != 0
}

func (f *fakeStore) SaveMotd(id int32, text string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.motdSaved = append(f.motdSaved, fmt.Sprintf("%d:%s", id, text))
	return true
}

func (f *fakeStore) LoadRecord() (uint32, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.record, !f.noRecord
}

var _ testStore = (*fakeStore)(nil)

// recClient records the game's session messages in order as text.
type recClient struct {
	mu       sync.Mutex
	name     string
	ev       []string
	accepted uint32
	verbose  bool // Also records 0x78 updates, 0x79 and 0xA1. Combat tests enable this after login.
}

func (c *recClient) rec(format string, a ...any) {
	c.mu.Lock()
	c.ev = append(c.ev, fmt.Sprintf(format, a...))
	c.mu.Unlock()
}

func (c *recClient) events() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.ev...)
}

// has reports whether any event contains sub.
func (c *recClient) has(sub string) bool {
	for _, e := range c.events() {
		if strings.Contains(e, sub) {
			return true
		}
	}
	return false
}

func (c *recClient) count(sub string) int {
	n := 0
	for _, e := range c.events() {
		if strings.Contains(e, sub) {
			n++
		}
	}
	return n
}

func (c *recClient) Accept(id uint32, am bool) {
	c.mu.Lock()
	c.accepted = id
	c.mu.Unlock()
	c.rec("accept:%v", am)
}
func (c *recClient) DisconnectClient(code uint8, text string) {
	c.rec("disconnectClient:%#x:%s", code, text)
}
func (c *recClient) Disconnect() { c.rec("disconnect") }
func (c *recClient) SendAddCreature(cr *Creature, pos position.Position, st uint32) {
	own := ""
	if cr.player != nil && cr.player.client == c {
		own = "(own)"
	}
	c.rec("add%s:%s@%d,%d,%d#%d", own, cr.Name(), pos.X, pos.Y, pos.Z, st)
}
func (c *recClient) SendRemoveCreature(cr *Creature, pos position.Position, st uint32) {
	c.rec("remove:%s@%d,%d,%d#%d", cr.Name(), pos.X, pos.Y, pos.Z, st)
}
func (c *recClient) SendMoveCreature(cr *Creature, nt *Tile, np position.Position, ns uint32, ot *Tile, op position.Position, os uint32, tp bool) {
	c.rec("move:%s:%d,%d,%d#%d>%d,%d,%d#%d tp=%v", cr.Name(), op.X, op.Y, op.Z, os, np.X, np.Y, np.Z, ns, tp)
}
func (c *recClient) SendCreatureTurn(cr *Creature, st int16) { c.rec("turn:%s#%d", cr.Name(), st) }
func (c *recClient) SendCreatureSay(cr *Creature, t enums.SpeakClasses, text string, pos *position.Position) {
	at := "nil"
	if pos != nil {
		at = fmt.Sprintf("%d,%d,%d", pos.X, pos.Y, pos.Z)
	}
	c.rec("say:%s:%d:%s@%s", cr.Name(), t, text, at)
}
func (c *recClient) SendCreatureLight(cr *Creature) {
	l := cr.CreatureLight()
	c.rec("light:%s:%d:%d", cr.Name(), l.Level, l.Color)
}
func (c *recClient) SendChangeSpeed(cr *Creature, speed uint32) {
	c.rec("speed:%s:%d", cr.Name(), speed)
}
func (c *recClient) SendMagicEffect(pos position.Position, e uint8) {
	c.rec("effect:%d@%d,%d,%d", e, pos.X, pos.Y, pos.Z)
}
func (c *recClient) SendDistanceShoot(from, to position.Position, e uint8) {
	c.rec("shoot:%d@%d,%d,%d>%d,%d,%d", e, from.X, from.Y, from.Z, to.X, to.Y, to.Z)
}
func (c *recClient) SendWorldLight(enums.LightInfo) {}
func (c *recClient) SendAddTileItem(_ *Tile, pos position.Position, stack uint32, it *Item) {
	c.rec("addtile:%d@%d,%d,%d#%d", it.ID, pos.X, pos.Y, pos.Z, stack)
}
func (c *recClient) SendUpdateTileItem(_ *Tile, pos position.Position, stack uint32, it *Item) {
	if c.verbose {
		c.rec("updtile:%d@%d,%d,%d#%d:%d", it.ID, pos.X, pos.Y, pos.Z, stack, it.SubType())
	}
}
func (c *recClient) SendRemoveTileItem(_ *Tile, pos position.Position, stack uint32) {
	if c.verbose {
		c.rec("remtile@%d,%d,%d#%d", pos.X, pos.Y, pos.Z, stack)
	}
}
func (c *recClient) SendAddInventoryItem(sl Slot, it *Item) { c.rec("addinv:%d:%d", sl, it.ID) }
func (c *recClient) SendUpdateInventoryItem(sl Slot, it *Item) {
	if c.verbose {
		c.rec("updinv:%d:%d:%d", sl, it.ID, it.SubType())
	}
}
func (c *recClient) SendRemoveInventoryItem(sl Slot) {
	if c.verbose {
		c.rec("reminv:%d", sl)
	}
}
func (c *recClient) SendStats() { c.rec("stats") }
func (c *recClient) SendSkills() {
	if c.verbose {
		c.rec("skills")
	}
}
func (c *recClient) SendIcons(i int32) { c.rec("icons:%d", i) }
func (c *recClient) SendTextMessage(cl enums.MessageClasses, text string) {
	c.rec("text:%#x:%s", int32(cl), text)
}
func (c *recClient) SendCancel(text string)       { c.rec("cancel:%s", text) }
func (c *recClient) SendCancelWalk()              { c.rec("cancelwalk") }
func (c *recClient) SendVIP(uint32, string, bool) {}
func (c *recClient) SendPing()                    { c.rec("ping") }
func (c *recClient) SendOutfitWindow()            { c.rec("outfitwindow") }

var _ GameClient = (*recClient)(nil)

// recScripts implements GameScripts with call counts and configurable responses.
type recScripts struct {
	noopCreatureRaidHooks
	mu            sync.Mutex
	logins        []string
	logouts       []string
	thinks        int
	talks         []string
	spells        []string
	records       []string
	loginOK       bool
	logoutOK      func(force bool) bool
	uniqueRemoves []*Item // RemoveUniqueThing calls in order (ScriptEnviroment::removeUniqueThing).
	talkEat       string  // Text that OnTalkAction consumes.
	spellRet      map[string]enums.ReturnValue
	order         []string
	uniqueAdds    int
	onMove        func(actor, creature *Creature, from, to *Tile, stepping bool) uint32
	weapons       map[uint16]*WeaponSpec
	equipItems    map[uint16]bool
	canUseItem    func(p *Player, it *Item, to position.Position) enums.ReturnValue
	hasAction     func(*Item) bool
	useItem       func(p *Player, it *Item, pos position.PositionEx, cid uint32) bool
	useItemEx     func(p *Player, it *Item, from, to position.PositionEx, hot bool, cid uint32) enums.ReturnValue
	onEquip       func(p *Player, it *Item, slot Slot, check bool) bool
	onDeEquip     func(p *Player, it *Item, slot Slot, removal bool) bool
	onItemMove    func(actor *Creature, it *Item, t *Tile, add bool) uint32
	onUseWeapon   func(p *Player, w *WeaponSpec, target *Creature, pos position.Position)
	useWeapons    []string // Targets passed to OnUseWeapon as "alvo:<name>" or "pos:x,y,z".

	// A nil test hook allows the action.
	onMoveItem     func(actor *Creature, it *Item, from, to position.Position) bool
	onPush         func(actor, target *Creature) bool
	onPrepareDeath func(v *Creature, killers []DeathEntry) bool
	onKill         func(killer, victim *Creature, e DeathEntry) bool
	onDeath        func(v *Creature, corpse *Item, killers []DeathEntry) bool
}

func (s *recScripts) AddUniqueThing(*Item) { s.uniqueAdds++ }
func (s *recScripts) RemoveUniqueThing(it *Item) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.uniqueRemoves = append(s.uniqueRemoves, it)
}
func (s *recScripts) OnLogin(p *Player) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.logins = append(s.logins, p.Name())
	return s.loginOK
}
func (s *recScripts) OnLogout(p *Player, force bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.logouts = append(s.logouts, fmt.Sprintf("%s:%v", p.Name(), force))
	return s.logoutOK == nil || s.logoutOK(force)
}
func (s *recScripts) OnThink(c *Creature, interval uint32) {
	s.mu.Lock()
	s.thinks++
	s.mu.Unlock()
}
func (s *recScripts) OnTalkAction(p *Player, ch uint16, words string, ignore bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.order = append(s.order, "talk")
	s.talks = append(s.talks, fmt.Sprintf("%d:%s", ch, words))
	return words == s.talkEat
}
func (s *recScripts) OnSpellSay(p *Player, words string) enums.ReturnValue {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.order = append(s.order, "spell")
	s.spells = append(s.spells, words)
	if r, ok := s.spellRet[words]; ok {
		return r
	}
	return enums.RET_NOTPOSSIBLE
}
func (s *recScripts) OnRecord(cur, old uint32, p *Player) {
	s.mu.Lock()
	s.records = append(s.records, fmt.Sprintf("%d>%d:%s", old, cur, p.Name()))
	s.mu.Unlock()
}

func (s *recScripts) Weapon(id uint16) *WeaponSpec { return s.weapons[id] }
func (s *recScripts) OnUseWeapon(p *Player, w *WeaponSpec, target *Creature, pos position.Position) {
	if s.onUseWeapon != nil {
		s.onUseWeapon(p, w, target, pos)
	}
	if target != nil {
		s.useWeapons = append(s.useWeapons, "alvo:"+target.Name())
	} else {
		s.useWeapons = append(s.useWeapons, fmt.Sprintf("pos:%d,%d,%d", pos.X, pos.Y, pos.Z))
	}
}
func (s *recScripts) HasEquipEvent(it *Item) bool { return s.equipItems[it.ID] }
func (s *recScripts) CanUseItem(p *Player, it *Item, to position.Position) enums.ReturnValue {
	if s.canUseItem != nil {
		return s.canUseItem(p, it, to)
	}
	return enums.RET_NOERROR
}
func (s *recScripts) HasAction(it *Item) bool {
	return s.hasAction != nil && s.hasAction(it)
}
func (s *recScripts) UseItem(p *Player, it *Item, pos position.PositionEx, cid uint32) bool {
	return s.useItem != nil && s.useItem(p, it, pos, cid)
}
func (s *recScripts) UseItemEx(p *Player, it *Item, from, to position.PositionEx, hot bool, cid uint32) enums.ReturnValue {
	if s.useItemEx != nil {
		return s.useItemEx(p, it, from, to, hot, cid)
	}
	return enums.RET_CANNOTUSETHISOBJECT
}
func (s *recScripts) OnPlayerEquip(p *Player, it *Item, slot Slot, check bool) bool {
	return s.onEquip == nil || s.onEquip(p, it, slot, check)
}
func (s *recScripts) OnPlayerDeEquip(p *Player, it *Item, slot Slot, removal bool) bool {
	return s.onDeEquip == nil || s.onDeEquip(p, it, slot, removal)
}
func (s *recScripts) OnItemMove(actor *Creature, it *Item, t *Tile, add bool) uint32 {
	if s.onItemMove != nil {
		return s.onItemMove(actor, it, t, add)
	}
	return 1
}

func (*recScripts) OnTarget(*Creature, *Creature) bool { return true }

var _ GameScripts = (*recScripts)(nil)

// scenario creates a Game with a small two-floor map (Z=7 and Z=6), real
// datapack data and a fake Store. The game queue runs until test cleanup.
type scenario struct {
	t            *testing.T
	g            *Game
	q            *dispatch.Queue
	store        *fakeStore
	scripts      *recScripts
	ids          ids
	now          int64
	nowMu        sync.Mutex
	taskProgress chan struct{}
	fixtureTask  bool // Owned by the queue.
}

func requireReference(t testing.TB) {
	t.Helper()
	if _, err := os.Stat(referenceRoot); os.IsNotExist(err) {
		t.Skipf("Reference directory is missing: %s", referenceRoot)
	} else if err != nil {
		t.Fatal(err)
	}
}

func newScenario(t *testing.T, cfgLua string) *scenario {
	t.Helper()
	g, _ := newTestGame(t)
	groups, _, err := datapack.LoadGroups(filepath.Join(dataRoot, "XML", "groups.xml"))
	if err != nil {
		t.Fatalf("groups.xml: %v", err)
	}
	voc, _, err := datapack.LoadVocations(filepath.Join(dataRoot, "XML", "vocations.xml"))
	if err != nil {
		t.Fatalf("vocations.xml: %v", err)
	}
	outfits, _, err := datapack.LoadOutfits(filepath.Join(dataRoot, "XML", "outfits.xml"))
	if err != nil {
		t.Fatalf("outfits.xml: %v", err)
	}
	s := &scenario{t: t, g: g, store: newFakeStore(), scripts: &recScripts{loginOK: true}, ids: pick(t, g), now: 1_700_000_000_000}
	// Walkable ground needs a speed so creatures get a nonzero step duration.
	s.ids.ground = find(t, g, "ground with speed", func(it *items.ItemType) bool {
		return it.IsGroundTile() && !it.BlockSolid && it.Speed > 0
	})
	g.Groups, g.Vocations, g.Outfits = groups, voc, outfits
	g.SetPersistence(s.store)
	g.Scripts = s.scripts
	g.Status = NewStatusBoard(time.Now())
	g.Status.SetState(GAMESTATE_NORMAL)
	g.Config = testConfig(t, cfgLua)
	start := time.Now()
	// The game clock adds manual advances to elapsed real time.
	g.Now = func() int64 {
		s.nowMu.Lock()
		defer s.nowMu.Unlock()
		return s.now + int64(time.Since(start)/time.Millisecond)
	}
	g.AddTown(1, "Test", position.New(105, 105, 7))

	// Walkable ground: Z=7 at 90..140 by 95..130 and Z=6 at 105..120 by 100..110.
	ground := s.ids.ground
	for x := uint16(90); x <= 140; x++ {
		for y := uint16(95); y <= 130; y++ {
			s.tile(x, y, 7, ground)
		}
	}
	for x := uint16(105); x <= 120; x++ {
		for y := uint16(100); y <= 110; y++ {
			s.tile(x, y, 6, ground)
		}
	}

	s.taskProgress = make(chan struct{}, 1)
	s.q = dispatch.New(dispatch.Options{AfterTask: func() {
		if s.fixtureTask {
			s.fixtureTask = false
			return
		}
		select {
		case s.taskProgress <- struct{}{}:
		default:
		}
	}})
	g.Attach(s.q)
	go s.q.Run()
	t.Cleanup(func() { s.q.Shutdown() })
	return s
}

func (s *scenario) tile(x, y, z uint16, groundID uint16) *Tile {
	t := newTile(position.New(x, y, z), true, nil)
	t.InternalAddItem(mustItem(s.t, s.g, groundID, 0))
	s.g.SetTile(x, y, z, t)
	return t
}

// do runs f on the queue goroutine and waits for it to finish.
func (s *scenario) do(f func()) {
	s.t.Helper()
	done := make(chan struct{})
	if !s.q.Post(func() {
		s.fixtureTask = true
		defer close(done)
		f()
	}) {
		s.t.Fatal("the queue rejected the task")
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		s.t.Fatal("the queued task did not finish")
	}
}

// advance moves the game clock forward by the given milliseconds.
func (s *scenario) advance(ms int64) {
	s.nowMu.Lock()
	s.now += ms
	s.nowMu.Unlock()
}

// record creates a level 20 knight at pos.
func (s *scenario) record(guid uint32, pos position.Position) persist.PlayerRecord {
	rec := persist.PlayerRecord{
		GUID: guid, AccountID: guid * 10, GroupID: 1, Sex: 1, Vocation: 4, Level: 20,
		Experience: expForLevel(20) + 100, MagLevel: 2, Health: 300, HealthMax: 400, Mana: 50, ManaMax: 60, Soul: 100,
		LookType: 128, LookHead: 78, LookBody: 68, LookLegs: 58, LookFeet: 76,
		LoginPos: pos, Cap: 500, LastLogin: 1_600_000_000, LastLogout: 0, TownID: 1,
		Stamina: STAMINA_MAX, Account: fmt.Sprintf("acc%d", guid), Password: "x", PremiumDays: 10,
		LossExperience: 100, LossMana: 100, LossSkills: 100, LossContainers: 100, LossItems: 100,
	}
	rec.Skills[enums.SKILL_SWORD] = persist.SkillRecord{Level: 60, Tries: 1000, Present: true}
	return rec
}

// login calls Game.Login on the queue with a new client.
func (s *scenario) login(name string, acct uint32) *recClient {
	c := &recClient{name: name}
	s.do(func() {
		s.g.Login(LoginRequest{Name: name, AccountID: acct, OS: enums.CLIENTOS_WINDOWS, Version: 860, IP: 0x0100007F}, c)
	})
	return c
}

func (s *scenario) player(name string) *Player {
	var p *Player
	s.do(func() { p = s.g.PlayerByName(name) })
	return p
}

// presence checks on the queue whether the player is in the world and has a session.
func (s *scenario) presence(name string) (online, withClient bool) {
	s.do(func() {
		if p := s.g.PlayerByName(name); p != nil {
			online, withClient = true, p.HasClient()
		}
	})
	return
}

func (s *scenario) pos(name string) position.Position {
	var pos position.Position
	s.do(func() {
		if p := s.g.PlayerByName(name); p != nil {
			pos = p.Position()
		}
	})
	return pos
}

// waitFor rechecks cond after asynchronous work on the queue.
func (s *scenario) waitFor(what string, d time.Duration, cond func() bool) {
	s.t.Helper()
	deadline := time.After(d)
	for !cond() {
		progress := s.taskProgress
		if progress == nil {
			// A manually constructed fixture may supply a queue without an AfterTask callback.
			barrier := make(chan struct{})
			if !s.q.Post(func() { close(barrier) }) {
				s.t.Fatal("the queue rejected the barrier")
			}
			progress = barrier
		}
		select {
		case <-progress:
		case <-deadline:
			s.t.Fatalf("waiting %s", what)
		}
	}
}

func mustEq(t *testing.T, what string, got, want any) {
	t.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("%s = %v, expected %v", what, got, want)
	}
}

func (c *recClient) SendCancelTarget() { c.rec("canceltarget") }
func (c *recClient) SendAnimatedText(_ position.Position, color uint8, text string) {
	c.rec("animated:%d:%s", color, text)
}
func (c *recClient) SendCreatureHealth(cr *Creature) { c.rec("health:%s:%d", cr.Name(), cr.Health()) }
func (c *recClient) SendCreatureSkull(cr *Creature)  { c.rec("skull:%s:%d", cr.Name(), cr.Skull()) }
func (c *recClient) SendCreatureSquare(cr *Creature, color uint8) {
	c.rec("square:%s:%d", cr.Name(), color)
}

func (s *recScripts) OnCreatureMove(actor, creature *Creature, from, to *Tile, stepping bool) uint32 {
	if s.onMove != nil {
		return s.onMove(actor, creature, from, to, stepping)
	}
	return 1
}
