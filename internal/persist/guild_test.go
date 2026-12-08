// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"math"
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/enums"
)

func TestWarPayout(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		warWorld(t, d)
		if d.Engine() == db.EngineSQLite {
			mustExec(t, d, "ALTER TABLE guilds ADD COLUMN balance INTEGER NOT NULL DEFAULT 0")
		}
		mustExec(t, d, "UPDATE guild_wars SET frags = 2, payment = ? WHERE id = 7", int64(1)<<31)
		failTrigger(t, d, "reject_payout", "UPDATE", "guilds", "NEW.id = 1")
		if res, ok := s.GuildWar(7, enums.WAR_GUILD); ok || res.Ended {
			t.Fatal("war ended after a failed payout")
		}
		wantRows(t, "war after rollback", rows(t, d, "SELECT status, guild_kills FROM guild_wars WHERE id = 7", "status", "guild_kills"),
			"status=1|guild_kills=1")
		wantRows(t, "balance after rollback", rows(t, d, "SELECT balance FROM guilds WHERE id = 1", "balance"), "balance=0")
		mustExec(t, d, "DROP TRIGGER reject_payout")
		if res, ok := s.GuildWar(7, enums.WAR_GUILD); !ok || !res.Ended || res.War.Payment != 1<<31 {
			t.Fatalf("war result = %+v, %t", res, ok)
		}
		if _, ok := s.GuildWar(7, enums.WAR_GUILD); ok {
			t.Fatal("closed war accepted a frag")
		}
		wantRows(t, "balance after close", rows(t, d, "SELECT balance FROM guilds WHERE id = 1", "balance"), "balance=4294967296")
	})
}

func TestWarRejectsOverflow(t *testing.T) {
	s, d := env(t)
	warWorld(t, d)
	mustExec(t, d, "ALTER TABLE guilds ADD COLUMN balance INTEGER NOT NULL DEFAULT 0")
	mustExec(t, d, "UPDATE guilds SET balance = ? WHERE id = 1", int64(math.MaxInt64))
	mustExec(t, d, "UPDATE guild_wars SET frags = 2 WHERE id = 7")
	if _, ok := s.GuildWar(7, enums.WAR_GUILD); ok {
		t.Fatal("war accepted a payout outside SQLite's integer range")
	}
	wantRows(t, "war after overflow", rows(t, d, "SELECT status FROM guild_wars WHERE id = 7", "status"), "status=1")
}

func TestGuildCreationAndMembers(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		houseWorld(t, d)
		if d.Engine() == db.EngineSQLite {
			s = New(guildMySQLSource{d}, testConfig())
		}
		failTrigger(t, d, "reject_membership", "UPDATE", "players", "NEW.id = 101")
		if _, _, ok := s.CreateGuild("Nova", 101); ok {
			t.Fatal("guild created after membership update failed")
		}
		if n := dbtest.Count(t, d, "SELECT COUNT(*) AS n FROM guilds"); n != 2 {
			t.Fatalf("guilds = %d, want 2", n)
		}
		if n := dbtest.Count(t, d, "SELECT COUNT(*) AS n FROM guild_ranks"); n != 6 {
			t.Fatalf("ranks = %d, want 6", n)
		}
		mustExec(t, d, "DROP TRIGGER reject_membership")
		guild, rank, ok := s.CreateGuild("Nova", 101)
		if !ok || guild == 0 || rank == 0 {
			t.Fatal("guild creation retry failed")
		}
		mustExec(t, d, "UPDATE players SET guildnick = 'nick' WHERE id IN (100, 101)")
		if !s.ClearGuildMembers(guild) {
			t.Fatal("clearing members failed")
		}
		wantRows(t, "members", rows(t, d, "SELECT id, rank_id, guildnick FROM players WHERE id IN (100, 101) ORDER BY id", "id", "rank_id", "guildnick"),
			"id=100|rank_id=0|guildnick=nick", "id=101|rank_id=0|guildnick=")
	})
}
