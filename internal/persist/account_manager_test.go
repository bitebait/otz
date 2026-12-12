// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

func TestAccountManagerPersistsCredentialsAndCharacters(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		holder := holderWith(t, nil, map[config.NumberKey]int32{
			config.Encryption: config.EncryptionMD5, config.StartLevel: 10, config.StartMagiclevel: 4,
		})
		s, d := env(t, func(c *Config) { c.Holder, c.WorldID = holder, 7 })
		id := uint32(s.CreateAccount("New Account", "p'wd"))
		if id <= 1 || !s.AccountNameExists("New Account") || s.AccountNameExists("Missing") || s.CreateAccount("New Account", "different") != 0 {
			t.Fatal("creation and existence of account")
		}
		const md5 = enums.ENCRYPTION_MD5
		if a := s.LoadAccount(id, true); a.Password != tools.Encrypt("p'wd", md5, false) {
			t.Fatal("password of the account was not stored with the configured cryptography")
		}
		if !s.SetPassword(id, "new password") || !s.SetRecoveryKey(id, "AAAA-BBBB") ||
			!s.ValidRecoveryKey(id, "AAAA-BBBB") || s.ValidRecoveryKey(id, "AAAA-BBBC") {
			t.Fatal("update of password and key of recovery")
		}
		if a := s.LoadAccount(id, true); a.Password != tools.Encrypt("new password", md5, false) || a.RecoveryKey != tools.Encrypt("AAAA-BBBB", md5, false) {
			t.Fatal("persistence new of the password and key")
		}
		spy := dbtest.NewSpy(d)
		plain := New(spy, Config{})
		const plainKey = "ABC-XYZ"
		if !plain.SetRecoveryKey(id, plainKey) || !plain.ValidRecoveryKey(id, plainKey) {
			t.Fatal("key plain correct")
		}
		spy.Reset()
		if plain.ValidRecoveryKey(id, "OUTRA%_XYZ") {
			t.Error("key different supplied was accepted")
		}
		if d.Engine() == db.EngineSQLite {
			stmts := spy.Statements()
			if len(stmts) != 1 || !strings.HasSuffix(stmts[0].SQL, `LIKE ? ESCAPE '\' LIMIT 1`) ||
				len(stmts[0].Args) != 1 || stmts[0].Args[0] != `OUTRA\%\_XYZ` {
				t.Error("SQLite must escape the wildcards of the supplied key")
			}
		}
		spy.Reset()
		if plain.ValidRecoveryKey(id, "outra\x00chave") || len(spy.Statements()) != 0 {
			t.Error("a key with NUL must be refused before the database is queried")
		}
		in := CharacterCreation{
			AccountID: id, Name: "Hero", Vocation: 2, Sex: 3, TownID: 5, Position: position.New(32000, 32001, 7),
			RookGains: CharacterGains{Health: 5, Mana: 5, Capacity: 10},
			VocGains:  CharacterGains{Health: 10, Mana: 15, Capacity: -5},
		}
		if !s.CreateCharacter(in) || s.CreateCharacter(in) {
			t.Fatal("creation of character and duplicate")
		}
		rec, ok := s.LoadPlayer(in.Name, false)
		if !ok || rec.AccountID != id || rec.WorldID != 7 || rec.Level != 10 || rec.MagLevel != 4 ||
			rec.Experience != 9300 || rec.Sex != 3 || rec.Vocation != 2 || rec.TownID != 5 || rec.LoginPos != in.Position ||
			rec.Health != 205 || rec.HealthMax != 205 || rec.Mana != 65 || rec.ManaMax != 65 || rec.Cap != 460 ||
			rec.LookType != 128 || rec.LookBody != 68 || rec.LookFeet != 76 || rec.LookHead != 78 || rec.LookLegs != 39 {
			t.Errorf("created character: %+v ok=%t", rec, ok)
		}
		holder.Store(withKeys(t, holder.Load(), nil, map[config.NumberKey]int32{config.StartLevel: 0, config.StartMagiclevel: 6}))
		in.Name, in.Sex = "Zero", 2
		in.RookGains.Health = 65535
		if !s.CreateCharacter(in) {
			t.Fatal("config updated")
		}
		if rec, ok := s.LoadPlayer("Zero", false); !ok || rec.Level != 0 || rec.Experience != 0 || rec.MagLevel != 6 ||
			rec.Health != 143 || rec.LookType != 136 {
			t.Errorf("zero level in u32 and gain in u16: %+v ok=%t", rec, ok)
		}
	})
}

func TestDeleteCharacterChecksEligibilityAndClearsReferences(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		houseWorld(t, d)
		never := func(uint32) bool { t.Fatal("the house was verified before the account was confirmed"); return false }
		if _, got := s.DeleteCharacter(999, "Dono", true, never); got != DeleteCharacterOnline {
			t.Errorf("online before the account: %v", got)
		}
		if _, got := s.DeleteCharacter(999, "Dono", false, never); got != DeleteCharacterInternal {
			t.Errorf("different account: %v", got)
		}
		leader := s.GetRankIDByLevel(1, enums.GUILDLEVEL_LEADER)
		mustExec(t, d, "UPDATE players SET rank_id = ? WHERE id = 100", leader)
		if _, got := s.DeleteCharacter(10, "Dono", false, func(guid uint32) bool { return guid == 100 }); got != DeleteCharacterHouse {
			t.Errorf("house before the leadership: %v", got)
		}
		if _, got := s.DeleteCharacter(10, "Dono", false, nil); got != DeleteCharacterLeader {
			t.Errorf("leader: %v", got)
		}
		mustExec(t, d, "INSERT INTO guild_invites (player_id, guild_id) VALUES (103, 2)")
		mustExec(t, d, "INSERT INTO player_viplist (player_id, vip_id) VALUES (101, 103)")
		if guid, got := s.DeleteCharacter(10, "Mundo1", false, nil); guid != 103 || got != DeleteCharacterSuccess {
			t.Fatalf("delete of other world: %d, %v", guid, got)
		}
		if n := dbtest.Count(t, d, "SELECT (SELECT COUNT(*) FROM guild_invites WHERE player_id = 103) + (SELECT COUNT(*) FROM player_viplist WHERE vip_id = 103) AS n"); n != 0 {
			t.Error("delete left invite or entry VIP")
		}
		if n := dbtest.Count(t, d, "SELECT COUNT(*) AS n FROM players WHERE id = 103 AND deleted = 1795348800"); n != 1 {
			t.Error("delete logic with date in seconds")
		}
	})
}
