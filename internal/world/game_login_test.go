// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

func TestCombatDetachReconnectAndLogoutConserveState(t *testing.T) {
	s, clients := combatScenario(t, "pzLocked = 2000\n",
		cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(109, 105, 7), 4})
	g, original := s.g, clients["Alice"]
	var alice *Player
	var coin *Item
	var light *activeCondition
	var logoutTile *Tile
	var scheduler *vsched
	at := pos(110, 105, 7)
	s.must(func() {
		alice, scheduler = s.pl("Alice"), combatTestScheduler(g)
		monster := placeMonsterForCombatTest(g, "Hunter", pos(111, 105, 7))
		if monster == nil {
			t.Error("could not place the combat target")
			return
		}
		bob := s.pl("Bob")
		g.PlayerFollow(bob.id, alice.id)
		coin = equip(t, g, alice, SLOT_AMMO, 2148, 17)
		alice.SetStorage(9101, "combat")
		alice.lastAttack = uint64(g.now())
		g.PlayerSetFightModes(alice.id, FIGHTMODE_ATTACK, CHASEMODE_FOLLOW, SECUREMODE_OFF)
		g.PlayerSetAttackedCreature(alice.id, monster.id)
		alice.addCondition(ConditionSpec{Type: conditionLight, ID: enums.CONDITIONID_DEFAULT, Ticks: 30_000, LightLevel: 5})
		light = alice.getCondition(conditionLight, enums.CONDITIONID_DEFAULT, 0)
		alice.addCondition(ConditionSpec{Type: conditionHaste, ID: enums.CONDITIONID_COMBAT, Ticks: 30_000, SpeedDelta: 30})
		if !g.combatChangeHealth(enums.COMBAT_PHYSICALDAMAGE, monster, &alice.Creature, -20, 0, 0, false) ||
			alice.health != 280 || !alice.HasCondition(conditionInFight, 0) || alice.attacked != monster || alice.followed != monster ||
			bob.followed != &alice.Creature || light == nil {
			t.Error("fixture did not enter combat with follow and active conditions")
			return
		}
		start := len(original.events())
		g.PlayerLogout(alice.id)
		wantEvents(t, "combat logout refusal", only(since(original, start), "cancel:"),
			[]string{"cancel:You may not logout during or immediately after a fight!"})
		g.ClientDetached(alice.id, original)
		alice.ReleaseClient(original)
		if g.PlayerByID(alice.id) != alice || alice.HasClient() || !s.store.online[alice.guid] || s.store.saves != 0 {
			t.Error("detaching during combat replaced, saved or removed the active player")
		}
	})
	if t.Failed() {
		return
	}

	reconnected := s.login("Alice", 10)
	s.must(func() {
		bob := s.pl("Bob")
		g.ClientDetached(alice.id, original)
		alice.ReleaseClient(original)
		if reconnected.accepted != alice.id || g.PlayerByID(alice.id) != alice ||
			!g.IsCurrentPlayerClient(alice.id, reconnected) || g.IsCurrentPlayerClient(alice.id, original) ||
			alice.health != 280 || alice.Position() != at || alice.inventory[SLOT_AMMO] != coin ||
			coin.parentPlayer() != alice || coin.ItemCount() != 17 || !alice.HasCondition(conditionInFight, 0) ||
			alice.getCondition(conditionLight, enums.CONDITIONID_DEFAULT, 0) != light ||
			alice.attacked == nil || alice.followed != alice.attacked || bob.followed != &alice.Creature || s.store.saves != 0 {
			t.Error("reconnecting changed the live creature, combat state, client or inventory")
		}
		scheduler.now += 2_001
		alice.tickConditions(2_001)
		if alice.HasCondition(conditionInFight, 0) || !alice.HasCondition(conditionHaste, 0) {
			t.Error("expiry did not remove only the battle lock")
			return
		}
		logoutTile = alice.tile
		g.PlayerLogout(alice.id)
		if g.PlayerByID(alice.id) != nil || s.store.online[alice.guid] || s.store.saves != 1 || bob.followed != nil {
			t.Error("logout did not save once, remove Alice and clear the observer's follow target")
		}
		saved, ok := s.store.LoadPlayer("Alice", false)
		if !ok || saved.LoginPos != at {
			t.Errorf("logout saved position %v, want %v", saved.LoginPos, at)
		}
		g.ClientDetached(alice.id, reconnected)
		alice.ReleaseClient(reconnected)
		if coin.HasParent() || alice.HasClient() {
			t.Error("the released session retained the old inventory or client")
		}
	})
	reloaded := s.login("Alice", 10)
	s.must(func() {
		p := s.pl("Alice")
		if p == nil || p == alice || reloaded.accepted != p.id || !g.IsCurrentPlayerClient(p.id, reloaded) {
			t.Error("logout followed by login did not load a fresh active player")
			return
		}
		item := p.inventory[SLOT_AMMO]
		value, _ := p.Storage(9101)
		restored := p.getCondition(conditionLight, enums.CONDITIONID_DEFAULT, 0)
		if p.Position() != at || p.health != 280 || p.mana != 100 || p.level != 20 ||
			p.experience != expForLevel(20)+100 || value != "combat" {
			t.Errorf("restored player state: position=%v, health=%d, mana=%d, level=%d, experience=%d, storage=%q",
				p.Position(), p.health, p.mana, p.level, p.experience, value)
		}
		if item == nil || item == coin || item.ID != 2148 || item.ItemCount() != 17 || item.parentPlayer() != p {
			t.Error("reloaded inventory lost its stack or kept the old item or owner")
		}
		if restored == nil || restored == light {
			t.Error("persistent condition was lost or aliased")
		} else if restored.Ticks != 27_999 || p.internalLight.Level != 5 {
			t.Errorf("persistent light has %d ticks and level %d, want 27999 and 5", restored.Ticks, p.internalLight.Level)
		}
		if p.attacked != nil || p.followed != nil || p.HasCondition(conditionInFight, 0) || p.HasCondition(conditionHaste, 0) ||
			!s.store.online[p.guid] || s.store.saves != 1 {
			t.Error("reloaded player kept transient combat or incorrect online state")
		}
		g.checkCreatures()
		scheduler.advance(1_000)
		assertCreatureReleased(t, g, &alice.Creature, logoutTile)
	})
	mustEq(t, "recovered panics", s.q.TickMetrics().RecoveredPanics, uint64(0))
}

func TestRejectLoginRollbackKeepsOrphanLinks(t *testing.T) {
	orphanLinkScenario(t, func(g *Game, p *Player) { g.rejectLogin(p) })
}

func TestLoginKickDuringAppearance(t *testing.T) {
	for _, tc := range []struct {
		name        string
		kickOnEquip bool
	}{
		{name: "equip", kickOnEquip: true},
		{name: "record"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newScenario(t, "")
			rec := s.record(1, pos(110, 105, 7))
			rec.Inventory = []persist.ItemRecord{
				{Slot: int32(SLOT_LEFT), ID: s.ids.plain, Count: 1},
				{Slot: int32(SLOT_RIGHT), ID: s.ids.plain, Count: 1},
			}
			s.store.add("Alice", rec)

			var id uint32
			kick := func(p *Player) {
				id = p.ID()
				p.Kick(true, true)
			}
			equips := 0
			s.scripts.onEquip = func(p *Player, _ *Item, _ Slot, check bool) bool {
				if !check {
					equips++
					if tc.kickOnEquip && equips == 1 {
						kick(p)
					}
				}
				return true
			}
			if !tc.kickOnEquip {
				s.do(func() { s.g.Scripts = loginRecordScripts{s.scripts, kick} })
			}

			client := s.login("Alice", rec.AccountID)
			if id == 0 || client.accepted != 0 || !client.has("disconnect") {
				t.Errorf("callback player ID=%d, accepted=%d, disconnected=%t", id, client.accepted, client.has("disconnect"))
			}
			s.do(func() {
				if s.g.PlayerByID(id) != nil {
					t.Error("kicked player is still registered")
				}
			})
			if online, written := s.store.online[rec.GUID]; !written || online {
				t.Errorf("persisted online=%t, written=%t, want explicit offline", online, written)
			}
			mustEq(t, "logout callbacks", s.scripts.logouts, []string{"Alice:true"})
			mustEq(t, "player saves", s.store.saves, 1)
			mustEq(t, "login callbacks", len(s.scripts.logins), 0)
			if tc.kickOnEquip {
				mustEq(t, "equip callbacks", equips, 1)
				mustEq(t, "record callbacks", len(s.scripts.records), 0)
			}
		})
	}
}

func TestFailedLoginRollsBackUIDs(t *testing.T) {
	s := newScenario(t, "")
	const inventoryUID, depotUID, existingUID = 5000, 0x1234, 5002
	entry := position.New(500, 500, 7)
	rec := s.record(1, entry)
	rec.TownID = 2
	hooks := &loginUIDHooks{recScripts: s.scripts, items: make(map[int32]*Item)}
	s.must(func() {
		g := s.g
		g.Scripts = hooks
		g.AddTown(rec.TownID, "Test", position.New(510, 510, 7))
		bag := mustItem(t, g, s.ids.container, 0)
		bag.attrs.SetInt("uid", inventoryUID)
		duplicate := mustItem(t, g, s.ids.plain, 0)
		duplicate.attrs.SetInt("uid", existingUID)
		rec.Inventory = []persist.ItemRecord{itemToRecord(int32(SLOT_BACKPACK), bag), itemToRecord(int32(SLOT_LEFT), duplicate)}
		rec.Depots = []persist.ItemRecord{{ID: s.ids.depot, Slot: 1, Items: []persist.ItemRecord{{
			ID: s.ids.plain, Attrs: []byte{byte(ATTR_UNIQUE_ID), 0x34, 0x12, byte(ATTR_END)},
		}}}}
		existing := mustItem(t, g, s.ids.plain, 0)
		existing.SetUniqueID(existingUID)
		s.store.add("Alice", rec)

		request := LoginRequest{Name: "Alice", AccountID: rec.AccountID}
		refused := &recClient{}
		g.Login(request, refused)
		mustEq(t, "refusal", refused.events(), []string{"disconnectClient:0x14:Temple position is wrong. Contact with the administration."})
		if g.PlayerByName("Alice") != nil || len(g.creatures) != 0 || len(g.usedAutoIDs) != 0 || s.store.online[rec.GUID] {
			t.Error("login refused left player, creature ID or status online")
		}
		if len(hooks.items) != 1 || hooks.items[existingUID] != existing {
			t.Error("login refused changed UID index")
		}

		s.tile(entry.X, entry.Y, uint16(entry.Z), s.ids.ground)
		moveSawUIDs := false
		s.scripts.onMove = func(_ *Creature, c *Creature, _, _ *Tile, stepping bool) uint32 {
			if stepping && c.player != nil {
				moveSawUIDs = hooks.items[inventoryUID] == c.player.InventoryItem(SLOT_BACKPACK) &&
					hooks.items[depotUID] == c.player.depots[1].locker.Contents()[0]
			}
			return 1
		}
		accepted := &recClient{name: "Alice"}
		g.Login(request, accepted)
		p := g.PlayerByName("Alice")
		if p == nil || accepted.accepted != p.id || !moveSawUIDs || hooks.items[existingUID] != existing {
			t.Error("new login should publish the UIDs of the items loaded before step-in, preserving the third-party UID")
		}
	})
}

func TestReconnectSkipsClosedClient(t *testing.T) {
	s, clients := combatScenario(t, "replaceKickOnLogin = true\n", cfx{name: "Alice", at: pos(110, 105, 7)})
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		scheduler := &vsched{}
		g.SetEventScheduler(scheduler)
		request := LoginRequest{Name: p.name, AccountID: p.accountID}
		old := clients[p.name]
		closed := &reconnectClient{}
		g.Login(request, closed)
		g.ClientDetached(p.id, old)
		closed.closing = true
		if !old.has("disconnect") || !p.isConnecting || p.client != nil {
			t.Error("reconnect must wait for the scheduler after decouple the old session")
		}
		scheduler.advance(999)
		if !p.isConnecting || len(closed.events()) != 0 {
			t.Error("scheduler should not complete reconnection before 1000 ms")
		}
		scheduler.advance(1)
		if p.client != nil || p.isConnecting || len(closed.events()) != 0 {
			t.Error("closed session received the reconnection or left the player waiting")
		}
		live := &recClient{name: p.name}
		g.Login(request, live)
		if p.client != live || live.accepted != p.id {
			t.Error("later session must resume the same player")
		}

		closed = &reconnectClient{}
		g.Login(request, closed)
		scheduler.advance(100)
		replacement := &recClient{name: p.name}
		g.Login(request, replacement)
		g.ClientDetached(p.id, live)
		closed.closing = true
		scheduler.advance(900)
		if p.client != nil || !p.isConnecting || len(closed.events()) != 0 {
			t.Error("closed session task interfered in the reconnection of the waiting session")
		}
		scheduler.advance(100)
		if p.client != replacement || p.isConnecting || replacement.accepted != p.id {
			t.Error("session on hold must resume the same player within the expected deadline")
		}

		refused := &recClient{}
		g.Login(request, refused)
		scheduler.advance(1000)
		mustEq(t, "refusal without decouple", refused.events(), []string{"disconnectClient:0x14:You are already logged in."})
		if p.client != replacement || p.isConnecting {
			t.Error("reconnect refused left the player in standby")
		}
	})
}

func TestLogoutBattleManual(t *testing.T) {
	db := dbtest.NewPureSchema(t)
	dbtest.AddAccount(t, db, dbtest.Account{ID: 10, Name: "ordinary", GroupID: 1})
	dbtest.AddAccount(t, db, dbtest.Account{ID: 20, Name: "privileged", GroupID: 6})

	const (
		fightCancel = "You may not logout during or immediately after a fight!"
		tileCancel  = "You cannot logout here."
	)
	for _, tc := range []struct {
		name       string
		account    uint32
		character  uint32
		tile       TileFlags
		battle     bool
		subID      uint32
		pzLocked   bool
		veto       bool
		timeout    bool
		wantCancel string
		wantHook   string
		wantLogout bool
	}{
		{name: "regular account in battle", account: 10, character: 1, battle: true, wantCancel: fightCancel},
		{name: "privileged account without the character flag remains in fight", account: 20, character: 1, battle: true, wantCancel: fightCancel},
		{name: "character flag allows logout during combat", account: 10, character: 6, battle: true, wantHook: "Alice:true", wantLogout: true},
		{name: "in-fight condition with sub-ID blocks manual logout", account: 10, character: 1, battle: true, subID: 7, wantCancel: fightCancel},
		{name: "in-fight condition with sub-ID blocks timeout logout", account: 10, character: 1, battle: true, subID: 7, timeout: true},
		{name: "protection zone with in-fight condition and PZ lock", account: 10, character: 1, tile: TILESTATE_PROTECTIONZONE, battle: true, pzLocked: true, wantHook: "Alice:false", wantLogout: true},
		{name: "no-logout tile without in-fight condition", account: 10, character: 1, tile: TILESTATE_NOLOGOUT, wantCancel: tileCancel},
		{name: "NOLOGOUT takes precedence over combat", account: 10, character: 1, tile: TILESTATE_NOLOGOUT, battle: true, wantCancel: tileCancel},
		{name: "NOLOGOUT applies in a protection zone", account: 10, character: 1, tile: TILESTATE_NOLOGOUT | TILESTATE_PROTECTIONZONE, battle: true, wantCancel: tileCancel},
		{name: "character flag bypasses no-logout tiles, combat, and veto", account: 10, character: 6, tile: TILESTATE_NOLOGOUT, battle: true, pzLocked: true, veto: true, wantHook: "Alice:true", wantLogout: true},
		{name: "OnLogout vetoes logout in a protection zone", account: 10, character: 1, tile: TILESTATE_PROTECTIONZONE, battle: true, veto: true, wantHook: "Alice:false"},
		{name: "OnLogout vetoes timeout despite the character flag", account: 10, character: 6, veto: true, timeout: true, wantHook: "Alice:true"},
		{name: "PZ lock without in-fight condition", account: 10, character: 1, pzLocked: true, wantHook: "Alice:false", wantLogout: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newScenario(t, "")
			g := s.g
			var now *int64
			s.do(func() {
				now = clockAt(g, 100_000)
				g.SetPersistence(logoutBattleStore{s.store, persist.New(db, persist.Config{Groups: logoutBattleGroups{g.Groups}})})
				record := s.record(1, pos(110, 105, 7))
				record.AccountID = tc.account
				s.store.add("Alice", record)
			})
			client := s.login("Alice", tc.account)
			p := s.player("Alice")
			if p == nil {
				t.Fatal("Alice login failed")
			}

			s.do(func() {
				tile := p.tile
				tile.SetFlag(tc.tile)
				if tc.battle {
					if tc.subID == 0 {
						p.addInFightTicks(tc.pzLocked)
					} else {
						p.addCondition(ConditionSpec{Type: conditionInFight, ID: enums.CONDITIONID_DEFAULT, SubID: tc.subID, Ticks: 120_000})
					}
					if !p.HasCondition(conditionInFight, tc.subID) {
						t.Error("fixture did not apply INFIGHT")
						return
					}
				} else {
					p.pzLocked = tc.pzLocked
				}
				// Set INFIGHT before switching to group 6, which prevents adding it.
				p.SetGroup(tc.character)
				s.scripts.logoutOK = func(bool) bool { return !tc.veto }
				var wantHooks, wantCancels []string
				if tc.wantHook != "" {
					wantHooks = []string{tc.wantHook}
				}
				if tc.wantCancel != "" {
					wantCancels = []string{"cancel:" + tc.wantCancel}
				}
				before := len(client.events())

				if tc.timeout {
					*now += 60_000
					g.creatureThink(&p.Creature, 500)
				} else {
					g.PlayerLogout(p.id)
				}

				var cancels []string
				disconnected := false
				for _, event := range client.events()[before:] {
					if strings.HasPrefix(event, "cancel:") {
						cancels = append(cancels, event)
					}
					disconnected = disconnected || event == "disconnect"
				}
				if !slices.Equal(cancels, wantCancels) || !slices.Equal(s.scripts.logouts, wantHooks) {
					t.Errorf("cancellations = %v, hooks = %v, expected %v, %v", cancels, s.scripts.logouts, wantCancels, wantHooks)
				}
				wantSaves := 0
				if tc.wantLogout {
					wantSaves = 1
				}
				if disconnected != tc.wantLogout || p.IsRemoved() != tc.wantLogout ||
					(g.PlayerByID(p.id) == nil) != tc.wantLogout || slices.Contains(tile.Creatures(), &p.Creature) == tc.wantLogout ||
					s.store.online[1] == tc.wantLogout || s.store.saves != wantSaves {
					t.Errorf("expected output %v: removed=%v disconnected=%v online=%v saves=%d",
						tc.wantLogout, p.IsRemoved(), disconnected, s.store.online[1], s.store.saves)
				}
			})
		})
	}
}

func TestLogoutBattleDetached(t *testing.T) {
	s := newScenario(t, "pzLocked = 1000\n")
	g := s.g
	var now *int64
	s.do(func() {
		now = clockAt(g, 100_000)
		s.store.add("Alice", s.record(1, pos(110, 105, 7)))
		s.store.add("Bob", s.record(2, pos(111, 105, 7)))
	})
	client := s.login("Alice", 10)
	observer := s.login("Bob", 20)
	p := s.player("Alice")
	if p == nil || s.player("Bob") == nil {
		t.Fatal("Alice or Bob login failed")
	}

	s.do(func() {
		tile := p.tile
		tile.SetFlag(TILESTATE_PROTECTIONZONE)
		wantRetained := func(stage string) bool {
			t.Helper()
			if p.HasClient() || p.IsRemoved() || g.PlayerByID(p.id) != p ||
				!slices.Contains(tile.Creatures(), &p.Creature) || !s.store.online[1] || s.store.saves != 0 {
				t.Errorf("%s: player should stay online on the tile without a client or a save", stage)
				return false
			}
			return true
		}
		// The 60 s limit starts at the last pong.
		*now = 159_999
		g.creatureThink(&p.Creature, 500)
		if p.IsRemoved() || !p.HasClient() || len(s.scripts.logouts) != 0 {
			t.Error("logout should not be attempted before 60 s have elapsed since the last pong")
			return
		}
		p.addInFightTicks(false)
		if p.pzLocked || !p.HasCondition(conditionInFight, 0) {
			t.Error("expected INFIGHT of PvE without pzLocked")
			return
		}
		g.ClientDetached(p.id, client)
		if !wantRetained("disconnection during INFIGHT") {
			return
		}
		*now = 160_000
		g.creatureThink(&p.Creature, 500)
		if !wantRetained("60 s without pong, PZ and INFIGHT") {
			return
		}
		*now = 160_999
		g.creatureThink(&p.Creature, 500)
		if !wantRetained("last inclusive ms of INFIGHT") {
			return
		}
		*now = 161_000
		p.pzLocked = true
		// Set isolated locks after condition expiry clears pzLocked.
		tile.SetFlag(TILESTATE_NOLOGOUT)
		g.creatureThink(&p.Creature, 500)
		if p.pzLocked || p.HasCondition(conditionInFight, 0) {
			t.Error("expiring INFIGHT should end combat and clear pzLocked")
		}
		if !wantRetained("NOLOGOUT after expiration") {
			return
		}
		tile.flags &^= TILESTATE_NOLOGOUT
		p.pzLocked = true
		g.creatureThink(&p.Creature, 500)
		if !wantRetained("pzLocked without INFIGHT after 60 s") {
			return
		}
		p.pzLocked = false
		if len(s.scripts.logouts) != 0 {
			t.Errorf("OnLogout called while there was blocking: %v", s.scripts.logouts)
		}
		s.scripts.logoutOK = func(bool) bool { return false }
		g.creatureThink(&p.Creature, 500)
		if !wantRetained("OnLogout veto after expiration") {
			return
		}

		s.scripts.logoutOK = nil
		before := len(observer.events())
		g.creatureThink(&p.Creature, 500)
		if !p.IsRemoved() || g.PlayerByID(p.id) != nil || slices.Contains(tile.Creatures(), &p.Creature) ||
			s.store.online[1] || s.store.saves != 1 {
			t.Error("after release, expected removal of the Tile and World, offline and a save")
		}
		if !slices.Equal(s.scripts.logouts, []string{"Alice:false", "Alice:false"}) {
			t.Errorf("OnLogout without client = %v, expected veto and new call with force=false", s.scripts.logouts)
		}
		for _, event := range observer.events()[before:] {
			if strings.HasPrefix(event, "effect:") {
				t.Errorf("clientless removal sent effect to Bob: %q", event)
			}
		}
	})
}

type logoutCaptureStore struct {
	*fakeStore
	beforeSave func(*persist.PlayerRecord, bool)
}

func (s logoutCaptureStore) Transfer(ctx context.Context, batch persist.TransferBatch) persist.WorldSaveResult {
	for _, p := range batch.Players {
		rec := p.Record
		s.beforeSave(&rec, p.PreSave)
	}
	return s.fakeStore.Transfer(ctx, batch)
}

func (s logoutCaptureStore) SavePlayer(rec *persist.PlayerRecord, preSave, shallow bool) bool {
	s.beforeSave(rec, preSave)
	return s.fakeStore.SavePlayer(rec, preSave, shallow)
}

func TestLogoutOrder(t *testing.T) {
	for _, tc := range []struct {
		name           string
		death          bool
		moveInCallback bool
		saveInCallback bool
		failSaves      int
	}{
		{name: "logout", moveInCallback: true},
		{name: "logout with callback save", moveInCallback: true, saveInCallback: true},
		{name: "logout retries after save failures", failSaves: 3},
		{name: "death", death: true},
		{name: "death with save failures", death: true, failSaves: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start, moved := pos(110, 105, 7), pos(109, 105, 7)
			s, clients := combatScenario(t, "", cfx{"Alice", start, 1}, cfx{"Bob", pos(111, 105, 7), 1})
			s.must(func() {
				g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
				guid := alice.GUID()
				if tc.moveInCallback {
					alice.loginPos = moved // Explicit save can restore the previous login position.
				}
				g.PlayerInviteToParty(alice.id, bob.id)
				g.PlayerJoinParty(bob.id, alice.id)
				g.PlayerRequestChannels(alice.id)
				g.PlayerOpenChannel(alice.id, channelPartyID)
				alice.trade = playerTrade{phase: tradeInitiated, partner: bob}
				bob.trade = playerTrade{phase: tradeAcknowledge, partner: alice}
				npc := &NPC{states: make(map[uint32]*npcInteraction)}
				alice.shop = &shopWindow{npc: npc}
				npc.shopPlayers = []*Player{alice}
				var order []string
				g.Scripts = commerceHooks{recScripts: s.scripts, end: func(_ *NPC, p *Player) {
					order = append(order, "loja")
					if p != alice || p.shop != nil || alice.trade.partner != bob || alice.party == nil {
						t.Error("store callback should see shop closed, exchange and party still active")
					}
					p.SetStorage(1201, "salvo pelo callback")
					if tc.moveInCallback {
						if ret := g.MoveCreature(&p.Creature, position.WEST, 0); ret != enums.RET_NOERROR {
							t.Errorf("callback movement: %v", ret)
						}
					}
					if tc.saveInCallback {
						if !p.Save(false) {
							t.Error("doPlayerSave failed in the callback")
						}
						if saved := s.store.get(guid).LoginPos; saved != moved {
							t.Errorf("position recorded in callback = %v, expected %v", saved, moved)
						}
					}
				}}
				mark := len(clients["Alice"].events())
				if tc.death {
					alice.loginPos, alice.lastLogout = pos(105, 105, 7), 12
				}
				wantLogin := start
				if tc.saveInCallback {
					wantLogin = moved
				}
				tradeAndPartyOpen := func() bool {
					return alice.trade.partner == bob && bob.trade.partner == alice && alice.party != nil && alice.party == bob.party
				}
				g.SetPersistence(logoutCaptureStore{s.store, func(rec *persist.PlayerRecord, preSave bool) {
					if effects := only(since(clients["Alice"], mark), "effect:2@"); len(effects) != 0 {
						t.Errorf("POFF before confirming exit save: %v", effects)
					}
					if !preSave {
						order = append(order, "save-lua")
						if !tc.saveInCallback || rec.LoginPos != moved || alice.trade.partner != bob || alice.party == nil {
							t.Errorf("callback save: case=%s position=%v exchange=%v party=%v", tc.name, rec.LoginPos, alice.trade.partner == bob, alice.party != nil)
						}
						return
					}
					order = append(order, "save")
					if tc.death && (rec.LoginPos != pos(105, 105, 7) || rec.LastLogout != 12) {
						t.Errorf("death record = %v/%d", rec.LoginPos, rec.LastLogout)
					}
					if tc.moveInCallback && (rec.LoginPos != wantLogin || alice.Position() != moved) {
						t.Errorf("logout record = %v, expected %v; post callback position = %v", rec.LoginPos, wantLogin, alice.Position())
					}
					if alice.shop != nil {
						t.Error("save before closing shop")
					}
					if tc.death {
						if alice.party != nil || bob.party != nil || alice.trade.partner != nil || bob.trade.partner != nil {
							t.Error("save from death before closing exchange and party")
						}
					} else if !tradeAndPartyOpen() {
						t.Error("logout closed the exchange or party before confirming the save")
					}
					if !slices.Contains(rec.Storage, persist.StorageEntry{Key: persist.NumericStorageKey(1201), Value: "salvo pelo callback"}) {
						t.Errorf("storage on save = %+v", rec.Storage)
					}
				}})
				want := []string{"loja", "save"}
				switch {
				case tc.death:
					if tc.failSaves > 0 {
						s.store.failSaves = tc.failSaves
						want = []string{"loja", "save", "save", "save"}
					}
					g.removeCreatureDeath(alice)
					if alice.client == nil {
						t.Error("death removal ended session before 0x28")
					}
				case tc.failSaves > 0:
					s.store.failSaves = tc.failSaves
					g.PlayerLogout(alice.id)
					if alice.IsRemoved() || alice.client == nil {
						t.Error("save failure discarded player or session")
					}
					if !tradeAndPartyOpen() {
						t.Error("save failure terminated swap or party")
					}
					if events := only(since(clients["Alice"], mark), "SendCloseTrade", "closepriv:1", "effect:2@"); len(events) != 0 {
						t.Errorf("save failed published output: %v", events)
					}
					g.PlayerLogout(alice.id)
					want = []string{"loja", "save", "save", "save", "save"}
				case tc.saveInCallback:
					g.PlayerLogout(alice.id)
					want = []string{"loja", "save-lua", "save"}
				default:
					g.PlayerLogout(alice.id)
				}
				if !slices.Equal(order, want) || !alice.IsRemoved() {
					t.Errorf("output = %v (removed=%v), expected %v", order, alice.IsRemoved(), want)
				}
				if alice.party != nil || bob.party != nil || alice.trade.partner != nil || bob.trade.partner != nil {
					t.Error("exit did not close exchange and party")
				}
				wantPackets := []string{"SendCloseShop"}
				if !tc.death {
					wantPackets = append(wantPackets, recordedMagicEffect(enums.MAGIC_EFFECT_POFF, start))
					if saved := s.store.get(guid).LoginPos; saved != wantLogin {
						t.Errorf("last save position = %v, expected %v", saved, wantLogin)
					}
				}
				wantPackets = append(wantPackets, "SendCloseTrade", "closepriv:1", "closepriv:1")
				wantEvents(t, "packet order", only(since(clients["Alice"], mark), "SendCloseShop", "SendCloseTrade", "closepriv:1", "effect:2@"), wantPackets)
			})
		})
	}
}

func TestBattleLogoutAndRelogPreserveInventory(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		now := clockAt(g, 10_000)
		equip(t, g, p, SLOT_AMMO, 2148, 17)
		equip(t, g, p, SLOT_LEFT, 2376, 1)
		p.addCondition(ConditionSpec{Type: conditionInFight, ID: enums.CONDITIONID_DEFAULT, SubID: 7, Ticks: 1_000})
		*now += 1_000
		p.tickConditions(1_000)
		start := mark(cl["Alice"])
		g.PlayerLogout(p.id)
		if g.livePlayer(p.id) != p || p.Money() != 17 || p.ItemCount(2376, -1) != 1 ||
			!slices.Equal(only(since(cl["Alice"], start), "cancel:"), []string{"cancel:You may not logout during or immediately after a fight!"}) {
			t.Error("battle did not keep the player and inventory online")
		}
		*now++
		p.tickConditions(1)
		g.PlayerLogout(p.id)
		if g.livePlayer(p.id) != nil || s.store.online[p.guid] {
			t.Error("logout stayed blocked after battle expired")
		}
	})
	if client := s.login("Alice", 10); client.accepted == 0 {
		t.Fatal("relogin after valid logout failed")
	}
	s.must(func() {
		p := s.pl("Alice")
		if p == nil || p.Money() != 17 || p.ItemCount(2376, -1) != 1 || p.HasCondition(conditionInFight, anyConditionSubID) {
			t.Error("relogin changed the saved inventory or restored expired battle state")
		}
	})
}

func TestOutfitAttributesOnLogoutAndRelogin(t *testing.T) {
	s := newScenario(t, "")
	s.g.Outfits = loadOutfitTestCatalog(t)
	rec := s.record(1, pos(110, 105, 7))
	rec.LookAddons = 1
	s.store.add("Alice", rec)
	s.login("Alice", 10)
	p := s.player("Alice")
	s.do(func() {
		p.health, p.mana = 450, 80
		s.store.failSaves = 3
		s.g.PlayerLogout(p.id)
		if p.IsRemoved() || !p.outfitAttributes {
			t.Error("save failure removed the player or active outfit")
		}
		mustEq(t, "maximum health after logout failure", p.maxHealth(), 520)
		mustEq(t, "speed after logout failure", p.varSpeed, 35)
		s.g.PlayerLogout(p.id)
		if !p.IsRemoved() {
			t.Error("logout did not remove the player after saving")
		}
	})
	saved := s.store.get(1)
	mustEq(t, "current health recorded", saved.Health, 450)
	mustEq(t, "current recorded mana", saved.Mana, 80)
	mustEq(t, "recorded health base", saved.HealthMax, rec.HealthMax)
	mustEq(t, "recorded mana base", saved.ManaMax, rec.ManaMax)
	mustEq(t, "base skill recorded", saved.Skills[enums.SKILL_SWORD].Level, 60)
	mustEq(t, "permanent conditions omitted from the save", len(saved.Conditions), 0)

	s.login("Alice", 10)
	s.do(func() {
		newPlayer := s.pl("Alice")
		if newPlayer == p || !newPlayer.outfitAttributes || !newPlayer.HasCondition(conditionInvisible, 0) {
			t.Error("relogin did not recreate the player under outfit conditions")
		}
		mustEq(t, "maximum health after relogin", newPlayer.maxHealth(), 520)
		mustEq(t, "max mana after relogin", newPlayer.maxMana(), 85)
		mustEq(t, "speed after relogin", newPlayer.varSpeed, 35)
		mustEq(t, "skill after relogin", newPlayer.skillLevel(enums.SKILL_SWORD), 78)
	})
}

const rollbackTestStorageKey = 5212

func relogRollbackPlayer(g *Game, old *Player) (*Player, error) {
	client := &recClient{name: old.name}
	g.Login(LoginRequest{Name: old.name, AccountID: old.accountID, OS: enums.CLIENTOS_WINDOWS, Version: 860, IP: 0x0100007F}, client)
	p := g.PlayerByName(old.name)
	if client.accepted == 0 || p == nil || p == old {
		return nil, fmt.Errorf("relogin did not load a fresh %s: %v", old.name, client.events())
	}
	return p, nil
}

func TestStoreFailureLogout(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	_, store := newPersistenceFaultFixture(t, s)
	rng := rand.New(rand.NewPCG(persistenceFaultSeed, 5))
	s.must(func() {
		p, g := s.pl("Alice"), s.g
		for _, root := range []*Item{giveBackpackWithItems(t, g, p), p.depot(2)} {
			nestTestContainers(t, g, root, 2).internalAddThing(mustItem(t, g, goldCoin, 1))
		}
	})
	checkPersistenceFaultCycles(t, s, persistenceFaultCycles, "logout", func() error {
		g, p := s.g, s.pl("Alice")
		old, err := loadPlayerForRollbackCheck(store.testStore, p.name)
		if err != nil {
			return err
		}
		counts := [2]uint16{uint16(1 + rng.IntN(99)), uint16(1 + rng.IntN(99))}
		for i, root := range []*Item{p.inventory[SLOT_BACKPACK], p.depot(2)} {
			coins := root.Contents()[0].Contents()[0].Contents()[0]
			coins.SetItemCount(counts[i])
		}
		p.SetBalance(uint64(rng.IntN(500000)))
		p.SetStorage(rollbackTestStorageKey, strconv.Itoa(rng.IntN(500000)))
		want := p.toRecord()

		failures := []int{0, 1, 3}[rng.IntN(3)]
		store.fault = randomPlayerSaveFault(rng, p.guid, failures)
		g.PlayerLogout(p.id)
		if got := store.fault.hit; got != failures {
			return fmt.Errorf("logout fault coverage: got %d failures, want %d", got, failures)
		}
		store.fault = persistenceWriteFault{}
		if failures == 3 {
			if g.PlayerByName(p.name) != p || !samePersistedPlayer(p.toRecord(), want) {
				return errors.New("logout without a commit changed live data or removed the session")
			}
			if err := checkPlayerRollbackRecord(store.testStore, p.name, old); err != nil {
				return err
			}
			g.PlayerLogout(p.id)
		}
		if g.PlayerByName(p.name) != nil {
			return errors.New("durable logout left the player online")
		}
		if err := checkPlayerRollbackRecord(store.testStore, p.name, want); err != nil {
			return err
		}
		if rng.IntN(4) == 0 {
			store.fault = persistenceWriteFault{at: p.name, skip: rng.IntN(2), left: 1}
			if _, err := relogRollbackPlayer(g, p); err == nil || g.PlayerByName(p.name) != nil || store.fault.hit != 1 {
				return errors.New("failed login read left a live player or ignored the read failure")
			}
			store.fault = persistenceWriteFault{}
		}
		fresh, err := relogRollbackPlayer(g, p)
		if err != nil {
			return err
		}
		if !samePersistedPlayer(fresh.toRecord(), want) {
			return errors.New("relogin changed inventory, depot, balance or storage")
		}
		return nil
	})
}
