// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/enums"
)

func TestExpireOnlyMatchingBanRows(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		now := testNow.Unix()
		for _, b := range []struct {
			id, kind     int
			value, param uint32
			expires      int64
		}{
			{1, int(BanIP), 30, MaskAll, now},
			{2, int(BanIP), 30, MaskAll, now + 1},
			{3, int(BanAccount), 10, 100, now - 1},
			{4, int(BanAccount), 10, 100, -1},
			{5, int(BanAccount), 10, 101, now},
			{6, int(BanAccount), 10, 102, now + 1},
			{7, int(BanAccount), 11, 100, now},
		} {
			mustExec(t, d, "INSERT INTO bans (id, type, value, param, expires, added, comment) VALUES (?, ?, ?, ?, ?, 0, '')", b.id, b.kind, b.value, b.param, b.expires)
		}
		if !s.IsIPBanished(30, MaskAll) || !s.IsAccountBanished(10, 100) {
			t.Fatal("a valid ban was hidden by an expired entry")
		}
		wantRows(t, "filtered lookup", rows(t, d, "SELECT id FROM bans WHERE active = 1 ORDER BY id", "id"), "id=2", "id=4", "id=5", "id=6", "id=7")
		if !s.IsAccountBanished(10, 0) || s.IsAccountBanished(11, 100) {
			t.Fatal("account lookup returned the wrong ban state")
		}
		wantRows(t, "active bans", rows(t, d, "SELECT id FROM bans WHERE active = 1 ORDER BY id", "id"), "id=2", "id=4", "id=6")
	})
}

func TestUnknownByteBan(t *testing.T) {
	const now = 1700000000
	forBackends(t, func(t *testing.T, open envFunc) {
		s, d := open(t)
		for i, tc := range []struct {
			name    string
			before  int
			expires int64
			action  enums.ViolationAction
		}{
			{"comum", 0, now + 60, enums.ACTION_BANISHMENT},
			{"final", 1, now + 150, enums.ACTION_BANFINAL},
			{"delecao", 2, -1, enums.ACTION_DELETION},
		} {
			t.Run(tc.name, func(t *testing.T) {
				account := uint32(i + 10)
				dbtest.AddAccount(t, d, dbtest.Account{ID: account, Name: tc.name, Warnings: tc.before, PremDays: 4, LastDay: 111})
				if !s.ApplyUnknownByteBan(account, 100, now, 2, 3, 60, 150) {
					t.Fatal("sanction was rejected")
				}
				if s.ApplyUnknownByteBan(account, 101, now, 2, 3, 60, 150) {
					t.Fatal("an active sanction allowed another character on the account to be banned")
				}
				a := s.LoadAccount(account, true)
				if a.Warnings != int32(tc.before+1) || a.PremiumDays != 4 || a.LastDay != 111 {
					t.Fatalf("unexpected account state after the sanction: %+v", a)
				}
				q := "SELECT `type`, `value`, `param`, `active`, `expires`, `added`, `admin_id`, `reason`, `action`, `comment`, `statement` FROM `bans` WHERE `value` = " + u(account)
				wantRows(t, "sanction", rows(t, d, q, "type", "value", "param", "active", "expires", "added", "admin_id", "reason", "action", "comment", "statement"),
					fmt.Sprintf("type=3|value=%d|param=100|active=1|expires=%d|added=%d|admin_id=0|reason=13|action=%d|comment=Sending unknown packets to the server.|statement=", account, tc.expires, now, tc.action))
			})
		}

		if s.ApplyUnknownByteBan(99, 100, now, 2, 3, 60, 150) {
			t.Fatal("non-existent account received a sanction")
		}
		wantRows(t, "missing account", rows(t, d, "SELECT id FROM bans WHERE value = 99", "id"))

		dbtest.AddAccount(t, d, dbtest.Account{ID: 20, Name: "Expirados"})
		mustExec(t, d, "INSERT INTO bans (type, value, param, expires, added, comment) VALUES (3,20,100,?,0,''), (3,20,101,?,0,''), (3,20,102,0,0,'')", now-1, now)
		if s.ApplyUnknownByteBan(20, 103, now, 2, 3, 60, 150) {
			t.Fatal("expired sanctions hid the permanent sanction")
		}
		mustExec(t, d, "UPDATE bans SET active = 0 WHERE value = 20 AND param = 102")
		if !s.ApplyUnknownByteBan(20, 103, now, 2, 3, 60, 150) {
			t.Fatal("expired sanctions prevented a new sanction")
		}
		wantRows(t, "expiration at the cutoff", rows(t, d, "SELECT param, active FROM bans WHERE value = 20 ORDER BY id", "param", "active"),
			"param=100|active=0", "param=101|active=0", "param=102|active=0", "param=103|active=1")
	})
}

func TestConcurrentSanctionsAndPremium(t *testing.T) {
	forBackends(t, func(t *testing.T, open envFunc) {
		s, d := open(t)
		dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "Concorrente", Warnings: 1, PremDays: 5})
		stale := s.LoadAccount(10, true)
		start := make(chan struct{})
		done := make(chan bool, 2)
		for _, guid := range []uint32{100, 101} {
			go func() {
				<-start
				done <- s.ApplyUnknownByteBan(10, guid, testNow.Unix(), 2, 3, 60, 150)
			}()
		}
		close(start)
		first, second := <-done, <-done
		if first == second {
			t.Fatalf("expected exactly one commit, got %t and %t", first, second)
		}

		s.RemovePremium(stale)
		a := s.LoadAccount(10, true)
		if a.Warnings != 2 || a.PremiumDays != 5 || a.LastDay != uint32(testNow.Unix()) {
			t.Fatalf("premium update overwrote the warning count or failed to update the account: %+v", a)
		}
		wantRows(t, "single sanction", rows(t, d, "SELECT action FROM bans WHERE value = 10", "action"),
			fmt.Sprintf("action=%d", enums.ACTION_BANFINAL))
	})
}

func TestWarningsFailureRollsBack(t *testing.T) {
	forBackends(t, func(t *testing.T, open envFunc) {
		s, d := open(t)
		now := testNow.Unix()
		dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "Rollback", Warnings: 1})
		mustExec(t, d, "INSERT INTO bans (type, value, param, expires, added, comment) VALUES (3,10,100,?,0,'')", now-1)
		if d.Engine() == db.EngineMySQL {
			mustExec(t, d, "CREATE TRIGGER deny_warnings BEFORE UPDATE ON accounts FOR EACH ROW SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = 'warning update failed'")
		} else {
			mustExec(t, d, "CREATE TRIGGER deny_warnings BEFORE UPDATE OF warnings ON accounts BEGIN SELECT RAISE(ABORT, 'warning update failed'); END")
		}
		if s.ApplyUnknownByteBan(10, 101, now, 2, 3, 60, 150) {
			t.Fatal("committed despite failing to write warnings")
		}
		wantRows(t, "rollback of the INSERT and expiration update", rows(t, d, "SELECT param, active FROM bans WHERE value = 10", "param", "active"),
			"param=100|active=1")
		if got := s.LoadAccount(10, true).Warnings; got != 1 {
			t.Fatalf("warnings after rollback: %d", got)
		}
		mustExec(t, d, "DROP TRIGGER deny_warnings")
		if !s.ApplyUnknownByteBan(10, 101, now, 2, 3, 60, 150) {
			t.Fatal("retry was rejected")
		}
	})
}

func TestCommitFailureRollsBackSQLite(t *testing.T) {
	s, d := env(t)
	dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "Commit", Warnings: 1})
	mustExec(t, d, "PRAGMA foreign_keys = ON")
	mustExec(t, d, "CREATE TABLE commit_parent (id INTEGER PRIMARY KEY)")
	mustExec(t, d, "CREATE TABLE commit_child (id INTEGER REFERENCES commit_parent(id) DEFERRABLE INITIALLY DEFERRED)")
	mustExec(t, d, "CREATE TRIGGER deny_commit AFTER UPDATE OF warnings ON accounts BEGIN INSERT INTO commit_child VALUES (1); END")
	if s.ApplyUnknownByteBan(10, 100, testNow.Unix(), 2, 3, 60, 150) {
		t.Fatal("reported success after a failed commit")
	}
	wantRows(t, "rolled-back sanction", rows(t, d, "SELECT id FROM bans WHERE value = 10", "id"))
	if got := s.LoadAccount(10, true).Warnings; got != 1 {
		t.Fatalf("warnings after failed commit: %d", got)
	}
	mustExec(t, d, "INSERT INTO commit_parent VALUES (1)")
	if !s.ApplyUnknownByteBan(10, 100, testNow.Unix(), 2, 3, 60, 150) {
		t.Fatal("retry was rejected")
	}
}

func TestIgnoredWriteRollsBackSQLite(t *testing.T) {
	s, d := env(t)
	dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "Ignorado", Warnings: 1})
	for _, operation := range []string{"INSERT ON bans", "UPDATE OF warnings ON accounts"} {
		t.Run(operation, func(t *testing.T) {
			mustExec(t, d, "CREATE TRIGGER ignored BEFORE "+operation+" BEGIN SELECT RAISE(IGNORE); END")
			defer mustExec(t, d, "DROP TRIGGER ignored")
			if s.ApplyUnknownByteBan(10, 100, testNow.Unix(), 2, 3, 60, 150) {
				t.Fatal("reported success after an ignored write")
			}
			wantRows(t, "no sanction", rows(t, d, "SELECT id FROM bans WHERE value = 10", "id"))
			if got := s.LoadAccount(10, true).Warnings; got != 1 {
				t.Fatalf("warnings after an ignored write: %d", got)
			}
		})
	}
}

func TestBanClockWidth(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t, func(c *Config) {
			c.Clock = func() time.Time { return time.Unix(1<<31, 0) }
		})
		addHeroPlayer(t, d)
		if !s.AddAccountBanishment(10, math.MaxInt32-1, 0, 0, "", 0, 0, "") {
			t.Fatal("failed to create the ban fixture")
		}
		if s.IsAccountBanished(10, 0) {
			t.Error("expired ban blocks the account after 2038")
		}
		if got := s.GetBanList(BanAccount, 10, 0); len(got) != 0 {
			t.Errorf("the ban list did not use the full timestamp: %+v", got)
		}
	})
}

func TestClearExpiredBans(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		now := testNow.Unix()
		for _, expiry := range []int64{now - 1, now, now + 1, -1} {
			mustExec(t, d, "INSERT INTO bans (type, value, expires, added, comment) VALUES (?, 10, ?, ?, '')", BanAccount, expiry, now)
		}
		if !s.ClearTemporials() {
			t.Fatal("clearing expired bans failed")
		}
		wantRows(t, "active ban dates", rows(t, d, "SELECT expires FROM bans WHERE active = 1 ORDER BY expires", "expires"),
			"expires=-1", "expires="+itoa64(now+1))
	})
}
