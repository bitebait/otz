// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/enums"
)

// Reloadable config changes affect the next read. WorldID remains fixed.
func TestHolderReloadableKeys(t *testing.T) {
	d := dbtest.New(t)
	dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "Conta10", Password: "pw"})
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 100, Name: "Dono", AccountID: 10})
	h := holderWith(t, map[config.BoolKey]bool{config.UseBlackSkull: false, config.StoreDirection: false}, map[config.NumberKey]int32{config.AllowClones: 0})
	cfg := testConfig()
	cfg.UseBlackSkull, cfg.StoreDirection = true, true
	cfg.Holder = h
	spy := dbtest.NewSpy(d)
	s := New(spy, cfg)

	save := func() (skull string, dir bool) {
		spy.Reset()
		rec := fullRecord()
		rec.Skull = enums.SKULL_BLACK
		if !s.SavePlayer(&rec, false, true) {
			t.Fatal("SavePlayer")
		}
		for _, st := range spy.Statements() {
			if strings.HasPrefix(st.SQL, "UPDATE `players` SET `lastlogin`") {
				dir = strings.Contains(st.SQL, "`direction` = ?")
			}
		}
		r := rows(t, d, "SELECT `skull` FROM `players` WHERE `id` = 100", "skull")
		return strings.TrimPrefix(r[0], "skull="), dir
	}
	red, black := itoa64(int64(enums.SKULL_RED)), itoa64(int64(enums.SKULL_BLACK))
	if sk, dir := save(); sk != red || dir {
		t.Errorf("holder A: skull=%s direction=%t, want %s and false", sk, dir, red)
	}
	h.Store(withKeys(t, h.Load(), map[config.BoolKey]bool{config.UseBlackSkull: true, config.StoreDirection: true}, nil))
	if sk, dir := save(); sk != black || !dir {
		t.Errorf("holder B: skull=%s direction=%t, want %s and true", sk, dir, black)
	}

	mustExec(t, d, "UPDATE `players` SET `online` = 0 WHERE `id` = 100")
	s.UpdateOnlineStatus(100, true)
	s.UpdateOnlineStatus(100, true)
	if r := rows(t, d, "SELECT `online` FROM `players` WHERE `id` = 100", "online"); r[0] != "online=1" {
		t.Errorf("unexpected result with clones disabled: %v", r)
	}
	h.Store(withKeys(t, h.Load(), nil, map[config.NumberKey]int32{config.AllowClones: 1}))
	s.UpdateOnlineStatus(100, true)
	s.UpdateOnlineStatus(100, true)
	if r := rows(t, d, "SELECT `online` FROM `players` WHERE `id` = 100", "online"); r[0] != "online=3" {
		t.Errorf("unexpected result with clones enabled: %v", r)
	}

	if s.conf().WorldID != cfg.WorldID {
		t.Error("WorldID changed")
	}
}

// An offline full save must preserve conditions loaded as opaque bytes.
func TestSavePlayerConditionsAfterOfflineAction(t *testing.T) {
	// Regeneration condition with 90 seconds remaining.
	regeneration := []byte{
		1, 0, 0x20, 0, 0,
		2, 255, 255, 255, 255,
		3, 0x90, 0x5f, 1, 0,
		26, 0, 0, 0, 0,
		27, 0, 0, 0, 0,
		4, 0xe8, 3, 0, 0,
		5, 2, 0, 0, 0,
		6, 0xe8, 3, 0, 0,
		7, 1, 0, 0, 0,
		254,
	}
	active := bytes.Clone(regeneration)
	binary.LittleEndian.PutUint32(active[11:15], 60_000)

	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "Conta10", Password: "pw"})
		dbtest.AddPlayer(t, d, dbtest.Player{ID: 100, Name: "Bia", AccountID: 10})
		for _, tc := range []struct {
			name    string
			virtual bool
			save    int
			soul    int32
			payload []byte
			want    []byte
		}{
			{name: "offline mail", virtual: true, save: 1, soul: 30},
			{name: "offline wake-up", virtual: true, save: 1, soul: 31},
			{name: "active session", save: 1, soul: 30, payload: active, want: active},
			{name: "save=0 preserves the blob", virtual: true, soul: 30, want: regeneration},
		} {
			t.Run(tc.name, func(t *testing.T) {
				mustExec(t, d, "UPDATE `players` SET `conditions` = ?, `health` = 50, `mana` = 10, `soul` = 30, `save` = ? WHERE `id` = 100", regeneration, tc.save)
				rec, ok := s.LoadPlayer("Bia", false)
				if !ok || !bytes.Equal(rec.Conditions, regeneration) {
					t.Fatalf("initial load: conditions=%x ok=%t", rec.Conditions, ok)
				}

				rec.Conditions, rec.Soul = tc.payload, tc.soul
				rec.Virtual, rec.Saving = tc.virtual, true
				if !s.SavePlayer(&rec, true, false) {
					t.Fatal("SavePlayer failed")
				}
				got, ok := New(d, testConfig()).LoadPlayer("Bia", false)
				if !ok || !bytes.Equal(got.Conditions, tc.want) {
					t.Fatalf("after reload: conditions=%x, want %x, ok=%t", got.Conditions, tc.want, ok)
				}
				if got.Health != 50 || got.Mana != 10 || got.Soul != tc.soul {
					t.Errorf("after reload: health=%d mana=%d soul=%d, want 50/10/%d", got.Health, got.Mana, got.Soul, tc.soul)
				}
			})
		}
	})
}

func TestOfflinePlayerPremiumAndLevel(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		_, d := env(t)
		const alwaysPremium = 1 << uint(enums.PlayerFlag_IsAlwaysPremium)
		holder := holderWith(t, nil, nil)
		spy := dbtest.NewSpy(d)
		s := New(spy, Config{Holder: holder, Groups: fakeGroups{
			flags:  map[int32]uint64{4: alwaysPremium, -1: alwaysPremium},
			custom: map[int32]uint64{3: alwaysPremium},
		}})
		dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "NoDays", Password: "pw", GroupID: 3})
		dbtest.AddAccount(t, d, dbtest.Account{ID: 11, Name: "WithDays", Password: "pw", PremDays: 1})
		dbtest.AddAccount(t, d, dbtest.Account{ID: 12, Name: "SignedDays", Password: "pw", PremDays: -1})
		mustExec(t, d, "INSERT INTO `accounts` (`id`, `name`, `password`, `premdays`) VALUES (-1, 'SignedID', 'pw', 1)")

		for _, p := range []dbtest.Player{
			{ID: 100, Name: "CustomFlagOnly", AccountID: 10, GroupID: 3, WorldID: 7, Level: 81},
			{ID: 101, Name: "NormalFlag", AccountID: 10, GroupID: 4, Level: 42},
			{ID: 102, Name: "PaidPremium", AccountID: 11, GroupID: 5, Level: 17},
			{ID: 103, Name: "SignedLevelAndDays", AccountID: 12, Level: -1},
			{ID: 104, Name: "Deleted", AccountID: 11, GroupID: 3, Level: 81, Deleted: 1},
			{ID: 105, Name: "SignedGroup", AccountID: 10, GroupID: -1, Level: 20},
			{ID: 106, Name: "SignedAccountID", AccountID: 10, Level: 25},
		} {
			dbtest.AddPlayer(t, d, p)
		}

		mustExec(t, d, "UPDATE `players` SET `account_id` = -1 WHERE `id` = 106")

		for _, tc := range []struct {
			guid    uint32
			premium bool
			level   uint32
		}{
			{100, false, 81},
			{101, true, 42},
			{102, true, 17},
			{103, true, ^uint32(0)},
			{104, false, 0},
			{105, true, 20},
			{106, false, 25},
			{999, false, 0},
		} {
			if premium, level := s.IsPremium(tc.guid), s.GetLevel(tc.guid); premium != tc.premium || level != tc.level {
				t.Errorf("GUID %d: premium=%t, level=%d, want %t, %d", tc.guid, premium, level, tc.premium, tc.level)
			}
		}

		free := withKeys(t, holder.Load(), map[config.BoolKey]bool{config.FreePremium: true}, nil)
		holder.Store(free)
		spy.Reset()
		if !s.IsPremium(999) || len(spy.Statements()) != 0 {
			t.Error("freePremium should return true before querying SQL, even for an unknown GUID")
		}
	})
}
