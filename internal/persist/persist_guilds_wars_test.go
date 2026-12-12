// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/enums"
)

func TestGetGuildIDByName(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		houseWorld(t, d)
		if id, ok := s.GetGuildIDByName("Clan"); !ok || id != 1 {
			t.Errorf("Clan = %d %v", id, ok)
		}
		if id, ok := s.GetGuildIDByName("cLaN"); !ok || id != 1 {
			t.Errorf("case = %d %v", id, ok)
		}
		for _, n := range []string{"", "Outro", "Cla", "x' OR '1'='1"} {
			if id, ok := s.GetGuildIDByName(n); ok {
				t.Errorf("GetGuildIDByName(%q) = %d", n, id)
			}
		}
		s1 := New(d, Config{WorldID: 1})
		if id, ok := s1.GetGuildIDByName("Clan"); !ok || id != 2 {
			t.Errorf("world 1: %d %v", id, ok)
		}
	})
}

func TestGetGuildNameByID(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		_, d := env(t)
		houseWorld(t, d)
		mustExec(t, d, "UPDATE `guilds` SET `name` = ? WHERE `id` = 2", "Clã do outro mundo")
		spy := dbtest.NewSpy(d)
		var calls []dbtest.Statement
		for _, c := range []struct {
			world int32
			id    uint32
			name  string
			ok    bool
		}{
			{0, 1, "Clan", true},
			{0, 2, "", false},
			{1, 1, "", false},
			{1, 2, "Clã do outro mundo", true},
			{0, 99, "", false},
		} {
			s := New(spy, Config{WorldID: c.world})
			spy.Reset() // layout detection is not part of the asserted SQL
			if name, ok := s.GetGuildNameByID(c.id); name != c.name || ok != c.ok {
				t.Errorf("world %d, guild %d: name=%q, ok=%t, want %q, %t", c.world, c.id, name, ok, c.name, c.ok)
			}
			calls = append(calls, spy.Statements()...)
		}
		const literal = "SELECT `name` FROM `guilds` WHERE `id` = 1 AND `world_id` = 0 LIMIT 1"
		if len(calls) != 5 || calls[0].Kind != "store" || calls[0].SQL != literal {
			t.Errorf("queries = %v, want literal %q in the first query", calls, literal)
		}
	})
}

func TestGetRankIDByName(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		houseWorld(t, d)
		rankOf := func(guild, level int) uint32 { return rankID(t, d, guild, level) }
		for _, c := range []struct {
			guild uint32
			name  string
			want  uint32
		}{
			{1, "Leader", rankOf(1, 3)}, {1, "vice-leader", rankOf(1, 2)}, {1, "MEMBER", rankOf(1, 1)},
			{2, "Leader", rankOf(2, 3)},
			{1, "Chief", 0}, {1, "", 0}, {99, "Leader", 0}, {1, "x' OR '1'='1", 0},
		} {
			if got := s.GetRankIDByName(c.guild, c.name); got != c.want {
				t.Errorf("GetRankIDByName(%d, %q) = %d, want %d", c.guild, c.name, got, c.want)
			}
		}
		if rankOf(1, 3) == rankOf(2, 3) || rankOf(1, 3) == 0 {
			t.Error("fixture does not have distinct ranks")
		}
	})
}

func warWorld(t *testing.T, d db.DB) {
	t.Helper()
	houseWorld(t, d)
	mustExec(t, d, "INSERT INTO `guild_wars` (`id`, `guild_id`, `enemy_id`, `begin`, `end`, `frags`, `payment`, `guild_kills`, `enemy_kills`, `status`) VALUES (7, 1, 2, 1, 0, 3, 1000, 1, 1, 1)")
}

func killsOf(t *testing.T, d db.DB) []string {
	t.Helper()
	return rows(t, d, "SELECT `guild_id`, `war_id`, `death_id` FROM `guild_kills` ORDER BY `id`", "guild_id", "war_id", "death_id")
}

func TestGuildWar(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		warWorld(t, d)
		// The fixture imports the original schema, which has no guild balance.
		// Startup adds the column before a war can credit it.
		if d.Engine() == db.EngineSQLite {
			if err := db.NewManager(d, db.ManagerConfig{Encryption: db.EncryptionPlain}, slog.New(slog.DiscardHandler)).Startup(false); err != nil {
				t.Fatalf("startup: %v", err)
			}
		}

		spy := dbtest.NewSpy(d)
		guarded := New(spy, testConfig())
		spy.Reset() // layout detection is not part of the asserted SQL
		for _, side := range []WarType{-1, 2} {
			if _, ok := guarded.GuildWar(7, side); ok || len(spy.Statements()) != 0 {
				t.Fatalf("invalid side %d should return false without querying the database", side)
			}
		}

		res, ok := s.GuildWar(7, enums.WAR_GUILD)
		if !ok || res.Ended || res.War.Frags != [2]uint16{2, 1} || res.War.Limit != 3 || res.War.Payment != 1000 ||
			res.War.IDs != [2]uint32{1, 2} || res.War.Names != [2]string{"Clan", "Clan"} || res.War.Type != enums.WAR_GUILD || res.War.Status != 1 {
			t.Fatalf("unexpected result without an end time: %+v ok=%t", res, ok)
		}
		wantRows(t, "saved kill counts", rows(t, d, "SELECT `guild_kills`, `enemy_kills`, `status` FROM `guild_wars` WHERE `id` = 7", "guild_kills", "enemy_kills", "status"), "guild_kills=2|enemy_kills=1|status=1")

		res, ok = guarded.GuildWar(7, enums.WAR_GUILD)
		var writes []string
		for _, st := range spy.Statements() {
			if st.Kind == "exec" && !strings.HasSuffix(st.SQL, "WHERE 0") {
				if !st.InTx {
					t.Errorf("guild war write ran outside the transaction: %s", st)
				}
				writes = append(writes, st.SQL)
			}
		}
		if len(writes) != 2 || !strings.Contains(writes[0], "`status` = 5") || !strings.Contains(writes[1], "`balance` + 2000") {
			t.Errorf("unexpected war settlement and payment order: %q", writes)
		}
		if !ok || !res.Ended || res.War.Frags != [2]uint16{3, 1} {
			t.Fatalf("ending the war: %+v ok=%t", res, ok)
		}
		wantRows(t, "end time", rows(t, d, "SELECT `guild_kills`, `enemy_kills`, `status`, `end` FROM `guild_wars` WHERE `id` = 7", "guild_kills", "enemy_kills", "status", "end"), "guild_kills=3|enemy_kills=1|status=5|end="+itoa64(testNow.Unix()))
		wantRows(t, "guild 1 balance", rows(t, d, "SELECT `balance` FROM `guilds` WHERE `id` = 1", "balance"), "balance=2000")

		if _, ok := s.GuildWar(99, enums.WAR_GUILD); ok {
			t.Error("missing guild war should return ok=false")
		}

		mustExec(t, d, "UPDATE `guild_wars` SET `status` = 1, `end` = 5, `guild_kills` = 0, `enemy_kills` = 0, `frags` = 9 WHERE `id` = 7")
		res, ok = s.GuildWar(7, enums.WAR_ENEMY)
		if !ok || !res.Ended || res.War.Frags != [2]uint16{0, 1} {
			t.Errorf("war with expired deadline: %+v ok=%t", res, ok)
		}
		wantRows(t, "winning guild balance (enemy)", rows(t, d, "SELECT `balance` FROM `guilds` WHERE `id` = 2", "balance"), "balance=2000")

		mustExec(t, d, "UPDATE `guild_wars` SET `status` = 1, `end` = ?, `guild_kills` = 65535, `enemy_kills` = 0, `frags` = 9 WHERE `id` = 7", testNow.Unix()+100)
		res, ok = s.GuildWar(7, enums.WAR_GUILD)
		if !ok || res.Ended || res.War.Frags != [2]uint16{0, 0} {
			t.Errorf("frags[type]++ as uint16: %+v ok=%t", res, ok)
		}
		wantRows(t, "persisted 16-bit wraparound", rows(t, d, "SELECT `guild_kills` FROM `guild_wars` WHERE `id` = 7", "guild_kills"), "guild_kills=0")
	})
}

// Only the SQLite schema accepts a negative payment.
func TestGuildWarRejectsNegativePayment(t *testing.T) {
	_, d := env(t)
	warWorld(t, d)
	mustExec(t, d, "UPDATE `guild_wars` SET `payment` = -1, `guild_kills` = 2 WHERE `id` = 7")
	spy := dbtest.NewSpy(d)
	res, ok := New(spy, testConfig()).GuildWar(7, enums.WAR_GUILD)
	if ok || res.Ended {
		t.Fatalf("%+v ok=%t", res.War, ok)
	}
	for _, st := range spy.Statements() {
		if st.Kind == "exec" && !strings.HasSuffix(st.SQL, "WHERE 0") {
			t.Errorf("negative payment triggered a write: %s", st)
		}
	}
	wantRows(t, "unchanged guild war", rows(t, d, "SELECT status, guild_kills FROM guild_wars WHERE id = 7", "status", "guild_kills"), "status=1|guild_kills=2")
}

func TestPlayerDeathGuildKill(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		_, d := env(t)
		sqlite := d.Engine() == db.EngineSQLite
		warWorld(t, d)
		spy := dbtest.NewSpy(d)
		s := New(spy, testConfig())
		killers := []DeathKiller{{PlayerGUID: 101, Last: true, WarID: 7}, {Environment: "rat"}}

		ok, fragSaved := s.PlayerDeath(100, 20, testNow.Unix(), killers, &GuildKill{GuildID: 1, WarID: 7})
		if !ok || !fragSaved {
			t.Fatalf("war kill: ok=%t fragSaved=%t, want true, true", ok, fragSaved)
		}
		deaths := rows(t, d, "SELECT `id` FROM `player_deaths`", "id")
		if len(deaths) != 1 {
			t.Fatalf("player_deaths: got %d rows, want 1", len(deaths))
		}
		deathID := strings.TrimPrefix(deaths[0], "id=")
		wantRows(t, "guild_kills", killsOf(t, d), "guild_id=1|war_id=7|death_id="+deathID)

		got := strings.Join(spyStrings(spy.Statements()), "\n")
		got = strings.TrimSuffix(got, "\ntx.rollback")
		gotL := strings.Split(got, "\n")
		n := len(gotL)
		if n < 4 || !strings.HasPrefix(gotL[n-2], "tx.exec INSERT INTO `guild_kills` (`guild_id`, `war_id`, `death_id`) VALUES (?, ?, ?)") || gotL[n-1] != "tx.commit" ||
			!strings.HasPrefix(gotL[n-3], "tx.exec INSERT INTO `environment_killers`") {
			t.Errorf("SQL statement order: %q", gotL)
		}

		mustExec(t, d, "DELETE FROM `guild_kills`")
		ok, fragSaved = s.PlayerDeath(100, 20, testNow.Unix()+1, killers, &GuildKill{})
		if !ok || fragSaved != sqlite {
			t.Errorf("(0,0): ok=%t fragSaved=%t, want true, %t", ok, fragSaved, sqlite)
		}
		if sqlite {
			if k := killsOf(t, d); len(k) != 1 || !strings.HasPrefix(k[0], "guild_id=0|war_id=0|death_id=") {
				t.Errorf("SQLite should accept (0,0,deathId): %v", k)
			}
		} else if k := killsOf(t, d); len(k) != 0 {
			t.Errorf("MySQL should reject (0,0,deathId) on the foreign key: %v", k)
		}
		if n := dbtest.Count(t, d, "SELECT COUNT(*) AS `n` FROM `player_deaths`"); n != 2 {
			t.Errorf("processing the death should continue: %d deaths", n)
		}

		mustExec(t, d, "DELETE FROM `guild_kills`")
		if ok, fragSaved = s.PlayerDeath(100, 20, testNow.Unix()+2, killers, nil); !ok || fragSaved || len(killsOf(t, d)) != 0 {
			t.Errorf("nil frag: ok=%t fragSaved=%t, want true, false and no guild kill", ok, fragSaved)
		}
		if n := dbtest.Count(t, d, "SELECT COUNT(*) AS `n` FROM `player_deaths`"); n != 3 {
			t.Errorf("nil frag: got %d deaths, want 3", n)
		}

		failTrigger(t, d, "kill_fail", "INSERT", "killers", "NEW.final_hit = 0")
		before := dbtest.Count(t, d, "SELECT COUNT(*) AS `n` FROM `player_deaths`")
		if ok, fragSaved = s.PlayerDeath(100, 20, testNow.Unix()+3, killers, &GuildKill{GuildID: 1, WarID: 7}); ok || fragSaved {
			t.Errorf("failed killers INSERT: ok=%t fragSaved=%t, want false, false", ok, fragSaved)
		}
		if n := dbtest.Count(t, d, "SELECT COUNT(*) AS `n` FROM `player_deaths`"); n != before || len(killsOf(t, d)) != 0 {
			t.Errorf("rollback: %d deaths (previously %d), guild kills %v", n, before, killsOf(t, d))
		}
	})
}

func TestPlayerDeathGuildKillCommitFails(t *testing.T) {
	s, d := env(t)
	warWorld(t, d)
	mustExec(t, d, "CREATE TRIGGER `commit_fail` BEFORE INSERT ON `guild_kills` BEGIN SELECT RAISE(ROLLBACK, 'test failure'); END;")
	ok, fragSaved := s.PlayerDeath(100, 20, testNow.Unix(), []DeathKiller{{PlayerGUID: 101, Last: true, WarID: 7}}, &GuildKill{GuildID: 1, WarID: 7})
	if ok || fragSaved {
		t.Errorf("failed commit: ok=%t fragSaved=%t, want false, false", ok, fragSaved)
	}
	if n := dbtest.Count(t, d, "SELECT COUNT(*) AS `n` FROM `player_deaths`"); n != 0 {
		t.Errorf("failed commit: got %d deaths, want 0", n)
	}
	wantRows(t, "guild_kills", killsOf(t, d))
}

func TestPlayerDeathGuildKillInsertFails(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		warWorld(t, d)
		failTrigger(t, d, "fail_guild_kill", "INSERT", "guild_kills", "")
		ok, fragSaved := s.PlayerDeath(100, 20, testNow.Unix(), []DeathKiller{{PlayerGUID: 101, Last: true, WarID: 7}}, &GuildKill{GuildID: 1, WarID: 7})
		if !ok || fragSaved {
			t.Errorf("failed guild_kills INSERT: ok=%t fragSaved=%t, want true, false", ok, fragSaved)
		}
		if n := dbtest.Count(t, d, "SELECT COUNT(*) AS `n` FROM `player_deaths`"); n != 1 {
			t.Errorf("failed guild_kills INSERT: got %d deaths, want 1", n)
		}
		wantRows(t, "guild_kills", killsOf(t, d))
	})
}

// setSQLMode changes the server default for new connections and restores it at test cleanup.
func setSQLMode(t *testing.T, mode string) {
	t.Helper()
	admin, err := db.Open(mysqlOptions(t))
	if err != nil {
		t.Fatal(err)
	}
	r, _ := admin.StoreQuery("SELECT @@GLOBAL.sql_mode AS `m`")
	old := ""
	if r != nil {
		old = r.String("m")
		r.Close()
	}
	if err := admin.Query("SET GLOBAL sql_mode = '" + mode + "'"); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = admin.Query("SET GLOBAL sql_mode = '" + old + "'")
		admin.Close()
	})
}

func forGuildSQLModes(t *testing.T, sqliteOK bool, body func(*testing.T, *store, db.Source, bool)) {
	t.Helper()
	t.Run("sqlite", func(t *testing.T) {
		s, d := env(t)
		body(t, s, d, sqliteOK)
	})
	for _, c := range []struct {
		name, mode string
		wantOK     bool
	}{
		{"MySQL strict mode", "STRICT_TRANS_TABLES", false},
		{"MySQL with empty sql_mode", "", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			setSQLMode(t, c.mode)
			s, d := mysqlEnv(t)
			body(t, s, d, c.wantOK)
		})
	}
}

func TestCreateGuild(t *testing.T) {
	body := func(t *testing.T, s *store, d db.Source, wantOK bool) {
		houseWorld(t, d)
		guildID, rankID, ok := s.CreateGuild("Novo", 101)
		n := dbtest.Count(t, d, "SELECT COUNT(*) AS `n` FROM `guilds` WHERE `name` = 'Novo'")
		if !wantOK {
			if ok || guildID != 0 || rankID != 0 || n != 0 {
				t.Errorf("missing checkdata should cause failure: %d %d %t, %d rows", guildID, rankID, ok, n)
			}
			wantRows(t, "owner rank", rows(t, d, "SELECT `rank_id` FROM `players` WHERE `id` = 101", "rank_id"), "rank_id=0")
			return
		}
		if !ok || guildID == 0 || rankID == 0 || n != 1 {
			t.Fatalf("CreateGuild: %d %d %t, %d rows", guildID, rankID, ok, n)
		}
		wantRows(t, "guild", rows(t, d, "SELECT `name`, `ownerid`, `checkdata`, `world_id`, `motd` FROM `guilds` WHERE `id` = "+u(guildID), "name", "ownerid", "checkdata", "world_id", "motd"),
			"name=Novo|ownerid=101|checkdata=0|world_id=0|motd="+createGuildMotd)
		wantRows(t, "owner receives the level 3 rank", rows(t, d, "SELECT `r`.`level` AS `lv`, `p`.`rank_id` AS `rid` FROM `players` p, `guild_ranks` r WHERE `p`.`id` = 101 AND `r`.`id` = `p`.`rank_id`", "lv", "rid"), "lv=3|rid="+u(rankID))
		if n := dbtest.Count(t, d, "SELECT COUNT(*) AS `n` FROM `guild_ranks` WHERE `guild_id` = "+u(guildID)); n != 3 {
			t.Errorf("ranks inserted by the trigger = %d", n)
		}
	}
	forBackends(t, func(t *testing.T, open envFunc) {
		s, d := open(t)
		body(t, s, d, d.Engine() == db.EngineMySQL)
	})
	t.Run("mysql SQL without server", func(t *testing.T) {
		_, d := env(t)
		body(t, New(guildMySQLSource{d}, testConfig()), d, true)
	})
}

type guildMySQLSource struct{ db.Source }

func (guildMySQLSource) Engine() db.Engine { return db.EngineMySQL }

func TestCreateGuildWithoutCheckDataColumn(t *testing.T) {
	_, d := env(t)
	houseWorld(t, d)
	mustExec(t, d, "ALTER TABLE `guilds` DROP COLUMN `checkdata`")
	s := New(guildMySQLSource{d}, testConfig())
	if guild, rank, ok := s.CreateGuild("Novo", 101); !ok || guild == 0 || rank == 0 {
		t.Fatalf("CreateGuild without checkdata column = %d, %d, %t", guild, rank, ok)
	}
}

func TestIOGuildStore(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		houseWorld(t, d)

		if n, ok := s.GetGuildByID(1); !ok || n != "Clan" {
			t.Errorf("GetGuildByID(1) = %q, %t", n, ok)
		}
		if _, ok := s.GetGuildByID(2); ok {
			t.Error("guild 2 belongs to world 1")
		}
		if o, ok := s.SwapGuildIDToOwner(1); !ok || o != 100 {
			t.Errorf("SwapGuildIDToOwner = %d, %t", o, ok)
		}
		if _, ok := s.SwapGuildIDToOwner(2); ok {
			t.Error("SwapGuildIDToOwner found a guild from another world")
		}
		if !s.GuildExists(1) || s.GuildExists(2) || s.GuildExists(99) {
			t.Error("GuildExists")
		}
		leader, vice, member := s.GetRankIDByLevel(1, enums.GUILDLEVEL_LEADER), s.GetRankIDByLevel(1, enums.GUILDLEVEL_VICE), s.GetRankIDByLevel(1, enums.GUILDLEVEL_MEMBER)
		if leader == 0 || vice == 0 || member == 0 || leader == vice || vice == member || s.GetRankIDByLevel(1, enums.GUILDLEVEL_NONE) != 0 {
			t.Fatalf("ranks: %d %d %d", leader, vice, member)
		}
		wantRows(t, "rank created by the trigger", rows(t, d, "SELECT `name` FROM `guild_ranks` WHERE `id` = "+u(leader), "name"), "name=Leader")
		if id, name, ok := s.GetRankEx(0, 1, enums.GUILDLEVEL_VICE); !ok || id != vice || name != "Vice-Leader" {
			t.Errorf("GetRankEx(0) = %d %q %t", id, name, ok)
		}
		if id, name, ok := s.GetRankEx(member, 1, enums.GUILDLEVEL_MEMBER); !ok || id != member || name != "Member" {
			t.Errorf("GetRankEx(id) = %d %q %t", id, name, ok)
		}
		if _, _, ok := s.GetRankEx(member, 1, enums.GUILDLEVEL_LEADER); ok {
			t.Error("GetRankEx accepted an ID from a different level")
		}

		if r, n, ok := s.JoinGuild(101, 1); !ok || r != member || n != "Clan" {
			t.Fatalf("JoinGuild = %d %q %t", r, n, ok)
		}
		if _, _, ok := s.JoinGuild(101, 99); ok {
			t.Error("JoinGuild succeeded for a guild with no rank")
		}
		if !s.HasGuild(101) || s.HasGuild(100) || s.HasGuild(9999) {
			t.Error("HasGuild")
		}
		if s.GetRank(101) != "Member" || s.GetRank(100) != "" || s.GetGuildIDByGUID(101) != 1 || s.GetGuildIDByGUID(100) != 0 ||
			s.GetGuildLevel(101) != enums.GUILDLEVEL_MEMBER || s.GetGuildLevel(100) != enums.GUILDLEVEL_NONE {
			t.Error("unexpected result from GetRank, GetGuildIDByGUID or GetGuildLevel")
		}
		if !s.SetGuildLevel(101, enums.GUILDLEVEL_VICE) || s.GetGuildLevel(101) != enums.GUILDLEVEL_VICE {
			t.Error("SetGuildLevel")
		}
		if s.SetGuildLevel(100, enums.GUILDLEVEL_VICE) {
			t.Error("SetGuildLevel should find no rank when the player has no guild")
		}
		if !s.SetGuildNick(101, "Nick 'a' \\") {
			t.Error("SetGuildNick")
		}
		wantRows(t, "guildnick", rows(t, d, "SELECT `guildnick` FROM `players` WHERE `id` = 101", "guildnick"), "guildnick=Nick 'a' \\")
		if id, ok := s.ChangeRank(1, "Member", "Soldado"); !ok || id != member {
			t.Errorf("ChangeRank = %d %t", id, ok)
		}
		if _, ok := s.ChangeRank(1, "Nada", "x"); ok {
			t.Error("ChangeRank succeeded for a missing rank")
		}
		if !s.UpdateOwnerID(1, 101) {
			t.Error("UpdateOwnerID")
		}
		if o, _ := s.SwapGuildIDToOwner(1); o != 101 {
			t.Errorf("owner = %d", o)
		}
		if !s.SetMotd(1, "Olá 'mundo'") || s.GetMotd(1) != "Olá 'mundo'" || s.GetMotd(99) != "" {
			t.Error("SetMotd/GetMotd")
		}

		if s.IsInvited(1, 100) || !s.InvitePlayer(1, 100) || !s.IsInvited(1, 100) {
			t.Error("unexpected invitation state")
		}
		if s.InvitePlayer(1, 100) {
			t.Error("duplicate invite should violate the UNIQUE constraint")
		}
		if !s.RevokeInvite(1, 100) || s.IsInvited(1, 100) {
			t.Error("RevokeInvite")
		}

		id, ok := s.GetGuildIDByName("Cla_")
		if ok || id != 0 {
			t.Errorf("GetGuildIDByName treated _ as a wildcard: %d %t", id, ok)
		}
		if r := s.GetRankIDByName(1, "Vice-Lea_er"); r != 0 {
			t.Errorf("GetRankIDByName treated _ as a wildcard: %d", r)
		}

		mustExec(t, d, "UPDATE `players` SET `rank_id` = ?, `guildnick` = 'x' WHERE `id` = 102", vice)
		if !s.ResetGuildInformation(102) || !s.ResetGuildInformation(101) {
			t.Error("ResetGuildInformation")
		}
		wantRows(t, "player 101 guild data cleared", rows(t, d, "SELECT `rank_id`, `guildnick` FROM `players` WHERE `id` = 101", "rank_id", "guildnick"), "rank_id=0|guildnick=")
		wantRows(t, "deleted player was left intact", rows(t, d, "SELECT `rank_id`, `guildnick` FROM `players` WHERE `id` = 102", "rank_id", "guildnick"), "rank_id="+u(vice)+"|guildnick=x")
	})
}

// The original UPDATE uses AND inside the rank_id assignment, as an expression.
func TestDisbandGuildStore(t *testing.T) {
	setup := func(t *testing.T, d db.DB) {
		houseWorld(t, d)
		mustExec(t, d, "UPDATE `players` SET `rank_id` = (SELECT `id` FROM `guild_ranks` WHERE `guild_id` = 1 AND `level` = 3), `guildnick` = 'L' WHERE `id` = 100")
		mustExec(t, d, "UPDATE `players` SET `rank_id` = (SELECT `id` FROM `guild_ranks` WHERE `guild_id` = 1 AND `level` = 1), `guildnick` = 'M' WHERE `id` = 101")
		mustExec(t, d, "INSERT INTO `guild_invites` (`player_id`, `guild_id`) VALUES (102, 1)")
	}
	body := func(t *testing.T, s *store, d db.Source, _ bool) {
		setup(t, d)

		failTrigger(t, d, "guild_delete_fail", "DELETE", "guilds", "")
		if !s.ClearGuildMembers(1) {
			t.Fatal("ClearGuildMembers should succeed before DELETE")
		}
		wantRows(t, "members with guild data cleared", rows(t, d, "SELECT `id`, `rank_id`, `guildnick` FROM `players` WHERE `id` IN (100, 101) ORDER BY `id`", "id", "rank_id", "guildnick"),
			"id=100|rank_id=0|guildnick=", "id=101|rank_id=0|guildnick=")
		if !s.GuildExists(1) || !s.IsInvited(1, 102) || s.GetRankIDByLevel(1, enums.GUILDLEVEL_LEADER) == 0 {
			t.Error("guild, invite, and rank should exist when in-memory state changes")
		}
		spy := dbtest.NewSpy(d)
		disband := New(spy, testConfig())
		spy.Reset() // layout detection is not part of the asserted SQL
		ok := disband.DisbandGuild(1)
		statements := spy.Statements()
		if ok || len(statements) != 3 || statements[2].Kind != "rollback" || !s.GuildExists(1) {
			t.Error("failure of the first DELETE should preserve the guild and prevent later DELETEs")
		}
		mustExec(t, d, "DROP TRIGGER `guild_delete_fail`")

		if !s.DisbandGuild(1) {
			t.Error("all three DELETEs should succeed")
		}
		if n := dbtest.Count(t, d, "SELECT (SELECT COUNT(*) FROM `guilds` WHERE `id` = 1) + (SELECT COUNT(*) FROM `guild_ranks` WHERE `guild_id` = 1) + (SELECT COUNT(*) FROM `guild_invites` WHERE `guild_id` = 1) AS `n`"); n != 0 {
			t.Errorf("%d guild rows remained", n)
		}

		if !s.ClearGuildMembers(99) || !s.DisbandGuild(99) {
			t.Error("dissolving a missing guild should succeed")
		}
	}
	forGuildSQLModes(t, true, body)
}

func TestGuildRankAndInvites(t *testing.T) {
	s, d := env(t)
	world(t, s, d)

	rec := fullRecord()
	rec.GuildID, rec.GuildLevel, rec.GuildNick = 1, enums.GUILDLEVEL_LEADER, "Captain"
	rec.GuildInvites = []uint32{2}
	if !s.SavePlayer(&rec, false, false) {
		t.Fatal("save")
	}
	got, _ := s.LoadPlayer("Heroi", false)
	if got.RankID != rankID(t, d, 1, 3) || got.GuildNick != "Captain" || got.GuildLevel != enums.GUILDLEVEL_LEADER || got.RankName != "Leader" {
		t.Errorf("guild = %d %q %v %q", got.RankID, got.GuildNick, got.GuildLevel, got.RankName)
	}
	if got.GuildInvites != nil {
		t.Errorf("invites should not be queried for a player with a rank: %v", got.GuildInvites)
	}
	if n := dbtest.Count(t, d, "SELECT COUNT(*) AS `n` FROM `guild_invites` WHERE `player_id` = 100"); n != 1 {
		t.Errorf("saved invites = %d", n)
	}

	rec.GuildID, rec.GuildLevel, rec.GuildNick, rec.GuildInvites = 0, enums.GUILDLEVEL_NONE, "", []uint32{1, 2}
	if !s.SavePlayer(&rec, false, false) {
		t.Fatal("save 2")
	}
	got, _ = s.LoadPlayer("Heroi", false)
	if got.RankID != 0 || got.GuildID != 0 || got.GuildName != "" || len(got.Wars) != 0 {
		t.Errorf("unexpected record for a player without a guild: %+v", got)
	}
	if !reflect.DeepEqual(got.GuildInvites, []uint32{1, 2}) {
		t.Errorf("invites = %v", got.GuildInvites)
	}

	s2, d2 := env(t, func(c *Config) { c.IngameGuildManagement = false })
	world(t, s2, d2)
	rec = fullRecord()
	rec.GuildID, rec.GuildLevel, rec.GuildNick, rec.GuildInvites = 1, enums.GUILDLEVEL_LEADER, "x", []uint32{2}
	mustExec(t, d2, "UPDATE `players` SET `guildnick` = 'antigo', `rank_id` = 2 WHERE `id` = 100")
	mustExec(t, d2, "INSERT INTO `guild_invites` (`player_id`, `guild_id`) VALUES (100, 2)")
	if !s2.SavePlayer(&rec, false, false) {
		t.Fatal("save 3")
	}
	if n := dbtest.Count(t, d2, "SELECT COUNT(*) AS `n` FROM `players` WHERE `id` = 100 AND `guildnick` = 'antigo' AND `rank_id` = 2"); n != 1 {
		t.Error("guildnick or rank_id changed with IngameGuildManagement disabled")
	}
	if n := dbtest.Count(t, d2, "SELECT COUNT(*) AS `n` FROM `guild_invites`"); n != 1 {
		t.Errorf("invites = %d", n)
	}
	mustExec(t, d2, "UPDATE `players` SET `rank_id` = 0 WHERE `id` = 100")
	if g, _ := s2.LoadPlayer("Heroi", false); g.GuildInvites != nil {
		t.Errorf("invites were loaded with guild management disabled: %v", g.GuildInvites)
	}
}
