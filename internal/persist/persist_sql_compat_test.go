// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

type batchFake struct {
	db.DB
	stmts []string
	args  [][]any
	fail  map[int]bool
}

func (f *batchFake) MultiInsert() bool            { return true }
func (f *batchFake) EscapeString(s string) string { return "'" + s + "'" }
func (f *batchFake) EscapeBlob(b []byte) string   { return "'" + string(b) + "'" }
func (f *batchFake) Exec(q string, a ...any) (db.ExecResult, error) {
	n := len(f.stmts)
	f.stmts = append(f.stmts, q)
	f.args = append(f.args, a)
	if f.fail[n] {
		return nil, errors.New("simulated failure")
	}
	return nil, nil
}

func rowsIn(sql string) int { return strings.Count(sql, "(?") }

// The incoming row flushes the prior batch only when it already exceeds 8192 bytes.
func TestInserterByteBoundary(t *testing.T) {
	run := func(texts ...string) []int {
		f := &batchFake{}
		ins := newInserter(f, "INSERT INTO t (a) VALUES ")
		for _, v := range texts {
			if !ins.add(v) {
				t.Fatalf("add(%.10q) failed", v)
			}
		}
		if !ins.flush() {
			t.Fatal("flush failed")
		}
		var per []int
		for _, s := range f.stmts {
			per = append(per, rowsIn(s))
		}
		return per
	}
	eq := func(got, want []int, label string) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s: batches %v, want %v", label, got, want)
		}
		for i := range got {
			if got[i] != want[i] {
				t.Fatalf("%s: batches %v, want %v", label, got, want)
			}
		}
	}
	x := func(k int) string { return strings.Repeat("x", k) }

	eq(run(x(8188), "y"), []int{2}, "batch of 8192 bytes does not flush")

	eq(run(x(8189), "y"), []int{1, 1}, "batch of 8193 bytes flushes before the second row")

	eq(run(x(4092), x(4092), "z"), []int{2, 1}, "separator comma counts toward the limit")

	eq(run(x(4092), x(4091), "z"), []int{3}, "batch of 8192 bytes including the comma does not flush")

	eq(run(x(9000), "a", "b"), []int{1, 2}, "new buffer starts with the incoming row")
}

// A leading NUL and an empty value both count as an empty legacy literal.
func TestInserterRowTextLen(t *testing.T) {
	ins := newInserter(&batchFake{}, "")
	cases := []struct {
		name string
		row  []any
		want int
	}{
		{"integers", []any{int64(7), uint32(4000000000), int(-12)}, 2 + 1 + 2 + 10 + 2 + 3},
		{"text", []any{"abc"}, 2 + 5},
		{"empty text", []any{""}, 2 + 2},
		{"text with leading NUL", []any{"\x00abcdef"}, 2 + 2},
		{"blob with leading NUL", []any{[]byte{0, 1, 2, 3}}, 2 + 2},
		{"nil blob", []any{[]byte(nil)}, 2 + 2},
		{"blob", []any{[]byte("ab")}, 2 + 4},
		{"real", []any{1.5}, 2 + 3},
	}
	for _, c := range cases {
		if got := ins.rowTextLen(c.row); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}

// A failed flush drops both the old batch and the incoming row.
func TestInserterFailedFlushDropsNewRow(t *testing.T) {
	f := &batchFake{fail: map[int]bool{0: true}}
	ins := newInserter(f, "INSERT INTO t (a) VALUES ")
	if !ins.add(strings.Repeat("x", 9000)) {
		t.Fatal("failed to add the first row")
	}
	if ins.add("y") {
		t.Fatal("add should return false when execution of the previous batch fails")
	}
	if !ins.flush() || len(f.stmts) != 1 {
		t.Fatalf("flush after failure: %d executions, rejected row should not be written again", len(f.stmts))
	}
}

type capture struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (c *capture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.Write(p)
}
func (c *capture) String() string { c.mu.Lock(); defer c.mu.Unlock(); return c.buf.String() }

// A duplicate door list can discard part of a MySQL batch. SQLite groups the rows by parameter budget.
func TestHouseListsBatchBoundaryDuplicate(t *testing.T) {
	big := strings.Repeat("x", 9000)
	cases := []struct {
		name       string
		lists      []HouseAccessList
		dup        bool
		want       []string
		mysqlStmts int
		sqlStmts   int
	}{
		{"long guest list and duplicate door",
			[]HouseAccessList{{ListID: 256, Text: big}, {ListID: 7, Text: "a"}, {ListID: 7, Text: "b"}}, true,
			[]string{"listid=256"}, 2, 1},
		{"short guest list and duplicate door",
			[]HouseAccessList{{ListID: 256, Text: "g"}, {ListID: 7, Text: "a"}, {ListID: 7, Text: "b"}}, true,
			[]string{"listid=256"}, 1, 1},
		{"long guest list and distinct doors",
			[]HouseAccessList{{ListID: 256, Text: big}, {ListID: 7, Text: "a"}, {ListID: 8, Text: "b"}}, false,
			[]string{"listid=7", "listid=8", "listid=256"}, 2, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			forBackends(t, func(t *testing.T, env envFunc) {
				logs := &capture{}
				old := slog.Default()
				slog.SetDefault(slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelError})))
				t.Cleanup(func() { slog.SetDefault(old) })

				_, d := env(t)
				houseWorld(t, d)
				spy := dbtest.NewSpy(d)
				s := New(spy, testConfig())
				ok := s.SaveHouse(HouseRecord{ID: 1, Owner: 100, Lists: c.lists})

				mysql := d.Engine() == db.EngineMySQL

				if ok == c.dup {
					t.Errorf("SaveHouse = %t, want %t", ok, !c.dup)
				}
				got := rows(t, d, "SELECT `listid` FROM `house_lists` WHERE `house_id` = 1 AND `world_id` = 0 AND `listid` IN (7, 8, 256) ORDER BY `listid`", "listid")
				stmts := c.sqlStmts
				if mysql {
					stmts = c.mysqlStmts
				}
				wantRows(t, "saved access lists", got, c.want...)
				var n int
				for _, st := range spy.Statements() {
					if st.Kind == "exec" && strings.HasPrefix(st.SQL, "INSERT INTO `house_lists`") {
						n++
					}
				}
				if n != stmts {
					t.Errorf("INSERT into house_lists: %d, want %d", n, stmts)
				}

				if mysql && c.dup && !strings.Contains(logs.String(), "(1062)") {
					t.Errorf("missing log for error 1062: %q", logs.String())
				}
			})
		})
	}
}

type escFake struct {
	batchFake
	noBackslash bool
}

func (f *escFake) EscapeString(s string) string { return f.esc([]byte(s)) }
func (f *escFake) EscapeBlob(b []byte) string   { return f.esc(b) }
func (f *escFake) esc(b []byte) string {
	var sb strings.Builder
	sb.WriteByte('\'')
	for _, c := range b {
		switch {
		case f.noBackslash:
			if c == '\'' {
				sb.WriteByte('\'')
			}
			sb.WriteByte(c)
		case c == 0:
			sb.WriteString(`\0`)
		case c == '\'':
			sb.WriteString(`\'`)
		default:
			sb.WriteByte(c)
		}
	}
	sb.WriteByte('\'')
	return sb.String()
}

// Raw NUL under NO_BACKSLASH_ESCAPES changes the legacy length used for batching.
func TestInserterRowTextLenNulModes(t *testing.T) {
	cases := []struct {
		name        string
		noBackslash bool
		row         any
		want        int
	}{
		{"default mode with embedded NUL in text", false, "ab\x00cd", 2 + len(`'ab\0cd'`)},
		{"default mode with embedded NUL in a blob", false, []byte("ab\x00cd"), 2 + len(`'ab\0cd'`)},
		{"NO_BACKSLASH mode with embedded NUL in text", true, "ab\x00cd", 2 + len("'ab'")},
		{"NO_BACKSLASH mode with embedded NUL in a blob", true, []byte("ab\x00cd"), 2 + len("'ab'")},
		{"NO_BACKSLASH mode doubles quotes before NUL", true, "a'b\x00c", 2 + len("'a''b'")},
		{"NO_BACKSLASH mode with leading NUL yields empty text", true, "\x00abc", 2 + 2},
		{"NO_BACKSLASH mode without NUL", true, "abc", 2 + len("'abc'")},
	}
	for _, c := range cases {
		ins := newInserter(&escFake{noBackslash: c.noBackslash}, "")
		if got := ins.rowTextLen([]any{c.row}); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}

// Compare each statement and its order against engine-specific templates.
// Stable SQL fragments also have to match the original C++ source.
type want struct {
	kind       string
	tx         bool
	tmpl       string
	vals       []string
	args       []any
	sqliteOnly bool
	mysqlTmpl  string // Replaces tmpl when the statement differs on MySQL.
	cppTmpl    string // Replaces tmpl when the reference uses a different query.
}

func rd(tmpl string, vals ...string) want { return want{kind: "store", tmpl: tmpl, vals: vals} }
func rdText(tmpl string, text string, vals ...string) want {
	w := rd(tmpl, vals...)
	w.args = []any{text}
	return w
}
func rdArgs(tmpl string, args ...any) want {
	return want{kind: "store", tmpl: tmpl, args: args}
}

func rdPlayerName(name string, multiworld bool, bounds ...string) want {
	query := "SELECT `id`, `name`, `account_id`, `group_id` FROM `players` WHERE `deleted` = 0"
	var args []any
	if !multiworld {
		query += " AND `world_id` = ?"
		args = append(args, 0)
	}
	return want{kind: "player name", tmpl: query, args: args, vals: append([]string{name}, bounds...)}
}

func wr(tmpl string) want { return want{kind: "exec", tmpl: tmpl} }
func trd(tmpl string, vals ...string) want {
	return want{kind: "store", tx: true, tmpl: tmpl, vals: vals}
}
func twr(tmpl string) want { return want{kind: "exec", tx: true, tmpl: tmpl} }
func ctl(kind string) want { return want{kind: kind, tx: kind != "begin"} }
func beginStorageReconcile() want {
	return want{kind: "begin", tmpl: "SET TRANSACTION ISOLATION LEVEL READ COMMITTED"}
}

func (w want) sql(mysql bool) string {
	cmp, lim, lock, binary := "LIKE ", ";", "", "BLOB"
	if mysql {
		cmp, lim, lock, binary = "= ", " LIMIT 1;", " FOR UPDATE", "BINARY"
	}
	tmpl := w.tmpl
	if mysql && w.mysqlTmpl != "" {
		tmpl = w.mysqlTmpl
	}
	s := strings.NewReplacer("{cmp}", cmp, "{lim}", lim, "{lock}", lock, "{binary}", binary).Replace(tmpl)
	for _, v := range w.vals {
		s = strings.Replace(s, "{}", v, 1)
	}
	return s
}

func ins(tx bool, prefix, ph string, n int) []want {
	return []want{{kind: "ins", tx: tx, tmpl: prefix + "|" + ph + "|" + itoa2(n)}}
}

func itoa2(n int) string { return string(rune('0' + n)) }

func expand(list []want, mysql bool) []string {
	var out []string
	for _, w := range list {
		if mysql && w.sqliteOnly {
			continue
		}
		switch w.kind {
		case "player name":
			args := append([]any(nil), w.args...)
			var predicates []string
			for i := 1; i < len(w.vals); i += 2 {
				prefix, end := w.vals[i], w.vals[i+1]
				if mysql {
					predicates = append(predicates, "`name` LIKE ? ESCAPE '!'")
					args = append(args, prefix+"%")
				} else {
					predicates = append(predicates, "(`name` >= ? AND `name` < ?)")
					args = append(args, prefix, end)
				}
			}
			query := w.tmpl + " AND (" + strings.Join(predicates, " OR ") + ")"
			if !mysql {
				query += " AND `name` COLLATE NOCASE IN (?)"
				args = append(args, w.vals[0])
			}
			out = append(out, "store "+query+readArgs(args))
		case "ins":
			parts := strings.Split(w.tmpl, "|")
			prefix, ph, n := parts[0], parts[1], int(parts[2][0]-'0')
			pre := ""
			if w.tx {
				pre = "tx."
			}
			// Both engines send the rows of these small fixtures in one statement.
			if n > 0 {
				out = append(out, pre+"exec "+prefix+strings.TrimSuffix(strings.Repeat(ph+",", n), ","))
			}
		case "begin", "commit", "rollback":
			pre := "tx."
			if w.kind == "begin" {
				pre = ""
			}
			if mysql && w.tmpl != "" {
				out = append(out, pre+w.kind+" "+w.tmpl)
				continue
			}
			out = append(out, pre+w.kind)
		default:
			pre := ""
			if w.tx {
				pre = "tx."
			}
			out = append(out, pre+w.kind+" "+w.sql(mysql)+readArgs(w.args))
		}
	}
	return out
}

func readArgs(args []any) string {
	if len(args) == 0 {
		return ""
	}
	return fmt.Sprintf(" args=%#v", args)
}

func spyStrings(sts []dbtest.Statement) []string {
	out := make([]string, len(sts))
	for k, s := range sts {
		out[k] = s.String()
		if s.Kind == "store" {
			out[k] += readArgs(s.Args)
		}
	}
	return out
}

type fakeRes struct{}

func (fakeRes) LastInsertID() int64 { return 0 }
func (fakeRes) RowsAffected() int64 { return 1 }

type mysqlish struct{ db.Source }

func (mysqlish) StringComparer() string                     { return "= " }
func (mysqlish) UpdateLimiter() string                      { return " LIMIT 1;" }
func (mysqlish) MultiInsert() bool                          { return true }
func (mysqlish) Engine() db.Engine                          { return db.EngineMySQL }
func (mysqlish) Query(string) error                         { return nil }
func (mysqlish) Exec(string, ...any) (db.ExecResult, error) { return fakeRes{}, nil }
func (m mysqlish) NewScope() db.Scope                       { return mysqlishScope{m.Source.NewScope()} }

type mysqlishScope struct{ db.Scope }

func (mysqlishScope) Engine() db.Engine                          { return db.EngineMySQL }
func (mysqlishScope) UpdateLimiter() string                      { return " LIMIT 1;" }
func (mysqlishScope) Exec(string, ...any) (db.ExecResult, error) { return fakeRes{}, nil }
func (s mysqlishScope) BeginReadCommitted() (db.Tx, error)       { return s.Begin() }

func (s mysqlishScope) Begin() (db.Tx, error) {
	tx, err := s.Scope.Begin()
	if err != nil {
		return nil, err
	}
	return &mysqlishTx{Tx: tx}, nil
}

type mysqlishTx struct{ db.Tx }

func (t *mysqlishTx) StringComparer() string                     { return "= " }
func (t *mysqlishTx) UpdateLimiter() string                      { return " LIMIT 1;" }
func (t *mysqlishTx) MultiInsert() bool                          { return true }
func (t *mysqlishTx) Engine() db.Engine                          { return db.EngineMySQL }
func (t *mysqlishTx) Query(string) error                         { return nil }
func (t *mysqlishTx) Exec(string, ...any) (db.ExecResult, error) { return fakeRes{}, nil }

func (t *mysqlishTx) StoreQuery(sql string, args ...any) (db.Result, error) {
	return t.Tx.StoreQuery(strings.TrimSuffix(sql, " FOR UPDATE"), args...)
}

type flow struct {
	name       string
	cfg        func(*Config)
	setup      func(d db.DB)
	run        func(s *store, d db.DB)
	want       []want
	sqliteTail []want
}

func flowData(t *testing.T, d db.DB) {
	t.Helper()
	dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "Conta10", Password: "pw", PremDays: 30, GroupID: 3})
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 100, Name: "Heroi", AccountID: 10})
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 101, Name: "Amigo", AccountID: 10})
	mustExec(t, d, "INSERT INTO `guilds` (`name`, `ownerid`, `creationdata`, `checkdata`, `motd`) VALUES ('G1', 100, 1, 1, '')")
	mustExec(t, d, "UPDATE `players` SET `rank_id` = 2, `guildnick` = 'n' WHERE `id` = 100")
	mustExec(t, d, "INSERT INTO `guild_wars` (`guild_id`, `enemy_id`, `status`) VALUES (1, 1, 1)")
	mustExec(t, d, "INSERT INTO `player_items` (`player_id`, `pid`, `sid`, `itemtype`, `count`, `attributes`) VALUES (100, 1, 101, 2000, 1, x'')")
	mustExec(t, d, "INSERT INTO `bans` (`type`, `value`, `param`, `active`, `expires`, `added`, `admin_id`, `comment`, `reason`, `action`, `statement`) VALUES (1, 1, 4294967295, 1, 5, 0, 0, '', 0, 0, ''), (3, 10, 0, 1, 5, 0, 0, '', 0, 0, ''), (2, 100, 2, 1, 0, 0, 0, '', 0, 0, '')")
	mustExec(t, d, "UPDATE `bans` SET `expires` = 1 WHERE `expires` = 5")
}

var findHeroi = rdPlayerName("Heroi", false, "He", "Hf", "he", "hf", "HE", "HF", "hE", "hF")
var findHeroiAcrossWorlds = rdPlayerName("Heroi", true, "He", "Hf", "he", "hf", "HE", "HF", "hE", "hF")

const (
	qSave              = "SELECT `save` FROM `players` WHERE `id` = {} LIMIT 1"
	rankQ              = "SELECT `id` FROM `guild_ranks` WHERE `guild_id` = {} AND `level` = {} LIMIT 1"
	upd                = "UPDATE `players` SET `lastlogin` = ?, `lastip` = ?"
	updFull            = upd + ", `level` = ?, `group_id` = ?, `health` = ?, `healthmax` = ?, `experience` = ?, `lookbody` = ?, `lookfeet` = ?, `lookhead` = ?, `looklegs` = ?, `looktype` = ?, `lookaddons` = ?, `maglevel` = ?, `mana` = ?, `manamax` = ?, `manaspent` = ?, `soul` = ?, `town_id` = ?, `posx` = ?, `posy` = ?, `posz` = ?, `cap` = ?, `sex` = ?, `balance` = ?, `stamina` = ?, `skull` = ?, `skulltime` = ?, `promotion` = ?, `direction` = ?, `description` = ?, `conditions` = ?, `loss_experience` = ?, `loss_mana` = ?, `loss_skills` = ?, `loss_containers` = ?, `loss_items` = ?, `lastlogout` = ?, `blessings` = ?, `marriage` = ?, `guildnick` = ?, `rank_id` = ?, `vocation` = ? WHERE `id` = ?{lim}"
	skillUpd           = "UPDATE `player_skills` SET `value` = ?, `count` = ? WHERE `player_id` = ? AND `skillid` = ?{lim}"
	itemsPre           = " (`player_id`, `pid`, `sid`, `itemtype`, `count`, `attributes`) VALUES "
	ph6                = "(?, ?, ?, ?, ?, ?)"
	vipIDsQ            = "SELECT `id` FROM `players` WHERE `world_id` = ? AND `deleted` = 0 AND `id` IN ({}) ORDER BY `id`"
	houseSel           = "SELECT `id`, `price` FROM `houses` WHERE `world_id` = ?"
	clearGuildMembersQ = "UPDATE `players` SET `rank_id` = 0, `guildnick` = '' WHERE `rank_id` <> 0 AND `rank_id` IN (SELECT `id` FROM `guild_ranks` WHERE `guild_id` = ?)"
	warActive          = " AND `status` IN (1, 4)"
	warSelectQ         = "SELECT `g`.`name` AS `guild_name`, `e`.`name` AS `enemy_name`, `w`.* FROM `guild_wars` w INNER JOIN `guilds` g ON `w`.`guild_id` = `g`.`id` INNER JOIN `guilds` e ON `w`.`enemy_id` = `e`.`id` WHERE `w`.`id` = ?"
)

func flows() []flow {
	loadAccountByID := want{
		kind: "store",
		tmpl: "SELECT `name`, `password`, `premdays`, `lastday`, `key`, `warnings` FROM `accounts` WHERE `id` = ? LIMIT 1",
		args: []any{uint32(10)},
	}
	saveFull := func() []want {
		l := []want{rd(qSave, "100"), beginStorageReconcile(),
			trd(rankQ, "1", "2"),
			twr(updFull)}
		for k := 0; k < 7; k++ {
			l = append(l, twr(skillUpd))
		}
		l = append(l, twr("DELETE FROM `player_spells` WHERE `player_id` = ?"))
		l = append(l, ins(true, "INSERT INTO `player_spells` (`player_id`, `name`) VALUES ", "(?, ?)", 2)...)
		l = append(l, twr("DELETE FROM `player_items` WHERE `player_id` = ?"))
		l = append(l, ins(true, "INSERT INTO `player_items`"+itemsPre, ph6, 2)...)
		l = append(l, twr("DELETE FROM `player_depotitems` WHERE `player_id` = ?"))
		l = append(l, ins(true, "INSERT INTO `player_depotitems`"+itemsPre, ph6, 1)...)
		l = append(l, twr("DELETE FROM `player_storage` WHERE `player_id` = ?"))
		l = append(l, ins(true, "INSERT INTO `player_storage` (`player_id`, `key`, `value`) VALUES ", "(?, ?, ?)", 2)...)
		l = append(l, want{kind: "store", tx: true, tmpl: playerStorageTextQuery, args: []any{int64(100)}})
		l = append(l, twr("DELETE FROM `guild_invites` WHERE player_id = ?"))
		l = append(l, ins(true, "INSERT INTO `guild_invites` (`player_id`, `guild_id`) VALUES ", "(?, ?)", 1)...)
		l = append(l, twr("DELETE FROM `account_viplist` WHERE `account_id` = ? AND `world_id` = ?"))
		return l
	}
	return []flow{
		{name: "GetAccountID", run: func(s *store, d db.DB) { s.GetAccountID("Conta10") },
			want: []want{rdText("SELECT `id` FROM `accounts` WHERE `name` {cmp}? LIMIT 1", "Conta10")}},
		{name: "LoadAccount", run: func(s *store, d db.DB) { s.LoadAccount(10, false) },
			want: []want{
				loadAccountByID,
				rd("SELECT `name` FROM `players` WHERE `account_id` = {} AND `world_id` = {} AND `deleted` = 0", "10", "0")}},
		{name: "LoadAccount preLoad", run: func(s *store, d db.DB) { s.LoadAccount(10, true) },
			want: []want{loadAccountByID}},
		{name: "GetPassword", run: func(s *store, d db.DB) { s.GetPassword(10, "Heroi") },
			want: []want{rd("SELECT `password` FROM `accounts` WHERE `id` = {} LIMIT 1", "10"), rd("SELECT `name` FROM `players` WHERE `account_id` = {}", "10")}},
		{name: "HasFlag", run: func(s *store, d db.DB) { s.HasFlag(10, enums.PlayerFlag_CannotBeBanned) },
			want: []want{rd("SELECT `group_id` FROM `accounts` WHERE `id` = {} LIMIT 1", "10")}},
		{name: "GetNameByGUID", run: func(s *store, d db.DB) { s.GetNameByGUID(100, false) },
			want: []want{rd("SELECT `name` FROM `players` WHERE `id` = {} AND `deleted` = 0 AND `world_id` = {} LIMIT 1", "100", "0")}},
		{name: "GetNameByGUID multiworld", run: func(s *store, d db.DB) { s.GetNameByGUID(100, true) },
			want: []want{rd("SELECT `name` FROM `players` WHERE `id` = {} AND `deleted` = 0 LIMIT 1", "100")}},
		{name: "RemovePremium", run: func(s *store, d db.DB) { s.RemovePremium(Account{Number: 10, PremiumDays: 30}) },
			want: []want{wr("UPDATE `accounts` SET `premdays` = ?, `lastday` = ? WHERE `id` = ?{lim}")}},
		{name: "UpdateOnlineStatus", cfg: func(c *Config) { c.AllowClones = 1 }, run: func(s *store, d db.DB) { s.UpdateOnlineStatus(100, true) },
			want: []want{rd("SELECT `online` FROM `players` WHERE `id` = {} AND `deleted` = 0 LIMIT 1", "100"), wr("UPDATE `players` SET `online` = ? WHERE `id` = ?{lim}")}},
		{name: "UpdateOnlineStatus without clones", run: func(s *store, d db.DB) { s.UpdateOnlineStatus(100, false) },
			want: []want{wr("UPDATE `players` SET `online` = ? WHERE `id` = ?{lim}")}},

		{name: "IsIPBanished", run: func(s *store, d db.DB) { s.IsIPBanished(1, MaskAll) },
			want: []want{rd("SELECT `id`, `value`, `param`, `expires` FROM `bans` WHERE `type` = {} AND `active` = 1", "1"),
				wr(expireBan)}},
		{name: "IsPlayerBanished", run: func(s *store, d db.DB) { s.IsPlayerBanished(100, PlayerBanLock) },
			want: []want{rd("SELECT `id` FROM `bans` WHERE `type` = {} AND `value` = {} AND `param` = {} AND `active` = 1 LIMIT 1", "2", "100", "2")}},
		{name: "IsAccountBanished", run: func(s *store, d db.DB) { s.IsAccountBanished(10, 0) },
			want: []want{rd(acctBan, "3", "10"), wr(expireBan)}},
		{name: "IsAccountBanished with a player", run: func(s *store, d db.DB) { s.IsAccountBanished(10, 5) },
			want: []want{rd(acctBanPlayer, "3", "10", "5")}},
		{name: "GetBanData", run: func(s *store, d db.DB) { s.GetBanData(BanRecord{Value: 100, Param: 2, Type: BanPlayer}) },
			want: []want{rd("SELECT * FROM `bans` WHERE `value` = {} AND `param` = {} AND `type` = {} AND `active` = 1 AND (`expires` > {} OR `expires` <= 0) LIMIT 1", "100", "2", "2", "1795348800")}},
		{name: "GetBanData with value only", run: func(s *store, d db.DB) { s.GetBanData(BanRecord{Value: 100}) },
			want: []want{rd("SELECT * FROM `bans` WHERE `value` = {} AND `active` = 1 AND (`expires` > {} OR `expires` <= 0) LIMIT 1", "100", "1795348800")}},

		{name: "LoadMotd", run: func(s *store, d db.DB) { s.LoadMotd() },
			want: []want{rd("SELECT `id`, `text` FROM `server_motd` WHERE `world_id` = {} ORDER BY `id` DESC LIMIT 1", "0")}},
		{name: "SaveMotd", run: func(s *store, d db.DB) { s.SaveMotd(3, "x") },
			want: []want{wr("INSERT INTO `server_motd` (`id`, `world_id`, `text`) VALUES (?, ?, ?)")}},
		{name: "LoadRecord", run: func(s *store, d db.DB) { s.LoadRecord() },
			want: []want{rd("SELECT `record` FROM `server_record` WHERE `world_id` = {} ORDER BY `timestamp` DESC LIMIT 1", "0")}},

		{name: "LoadPlayer preLoad", run: func(s *store, d db.DB) { s.LoadPlayer("Heroi", true) },
			want: []want{
				findHeroi,
				rdArgs(loadPlayerQ, uint32(100), uint32(10), 0),
				loadAccountByID}},
		{name: "LoadPlayer with guild", run: func(s *store, d db.DB) { s.LoadPlayer("Heroi", false) },
			want: []want{
				findHeroi,
				rdArgs(loadPlayerQ, uint32(100), uint32(10), 0),
				loadAccountByID,
				rd("SELECT `guild_ranks`.`name` AS `rank`, `guild_ranks`.`guild_id` AS `guildid`, `guild_ranks`.`level` AS `level`, `guilds`.`name` AS `guildname` FROM `guild_ranks`, `guilds` WHERE `guild_ranks`.`id` = {} AND `guild_ranks`.`guild_id` = `guilds`.`id` LIMIT 1", "2"),
				rd("SELECT `id`, `guild_id`, `enemy_id` FROM `guild_wars` WHERE (`guild_id` = {} OR `enemy_id` = {}) AND `status` IN (1,4)", "1", "1"),
				rd("SELECT `skillid`, `value`, `count` FROM `player_skills` WHERE `player_id` = {}", "100"),
				rd("SELECT `player_id`, `name` FROM `player_spells` WHERE `player_id` = {}", "100"),
				rd("SELECT `pid`, `sid`, `itemtype`, `count`, `attributes` FROM `player_items` WHERE `player_id` = {} ORDER BY `sid` DESC", "100"),
				rd("SELECT `pid`, `sid`, `itemtype`, `count`, `attributes` FROM `player_depotitems` WHERE `player_id` = {} ORDER BY `sid` DESC", "100"),
				rdArgs(playerStorageReadQuery, int64(100), int64(100)),
				rd(loadAccountVIPQ, "10", "0")}},
		{name: "LoadPlayer without a guild, with invites and per-player VIP", cfg: func(c *Config) { c.VIPListPerPlayer = true },
			setup: func(d db.DB) { mustExec2(d, "UPDATE `players` SET `rank_id` = 0 WHERE `id` = 100") },
			run:   func(s *store, d db.DB) { s.LoadPlayer("Heroi", false) },
			want: []want{
				findHeroi,
				rdArgs(loadPlayerQ, uint32(100), uint32(10), 0),
				loadAccountByID,
				rd("SELECT `guild_id` FROM `guild_invites` WHERE `player_id` = {}", "100"),
				rd("SELECT `skillid`, `value`, `count` FROM `player_skills` WHERE `player_id` = {}", "100"),
				rd("SELECT `player_id`, `name` FROM `player_spells` WHERE `player_id` = {}", "100"),
				rd("SELECT `pid`, `sid`, `itemtype`, `count`, `attributes` FROM `player_items` WHERE `player_id` = {} ORDER BY `sid` DESC", "100"),
				rd("SELECT `pid`, `sid`, `itemtype`, `count`, `attributes` FROM `player_depotitems` WHERE `player_id` = {} ORDER BY `sid` DESC", "100"),
				rdArgs(playerStorageReadQuery, int64(100), int64(100)),
				rd(loadPlayerVIPQ, "100")}},

		{name: "SavePlayer full save", run: func(s *store, d db.DB) {
			rec := savedRecord()
			s.SavePlayer(&rec, false, false)
		}, want: append(append(saveFull(), want{kind: "store", tx: true, tmpl: vipIDsQ, vals: []string{"?, ?"}, args: []any{int32(0), uint32(100), uint32(101)}}),
			ins(true, "INSERT INTO `account_viplist` (`account_id`, `world_id`, `player_id`) VALUES ", "(?, ?, ?)", 2)...)},
		{name: "SavePlayer login-only update", run: func(s *store, d db.DB) {
			rec := savedRecord()
			rec.Saving = false
			s.SavePlayer(&rec, false, false)
		}, want: []want{rd(qSave, "100"), ctl("begin"), {kind: "exec", tx: true, tmpl: upd + " WHERE `id` = ?{lim}",
			mysqlTmpl: "UPDATE `players` SET `lastlogin` = {}, `lastip` = {} WHERE `id` = {}{lim}", vals: []string{"1700000000", "16777343", "100"}}}},
		{name: "SavePlayer shallow", run: func(s *store, d db.DB) {
			rec := savedRecord()
			s.SavePlayer(&rec, false, true)
		}, want: func() []want {
			l := []want{rd(qSave, "100"), ctl("begin"), trd(rankQ, "1", "2"), twr(updFull)}
			for k := 0; k < 7; k++ {
				l = append(l, twr(skillUpd))
			}
			return l
		}()},
		{name: "SavePlayer with per-player VIP and guild management disabled", cfg: func(c *Config) { c.VIPListPerPlayer = true; c.IngameGuildManagement = false },
			run: func(s *store, d db.DB) {
				rec := savedRecord()
				rec.GuildInvites = nil
				rec.VIP = []uint32{101}
				s.SavePlayer(&rec, false, false)
			}, want: func() []want {
				l := []want{rd(qSave, "100"), beginStorageReconcile(), twr(strings.Replace(updFull, ", `guildnick` = ?, `rank_id` = ?", "", 1))}
				for k := 0; k < 7; k++ {
					l = append(l, twr(skillUpd))
				}
				l = append(l, twr("DELETE FROM `player_spells` WHERE `player_id` = ?"))
				l = append(l, ins(true, "INSERT INTO `player_spells` (`player_id`, `name`) VALUES ", "(?, ?)", 2)...)
				l = append(l, twr("DELETE FROM `player_items` WHERE `player_id` = ?"))
				l = append(l, ins(true, "INSERT INTO `player_items`"+itemsPre, ph6, 2)...)
				l = append(l, twr("DELETE FROM `player_depotitems` WHERE `player_id` = ?"))
				l = append(l, ins(true, "INSERT INTO `player_depotitems`"+itemsPre, ph6, 1)...)
				l = append(l, twr("DELETE FROM `player_storage` WHERE `player_id` = ?"))
				l = append(l, ins(true, "INSERT INTO `player_storage` (`player_id`, `key`, `value`) VALUES ", "(?, ?, ?)", 2)...)
				l = append(l, want{kind: "store", tx: true, tmpl: playerStorageTextQuery, args: []any{int64(100)}})
				l = append(l, twr("DELETE FROM `player_viplist` WHERE `player_id` = ?"))
				l = append(l, want{kind: "store", tx: true, tmpl: vipIDsQ, vals: []string{"?"}, args: []any{int32(0), uint32(101)}})
				l = append(l, ins(true, "INSERT INTO `player_viplist` (`player_id`, `vip_id`) VALUES ", "(?, ?)", 1)...)
				return l
			}()},
	}
}

const (
	loadPlayerQ     = "SELECT `id`, `name`, `account_id`, `group_id`, `world_id`, `sex`, `vocation`, `experience`, `level`, `maglevel`, `health`, `healthmax`, `blessings`, `mana`, `manamax`, `manaspent`, `soul`, `lookbody`, `lookfeet`, `lookhead`, `looklegs`, `looktype`, `lookaddons`, `posx`, `posy`, `posz`, `cap`, `lastlogin`, `lastlogout`, `lastip`, `conditions`, `skull`, `skulltime`, `guildnick`, `rank_id`, `town_id`, `balance`, `stamina`, `direction`, `loss_experience`, `loss_mana`, `loss_skills`, `loss_containers`, `loss_items`, `marriage`, `promotion`, `save`, `description` FROM `players` WHERE `id` = ? AND `account_id` = ? AND `world_id` = ? AND `deleted` = 0"
	loadAccountVIPQ = "SELECT v.`player_id` AS `vip`, p.`name`, p.`world_id` FROM `account_viplist` v JOIN `players` p ON p.`id` = v.`player_id` AND p.`deleted` = 0 WHERE v.`account_id` = {} AND v.`world_id` = {} ORDER BY v.`player_id`"
	loadPlayerVIPQ  = "SELECT v.`vip_id` AS `vip`, p.`name`, p.`world_id` FROM `player_viplist` v JOIN `players` p ON p.`id` = v.`vip_id` AND p.`deleted` = 0 WHERE v.`player_id` = {} ORDER BY v.`vip_id`"
)

func mustExec2(d db.DB, q string) { _, _ = d.Exec(q) }

func savedRecord() PlayerRecord {
	rec := fullRecord()
	rec.GuildID, rec.GuildLevel, rec.GuildNick = 1, enums.GUILDLEVEL_VICE, "n"
	rec.Spells = []string{"Light", "Heal"}
	rec.Storage = []StorageEntry{{"1", "a"}, {"2", "b"}}
	rec.GuildInvites = []uint32{2}
	rec.VIP = []uint32{100, 101}
	rec.Inventory = []ItemRecord{item(1, 2000, 1, nil, item(0, 2160, 5, nil))}
	rec.Depots = []ItemRecord{item(0, 2591, 1, nil)}
	return rec
}

func TestSQLMatchesExpectedStatements(t *testing.T) {
	for _, f := range allFlows() {
		for _, mysql := range []bool{false, true} {
			name := f.name + "/sqlite"
			if mysql {
				name = f.name + "/mysql"
			}
			t.Run(name, func(t *testing.T) {
				real := dbtest.New(t)
				flowData(t, real)
				if f.setup != nil {
					f.setup(real)
				}
				var base db.Source = real
				if mysql {
					base = mysqlish{real}
				}
				spy := dbtest.NewSpy(base)
				cfg := testConfig()
				if f.cfg != nil {
					f.cfg(&cfg)
				}
				s := newStore(spy, cfg, detectSchema(real, cfg))
				spy.Reset()
				f.run(s, spy)
				got := spyStrings(spy.Statements())
				want := expand(f.want, mysql)
				if !mysql {
					want = append(want, expand(f.sqliteTail, false)...)
				}

				if len(want) > 0 && strings.HasPrefix(want[len(want)-1], "tx.exec") || hasBegin(want) {
					want = withTail(want)
				}
				if strings.Join(got, "\n") != strings.Join(want, "\n") {
					t.Errorf("SQL differs\n--- generated\n%s\n--- expected\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
				}
			})
		}
	}
}

func hasBegin(w []string) bool {
	for _, s := range w {
		if s == "begin" || strings.HasPrefix(s, "begin ") {
			return true
		}
	}
	return false
}

func withTail(w []string) []string { return append(w, "tx.commit", "tx.rollback") }

var (
	reAdjacent = regexp.MustCompile(`"\s*<<\s*"`)
	reStmts    = regexp.MustCompile(`"\s*;\s*[A-Za-z_>.-]*\s*<<\s*"`)
)

// cppSource joins adjacent literal fragments emitted by the C++ stream.
func cppSource(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join(filepath.Dir(dbtest.SchemaPath()), "..", "src")
	raw, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Skipf("reference/ is unavailable: %v", err)
	}
	s := strings.ReplaceAll(string(raw), "\\\n", "")
	s = reAdjacent.ReplaceAllString(s, "")
	return reStmts.ReplaceAllString(s, "")
}

func atoms(tmpl string) []string {
	s := strings.NewReplacer("{cmp}", "\x00", "{lim}", "\x00", "{}", "\x00", "?", "\x00").Replace(tmpl)
	var out []string
	for _, p := range strings.Split(s, "\x00") {
		for _, q := range strings.Split(p, ", `") {
			q = strings.Trim(q, " ,;")
			if q == "" {
				continue
			}
			if !strings.HasPrefix(q, "`") && strings.Contains(p, ", `"+q) {
				q = "`" + q
			}
			out = append(out, q)
		}
	}
	return out
}

func TestSQLFragmentsExistInCppSource(t *testing.T) {
	src := map[string]string{
		"iologindata.cpp":    cppSource(t, "iologindata.cpp"),
		"ioban.cpp":          cppSource(t, "ioban.cpp"),
		"game.cpp":           cppSource(t, "game.cpp"),
		"ioguild.cpp":        cppSource(t, "ioguild.cpp"),
		"iomapserialize.cpp": cppSource(t, "iomapserialize.cpp"),
	}
	all := ""
	for _, s := range src {
		all += s + "\n"
	}

	seen := map[string]bool{}
	for _, f := range allFlows() {
		for _, w := range f.want {
			if w.sqliteOnly || w.kind == "player name" || w.kind == "begin" {
				continue
			}
			tmpl := w.tmpl
			switch tmpl {
			case expireBan, vipIDsQ, clearGuildMembersQ, playerStorageTextQuery:
				continue
			case acctBan, acctBanPlayer:
				tmpl = strings.Replace(tmpl, "SELECT `id`, `expires`", "SELECT `expires`", 1)
			case houseSel:
				tmpl = "SELECT `price` FROM `houses` WHERE `id` = {} AND `world_id` = {} LIMIT 1"
			case warSelectQ + " AND `w`.`status` IN (1, 4){lock}":
				tmpl = warSelectQ
			case playerStorageReadQuery:
				tmpl = "SELECT `key`, `value` FROM `player_storage` WHERE `player_id` = {}"
			case loadPlayerQ:
				tmpl = strings.Replace(tmpl, "SELECT `id`, `name`,", "SELECT `id`,", 1)
				tmpl = strings.Replace(tmpl, "WHERE `id` = ? AND `account_id` = ? AND `world_id` = ? AND `deleted` = 0", "WHERE `name` {cmp}? AND `world_id` = {} AND `deleted` = 0 LIMIT 1", 1)
			case loadAccountVIPQ:
				// The JOIN folds the separate C++ name lookup into the VIP query.
				tmpl = "SELECT `player_id` AS `vip` FROM `account_viplist` WHERE `account_id` = {} AND `world_id` = {}"
			case loadPlayerVIPQ:
				tmpl = "SELECT `vip_id` AS `vip` FROM `player_viplist` WHERE `player_id` = {}"
			}
			if w.cppTmpl != "" {
				tmpl = w.cppTmpl
			}
			tmpl = strings.TrimSuffix(tmpl, warActive)
			if w.kind == "ins" {
				tmpl = strings.Split(tmpl, "|")[0]
			}
			for _, a := range atoms(tmpl) {
				if seen[a] {
					continue
				}
				seen[a] = true
				if !strings.Contains(all, a) {
					t.Errorf("%s: fragment has no match in the C++ source: %q", f.name, a)
				}
			}
		}
	}
}

var reCol = regexp.MustCompile("`([a-z_]+)` = ")

func TestSaveUpdateColumnOrderMatchesCpp(t *testing.T) {
	cpp := cppSource(t, "iologindata.cpp")
	a := strings.Index(cpp, "query << \"UPDATE `players` SET `lastlogin` = \"")
	const last = "`vocation` = "
	b := strings.Index(cpp[a:], last)
	if a < 0 || b < 0 {
		t.Fatal("savePlayer UPDATE is missing from the source")
	}
	var want []string
	for _, m := range reCol.FindAllStringSubmatch(cpp[a:a+b+len(last)], -1) {
		if m[1] != "id" {
			want = append(want, m[1])
		}
	}
	var got []string
	for _, m := range reCol.FindAllStringSubmatch(updFull[:strings.Index(updFull, " WHERE")], -1) {
		got = append(got, m[1])
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("column order\n got %v\nwant %v", got, want)
	}
	if len(got) < 40 {
		t.Errorf("found only %d columns", len(got))
	}
}

const (
	unjustQ       = "SELECT `pd`.`date` FROM `player_killers` pk LEFT JOIN `killers` k ON `pk`.`kill_id` = `k`.`id`LEFT JOIN `player_deaths` pd ON `k`.`death_id` = `pd`.`id` WHERE `pk`.`player_id` = {} AND `k`.`unjustified` = 1 AND `pd`.`date` >= {} AND `k`.`war` = 0"
	banQ          = "INSERT INTO `bans` (`id`, `type`, `value`, `param`, `expires`, `added`, `admin_id`, `comment`, `reason`, `action`, `statement`) VALUES (NULL, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)"
	acctBanPrefix = "SELECT `id`, `expires` FROM `bans` WHERE `type` = {} AND `value` = {}"
	acctBan       = acctBanPrefix + " AND `active` = 1"
	acctBanPlayer = acctBanPrefix + " AND `param` = {} AND `active` = 1"
	expireBan     = "UPDATE `bans` SET `active` = 0 WHERE `id` = ? AND `active` = 1 AND `expires` = ?"
)

const playerStorageTextQuery = "SELECT CAST(`key` AS {binary}) AS `key`, `value`, 3 AS kind FROM `otz_player_storage_text` WHERE `player_id` = ?"
const playerStorageReadQuery = "SELECT `key` AS `key`, `value`, 1 AS kind FROM `player_storage` WHERE `player_id` = ? UNION ALL " + playerStorageTextQuery

func allFlows() []flow {
	return append(append(flows(), houseDeathFlows()...), worldAndAccountSQLFlows()...)
}

func houseDeathFlows() []flow {
	return []flow{
		{name: "LoadHouseState", run: func(s *store, d db.DB) { s.LoadHouseState(0) },
			want: []want{rd("SELECT * FROM `houses` WHERE `world_id` = {}", "0")}},
		{name: "LoadHouseLists", run: func(s *store, d db.DB) { s.LoadHouseLists(0, 1) },
			want: []want{rd("SELECT `listid`, `list` FROM `house_lists` WHERE `house_id` = {} AND `world_id` = {}", "1", "0")}},
		{name: "GetGUIDByName", run: func(s *store, d db.DB) { s.GetGUIDByName("Heroi", false) },
			want: []want{findHeroi}},
		{name: "GetGUIDByName multiworld", run: func(s *store, d db.DB) { s.GetGUIDByName("O'Brien", true) },
			want: []want{rdPlayerName("O'Brien", true, "O'", "O(", "o'", "o(")}},
		{name: "GetGuildIDByName", run: func(s *store, d db.DB) { s.GetGuildIDByName("Clan") },
			want: []want{rdText("SELECT `id` FROM `guilds` WHERE `name` {cmp}? AND `world_id` = {} LIMIT 1", "Clan", "0")}},
		{name: "GetRankIDByName", run: func(s *store, d db.DB) { s.GetRankIDByName(1, "Leader") },
			want: []want{rdText("SELECT `id` FROM `guild_ranks` WHERE `guild_id` = {} AND `name` {cmp}? LIMIT 1", "Leader", "1")}},
		{name: "GetUnjustifiedDates", run: func(s *store, d db.DB) { s.GetUnjustifiedDates(100, testNow.Unix()) },
			want: []want{rd(unjustQ, "100", "1792756800")}},
		{name: "PlayerDeath", run: func(s *store, d db.DB) {
			s.PlayerDeath(100, 20, testNow.Unix(), []DeathKiller{{PlayerGUID: 101, Environment: "summon", Last: true, Unjustified: true, WarID: 3}, {Environment: "rat"}}, nil)
		}, want: []want{ctl("begin"),
			twr("INSERT INTO `player_deaths` (`player_id`, `date`, `level`) VALUES (?, ?, ?)"),
			twr("INSERT INTO `killers` (`death_id`, `final_hit`, `unjustified`, `war`) VALUES (?, ?, ?, ?)"),
			twr("INSERT INTO `player_killers` (`kill_id`, `player_id`) VALUES (?, ?)"),
			twr("INSERT INTO `environment_killers` (`kill_id`, `name`) VALUES (?, ?)"),
			twr("INSERT INTO `killers` (`death_id`, `final_hit`, `unjustified`, `war`) VALUES (?, ?, ?, ?)"),
			twr("INSERT INTO `environment_killers` (`kill_id`, `name`) VALUES (?, ?)")}},
		{name: "PlayerDeath without killers", run: func(s *store, d db.DB) { s.PlayerDeath(100, 20, testNow.Unix(), nil, nil) },
			want: []want{ctl("begin"), twr("INSERT INTO `player_deaths` (`player_id`, `date`, `level`) VALUES (?, ?, ?)")}},
		{name: "AddAccountBanishment without an existing ban", run: func(s *store, d db.DB) {
			s.AddAccountBanishment(77, testNow.Unix()+604800, 20, enums.ACTION_BANISHMENT, "Unjustified player killing.", 0, 100, "")
		}, want: []want{rd(acctBan, "3", "77"), wr(banQ)}},
		{name: "AddAccountBanishment after a ban expires", run: func(s *store, d db.DB) {
			s.AddAccountBanishment(10, testNow.Unix()+604800, 20, enums.ACTION_BANISHMENT, "x", 0, 100, "")
		}, want: []want{rd(acctBan, "3", "10"), wr(expireBan), wr(banQ)}},
	}
}

func worldAndAccountSQLFlows() []flow {
	nowS := itoa64(testNow.Unix())
	prices := want{kind: "store", tx: true, tmpl: houseSel, args: []any{int64(0)}}
	const (
		houseUpd  = "UPDATE `houses` SET `owner` = ?, `paid` = ?, `warnings` = ?, `lastwarning` = ?, `clear` = 0 WHERE `id` = ? AND `world_id` = ?{lim}"
		listDel   = "DELETE FROM `house_lists` WHERE `house_id` = ? AND `world_id` = ?"
		listPre   = "INSERT INTO `house_lists` (`house_id`, `world_id`, `listid`, `list`) VALUES "
		tileItPre = "INSERT INTO `tile_items` (`tile_id`, `world_id`, `sid`, `pid`, `itemtype`, `count`, `attributes`) VALUES "
		uRank     = "SELECT `guild_ranks`.`%s` FROM `players`, `guild_ranks` WHERE `players`.`id` = {} AND `guild_ranks`.`id` = `players`.`rank_id` LIMIT 1"
		banPre    = "INSERT INTO `bans` (`id`, `type`, `value`, `param`, `expires`, `added`, `admin_id`, `comment`, `reason`, `statement`) VALUES (NULL, ?, ?, ?, "
		banAct    = "INSERT INTO `bans` (`id`, `type`, `value`, `param`, `expires`, `added`, `admin_id`, `comment`, `reason`, `action`, `statement`) VALUES (NULL, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)"
		bansUpd   = "UPDATE `bans` SET `active` = 0 WHERE "
	)
	rk := func(col string) string {
		return "SELECT `guild_ranks`.`" + col + "` FROM `players`, `guild_ranks` WHERE `players`.`id` = {} AND `guild_ranks`.`id` = `players`.`rank_id` LIMIT 1"
	}
	return []flow{
		{name: "UpdateHouses inserts", run: func(s *store, d db.DB) {
			s.UpdateHouses(0, []HouseSync{{ID: 5, Name: "N", TownID: 1, Size: 2, Price: 3, Rent: 4, Doors: 5, Beds: 6, Tiles: 7, Guild: true}})
		}, want: []want{ctl("begin"), prices, twr("INSERT INTO `houses` (`id`, `world_id`, `owner`, `name`, `town`, `size`, `price`, `rent`, `doors`, `beds`, `tiles`, `guild`) VALUES (?, ?, 0, ?, ?, ?, ?, ?, ?, ?, ?, ?)")}},
		{name: "UpdateHouses updates", setup: func(d db.DB) {
			mustExec2(d, "INSERT INTO `houses` (`id`, `world_id`, `owner`, `name`) VALUES (5, 0, 0, 'x')")
		}, run: func(s *store, d db.DB) {
			s.UpdateHouses(0, []HouseSync{{ID: 5, Name: "N", Flags: HouseSyncName | HouseSyncTown | HouseSyncSize | HouseSyncPrice | HouseSyncRent | HouseSyncGuild}})
		}, want: []want{ctl("begin"), prices, {kind: "exec", tx: true, tmpl: "UPDATE `houses` SET {}`name` = ?, `town` = ?, `size` = ?, `price` = ?, `rent` = ?, `doors` = ?, `beds` = ?, `tiles` = ?, `guild` = ? WHERE `id` = ? AND `world_id` = ?{lim}", vals: []string{""}}}},
		{name: "UpdateHouses without flags", setup: func(d db.DB) {
			mustExec2(d, "INSERT INTO `houses` (`id`, `world_id`, `owner`, `name`) VALUES (5, 0, 0, 'x')")
		}, run: func(s *store, d db.DB) { s.UpdateHouses(0, []HouseSync{{ID: 5}}) },
			want: []want{ctl("begin"), prices, {kind: "exec", tx: true, tmpl: "UPDATE `houses` SET {}`doors` = ?, `beds` = ?, `tiles` = ? WHERE `id` = ? AND `world_id` = ?{lim}", vals: []string{""}}}},
		{name: "ExpiredAuctions", run: func(s *store, d db.DB) { s.ExpiredAuctions(0, testNow.Unix()) },
			want: []want{{
				kind: "store",
				tmpl: "SELECT `house_id`, `player_id`, `bid`, `endtime` FROM `house_auctions` WHERE `endtime` < ? AND `world_id` = ?",
				args: []any{testNow.Unix(), int32(0)},
				// Go also reads the expiration and filters by world for atomic settlement.
				cppTmpl: "SELECT `house_id`, `player_id`, `bid` FROM `house_auctions` WHERE `endtime` < {}",
			}}},
		{name: "SaveHouse", setup: func(d db.DB) {
			mustExec2(d, "INSERT INTO `houses` (`id`, `world_id`, `owner`, `name`) VALUES (1, 0, 0, 'x')")
		}, run: func(s *store, d db.DB) {
			s.SaveHouse(HouseRecord{ID: 1, Owner: 100, Lists: []HouseAccessList{{ListID: 256, Text: "a"}, {ListID: 257}, {ListID: 5, Text: "b"}}})
		}, want: append([]want{ctl("begin"), twr(houseUpd), twr(listDel)}, ins(true, listPre, "(?, ?, ?, ?)", 2)...)},
		{name: "LoadHouseData", run: func(s *store, d db.DB) { s.LoadHouseData(0) },
			want: []want{rd("SELECT `house_id`, `data` FROM `house_data` WHERE `world_id` = {}", "0")}},
		{name: "SaveHouseData", run: func(s *store, d db.DB) {
			s.SaveHouseData(0, []HouseBlob{{HouseID: 1, Data: []byte{1}}, {HouseID: 2}})
		}, want: append([]want{ctl("begin"), twr("DELETE FROM `house_data` WHERE `world_id` = ?")}, ins(true, "INSERT INTO `house_data` (`house_id`, `world_id`, `data`) VALUES ", "(?, ?, ?)", 2)...)},
		{name: "LoadHouseTiles", run: func(s *store, d db.DB) { s.LoadHouseTiles(0, 1) },
			want: []want{rd("SELECT * FROM `tiles` WHERE `house_id` = {} AND `world_id` = {}", "1", "0")}},
		{name: "TileIDAt", run: func(s *store, d db.DB) { s.TileIDAt(0, position.New(100, 200, 7)) },
			want: []want{rd("SELECT `id` FROM `tiles` WHERE `x` = {} AND `y` = {} AND `z` = {} AND `world_id` = {} LIMIT 1", "100", "200", "7", "0")}},
		{name: "LoadTileItems", run: func(s *store, d db.DB) { s.LoadTileItems(0, 5) },
			want: []want{rd("SELECT * FROM `tile_items` WHERE `tile_id` = {} AND `world_id` = {} ORDER BY `sid` DESC", "5", "0")}},
		{name: "SaveTiles", run: func(s *store, d db.DB) {
			s.SaveTiles(0, []TileRow{{ID: 1, HouseID: 1, Pos: position.New(1, 2, 3)}}, []TileItemRow{{TileID: 1, SID: 1}, {TileID: 1, SID: 2, PID: 1}})
		}, want: append([]want{ctl("begin"), twr("DELETE FROM `tile_items` WHERE `world_id` = ?"), twr("DELETE FROM `tiles` WHERE `world_id` = ?"),
			twr("INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) VALUES (?, ?, ?, ?, ?, ?)")}, ins(true, tileItPre, "(?, ?, ?, ?, ?, ?, ?)", 2)...)},

		{name: "GetGuildByID", run: func(s *store, d db.DB) { s.GetGuildByID(1) },
			want: []want{rd("SELECT `name` FROM `guilds` WHERE `id` = {} AND `world_id` = {} LIMIT 1", "1", "0")}},
		{name: "SwapGuildIDToOwner", run: func(s *store, d db.DB) { s.SwapGuildIDToOwner(1) },
			want: []want{rd("SELECT `ownerid` FROM `guilds` WHERE `id` = {} AND `world_id` = {} LIMIT 1", "1", "0")}},
		{name: "GuildExists", run: func(s *store, d db.DB) { s.GuildExists(1) },
			want: []want{rd("SELECT `id` FROM `guilds` WHERE `id` = {} AND `world_id` = {} LIMIT 1", "1", "0")}},
		{name: "GetRankIDByLevel", run: func(s *store, d db.DB) { s.GetRankIDByLevel(1, enums.GUILDLEVEL_VICE) },
			want: []want{rd(rankQ, "1", "2")}},
		{name: "GetRankEx without ID", run: func(s *store, d db.DB) { s.GetRankEx(0, 1, enums.GUILDLEVEL_VICE) },
			want: []want{rd("SELECT `id`, `name` FROM `guild_ranks` WHERE `guild_id` = {} AND `level` = {} LIMIT 1", "1", "2")}},
		{name: "GetRankEx with ID", run: func(s *store, d db.DB) { s.GetRankEx(2, 1, enums.GUILDLEVEL_VICE) },
			want: []want{rd("SELECT `id`, `name` FROM `guild_ranks` WHERE `guild_id` = {} AND `level` = {} AND `id` = {} LIMIT 1", "1", "2", "2")}},
		{name: "GetRank", run: func(s *store, d db.DB) { s.GetRank(100) }, want: []want{rd(rk("name"), "100")}},
		{name: "ChangeRank", run: func(s *store, d db.DB) { s.ChangeRank(1, "Vice-Leader", "V") },
			want: []want{rdText("SELECT `id` FROM `guild_ranks` WHERE `guild_id` = {} AND `name` {cmp}? LIMIT 1", "Vice-Leader", "1"), wr("UPDATE `guild_ranks` SET `name` = ? WHERE `id` = ?{lim}")}},
		{name: "JoinGuild", run: func(s *store, d db.DB) { s.JoinGuild(101, 1) },
			want: []want{rd("SELECT `id` FROM `guild_ranks` WHERE `guild_id` = {} AND `level` = {} LIMIT 1", "1", "1"), rd("SELECT `name` FROM `guilds` WHERE `id` = {} LIMIT 1", "1"), wr("UPDATE `players` SET `rank_id` = ? WHERE `id` = ?{lim}")}},
		{name: "ClearGuildMembers", run: func(s *store, d db.DB) { s.ClearGuildMembers(1) },
			want: []want{wr(clearGuildMembersQ)}},
		{name: "DisbandGuild", run: func(s *store, d db.DB) { s.DisbandGuild(1) },
			want: []want{ctl("begin"), twr("DELETE FROM `guilds` WHERE `id` = ?{lim}"), twr("DELETE FROM `guild_invites` WHERE `guild_id` = ?"), twr("DELETE FROM `guild_ranks` WHERE `guild_id` = ?")},
			sqliteTail: []want{
				twr("DELETE FROM `guild_kills` WHERE `guild_id` = ? OR `war_id` IN (SELECT `id` FROM `guild_wars` WHERE `guild_id` = ? OR `enemy_id` = ?)"),
				twr("DELETE FROM `guild_wars` WHERE `guild_id` = ? OR `enemy_id` = ?"),
			}},
		{name: "HasGuild", run: func(s *store, d db.DB) { s.HasGuild(100) }, want: []want{rd("SELECT `rank_id` FROM `players` WHERE `id` = {} LIMIT 1", "100")}},
		{name: "IsInvited", run: func(s *store, d db.DB) { s.IsInvited(1, 100) },
			want: []want{rd("SELECT `guild_id` FROM `guild_invites` WHERE `player_id` = {} AND `guild_id`= {} LIMIT 1", "100", "1")}},
		{name: "InvitePlayer", run: func(s *store, d db.DB) { s.InvitePlayer(1, 100) },
			want: []want{wr("INSERT INTO `guild_invites` (`player_id`, `guild_id`) VALUES (?, ?)")}},
		{name: "RevokeInvite", run: func(s *store, d db.DB) { s.RevokeInvite(1, 100) },
			want: []want{wr("DELETE FROM `guild_invites` WHERE `player_id` = ? AND `guild_id` = ?")}},
		{name: "GetGuildIDByGUID", run: func(s *store, d db.DB) { s.GetGuildIDByGUID(100) }, want: []want{rd(rk("guild_id"), "100")}},
		{name: "GetGuildLevel", run: func(s *store, d db.DB) { s.GetGuildLevel(100) }, want: []want{rd(rk("level"), "100")}},
		{name: "SetGuildLevel", run: func(s *store, d db.DB) { s.SetGuildLevel(100, enums.GUILDLEVEL_VICE) },
			want: []want{rd(rk("guild_id"), "100"), rd("SELECT `id` FROM `guild_ranks` WHERE `guild_id` = {} AND `level` = {} LIMIT 1", "1", "2"), wr("UPDATE `players` SET `rank_id` = ? WHERE `id` = ?{lim}")}},
		{name: "UpdateOwnerID", run: func(s *store, d db.DB) { s.UpdateOwnerID(1, 101) }, want: []want{wr("UPDATE `guilds` SET `ownerid` = ? WHERE `id` = ?{lim}")}},
		{name: "SetGuildNick", run: func(s *store, d db.DB) { s.SetGuildNick(100, "n") }, want: []want{wr("UPDATE `players` SET `guildnick` = ? WHERE `id` = ?{lim}")}},
		{name: "SetMotd", run: func(s *store, d db.DB) { s.SetMotd(1, "m") }, want: []want{wr("UPDATE `guilds` SET `motd` = ? WHERE `id` = ?{lim}")}},
		{name: "GetMotd", run: func(s *store, d db.DB) { s.GetMotd(1) }, want: []want{rd("SELECT `motd` FROM `guilds` WHERE `id` = {} LIMIT 1", "1")}},
		{name: "ResetGuildInformation", run: func(s *store, d db.DB) { s.ResetGuildInformation(100) },
			want: []want{wr("UPDATE `players` SET `rank_id` = 0, `guildnick` = '' WHERE `id` = ? AND `deleted` = 0{lim}")}},
		{name: "GuildWar continues", setup: func(d db.DB) { mustExec2(d, "UPDATE `guild_wars` SET `frags` = 5") }, run: func(s *store, d db.DB) { s.GuildWar(1, enums.WAR_GUILD) },
			want: []want{ctl("begin"), {kind: "exec", tx: true, tmpl: "UPDATE `guild_wars` SET `id` = `id` WHERE 0", sqliteOnly: true},
				{kind: "store", tx: true, tmpl: warSelectQ + " AND `w`.`status` IN (1, 4){lock}", args: []any{int64(1)}},
				twr("UPDATE `guild_wars` SET `guild_kills` = ?, `enemy_kills` = ? WHERE `id` = ?" + warActive)}},
		{name: "PlayerDeath with a guild kill", run: func(s *store, d db.DB) {
			s.PlayerDeath(100, 20, testNow.Unix(), []DeathKiller{{PlayerGUID: 101, Last: true, WarID: 3}}, &GuildKill{GuildID: 1, WarID: 3})
		}, want: []want{ctl("begin"),
			twr("INSERT INTO `player_deaths` (`player_id`, `date`, `level`) VALUES (?, ?, ?)"),
			twr("INSERT INTO `killers` (`death_id`, `final_hit`, `unjustified`, `war`) VALUES (?, ?, ?, ?)"),
			twr("INSERT INTO `player_killers` (`kill_id`, `player_id`) VALUES (?, ?)"),
			twr("INSERT INTO `guild_kills` (`guild_id`, `war_id`, `death_id`) VALUES (?, ?, ?)")}},

		{name: "GetLastIPByName", run: func(s *store, d db.DB) { s.GetLastIPByName("Heroi") },
			want: []want{findHeroiAcrossWorlds, rdArgs("SELECT `lastip` FROM `players` WHERE `id` = ? AND `deleted` = 0 LIMIT 1", uint32(100))}},
		{name: "GetAccountIDByName", run: func(s *store, d db.DB) { s.GetAccountIDByName("Heroi") },
			want: []want{findHeroiAcrossWorlds}},
		{name: "SaveAccount", run: func(s *store, d db.DB) { s.SaveAccount(Account{Number: 10}) },
			want: []want{wr("UPDATE `accounts` SET `premdays` = ?, `warnings` = ?, `lastday` = ? WHERE `id` = ?{lim}")}},

		{name: "AddIPBanishment", run: func(s *store, d db.DB) { s.AddIPBanishment(2, 9, 5, "c", 1, MaskAll, "s") },
			want: []want{rd("SELECT `id`, `value`, `param`, `expires` FROM `bans` WHERE `type` = {} AND `active` = 1", "1"), wr(banPre + "?, ?, ?, ?, ?, ?)")}},
		{name: "AddPlayerBanishment", run: func(s *store, d db.DB) {
			s.AddPlayerBanishment(101, 9, 5, enums.ACTION_BANISHMENT, "c", 1, PlayerBanBanishment, "")
		}, want: []want{rd("SELECT `id` FROM `bans` WHERE `type` = {} AND `value` = {} AND `param` = {} AND `active` = 1 LIMIT 1", "2", "101", "3"), wr(banAct)}},
		{name: "AddPlayerBanishmentByName", run: func(s *store, d db.DB) {
			s.AddPlayerBanishmentByName("Amigo", 9, 5, enums.ACTION_BANISHMENT, "c", 1, PlayerBanBanishment, "")
		}, want: []want{rdPlayerName("Amigo", false, "Am", "An", "am", "an", "AM", "AN", "aM", "aN"),
			rd("SELECT `id` FROM `bans` WHERE `type` = {} AND `value` = {} AND `param` = {} AND `active` = 1 LIMIT 1", "2", "101", "3"), wr(banAct)}},
		{name: "AddNotation", run: func(s *store, d db.DB) { s.AddNotation(10, 4, "c", 1, 100, "s") },
			want: []want{wr("INSERT INTO `bans` (`id`, `type`, `value`, `param`, `expires`, `added`, `admin_id`, `comment`, `reason`, `statement`) VALUES (NULL, ?, ?, ?, '-1', ?, ?, ?, ?, ?)")}},
		{name: "AddStatement with a channel", run: func(s *store, d db.DB) { s.AddStatement(100, 6, "c", 1, 3, "s") },
			want: []want{wr("INSERT INTO `bans` (`id`, `type`, `value`, `param`, `expires`, `added`, `admin_id`, `comment`, `reason`, `statement`) VALUES (NULL, ?, ?, ?, '-1', ?, ?, ?, ?, ?)")}},
		{name: "AddStatement without a channel", run: func(s *store, d db.DB) { s.AddStatement(100, 6, "c", 1, -1, "s") },
			want: []want{wr("INSERT INTO `bans` (`id`, `type`, `value`, `expires`, `added`, `admin_id`, `comment`, `reason`, `statement`) VALUES (NULL, ?, ?, '-1', ?, ?, ?, ?, ?)")}},
		{name: "RemoveIPBanishment", run: func(s *store, d db.DB) { s.RemoveIPBanishment(2, MaskAll) },
			want: []want{wr(bansUpd + "`value` = ? AND `param` = ? AND `type` = ? AND `active` = 1{lim}")}},
		{name: "RemovePlayerBanishment", run: func(s *store, d db.DB) { s.RemovePlayerBanishment(100, PlayerBanLock) },
			want: []want{wr(bansUpd + "`value` = ? AND `param` = ? AND `type` = ? AND `active` = 1{lim}")}},
		{name: "RemoveAccountBanishment with a player", run: func(s *store, d db.DB) { s.RemoveAccountBanishment(10, 100) },
			want: []want{wr(bansUpd + "`value` = ? AND `param` = ? AND `type` = ? AND `active` = 1{lim}")}},
		{name: "RemoveNotations", run: func(s *store, d db.DB) { s.RemoveNotations(10, 100) },
			want: []want{wr(bansUpd + "`value` = ? AND `param` = ? AND `type` = ? AND `active` = 1")}},
		{name: "RemoveStatements", run: func(s *store, d db.DB) { s.RemoveStatements(100, 3) },
			want: []want{wr(bansUpd + "`value` = ? AND `param` = ? AND `type` = ? AND `active` = 1")}},
		{name: "GetNotationsCount", run: func(s *store, d db.DB) { s.GetNotationsCount(10, 100) },
			want: []want{rd("SELECT COUNT(`id`) AS `count` FROM `bans` WHERE `value` = {} AND `param` = {} AND `type` = {} AND `active` = 1", "10", "100", "4")}},
		{name: "GetStatementsCount", run: func(s *store, d db.DB) { s.GetStatementsCount(100, 3) },
			want: []want{rd("SELECT COUNT(`id`) AS `count` FROM `bans` WHERE `value` = {} AND `param` = {} AND `type` = {} AND `active` = 1", "100", "3", "5")}},
		{name: "GetBanList", run: func(s *store, d db.DB) { s.GetBanList(BanPlayer, 100, 2) },
			want: []want{rd("SELECT * FROM `bans` WHERE `value` = {} AND `param` = {} AND `type` = {} AND `active` = 1 AND (`expires` > {} OR `expires` <= 0)", "100", "2", "2", nowS)}},
		{name: "ClearTemporials", run: func(s *store, d db.DB) { s.ClearTemporials() },
			want: []want{wr("UPDATE `bans` SET `active` = 0 WHERE `expires` <= ? AND `expires` >= 0 AND `active` = 1")}},
	}
}
