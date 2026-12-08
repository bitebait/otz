// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

// apiStore records database calls made through the script host.
type apiStore struct {
	*fakeStore
	amu        sync.Mutex
	lastIP     map[string]uint32
	acctByName map[string]uint32
	acctByAcc  map[string]uint32
	accounts   map[uint32]persist.Account
	saved      []persist.Account
	guidCalls  []string
	nameCalls  []string
	banData    map[uint32]persist.BanRecord // Keyed by ban value.
	banQueries []persist.BanRecord
	adminNames map[uint32]string
	saveCalls  []string
}

func newAPIStore(f *fakeStore) *apiStore {
	return &apiStore{fakeStore: f, lastIP: map[string]uint32{}, acctByName: map[string]uint32{}, acctByAcc: map[string]uint32{},
		accounts: map[uint32]persist.Account{}, banData: map[uint32]persist.BanRecord{}, adminNames: map[uint32]string{}}
}

func (s *apiStore) GetGUIDByName(name string, multiworld bool) (uint32, string, bool) {
	s.amu.Lock()
	s.guidCalls = append(s.guidCalls, fmt.Sprintf("%s/%t", name, multiworld))
	s.amu.Unlock()
	return s.fakeStore.GetGUIDByName(name, multiworld)
}

func (s *apiStore) GetNameByGUID(guid uint32, multiworld bool) (string, bool) {
	s.amu.Lock()
	s.nameCalls = append(s.nameCalls, fmt.Sprintf("%d/%t", guid, multiworld))
	if n, ok := s.adminNames[guid]; ok {
		s.amu.Unlock()
		return n, true
	}
	s.amu.Unlock()
	return s.fakeStore.GetNameByGUID(guid, multiworld)
}

func (s *apiStore) GetLastIPByName(name string) uint32    { return s.lastIP[name] }
func (s *apiStore) GetAccountIDByName(name string) uint32 { return s.acctByName[name] }
func (s *apiStore) GetAccountID(name string) (uint32, bool) {
	id, ok := s.acctByAcc[name]
	return id, ok
}
func (s *apiStore) LoadAccount(id uint32, _ bool) persist.Account {
	return s.accounts[id]
}
func (s *apiStore) SaveAccount(a persist.Account) bool {
	s.saved = append(s.saved, a)
	s.accounts[a.Number] = a
	return true
}
func (s *apiStore) GetBanData(b persist.BanRecord) (persist.BanRecord, bool) {
	s.banQueries = append(s.banQueries, b)
	got, ok := s.banData[b.Value]
	return got, ok
}

func (s *apiStore) Transfer(ctx context.Context, batch persist.TransferBatch) persist.WorldSaveResult {
	s.amu.Lock()
	for _, p := range batch.Players {
		s.saveCalls = append(s.saveCalls, fmt.Sprintf("pre=%t shallow=%t guid=%d", p.PreSave, p.Record.Mode == persist.PlayerSaveShallow, p.Record.GUID))
	}
	s.amu.Unlock()
	return s.fakeStore.Transfer(ctx, batch)
}

func (s *apiStore) SavePlayer(rec *persist.PlayerRecord, preSave, shallow bool) bool {
	s.amu.Lock()
	s.saveCalls = append(s.saveCalls, fmt.Sprintf("pre=%t shallow=%t guid=%d", preSave, shallow, rec.GUID))
	s.amu.Unlock()
	return s.fakeStore.SavePlayer(rec, preSave, shallow)
}

// apiScenario starts players on y=105 and installs the recording store.
func apiScenario(t *testing.T, cfg string, names ...string) (*scenario, map[string]*recClient, *apiStore) {
	t.Helper()
	fx := make([]cfx, len(names))
	for i, n := range names {
		fx[i] = cfx{n, pos(uint16(108+2*i), 105, 7), 4}
	}
	s, cl := combatScenario(t, cfg, fx...)
	st := newAPIStore(s.store)
	s.g.SetPersistence(st)
	return s, cl, st
}

func TestApiPlayerByNameWildcard(t *testing.T) {
	s, _, _ := apiScenario(t, "", "Bob", "Bobby", "Carol")
	s.must(func() {
		g := s.g
		for _, tc := range []struct {
			name string
			want string
			rv   enums.ReturnValue
		}{
			{"bo~", "", enums.RET_NAMEISTOOAMBIGUOUS},
			{"BOB*", "", enums.RET_NAMEISTOOAMBIGUOUS},
			{"bobb~", "Bobby", enums.RET_NOERROR},
			{"car~", "Carol", enums.RET_NOERROR},
			{"Bob", "Bob", enums.RET_NOERROR},
			{"bo", "", enums.RET_PLAYERWITHTHISNAMEISNOTONLINE},
			{"zz~", "", enums.RET_PLAYERWITHTHISNAMEISNOTONLINE},
			{"", "", enums.RET_PLAYERWITHTHISNAMEISNOTONLINE},
			{"~", "", enums.RET_NAMEISTOOAMBIGUOUS},
			{"bobbyy~", "", enums.RET_PLAYERWITHTHISNAMEISNOTONLINE},
		} {
			p, rv := g.PlayerByNameWildcard(tc.name)
			got := ""
			if p != nil {
				got = p.Name()
			}
			if rv != tc.rv || got != tc.want {
				t.Errorf("PlayerByNameWildcard (%q)=(%q, %d), expected (%q, %d)", tc.name, got, rv, tc.want, tc.rv)
			}
		}
		if enums.RET_NAMEISTOOAMBIGUOUS != 60 || enums.RET_PLAYERWITHTHISNAMEISNOTONLINE != 28 {
			t.Fatal("return values visible to Lua are 28 and 60")
		}
	})
}

func TestApiGuidNameIPAccount(t *testing.T) {
	s, _, st := apiScenario(t, "", "Alice", "Bob")
	st.fakeStore.add("Offline", persist.PlayerRecord{GUID: 77})
	st.lastIP["Offline"] = 0x0A000001
	st.acctByName["Offline"] = 4242
	st.acctByAcc["conta1"] = 99
	s.must(func() {
		g := s.g
		alice := s.pl("Alice")
		if guid, ok := g.PlayerGUIDByName("aLiCe", true); !ok || guid != alice.guid || len(st.guidCalls) != 0 {
			t.Fatalf("Online first, without consulting the bank: %d %t %v", guid, ok, st.guidCalls)
		}
		if guid, ok := g.PlayerGUIDByName("offline", true); !ok || guid != 77 || !slices.Equal(st.guidCalls, []string{"offline/true"}) {
			t.Fatalf("offline by Store with multiworld=true: %d %t %v", guid, ok, st.guidCalls)
		}
		if _, ok := g.PlayerGUIDByName("ninguem", false); ok {
			t.Fatal("nome desconhecido → nil")
		}
		if name, ok := g.NameByGUID(77, true); !ok || name != "Offline" || !slices.Equal(st.nameCalls, []string{"77/true"}) {
			t.Fatalf("NameByGUID uses only the Store: %q %t %v", name, ok, st.nameCalls)
		}
		if _, ok := g.NameByGUID(12345, false); ok {
			t.Fatal("guid desconhecido → nil")
		}
		if ip := g.IPByName("alice"); ip != alice.IP() || ip == 0 {
			t.Fatalf("Online player's IP: %#x", ip)
		}
		if ip := g.IPByName("Offline"); ip != 0x0A000001 {
			t.Fatalf("IP offline = getLastIPByName: %#x", ip)
		}
		if ip := g.IPByName("ninguem"); ip != 0 {
			t.Fatalf("IP desconhecido = 0: %#x", ip)
		}
		if id := g.AccountIDByName("alice"); id != alice.accountID || id == 0 {
			t.Fatalf("online account: %d", id)
		}
		if id := g.AccountIDByName("Offline"); id != 4242 {
			t.Fatalf("conta offline: %d", id)
		}
		if id, miss := g.AccountIDByAccount("conta1"), g.AccountIDByAccount("nenhuma"); id != 99 || miss != 0 {
			t.Fatalf("AccountIDByAccount: %d and %d (didn't find=0)", id, miss)
		}
		if c := g.CreatureByName("BOB"); c == nil || c.player == nil || c.Name() != "Bob" {
			t.Fatal("CreatureByName is case-insensitive")
		}
		if g.CreatureByName("") != nil || g.CreatureByName("ninguem") != nil {
			t.Fatal("empty or unknown name → nil (game.cpp: 705)")
		}
		bob := s.pl("Bob")
		bob.removed = true
		if g.CreatureByName("bob") != nil {
			t.Fatal("creature removed is not found")
		}
		bob.removed = false
	})
}

func TestPositiveMoneyWorths(t *testing.T) {
	worths := positiveMoneyWorths(map[int32]int32{100: 1, 50: 2, 0: 3, -1: 4})
	want := []int32{100, 50}
	if !slices.Equal(worths, want) {
		t.Fatalf("money worths = %v, want %v", worths, want)
	}
}

func TestApiMoney(t *testing.T) {
	s, cl, _ := apiScenario(t, "", "Alice")
	s.must(func() {
		g := s.g
		p := s.pl("Alice")
		equip(t, g, p, SLOT_BACKPACK, bagID, 1)
		mm := g.Items.MoneyMap()
		if p.Money() != 0 {
			t.Fatal("No coins")
		}
		g.AddMoney(p, 150)
		if coins := coinStacks(p, mm); p.Money() != 150 || !slices.Equal(coins, []uint32{100, 50}) {
			t.Fatalf("150=1 platinum + 50 gold: %d money, %v batteries", p.Money(), coins)
		}
		if !g.RemoveMoney(p, 120) || p.Money() != 30 {
			t.Fatalf("RemoveMoney(120) deixa 30: %d", p.Money())
		}
		if g.RemoveMoney(p, 31) || p.Money() != 30 {
			t.Fatal("dinheiro insuficiente: false e nada sai")
		}
		if !g.RemoveMoney(p, 0) || !g.RemoveMoney(p, -5) || p.Money() != 30 {
			t.Fatal("Money <=0 → true without moving (game.cpp: 1953)")
		}
		before := p.Money()
		g.AddMoney(p, -3)
		if got := p.Money(); got != before+253 {
			t.Fatalf("AddMoney (-3) adds Gold 253 (16 (-3)=65533 → u 8): %d → %d: %v", before, got, cl["Alice"].events())
		}
	})
}

func walkInventory(p *Player, f func(*Item)) {
	var q []*Item
	for s := SLOT_FIRST; s < SLOT_LAST; s++ {
		if it := p.inventory[s]; it != nil {
			q = append(q, it)
		}
	}
	for len(q) > 0 {
		it := q[0]
		q = q[1:]
		f(it)
		if it.IsContainer() {
			q = append(q, it.Contents()...)
		}
	}
}

func coinStacks(p *Player, mm map[int32]int32) []uint32 {
	byID := map[uint16]uint32{}
	for w, id := range mm {
		byID[uint16(id)] = uint32(w)
	}
	var out []uint32
	walkInventory(p, func(it *Item) {
		if w, ok := byID[it.ID]; ok {
			out = append(out, w*uint32(it.ItemCount()))
		}
	})
	return out
}

func TestApiChangeOutfitIllusionSummon(t *testing.T) {
	s, cl, _ := apiScenario(t, "", "Alice", "Bob")
	monsters, _, err := datapack.LoadMonsters(filepath.Join(dataRoot, "monster", "monsters.xml"), s.g.Items)
	if err != nil {
		t.Skipf("monsters.xml: %v", err)
	}
	s.must(func() {
		g := s.g
		alice := s.pl("Alice")
		mark := len(cl["Bob"].events())
		alice.requestedOutfit = true
		g.ChangeOutfit(&alice.Creature, enums.Outfit{LookType: 130, LookHead: 1})
		if alice.defaultOutfit.LookType != 130 || alice.currentOutfit.LookType != 130 || alice.requestedOutfit {
			t.Fatalf("Player:: changeOutfit (outfit, false): %v standard, current %v, requestedOutfit=%t", alice.defaultOutfit, alice.currentOutfit, alice.requestedOutfit)
		}
		wantEvents(t, "Bob sees the change", only(since(cl["Bob"], mark), "outfit:"), []string{"outfit:Alice:130"})

		alice.addCondition(ConditionSpec{Type: conditionOutfit, ID: enums.CONDITIONID_DEFAULT, SubID: 1, Ticks: -1, Outfits: []enums.Outfit{{LookType: 200}}})
		if alice.currentOutfit.LookType != 200 {
			t.Fatalf("the condition applies the outfit: %v", alice.currentOutfit)
		}
		mark = len(cl["Bob"].events())
		g.ChangeOutfit(&alice.Creature, enums.Outfit{LookType: 131})
		if alice.defaultOutfit.LookType != 131 || alice.currentOutfit.LookType != 200 || len(only(since(cl["Bob"], mark), "outfit:")) != 0 {
			t.Fatalf("subId 1: %d (131) standard, current %d (200), %v events", alice.defaultOutfit.LookType, alice.currentOutfit.LookType, since(cl["Bob"], mark))
		}
		alice.removeConditions(conditionOutfit)

		if rv := g.IllusionItem(&alice.Creature, 0, 1000); rv != enums.RET_NOTPOSSIBLE {
			t.Fatalf("item 0: %d", rv)
		}
		if rv := g.IllusionItem(&alice.Creature, 60000, 1000); rv != enums.RET_NOTPOSSIBLE {
			t.Fatalf("item without type: %d", rv)
		}
		if rv := g.IllusionItem(&alice.Creature, 2160, 5000); rv != enums.RET_NOERROR || alice.currentOutfit.LookTypeEx != 2160 || alice.currentOutfit.LookType != 0 {
			t.Fatalf("item 2160: %d, %v", rv, alice.currentOutfit)
		}
		if c := alice.getCondition(conditionOutfit, enums.CONDITIONID_COMBAT, 0); c == nil || c.Ticks != 5000 {
			t.Fatalf("The illusion is a ConditionOutfit COMBAT by 5000 ms: %v", c)
		}
		alice.removeConditions(conditionOutfit)

		if rv := g.IllusionMonster(&alice.Creature, "Dragon", -1); rv != enums.RET_CREATUREDOESNOTEXIST {
			t.Fatalf("without g.Monsters: %d", rv)
		}
		g.Monsters = monsters
		if rv := g.IllusionMonster(&alice.Creature, "Name That Does Not Exist", -1); rv != enums.RET_CREATUREDOESNOTEXIST {
			t.Fatalf("tipo inexistente: %d", rv)
		}
		var yes, no *datapack.MonsterType
		for mt := range monsters.All() {
			if mt.IsIllusionable && yes == nil && mt.Outfit.LookType != 0 {
				yes = mt
			}
			if !mt.IsIllusionable && no == nil {
				no = mt
			}
		}
		if yes == nil || no == nil {
			t.Fatal("the original monsters.xml has illusionable and non-illusionable monsters")
		}
		if rv := g.IllusionMonster(&alice.Creature, no.Name, -1); rv != enums.RET_NOTPOSSIBLE {
			t.Fatalf("%s non-illusionable without CanIllusionAll: %d", no.Name, rv)
		}
		if rv := g.IllusionMonster(&alice.Creature, strings.ToUpper(yes.Name), -1); rv != enums.RET_NOERROR || alice.currentOutfit != yes.Outfit {
			t.Fatalf("%s illusionable: %d, %v ≠ %v", yes.Name, rv, alice.currentOutfit, yes.Outfit)
		}
		alice.removeConditions(conditionOutfit)
		grp := *alice.group
		grp.Flags |= 1 << uint(enums.PlayerFlag_CanIllusionAll)
		alice.group = &grp
		if rv := g.IllusionMonster(&alice.Creature, no.Name, -1); rv != enums.RET_NOERROR || alice.currentOutfit != no.Outfit {
			t.Fatalf("with CanIllusionAll: %d, %v", rv, alice.currentOutfit)
		}

		if rv := g.PlaceSummon(&alice.Creature, "Does not exist"); rv != enums.RET_NOTPOSSIBLE {
			t.Fatalf("tipo desconhecido: %d", rv)
		}
		if rv := g.PlaceSummon(&alice.Creature, "Rat"); rv != enums.RET_NOERROR || len(alice.Summons()) != 1 || alice.Summons()[0].Master() != &alice.Creature {
			t.Fatalf("Rat factory: %d, summons=%v", rv, alice.Summons())
		}
		var gotName string
		g.MonsterSummoner = func(c *Creature, name string) enums.ReturnValue {
			gotName = name
			return enums.RET_NOTENOUGHROOM
		}
		if rv := g.PlaceSummon(&alice.Creature, "Rat"); rv != enums.RET_NOTENOUGHROOM || gotName != "Rat" {
			t.Fatalf("Factory: %d %q", rv, gotName)
		}
	})
}

func TestApiTables(t *testing.T) {
	s, cl, _ := apiScenario(t, "", "Alice")
	monsters, _, err := datapack.LoadMonsters(filepath.Join(dataRoot, "monster", "monsters.xml"), s.g.Items)
	if err != nil {
		t.Skipf("monsters.xml: %v", err)
	}
	var logBuf bytes.Buffer
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	s.must(func() {
		g := s.g
		alice := s.pl("Alice")
		known := g.Group(1)
		if known == nil || known.ID != 1 || logBuf.Len() != 0 {
			t.Fatalf("1 group exists and does not warn: %v %q", known, logBuf.String())
		}
		def := g.Group(99)
		if def == nil || def.Access != 0 || def.Flags != 0 || !strings.Contains(logBuf.String(), "[Warning - Groups::getGroup] Group 99 not found.") {
			t.Fatalf("grupo 99: %v, log %q", def, logBuf.String())
		}
		logBuf.Reset()
		alice.SetGroup(99)
		if alice.group != def || alice.GroupID() != def.ID || !strings.Contains(logBuf.String(), "Group 99 not found.") {
			t.Fatalf("SetGroup (99): standard group and groupId=group-> getId () (%d), log %q", alice.GroupID(), logBuf.String())
		}
		m := len(cl["Alice"].events())
		alice.SetGroup(1)
		if alice.group != known || alice.GroupID() != 1 || alice.Access() != known.Access || len(since(cl["Alice"], m)) != 0 {
			t.Fatalf("SetGroup(1): only group and groupId, no packet (player.cpp:5113-5120): %d %v", alice.GroupID(), since(cl["Alice"], m))
		}
		alice.setGroupID(99)
		if alice.GroupID() != 99 || alice.group != def {
			t.Fatalf("setGroupId (99): groupId %d (99), standard group %v", alice.GroupID(), alice.group == def)
		}

		logBuf.Reset()
		if v := g.Vocation(4); v == nil || v.ID != 4 || logBuf.Len() != 0 {
			t.Fatalf("vocation 4: %v %q", v, logBuf.String())
		}
		if v := g.Vocation(77); v == nil || !strings.Contains(logBuf.String(), "[Warning - Vocations::getVocation] Vocation 77 not found.") {
			t.Fatalf("vocation 77: %v %q", v, logBuf.String())
		}

		if id, ok := g.ItemIDByName("GOLD coin"); !ok || id != 2148 {
			t.Fatalf("gold coin: %d %t", id, ok)
		}
		if _, ok := g.ItemIDByName("item that does not exist"); ok {
			t.Fatal("no item → false")
		}
		if _, ok := g.ItemIDByName(""); ok {
			t.Fatal("empty name → false (items.cpp: 1817)")
		}

		g.Monsters = monsters
		if mt, ok := g.MonsterType("RAT"); !ok || mt == nil || !strings.EqualFold(mt.Name, "rat") {
			t.Fatalf("MonsterType(rat): %v %t", mt, ok)
		}
		if _, ok := g.MonsterType("Nenhum Monstro"); ok {
			t.Fatal("unknown monster → false")
		}

		for _, n := range []string{"b", "A", "a", "Temple"} {
			g.AddWaypoint(n, pos(100, 100, 7))
		}
		g.AddWaypoint("Temple", pos(101, 102, 7))
		if p, ok := g.Waypoint("Temple"); !ok || p != pos(101, 102, 7) {
			t.Fatalf("Temple: %v %t", p, ok)
		}
		if _, ok := g.Waypoint("temple"); ok {
			t.Fatal("the waypoint name is exact")
		}
		var names []string
		for _, w := range g.Waypoints() {
			names = append(names, w.Name)
		}
		if !slices.Equal(names, []string{"A", "Temple", "a", "b"}) {
			t.Fatalf("Byte Order: %v", names)
		}
	})
}

func itoa(v uint32) string { return strconv.FormatUint(uint64(v), 10) }

func texts(c *recClient, mark int) []string { return only(since(c, mark), "text:", "cancel:", "fyi:") }

func msg(class enums.MessageClasses, text string) string {
	return fmt.Sprintf("text:%#x:%s", int32(class), text)
}

func TestNativeSoftwareDiagnostics(t *testing.T) {
	s, cl, _ := apiScenario(t, "", "Alice", "Bob")
	oldBuild := buildTime
	buildTime = func() time.Time { return time.Date(2026, 11, 3, 9, 5, 7, 0, time.Local) }
	t.Cleanup(func() { buildTime = oldBuild })
	previous := enums.SoftwareVersion
	t.Cleanup(func() { enums.SoftwareVersion = previous })
	s.must(func() {
		g := s.g
		alice := s.pl("Alice")
		for _, tc := range []struct {
			version, want string
		}{
			{"dev", "dev"},
			{"0.1.0", "0.1.0"},
			{"v0.1.0", "0.1.0"},
		} {
			enums.SoftwareVersion = tc.version
			m := len(cl["Alice"].events())
			if !g.TalkFunction("software", &alice.Creature, "/software", "") {
				t.Fatal("software consumes speech")
			}
			wantEvents(t, "/software with "+tc.version, only(since(cl["Alice"], m), "text:"), []string{
				"text:0x19:OTZ, version " + tc.want + "\n",
				"text:0x19:Compiled at: Nov  3 2026, 09:05:07.\n",
				"text:0x1b:Libraries:\n--------------------\nPlatform: " + runtime.GOOS + "/" + runtime.GOARCH + "\nCompiler: " + runtime.Version() +
					"\nBoost: 0\nASIO: 0\nXML: 1.0\nLua: Lua 5.1\n",
			})
		}

		g.Status.SetNpcsOnline(3)
		m := len(cl["Alice"].events())
		if !g.TalkFunction("diagnostics", &alice.Creature, "/diag", "") {
			t.Fatal("diagnostics consumes speech")
		}
		wantEvents(t, "/diag", only(since(cl["Alice"], m), "text:"), []string{
			"text:0x1b:Server diagonostic:\n",
			"text:0x1b:World:\n--------------------\nPlayer: 2 (2)\nNpc: 3 (3)\nMonster: 0 (0)\n\n",
			"text:0x1b:Protocols:\n--------------------\nProtocolGame: 2\nProtocolLogin: 0\nProtocolManager: 0\nProtocolStatus: 0\nProtocolOld: 0\n\n",
			"text:0x1b:Connections:\n--------------------\nActive connections: 2\nTotal message pool: 0\nAuto message pool: 0\nQueued message pool: 0\nFree message pool: 0\n",
		})
		if g.TalkFunction("software", nil, "", "") || g.TalkFunction("nenhuma", &alice.Creature, "", "") {
			t.Fatal("without creature or without native → false")
		}
	})
}

type execHooks struct {
	*recScripts
	calls []string
}

func (h *execHooks) OnTalkAction(p *Player, ch uint16, words string, ignore bool) bool {
	h.calls = append(h.calls, p.Name()+"|"+strconv.Itoa(int(ch))+"|"+words+"|"+strconv.FormatBool(ignore))
	return true
}

func TestNativeAttr(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(108, 105, 7), 4}, cfx{"Bob", pos(109, 105, 7), 4})
	s.must(func() {
		g := s.g
		alice, bob := s.pl("Alice"), s.pl("Bob")
		alice.direction = position.EAST
		hooks := &execHooks{recScripts: s.scripts}
		g.Scripts = hooks
		run := func(param string) (events []string) {
			m := len(cl["Alice"].events())
			if !g.TalkFunction("thingProporties", &alice.Creature, "/attr", param) {
				t.Fatalf("/attr %q consumes speech", param)
			}
			return since(cl["Alice"], m)
		}

		bob.stamina = 0
		ev := run("health -50 maxhealth 500 mana -30 maxmana 90 basespeed 321 droploot 2 lossskill no cannotmove yes skull red speaktype 5")
		if bob.health != 250 || bob.healthMax != 500 || bob.mana != 70 || bob.manaMax != 90 || bob.baseSpeed != 321 || bob.lootDrop != lootDropNone ||
			bob.skillLoss || !bob.cannotMove || bob.skull != enums.SKULL_RED || bob.speakType != 5 {
			t.Fatalf("Creature actions: %d / %d mana %d / %d vel %d loot %d loss %t without-moving %t skull %d speaks %d",
				bob.health, bob.healthMax, bob.mana, bob.manaMax, bob.baseSpeed, bob.lootDrop, bob.skillLoss, bob.cannotMove, bob.skull, bob.speakType)
		}
		if len(only(ev, "updtile@109,105,7")) != 1 || len(only(ev, "effect:14@109,105,7")) != 1 {
			t.Fatalf("sendUpdateTile e WRAPS_GREEN: %v", ev)
		}
		for v, want := range map[string]lootDropKind{"0": lootDropFull, "1": lootDropPrevent, "2": lootDropNone, "9": 0xFF} {
			run("droploot " + v)
			if bob.lootDrop != want {
				t.Fatalf("Droploot %s → %d, expected %d", v, bob.lootDrop, want)
			}
		}

		run("fyi olá stamina 100 balance 3000000000 marriage 7 idle 12 cap 777 group 99 vocation 2 sex 0 save")
		if len(only(cl["Bob"].events(), "fyi:olá")) != 1 {
			t.Fatal("fyi")
		}
		if bob.stamina != uint64(100*STAMINA_MULTIPLIER) || bob.Balance() != 3000000000 || bob.rec.Marriage != 7 || bob.idleTime != 12 ||
			bob.capacity != 777 || bob.GroupID() != 99 || bob.group.ID != 0 || bob.vocationID != 2 || bob.sex != 0 || bob.saving {
			t.Fatalf("Player actions: stamina %d balance %d marriage %d idle %d cap %g group %d vocation %d sex %d saving %t",
				bob.stamina, bob.Balance(), bob.rec.Marriage, bob.idleTime, bob.capacity, bob.GroupID(), bob.vocationID, bob.sex, bob.saving)
		}
		run("balance -5")
		if got := bob.Balance(); got != 0 {
			t.Fatalf("negative balance set balance to %d, want 0", got)
		}
		run("stamina 99999999")
		if bob.stamina != uint64(STAMINA_MAX) {
			t.Fatalf("stamina caps at STAMINA_MAX: %d", bob.stamina)
		}
		run("stamina 71583")
		minutes, mult := uint32(71583), uint32(STAMINA_MULTIPLIER)
		if want := uint64(minutes * mult); want != 12704 || bob.stamina != want {
			t.Fatalf("stamina in u 32: %d, expected 12704", bob.stamina)
		}
		run("rates 3 2.5")
		if bob.skillRates[3] != 2.5 {
			t.Fatalf("skill rate at index 3 is %g, want 2.5", bob.skillRates[3])
		}
		run("execute 7 hello yes")
		if want := []string{"Bob|7|hello|true"}; !slices.Equal(hooks.calls, want) {
			t.Fatalf("run: %v, expected %v", hooks.calls, want)
		}
		g.AddTown(2, "Porto", pos(130, 120, 7))
		run("town porto")
		if bob.town != 2 || bob.masterPos != pos(130, 120, 7) || bob.masterRadius != 1 {
			t.Fatalf("town: %d %v %d", bob.town, bob.masterPos, bob.masterRadius)
		}
		run("town inexistente")
		if bob.town != 2 {
			t.Fatal("unknown town doesn't change anything")
		}

		hp := bob.health
		ev = run("health 50 bogus xyz health 10")
		if bob.health != hp+50 { // Health is a delta. The invalid action prevents the second action.
			t.Fatalf("action after invalid does not run: %d → %d", hp, bob.health)
		}
		if len(only(ev, msg(enums.MSG_STATUS_CONSOLE_BLUE, "Following action was invalid: bogus (xyz)"))) != 1 {
			t.Fatalf("Invalid action message: %v", ev)
		}

		alice.direction = position.NORTH
		item := placeItem(t, g, pos(108, 104, 7), s.ids.plain)
		run(`set foo 5 set bar hello set zero 0 set txt "olá mundo cruel" aid 150`)
		if v, ok := item.attrs.Int("foo"); !ok || v != 5 {
			t.Fatalf("set foo 5: %d %t", v, ok)
		}
		if v, ok := item.attrs.String("bar"); !ok || v != "hello" {
			t.Fatalf("set bar hello: %q %t", v, ok)
		}
		if v, ok := item.attrs.Int("zero"); !ok || v != 0 {
			t.Fatal(`value "0" vira inteiro (talkaction.cpp:938)`)
		}
		if v, ok := item.attrs.String("txt"); !ok || v != "olá mundo cruel" {
			t.Fatalf("parseParams joins tokens in quotes: %q", v)
		}
		if item.ActionID() != 150 {
			t.Fatalf("aid: %d", item.ActionID())
		}
		ev = run("set a 1 bogus x set b 2")
		if v, ok := item.attrs.Int("a"); !ok || v != 1 || item.attrs.HasInt("b") ||
			len(only(ev, msg(enums.MSG_STATUS_CONSOLE_BLUE, "Following action was invalid: bogus (x)"))) != 1 {
			t.Fatalf("item: a=1, without b, and invalid action message: %v", ev)
		}
		run("action 0")
		if item.ActionID() != 0 {
			t.Fatal("aid ≤ 0 apaga o aid (resetActionId)")
		}
		run("erase foo remove bar")
		if item.attrs.HasInt("foo") || item.attrs.HasString("bar") {
			t.Fatal("erase/remove")
		}
		run("uid 2000")
		run("uniqueid 3000")
		if item.UniqueID() != 2000 {
			t.Fatalf("uid: %d", item.UniqueID())
		}
		alice.direction = position.SOUTH
		tp := placeItem(t, g, pos(108, 106, 7), s.ids.teleport)
		run("destination 1327 1309 8")
		if got, want := tp.Destination(), pos(1327, 1309, 8); got != want {
			t.Fatalf("teleport destination = %v, want %v", got, want)
		}
		alice.direction = position.WEST
		placeItem(t, g, pos(107, 105, 7), s.ids.plain)
		ev = run("pos 1 2 3")
		if len(only(ev, msg(enums.MSG_STATUS_CONSOLE_BLUE, "Following action was invalid: pos (1)"))) != 1 {
			t.Fatalf("setting a destination on a non-teleport item: %v", ev)
		}
	})
}

func TestNativeGhost(t *testing.T) {
	s, cl, st := apiScenario(t, "", "Alice", "Bob")
	s.must(func() {
		g := s.g
		alice := s.pl("Alice")
		grp := *alice.group
		grp.GhostAccess = 5
		alice.group = &grp
		ghost := func() (mine, others []string) {
			ma, mb := len(cl["Alice"].events()), len(cl["Bob"].events())
			if !g.TalkFunction("ghost", &alice.Creature, "/ghost", "") {
				t.Fatal("Ghost consumes speech")
			}
			return only(since(cl["Alice"], ma), "text:", "effect:"), only(since(cl["Bob"], mb), "effect:", "add:", "remove:")
		}
		cond := func() bool { return alice.getCondition(conditionGamemaster, enums.CONDITIONID_DEFAULT, 0) != nil }

		mine, others := ghost()
		wantEvents(t, "invisible: self", mine, []string{msg(enums.MSG_INFO_DESCR, "You are now invisible."), "effect:65@108,105,7"})
		wantEvents(t, "invisible: Bob", others, []string{"remove:Alice@108,105,7#1", "effect:2@108,105,7"})
		if !cond() || !alice.IsGhost() || st.online[alice.guid] {
			t.Fatalf("%t condition, ghost %t, online at %t bank (false)", cond(), alice.IsGhost(), st.online[alice.guid])
		}

		mine, others = ghost()
		wantEvents(t, "visible: self", mine, []string{msg(enums.MSG_INFO_DESCR, "You are visible again."), "effect:2@108,105,7"})
		// Spectators who could not see Alice get TELEPORT before the tile-add packet.
		wantEvents(t, "visible: Bob", others, []string{"effect:10@108,105,7", "add:Alice@108,105,7#1"})
		if cond() || alice.IsGhost() || !st.online[alice.guid] {
			t.Fatalf("%t condition, ghost %t, online at %t bank (true)", cond(), alice.IsGhost(), st.online[alice.guid])
		}

		grp.Flags |= 1 << uint(enums.PlayerFlag_CannotBeSeen)
		alice.group = &grp
		mine, _ = ghost()
		wantEvents(t, "flag", mine, []string{msg(enums.MSG_INFO_DESCR, "Command disabled for players with special, invisibility flag.")})
		if cond() {
			t.Fatal("refusal does not create the condition")
		}
	})
}

func TestNativeBanishmentInfo(t *testing.T) {
	s, cl, st := apiScenario(t, "", "Alice")
	st.fakeStore.add("Offline", persist.PlayerRecord{GUID: 77})
	st.acctByAcc["conta1"] = 123
	st.acctByName["Offline"] = 555
	st.adminNames[5] = "Admin God"
	added, expires := int64(1700000000), int64(1700086400)
	date := func(t int64) string { return time.Unix(t, 0).Format("02 Jan 2006, 15:04:05") }
	st.banData[77] = persist.BanRecord{Added: uint32(added), Expires: int32(expires), AdminID: 5, Reason: 5, Action: enums.ACTION_BANISHMENT, Comment: "spam!"}
	st.banData[123] = persist.BanRecord{Added: uint32(added), Expires: -1, AdminID: 0, Reason: 13, Action: enums.ACTION_DELETION, Comment: "hack"}
	s.must(func() {
		g := s.g
		alice := s.pl("Alice")
		run := func(param string) []string {
			m := len(cl["Alice"].events())
			if !g.TalkFunction("banishmentInfo", &alice.Creature, "/baninfo", param) {
				t.Fatalf("/baninfo %q consumes speech", param)
			}
			return only(since(cl["Alice"], m), "cancel:", "fyi:", "text:")
		}
		wantEvents(t, "vazio", run(""), []string{"cancel:Invalid account name or id."})
		wantEvents(t, "personagem inexistente", run("p, nobody"), []string{"cancel:Invalid character name or id."})
		wantEvents(t, "no ban", run("999"), []string{"cancel:That player or account is not banished or deleted."})

		st.guidCalls, st.banQueries = nil, nil
		want := "fyi:Character has been banished at:\n" + date(added) + " by: Admin God,\nfor the following reason:\nSpamming.\nThe action taken was:\nBanishment.\n" +
			"The comment given was:\nspam!.\nBanishment will be lifted at:\n" + date(expires) + "."
		wantEvents(t, "personagem banido", run("player, Offline"), []string{want})
		if !slices.Equal(st.guidCalls, []string{"Offline/true"}) || len(st.banQueries) != 1 ||
			st.banQueries[0].Type != persist.BanPlayer || st.banQueries[0].Param != uint32(persist.PlayerBanBanishment) || st.banQueries[0].Value != 77 {
			t.Fatalf("consulta: %v %+v", st.guidCalls, st.banQueries)
		}
		st.banQueries = nil
		wantDel := "fyi:Account has been deleted at:\n" + date(added) + " by: Automatic deletion,\nfor the following reason:\nHacking.\nThe action taken was:\nDeletion.\n" +
			"The comment given was:\nhack.\nAccount won't be undeleted.."
		wantEvents(t, "conta por nome", run("conta1"), []string{wantDel})
		wantEvents(t, "account by number", run("123"), []string{wantDel})
		if len(st.banQueries) != 2 || st.banQueries[0].Type != persist.BanAccount || st.banQueries[0].Value != 123 || st.banQueries[0].Param != 0 {
			t.Fatalf("account lookups: %+v", st.banQueries)
		}
		wantEvents(t, "conta pelo personagem", run("Offline"), []string{"cancel:That player or account is not banished or deleted."})
		if st.banQueries[len(st.banQueries)-1].Value != 555 {
			t.Fatalf("The 2 feature is getAccountIdByName: %+v", st.banQueries)
		}
	})
}

func TestStateOnLook(t *testing.T) {
	e := stateScenario(t, "", time.Date(2026, 11, 23, 6, 0, 0, 0, time.UTC))
	s := e.s
	s.must(func() {
		g := s.g
		alice := g.PlayerByName("Alice")
		mark := len(e.cl["Alice"].events())
		g.PlayerLookAt(alice.id, pos(112, 105, 7), 0, 1)
		if fmt.Sprint(e.h.calls) != "[look:Alice:112,105,7#1:d2]" || len(only(since(e.cl["Alice"], mark), "text:0x19:You see Bob")) != 1 {
			t.Errorf("look at Bob (2 distance): %v %v", e.h.calls, since(e.cl["Alice"], mark))
		}
		e.h.calls = nil
		mark = len(e.cl["Alice"].events())
		e.h.look = func(*Player, Thing, position.Position, int16, int32) bool { return false }
		g.PlayerLookAt(alice.id, pos(112, 105, 7), 0, 1)
		if len(e.h.calls) != 1 || len(only(since(e.cl["Alice"], mark), "text:0x19")) != 0 {
			t.Errorf("look denied cancels description: %v %v", e.h.calls, since(e.cl["Alice"], mark))
		}
		e.h.look = nil
		e.h.calls = nil
		g.PlayerLookAt(alice.id, pos(110, 105, 7), 0, 1) // A self-look uses distance -1.
		if fmt.Sprint(e.h.calls) != "[look:Alice:110,105,7#1:d-1]" {
			t.Errorf("look at itself: %v", e.h.calls)
		}
	})
}

func TestClientFakeRecordsPlayerSends(t *testing.T) {
	g, _ := newTestGame(t)
	p := barePlayer(g, "Ana", 0x10000001, 0, 0)
	p.SendTextMessage(enums.MSG_STATUS_DEFAULT, "oi")
	p.SendCancel("x")
	p.SendOutfitWindow()
	if p.RequestedOutfit() {
		t.Error("no session there's no window, so requestedOutfit gets fake")
	}
	fc := &fakeClient{}
	p.client = fc
	p.SendTextMessage(enums.MSG_STATUS_DEFAULT, "oi")
	p.SendCancel("não")
	p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
	p.SendCancelMessage(enums.RET_DONTSHOWMESSAGE)
	p.SendOutfitWindow()
	if !p.RequestedOutfit() {
		t.Error("SendOutfitWindow with session must mark requestedOutfit")
	}
	want := []string{"SendTextMessage", "SendCancel:não", "SendCancel:Sorry, not possible.", "SendOutfitWindow"}
	if len(fc.calls) != len(want) {
		t.Fatalf("calls = %v", fc.calls)
	}
	for i := range want {
		if fc.calls[i] != want[i] {
			t.Errorf("Call %d=%q, expected %q", i, fc.calls[i], want[i])
		}
	}
	if !p.HasClient() || p.IP() != 0 {
		t.Error("HasClient/IP")
	}
}
