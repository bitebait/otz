// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

// Session release uses the player pointer even after removal from the ID registry.
func TestReleaseClientByPointer(t *testing.T) {
	g, _ := newTestGame(t)
	a, b := &fakeClient{}, &fakeClient{}

	t.Run("player removed from registries", func(t *testing.T) {
		p := g.newPlayer("Alice", a)
		p.removed = true
		delete(g.creatures, p.id)
		if g.protocolPlayer(p.id) != nil {
			t.Fatal("player is still registered")
		}
		g.ClientDetached(p.id, a)
		if !p.HasClient() {
			t.Fatal("the test does not reproduce the retention: ClientDetached has already released the bond")
		}
		p.ReleaseClient(a)
		if p.HasClient() {
			t.Error("the retired player still points to the session")
		}
		p.ReleaseClient(a)
	})

	t.Run("replacement session is untouched", func(t *testing.T) {
		p := g.newPlayer("Bob", b) // Session a closes after session b takes over.
		p.ReleaseClient(a)
		if p.client != GameClient(b) {
			t.Error("the old session released the new session of the same player")
		}
		p.ReleaseClient(b)
		if p.HasClient() {
			t.Error("the current session did not release the link")
		}
	})

	t.Run("player still in the world uses ClientDetached", func(t *testing.T) {
		p := g.newPlayer("Carol", a)
		g.creatures[p.id] = &p.Creature
		g.ClientDetached(p.id, a)
		if p.HasClient() {
			t.Error("ClientDetached stopped releasing the registered player")
		}
	})

	t.Run("nil inputs", func(t *testing.T) {
		var p *Player
		p.ReleaseClient(a)
		g.newPlayer("Dave", a).ReleaseClient(nil)
	})
}

func TestStateClosedKicksOnlyWithoutCanAlwaysLogin(t *testing.T) {
	e := stateScenario(t, "", time.Date(2026, 11, 23, 6, 0, 0, 0, time.UTC))
	s := e.s
	s.must(func() {
		g := s.g
		withFlag(g.PlayerByName("Bob"), enums.PlayerFlag_CanAlwaysLogin)
		e.store.saves = nil
		g.setGameState(GAMESTATE_CLOSED)
		e.wantOrder(t, "CLOSED", "state:5", "closed:kick", "save:players", "save:map")
		if g.PlayerByName("Alice") != nil || g.PlayerByName("Bob") == nil {
			t.Error("Only those who don't have CanAlwaysLogin come out")
		}
		if fmt.Sprint(e.store.saves) != "[1:true:false 2:false:false]" {
			t.Errorf("saves: %v", e.store.saves)
		}
	})
}

type dispatchEvent = dispatch.EventID

type raidVMCounter struct {
	*stateHooks
	resets int
}

func (c *raidVMCounter) ResetRaidVM() { c.resets++ }

type logoutBattleGroups struct{ *datapack.Groups }

func (groups logoutBattleGroups) HasFlag(id int32, flag enums.PlayerFlags) bool {
	group := groups.Get(uint32(id))
	return group != nil && group.HasFlag(uint64(flag))
}

func (groups logoutBattleGroups) HasCustomFlag(id int32, flag enums.PlayerCustomFlags) bool {
	group := groups.Get(uint32(id))
	return group != nil && group.HasCustomFlag(uint64(flag))
}

type logoutBattleStore struct {
	testStore
	accounts persist.AccountAuth
}

func (store logoutBattleStore) Transfer(ctx context.Context, batch persist.TransferBatch) persist.WorldSaveResult {
	return store.testStore.(worldTransferWriter).Transfer(ctx, batch)
}

func (store logoutBattleStore) HasCustomFlag(id uint32, flag enums.PlayerCustomFlags) bool {
	return store.accounts.HasCustomFlag(id, flag)
}

func TestLoginLoadsPlayerAndShowsIt(t *testing.T) {
	s := newScenario(t, "")
	rec := s.record(1, position.New(110, 105, 7))
	rec.Storage = []persist.StorageEntry{{Key: persist.NumericStorageKey(5000), Value: "7"}, {Key: persist.NumericStorageKey(30001), Value: "1"}}
	rec.VIP = []uint32{9, 3}
	rec.Description = " the brave"
	left := mustItem(t, s.g, s.ids.plain, 0)
	left.attrs.SetString("description", "uma espada")
	bp := mustItem(t, s.g, s.ids.container, 0)
	bp.AddItem(mustItem(t, s.g, s.ids.stack, 5))
	rec.Inventory = []persist.ItemRecord{itemToRecord(int32(SLOT_LEFT), left), itemToRecord(int32(SLOT_BACKPACK), bp)}
	s.store.add("Alice", rec)

	c := s.login("Alice", 10)
	if c.accepted == 0 || c.accepted&0xF0000000 != 0x10000000 {
		t.Fatalf("Accept with id %#x", c.accepted)
	}
	ev := c.events()
	mustEq(t, "initial add event", ev[0], "add(own):Alice@110,105,7#1")
	mustEq(t, "admission", ev[len(ev)-1], "accept:false")

	var p *Player
	s.do(func() { p = s.g.PlayerByName("ALICE") })
	if p == nil || p.GUID() != 1 || p.AccountName() != "acc1" || p.Group() == nil {
		t.Fatalf("player: %+v", p)
	}
	mustEq(t, "name", p.nameDesc, "Alice the brave")
	mustEq(t, "level/exp%", fmt.Sprint(p.Level(), " ", p.LevelPercent()), "20 "+fmt.Sprint(percentLevel(100, expForLevel(21)-expForLevel(20))))
	mustEq(t, "vocation", p.vocation.Description, "a knight")
	mustEq(t, "base speed", p.BaseSpeed(), uint32(p.vocation.BaseSpeed+2*19))
	mustEq(t, "sword skill", fmt.Sprint(p.Skill(enums.SKILL_SWORD, SKILL_LEVEL), "/", p.Skill(enums.SKILL_SWORD, SKILL_PERCENT)),
		"60/"+fmt.Sprint(percentLevel(1000, uint64(p.vocation.ReqSkillTries(int32(enums.SKILL_SWORD), 61)))))
	mustEq(t, "default skill", p.Skill(enums.SKILL_FIST, SKILL_LEVEL), 10)
	if v, _ := p.Storage(5000); v != "7" {
		t.Errorf("storage 5000 = %q", v)
	}
	mustEq(t, "sorted VIP list", p.VIPList(), []uint32{3, 9})
	if it := p.InventoryItem(SLOT_LEFT); it == nil || it.ID != s.ids.plain || it.specialDescription() != "uma espada" {
		t.Errorf("left slot = %+v", it)
	}
	if bp := p.InventoryItem(SLOT_BACKPACK); bp == nil || len(bp.Contents()) != 1 || bp.Contents()[0].ItemCount() != 5 {
		t.Errorf("backpack=%+v", bp)
	}
	if !s.store.online[1] {
		t.Error("UpdateOnlineStatus (login) did not run")
	}
	if s.g.Status.PlayersOnline() != 1 || !s.g.Status.IsOnline("alice") || len(s.g.Status.Players()) != 1 || s.g.Status.PlayersRecord() != 1 {
		t.Errorf("status: online=%d record=%d", s.g.Status.PlayersOnline(), s.g.Status.PlayersRecord())
	}
	mustEq(t, "OnLogin", s.scripts.logins, []string{"Alice"})
	mustEq(t, "OnRecord", s.scripts.records, []string{"0>1:Alice"})
	if !p.HasClient() || p.IP() != 0x0100007F || p.OperatingSystem() != enums.CLIENTOS_WINDOWS {
		t.Error("player session")
	}
	if p.lastLogin != rec.LastLogin+1 && p.lastLogin < s.now/1000 {
		t.Errorf("lastLogin = %d", p.lastLogin)
	}
}

func TestLoginRefusals(t *testing.T) {
	s := newScenario(t, "")
	ok := s.record(1, position.New(110, 105, 7))
	s.store.add("Alice", ok)
	s.store.add("Banned", s.record(2, position.New(110, 105, 7)))
	s.store.bans[2] = persist.BanRecord{Type: persist.BanPlayer, Action: enums.ACTION_BANISHMENT, Value: 2, Added: 1_700_000_000, Expires: 1_800_000_000, Reason: 5, Comment: "stop it"}
	s.store.add("Deleted", s.record(3, position.New(110, 105, 7)))
	s.store.bans[3] = persist.BanRecord{Type: persist.BanPlayer, Action: enums.ACTION_DELETION, Value: 3, Added: 1_700_000_000, Expires: -1, Reason: 4, AdminID: 1}
	s.store.names[1] = "Alice"
	s.store.add("Locked", s.record(4, position.New(110, 105, 7)))
	s.store.locked[4] = true

	check := func(name string, acct uint32, want string) {
		t.Helper()
		c := s.login(name, acct)
		last := c.events()[len(c.events())-1]
		if !strings.HasPrefix(last, "disconnectClient:0x14:") || !strings.Contains(last, want) {
			t.Errorf("%s: %q (expected to contain %q)", name, last, want)
		}
		if s.player(name) != nil {
			t.Errorf("%s stayed in the world", name)
		}
	}
	check("Nobody", 10, "Your character could not be loaded.")
	check("Banned", 20, "Your character has been banished at:")
	check("Banned", 20, "by: Automatic banishment,\nfor the following reason:\nSpamming.\nThe action taken was:\nBanishment.\nThe comment given was:\nstop it.\nYour banishment will be lifted at:\n")
	check("Deleted", 30, "by: Alice,\nfor the following reason:\nOffensive Statement.\nThe action taken was:\nDeletion.\nThe comment given was:\n.\nYour character won't be undeleted..")
	check("Locked", 40, "Your character has been namelocked.")

	s.g.Status.SetState(GAMESTATE_CLOSED)
	check("Alice", 10, "Gameworld is currently closed, please come back later.")
	s.g.Status.SetState(GAMESTATE_CLOSING)
	check("Alice", 10, "Gameworld is just going down, please come back later.")
	s.g.Status.SetState(GAMESTATE_NORMAL)

	c := &recClient{}
	s.do(func() { s.g.Login(LoginRequest{Name: "Alice", AccountID: 10, GameMaster: true}, c) })
	if !c.has("You are not a gamemaster! Turn off the gamemaster mode in your IP changer.") {
		t.Errorf("gamemaster: %v", c.events())
	}

	s2 := newScenario(t, "onePlayerOnAccount = true\n")
	s2.store.add("One", s2.record(1, position.New(110, 105, 7)))
	rec2 := s2.record(2, position.New(111, 105, 7))
	rec2.AccountID = 10
	s2.store.add("Two", rec2)
	r1 := s2.record(1, position.New(110, 105, 7))
	r1.AccountID = 10
	s2.store.add("One", r1)
	s2.login("One", 10)
	c2 := s2.login("Two", 10)
	if !c2.has("You may only login with one character\nof your account at the same time.") {
		t.Errorf("onePlayerOnAccount: %v", c2.events())
	}
}

func TestLoginKickedByScript(t *testing.T) {
	s := newScenario(t, "")
	s.scripts.loginOK = false
	s.store.add("Alice", s.record(1, position.New(110, 105, 7)))
	c := s.login("Alice", 10)
	waitGone := func() bool { return s.player("Alice") == nil }
	s.waitFor("Alice logs out", 2*time.Second, waitGone)
	if !c.has("disconnect") || c.accepted != 0 || s.store.online[1] {
		t.Errorf("events: %v online=%v", c.events(), s.store.online[1])
	}
	mustEq(t, "OnLogout", s.scripts.logouts, []string{"Alice:true"})
	if s.store.saves != 1 {
		t.Errorf("saves = %d", s.store.saves)
	}
}

func TestVetoedLoginCannotBeResumedAfterSaveFailure(t *testing.T) {
	s := newScenario(t, "")
	s.scripts.loginOK = false
	s.scripts.logoutOK = func(bool) bool { return false }
	s.store.failSaves = 6
	s.store.add("Alice", s.record(1, position.New(110, 105, 7)))
	for i := range 2 {
		c := s.login("Alice", 10)
		if c.accepted != 0 || !c.has("disconnect") || s.player("Alice") != nil || s.g.Status.IsOnline("Alice") {
			t.Fatalf("Try %d withheld admission or character: %v", i+1, c.events())
		}
	}
	mustEq(t, "veto checked again on relogin", s.scripts.logins, []string{"Alice", "Alice"})
	mustEq(t, "write failures", s.store.failSaves, 0)
	mustEq(t, "confirmed writes", s.store.saves, 0)
}

func TestReplaceKickOnLoginAndDetach(t *testing.T) {
	s := newScenario(t, "")
	s.store.add("Alice", s.record(1, position.New(110, 105, 7)))
	s.store.add("Bob", s.record(2, position.New(112, 105, 7)))
	c1 := s.login("Alice", 10)
	cb := s.login("Bob", 20)
	var id uint32
	s.do(func() { id = s.g.PlayerByName("Alice").ID() })

	c2 := s.login("Alice", 10)
	if !c1.has("disconnect") || len(c2.events()) != 0 {
		t.Fatalf("exchange: former %v new %v", c1.events(), c2.events())
	}
	s.do(func() { s.g.ClientDetached(id, c1) })
	if online, withClient := s.presence("Alice"); !online || withClient {
		t.Fatal("the player should stay in the world without session")
	}
	s.waitFor("the new session connects", 3*time.Second, func() bool { return c2.has("add(own):Alice") })
	mustEq(t, "new session", c2.events()[0], "accept:false")
	if cb.has("remove:Alice") {
		t.Error("Bob saw Alice disappear in the session exchange")
	}

	s.do(func() { s.g.ClientDetached(id, c1) })
	if _, withClient := s.presence("Alice"); !withClient {
		t.Error("Ancient session ClientDetached released the current")
	}

	s2 := newScenario(t, "replaceKickOnLogin = false\n")
	s2.store.add("Alice", s2.record(1, position.New(110, 105, 7)))
	s2.login("Alice", 10)
	c3 := s2.login("Alice", 10)
	if !c3.has("disconnectClient:0x14:You are already logged in.") {
		t.Errorf("No exchange: %v", c3.events())
	}

	s3 := newScenario(t, "")
	s3.store.add("Alice", s3.record(1, position.New(110, 105, 7)))
	c4 := s3.login("Alice", 10)
	var id3 uint32
	s3.do(func() { id3 = s3.g.PlayerByName("Alice").ID() })
	s3.do(func() { s3.g.ClientDetached(id3, c4) })
	c5 := s3.login("Alice", 10)
	if !c5.has("add(own):Alice@110,105,7#1") || c4.count("disconnect") != 0 {
		t.Errorf("reassumir: %v", c5.events())
	}
}

func TestPingPongAndIdleKick(t *testing.T) {
	s := newScenario(t, "")
	s.store.add("Alice", s.record(1, position.New(110, 105, 7)))
	ca := s.login("Alice", 10)
	var p *Player
	s.do(func() { p = s.g.PlayerByName("Alice") })

	s.do(func() { p.onThink(500) })
	mustEq(t, "no ping before 5 s", ca.count("ping"), 0)
	s.advance(5000)
	s.do(func() { p.onThink(500) })
	mustEq(t, "ping at 5 s", ca.count("ping"), 1)
	s.advance(30_000)
	s.do(func() { s.g.PlayerReceivePing(p.ID()) })
	s.advance(59_000)
	s.do(func() { p.onThink(500) })
	if s.player("Alice") == nil {
		t.Fatal("left before the 60s without pong")
	}
	s.advance(2000)
	s.do(func() { p.onThink(500) })
	if s.player("Alice") != nil || !ca.has("disconnect") || s.store.saves != 1 {
		t.Errorf("did not kick: %v saves=%d", ca.events(), s.store.saves)
	}
}

func TestSaveRetriesAndPreSave(t *testing.T) {
	s := newScenario(t, "")
	rec := s.record(1, position.New(110, 105, 7))
	s.store.add("Alice", rec)
	s.login("Alice", 10)
	s.store.failSaves = 2
	var id uint32
	s.do(func() { id = s.g.PlayerByName("Alice").ID() })
	s.do(func() { s.g.PlayerLogout(id) })
	mustEq(t, "saves", s.store.saves, 1)
	mustEq(t, "failSaves", s.store.failSaves, 0)

	s.login("Alice", 10)
	var p *Player
	s.do(func() { p = s.g.PlayerByName("Alice"); p.health = 0; p.mana = 0 })
	s.do(func() { s.g.PlayerLogout(p.ID()) })
	got := s.store.get(1)
	mustEq(t, "restored health", got.Health, rec.HealthMax)
	mustEq(t, "restored mana", got.Mana, rec.ManaMax)

	s.login("Alice", 10)
	s.store.failSaves = 3
	s.do(func() { p = s.g.PlayerByName("Alice") })
	s.do(func() { s.g.PlayerLogout(p.ID()) })
	mustEq(t, "saves after 3 failures", s.store.saves, 2)
	if online, attached := s.presence("Alice"); !online || !attached {
		t.Fatal("saving failed to discard character or session")
	}

	// Failed saves must preserve the character even after its session detaches.
	s.do(func() {
		s.g.ClientDetached(p.ID(), p.client)
		s.store.failSaves = 3
		if s.g.RemoveCreature(&p.Creature) {
			t.Error("removal without session advanced with failed save")
		}
	})
	if online, attached := s.presence("Alice"); !online || attached {
		t.Fatal("removal failure did not preserve the character without session")
	}
	s.do(func() { s.g.KickPlayer(p.ID(), true) })
	if online, _ := s.presence("Alice"); online {
		t.Fatal("new attempt without session should remove the character")
	}
	mustEq(t, "saves after a new attempt without a session", s.store.saves, 3)
}

func TestRoundTripKeepsWhatTheWorldDoesNotInterpret(t *testing.T) {
	s := newScenario(t, "")
	rec := s.record(1, position.New(110, 105, 7))
	rec.Marriage, rec.Balance = 7, 999
	rec.GuildID, rec.GuildName, rec.RankName, rec.GuildNick = 5, "Guild", "Leader", "nick"
	rec.Spells = []string{"exura", "exori"}
	rec.Storage = []persist.StorageEntry{{Key: persist.NumericStorageKey(1), Value: "a"}, {Key: persist.NumericStorageKey(2), Value: "b"}}
	s.store.add("Alice", rec)
	s.login("Alice", 10)
	var id uint32
	s.do(func() { id = s.g.PlayerByName("Alice").ID() })
	s.do(func() { s.g.PlayerLogout(id) })
	got := s.store.get(1)
	mustEq(t, "conditions", len(got.Conditions), 0)
	mustEq(t, "marriage/balance", fmt.Sprintf("%d/%d", got.Marriage, got.Balance), "7/999")
	mustEq(t, "guild", fmt.Sprintf("%d %s %s %s", got.GuildID, got.GuildName, got.RankName, got.GuildNick), "5 Guild Leader nick")
	mustEq(t, "spells", got.Spells, rec.Spells)
	mustEq(t, "storage", got.Storage, rec.Storage)
	mustEq(t, "skill", got.Skills[enums.SKILL_SWORD], rec.Skills[enums.SKILL_SWORD])
	mustEq(t, "base vocation", got.Vocation, int32(4))
	mustEq(t, "outfit", fmt.Sprintf("%d %d %d %d %d", got.LookType, got.LookHead, got.LookBody, got.LookLegs, got.LookFeet), "128 78 68 58 76")
	if !got.Saving || got.Premium != true || got.Account != "acc1" {
		t.Errorf("save flags: %+v", got)
	}
}
