// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/enums"
)

func addBan(t *testing.T, d db.DB, typ BanType, value, param uint32, expires int64, active int) {
	t.Helper()
	mustExec(t, d, "INSERT INTO `bans` (`type`, `value`, `param`, `expires`, `added`, `admin_id`, `comment`, `reason`, `action`, `statement`, `active`) "+
		"VALUES (?, ?, ?, ?, 1, 7, 'why', 3, 1, 'said', ?)", int64(typ), int64(value), int64(param), expires, active)
}

// holdPlayersLock blocks readers of `players` until the returned func runs.
func holdPlayersLock(t *testing.T, src db.Source) func() {
	t.Helper()
	d := src.(db.DB)
	if d.Engine() == db.EngineSQLite {
		mustExec(t, d, "PRAGMA busy_timeout = 30000")
		other := openOtherWorldSaveSQLite(t, d)
		if err := other.Query("BEGIN EXCLUSIVE"); err != nil {
			t.Fatal(err)
		}
		return func() { _ = other.Query("ROLLBACK") }
	}
	held, err := src.(db.ContextSource).BeginContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := held.Query("LOCK TABLES `players` WRITE, `bans` WRITE, `accounts` WRITE"); err != nil {
		t.Fatal(err)
	}
	return func() { _ = held.Query("UNLOCK TABLES"); _ = held.Rollback() }
}

func TestResolveAdmission(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, src := env(t)
		d := src.(db.DB)
		houseWorld(t, d)
		want := AdmissionRequest{AccountID: 10, GUID: 100, Name: "Dono"}
		for _, name := range []string{"Dono", "dono", "DONO"} {
			if req, found, err := s.ResolveAdmission(t.Context(), 10, name); err != nil || !found || req != want {
				t.Errorf("%q = %+v, %t, %v", name, req, found, err)
			}
		}
		guid, canonical, _, ok := s.GetGUIDByNameEx("dono")
		if !ok || guid != want.GUID || canonical != want.Name {
			t.Fatalf("legacy lookup disagrees: %d %q %t", guid, canonical, ok)
		}
		for name, c := range map[string]struct {
			account uint32
			name    string
		}{
			"other account": {11, "Dono"},
			"any account":   {AnyAccount, "Dono"},
			"deleted":       {10, "Excluido"},
			"other world":   {10, "Mundo1"},
			"unknown":       {10, "Ninguem"},
			"empty":         {10, ""},
			"prefix":        {10, "Don"},
			"wildcard":      {10, "Do_o"},
			"percent":       {10, "%"},
		} {
			if req, found, err := s.ResolveAdmission(t.Context(), c.account, c.name); err != nil || found || req != (AdmissionRequest{}) {
				t.Errorf("%s = %+v, %t, %v", name, req, found, err)
			}
		}
		mustExec(t, d, "UPDATE `players` SET `name` = 'Novo' WHERE `id` = 100")
		if _, found, err := s.ResolveAdmission(t.Context(), 10, "Dono"); found || err != nil {
			t.Fatalf("old name after rename: %t, %v", found, err)
		}
		if req, found, err := s.ResolveAdmission(t.Context(), 10, "novo"); err != nil || !found || req.Name != "Novo" {
			t.Fatalf("new name = %+v, %t, %v", req, found, err)
		}
		mustExec(t, d, "ALTER TABLE `players` RENAME TO `m16_missing_players`")
		if _, found, err := s.ResolveAdmission(t.Context(), 10, "Novo"); found || err == nil {
			t.Fatalf("missing table reported as not found: %t, %v", found, err)
		}
	})
}

func TestResolveAdmissionCancels(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, src := env(t)
		houseWorld(t, src.(db.DB))
		done, ctx := cancelDuringLock(t, src, func(ctx context.Context) error {
			_, _, err := s.ResolveAdmission(ctx, 10, "Dono")
			return err
		})
		done()
		if _, found, err := s.ResolveAdmission(t.Context(), 10, "Dono"); err != nil || !found {
			t.Fatalf("read after the cancelled one: %t, %v (%v)", found, err, ctx.Err())
		}
	})
}

// cancelDuringLock runs read behind a SQLite lock and cancels it from the
// busy-wait hook. MySQL table locks have no such hook and stay in the stress tests.
func cancelDuringLock(t *testing.T, src db.Source, read func(context.Context) error) (release func(), ctx context.Context) {
	t.Helper()
	if src.(db.DB).Engine() != db.EngineSQLite {
		t.Skip("MySQL lock cancellation is covered by the stress tests")
	}
	release = holdPlayersLock(t, src)
	t.Cleanup(release)
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	db.SetSQLiteReadWaitHook(func() { cancel() })
	t.Cleanup(func() { db.SetSQLiteReadWaitHook(nil) })
	done := make(chan error, 1)
	go func() { done <- read(ctx) }()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled read ended with %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("read ignored cancellation")
	}
	return release, ctx
}

func TestReadAdmissionPolicy(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, src := env(t)
		d := src.(db.DB)
		houseWorld(t, d)
		q := AdmissionPolicyQuery{Character: AdmissionRequest{AccountID: 10, GUID: 100, Name: "Dono"}, AuthAccountID: 10}
		now := testNow.Unix()
		read := func() AdmissionPolicy {
			t.Helper()
			p, err := s.ReadAdmissionPolicy(t.Context(), q)
			if err != nil {
				t.Fatal(err)
			}
			return p
		}
		if p := read(); p != (AdmissionPolicy{}) {
			t.Fatalf("clean account = %+v", p)
		}

		// Player ban: only the active, unexpired banishment of this GUID counts.
		addBan(t, d, BanPlayer, 100, uint32(PlayerBanBanishment), now-10, 1)
		addBan(t, d, BanPlayer, 100, uint32(PlayerBanBanishment), now+100, 0)
		addBan(t, d, BanPlayer, 101, uint32(PlayerBanBanishment), now+100, 1)
		addBan(t, d, BanPlayer, 100, uint32(PlayerBanLock+5), now+100, 1)
		if p := read(); p.PlayerBanFound || p.NameLocked {
			t.Fatalf("expired, inactive or foreign bans applied: %+v", p)
		}
		addBan(t, d, BanPlayer, 100, uint32(PlayerBanBanishment), now+100, 1)
		p := read()
		legacy, legacyFound := s.GetBanData(BanRecord{Value: 100, Param: uint32(PlayerBanBanishment), Type: BanPlayer})
		if !p.PlayerBanFound || !legacyFound || p.PlayerBan != legacy || p.PlayerBan.Comment != "why" || p.PlayerBan.AdminID != 7 {
			t.Fatalf("player ban = %+v, legacy %+v %t", p.PlayerBan, legacy, legacyFound)
		}
		mustExec(t, d, "UPDATE `bans` SET `expires` = 0 WHERE `value` = 100 AND `param` = ?", int64(PlayerBanBanishment))
		if !read().PlayerBanFound {
			t.Fatal("permanent ban ignored")
		}

		// Name lock ignores expiry, as IsPlayerBanished does.
		addBan(t, d, BanPlayer, 100, uint32(PlayerBanLock), now-10, 1)
		if p := read(); !p.NameLocked || !s.IsPlayerBanished(100, PlayerBanLock) {
			t.Fatalf("name lock = %+v", p)
		}

		// Account ban: expired rows stay untouched because the view is read-only.
		addBan(t, d, BanAccount, 10, 0, now-10, 1)
		addBan(t, d, BanAccount, 11, 0, 0, 1)
		if p := read(); p.AccountBanned {
			t.Fatalf("expired or foreign account ban applied: %+v", p)
		}
		if n := dbtest.Count(t, d, "SELECT COUNT(*) AS n FROM `bans` WHERE `type` = 3 AND `value` = 10 AND `active` = 1"); n != 1 {
			t.Fatalf("read-only view deactivated %d expired ban(s)", 1-n)
		}
		addBan(t, d, BanAccount, 10, 0, now+500, 1)
		if p := read(); !p.AccountBanned || p.AccountBan.Value != 10 || p.AccountBan.Expires != int32(now+500) || !s.IsAccountBanished(10, 0) {
			t.Fatalf("account ban = %+v", p)
		}

		// Group flags come from the account group; an unknown account has none.
		if p := read(); p.CannotBeBanned || p.CanLoginMulti {
			t.Fatalf("group 1 flags = %+v", p)
		}
		mustExec(t, d, "UPDATE `accounts` SET `group_id` = 3 WHERE `id` = 10")
		if p := read(); !p.CannotBeBanned || !p.CanLoginMulti ||
			!s.HasFlag(10, enums.PlayerFlag_CannotBeBanned) || !s.HasCustomFlag(10, enums.PlayerCustomFlag_CanLoginMultipleCharacters) {
			t.Fatalf("group 3 flags = %+v", p)
		}
		q.AuthAccountID = 999
		if p := read(); p.CannotBeBanned || p.CanLoginMulti || p.AccountBanned {
			t.Fatalf("unknown account = %+v", p)
		}

		mustExec(t, d, "ALTER TABLE `bans` RENAME TO `m16_missing_bans`")
		if _, err := s.ReadAdmissionPolicy(t.Context(), q); err == nil {
			t.Fatal("missing table reported as a clean policy")
		}
	})
}

func TestReadAdmissionPolicyCancels(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, src := env(t)
		d := src.(db.DB)
		houseWorld(t, d)
		q := AdmissionPolicyQuery{Character: AdmissionRequest{AccountID: 10, GUID: 100, Name: "Dono"}, AuthAccountID: 10, IP: 1, IPMask: ^uint32(0)}
		done, _ := cancelDuringLock(t, src, func(ctx context.Context) error {
			_, err := s.ReadAdmissionPolicy(ctx, q)
			return err
		})
		done()
		if _, err := s.ReadAdmissionPolicy(t.Context(), q); err != nil {
			t.Fatalf("read after the cancelled one: %v", err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := s.ReadAdmissionPolicy(ctx, q); !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled before start: %v", err)
		}
	})
}

func TestResolveAdmissionAnyAccount(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, src := env(t)
		d := src.(db.DB)
		houseWorld(t, d)
		mustExec(t, d, "DELETE FROM `players` WHERE `name` = 'Account Manager'")
		dbtest.AddAccount(t, d, dbtest.Account{ID: 12, Name: "Conta12", Password: "pw"})
		dbtest.AddPlayer(t, d, dbtest.Player{ID: 7, Name: "Account Manager", AccountID: 12})
		want := AdmissionRequest{AccountID: 12, GUID: 7, Name: "Account Manager"}
		if req, found, err := s.ResolveAdmission(t.Context(), AnyAccount, "Account Manager"); err != nil || !found || req != want {
			t.Fatalf("template = %+v, %t, %v", req, found, err)
		}
		if req, found, err := s.ResolveAdmission(t.Context(), 12, "Account Manager"); err != nil || !found || req != want {
			t.Fatalf("explicit account = %+v, %t, %v", req, found, err)
		}
		if _, found, err := s.ResolveAdmission(t.Context(), 99, "Account Manager"); err != nil || found {
			t.Fatalf("foreign account got the template: %t, %v", found, err)
		}
		// Only the literal name opens the account filter.
		for _, name := range []string{"Dono", "account manager", "Account Manager ", ""} {
			if req, found, err := s.ResolveAdmission(t.Context(), AnyAccount, name); err != nil || found || req != (AdmissionRequest{}) {
				t.Errorf("AnyAccount %q = %+v, %t, %v", name, req, found, err)
			}
		}
		mustExec(t, d, "UPDATE `players` SET `world_id` = 1 WHERE `id` = 7")
		if _, found, err := s.ResolveAdmission(t.Context(), AnyAccount, "Account Manager"); err != nil || found {
			t.Fatalf("template of another world: %t, %v", found, err)
		}
		mustExec(t, d, "UPDATE `players` SET `world_id` = 0, `deleted` = 1 WHERE `id` = 7")
		if _, found, err := s.ResolveAdmission(t.Context(), AnyAccount, "Account Manager"); err != nil || found {
			t.Fatalf("deleted template: %t, %v", found, err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, found, err := s.ResolveAdmission(ctx, AnyAccount, "Dono"); found || !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled refusal: %t, %v", found, err)
		}
	})
}

func TestReadAdmissionPolicyIPAndAuthAccount(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, src := env(t)
		d := src.(db.DB)
		houseWorld(t, d)
		now := testNow.Unix()
		const all = ^uint32(0)
		ip := uint32(192<<24 | 168<<16 | 1<<8 | 20)
		q := AdmissionPolicyQuery{Character: AdmissionRequest{AccountID: 10, GUID: 100, Name: "Dono"}, AuthAccountID: 10, IP: ip, IPMask: all}
		read := func() AdmissionPolicy {
			t.Helper()
			p, err := s.ReadAdmissionPolicy(t.Context(), q)
			if err != nil {
				t.Fatal(err)
			}
			if p.IPBanned != s.IsIPBanished(q.IP, q.IPMask) {
				t.Fatalf("IPBanned = %t, legacy disagrees", p.IPBanned)
			}
			return p
		}
		// Inactive, expired and non-matching IP bans do not apply.
		addBan(t, d, BanIP, ip, all, now+100, 0)
		addBan(t, d, BanIP, ip+1, all, now+100, 1)
		if read().IPBanned {
			t.Fatal("inactive or other-address ban applied")
		}
		addBan(t, d, BanIP, ip, all, now-10, 1)
		// The legacy reader deactivates expired bans, so the read-only view goes first.
		if p, err := s.ReadAdmissionPolicy(t.Context(), q); err != nil || p.IPBanned {
			t.Fatalf("expired ban applied: %+v, %v", p, err)
		}
		if n := dbtest.Count(t, d, "SELECT COUNT(*) AS n FROM `bans` WHERE `type` = 1 AND `value` = "+u(ip)+" AND `expires` = "+itoa64(now-10)+" AND `active` = 1"); n != 1 {
			t.Fatal("read-only view deactivated the expired IP ban")
		}
		// A masked ban covers the whole /24; the same ban misses another network.
		mustExec(t, d, "DELETE FROM `bans`")
		addBan(t, d, BanIP, 192<<24|168<<16|1<<8, 0xFFFFFF00, 0, 1)
		if !read().IPBanned {
			t.Fatal("subnet ban missed an address inside it")
		}
		q.IP = 10<<24 | 1
		if read().IPBanned {
			t.Fatal("subnet ban hit another network")
		}
		// The query mask narrows the comparison like IsIPBanished.
		q.IP, q.IPMask = ip, 0xFFFF0000
		if !read().IPBanned {
			t.Fatal("masked login address missed the ban")
		}
		// Zero skips the check even when a ban could match.
		mustExec(t, d, "DELETE FROM `bans`")
		addBan(t, d, BanIP, 0, 0, 0, 1)
		q.IP, q.IPMask = 0, all
		if p, err := s.ReadAdmissionPolicy(t.Context(), q); err != nil || p.IPBanned {
			t.Fatalf("IP 0 = %+v, %v", p, err)
		}

		// Account data follows AuthAccountID; character data follows Character.GUID.
		mustExec(t, d, "DELETE FROM `bans`")
		mustExec(t, d, "UPDATE `accounts` SET `group_id` = 3 WHERE `id` = 10")
		dbtest.AddAccount(t, d, dbtest.Account{ID: 11, Name: "Conta11", Password: "pw"})
		addBan(t, d, BanAccount, 10, 0, 0, 1)
		addBan(t, d, BanPlayer, 100, uint32(PlayerBanBanishment), 0, 1)
		addBan(t, d, BanPlayer, 100, uint32(PlayerBanLock), 0, 1)
		q.IP = ip
		q.AuthAccountID = 11 // Template or foreign row: Character.AccountID stays 10.
		p := read()
		if p.AccountBanned || p.CannotBeBanned || p.CanLoginMulti || !p.PlayerBanFound || !p.NameLocked {
			t.Fatalf("auth account 11 = %+v", p)
		}
		q.AuthAccountID = 10
		p = read()
		if !p.AccountBanned || p.AccountBan.Value != 10 || !p.CannotBeBanned || !p.CanLoginMulti || !p.PlayerBanFound || !p.NameLocked {
			t.Fatalf("auth account 10 = %+v", p)
		}
		q.Character.GUID = 101
		if p := read(); p.PlayerBanFound || p.NameLocked || !p.AccountBanned {
			t.Fatalf("character 101 inherited 100's bans: %+v", p)
		}
	})
}

func TestReadAdmissionPolicyCharacterIdentity(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, src := env(t)
		d := src.(db.DB)
		houseWorld(t, d)
		q := AdmissionPolicyQuery{Character: AdmissionRequest{AccountID: 10, GUID: 100, Name: "Dono"}, AuthAccountID: 10}
		missing := func() bool {
			t.Helper()
			p, err := s.ReadAdmissionPolicy(t.Context(), q)
			if err != nil {
				t.Fatal(err)
			}
			return p.CharacterMissing
		}
		if missing() {
			t.Fatal("valid identity reported missing")
		}
		// The canonical name is compared exactly, as readAdmissionImage does.
		q.Character.Name = "dono"
		if !missing() {
			t.Fatal("case-only difference accepted")
		}
		q.Character.Name = "Dono"

		// Each divergence the image snapshot could not see must be flagged.
		for _, c := range []struct {
			name   string
			change func(*AdmissionPolicyQuery)
			sql    string
		}{
			{"renamed", nil, "UPDATE `players` SET `name` = 'Novo' WHERE `id` = 100"},
			{"deleted", nil, "UPDATE `players` SET `deleted` = 1 WHERE `id` = 100"},
			{"other world", nil, "UPDATE `players` SET `world_id` = 1 WHERE `id` = 100"},
			{"other account", nil, "UPDATE `players` SET `account_id` = 11 WHERE `id` = 100"},
			{"unknown guid", func(q *AdmissionPolicyQuery) { q.Character.GUID = 999 }, ""},
		} {
			dbtest.AddAccount(t, d, dbtest.Account{ID: 11, Name: "Conta11" + c.name, Password: "pw"})
			if c.sql != "" {
				mustExec(t, d, c.sql)
			}
			probe := q
			if c.change != nil {
				c.change(&probe)
			}
			p, err := s.ReadAdmissionPolicy(t.Context(), probe)
			if err != nil || !p.CharacterMissing {
				t.Fatalf("%s: %+v, %v", c.name, p, err)
			}
			mustExec(t, d, "UPDATE `players` SET `name` = 'Dono', `deleted` = 0, `world_id` = 0, `account_id` = 10 WHERE `id` = 100")
			mustExec(t, d, "DELETE FROM `accounts` WHERE `id` = 11")
			if missing() {
				t.Fatalf("%s: restored identity still reported missing", c.name)
			}
		}

		// AnyAccount drops the account filter only; GUID zero is not checked.
		mustExec(t, d, "UPDATE `players` SET `account_id` = 10 WHERE `id` = 100")
		q.Character.AccountID = AnyAccount
		if missing() {
			t.Fatal("AnyAccount rejected a live row")
		}
		mustExec(t, d, "UPDATE `players` SET `name` = 'Novo' WHERE `id` = 100")
		if !missing() {
			t.Fatal("AnyAccount hid a rename")
		}
		q.Character.GUID = 0
		if missing() {
			t.Fatal("zero GUID was checked")
		}

		// A missing character does not hide the bans of the same read.
		q.Character = AdmissionRequest{AccountID: 10, GUID: 100, Name: "Dono"}
		addBan(t, d, BanPlayer, 100, uint32(PlayerBanBanishment), 0, 1)
		if p, err := s.ReadAdmissionPolicy(t.Context(), q); err != nil || !p.CharacterMissing || !p.PlayerBanFound {
			t.Fatalf("renamed row with a ban: %+v, %v", p, err)
		}
	})
}
