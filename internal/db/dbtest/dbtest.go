// SPDX-License-Identifier: GPL-3.0-or-later

// Package dbtest imports the original SQLite schema into disposable fixtures.

package dbtest

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/db"
)

// SchemaPath resolves the schema relative to this source file.
func SchemaPath() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..", "..", "reference", "3777", "schemas", "sqlite.sql")
}

// NewPureSchema imports the unmodified schema. SQLite rejects the Account
// Manager INSERT due to a missing comma, so the players table starts empty.
func NewPureSchema(t testing.TB) db.Source { return open(t, nil, false) }

// NewPureSchemaLogged accepts a logger. Nil sends output to the test log.
func NewPureSchemaLogged(t testing.TB, log *slog.Logger) db.Source { return open(t, log, false) }

// NewWithAccountManager explicitly inserts the player missing from NewPureSchema.
func NewWithAccountManager(t testing.TB) db.Source { return open(t, nil, true) }

// NewWithAccountManagerLogged accepts a logger. Nil sends output to the test log.
func NewWithAccountManagerLogged(t testing.TB, log *slog.Logger) db.Source { return open(t, log, true) }

// New is an alias for NewWithAccountManager.
func New(t testing.TB) db.Source { return NewWithAccountManager(t) }

// NewLogged is an alias for NewWithAccountManagerLogged.
func NewLogged(t testing.TB, log *slog.Logger) db.Source { return NewWithAccountManagerLogged(t, log) }

func open(t testing.TB, log *slog.Logger, accountManager bool) db.Source {
	t.Helper()
	raw, err := os.ReadFile(SchemaPath())
	if err != nil {
		t.Skipf("schemas/sqlite.sql unavailable (reference/ is not tracked in Git): %v", err)
	}
	file := filepath.Join(t.TempDir(), "fixture.s3db")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if log == nil {
		log = slog.New(slog.NewTextHandler(testWriter{t}, nil))
	}
	h, err := db.Open(db.Options{Type: "sqlite", File: file, Logger: log})
	if err != nil {
		t.Fatalf("dbtest: open: %v", err)
	}
	t.Cleanup(func() { h.Close() })
	loadSchema(t, h, string(raw), accountManager)
	return h
}

type testWriter struct{ t testing.TB }

// Write routes a logger write to the owning test without adding a second newline.
func (w testWriter) Write(p []byte) (int, error) {
	w.t.Log(strings.TrimRight(string(p), "\n"))
	return len(p), nil
}

const accountManagerInsert = `INSERT INTO "players" VALUES (1, 'Account Manager'`

// IsAccountManagerInsert identifies the malformed schema statement.
func IsAccountManagerInsert(stmt string) bool {
	return strings.HasPrefix(strings.TrimSpace(stmt), accountManagerInsert)
}

// loadSchema optionally runs a corrected Account Manager INSERT separately.
// It still precedes oncreate_players, so it does not create skills for that player.
func loadSchema(t testing.TB, d db.DB, schema string, accountManager bool) {
	t.Helper()
	for _, stmt := range splitSchema(schema) {
		if IsAccountManagerInsert(stmt) {
			if !accountManager {
				continue
			}
			fixed := strings.Replace(stmt, "0 '');", "0, '');", 1)
			if fixed == stmt {
				t.Fatalf("dbtest: the Account Manager INSERT changed in the schema (line 114)")
			}
			stmt = fixed
		}
		if err := d.Query(stmt); err != nil {
			t.Fatalf("dbtest: schema (%.70q): %v", stmt, err)
		}
	}
}

// splitSchema treats END; as the statement terminator inside CREATE TRIGGER.
func splitSchema(s string) []string {
	var out []string
	var cur []string
	trigger := false
	for _, line := range strings.Split(s, "\n") {
		if len(cur) == 0 && strings.TrimSpace(line) == "" {
			continue
		}
		if len(cur) == 0 {
			trigger = strings.HasPrefix(strings.ToUpper(strings.TrimSpace(line)), "CREATE TRIGGER")
		}
		cur = append(cur, line)
		end := strings.HasSuffix(strings.TrimSpace(line), ";")
		if trigger {
			end = strings.TrimSpace(line) == "END;"
		}
		if end {
			out = append(out, strings.Join(cur, "\n"))
			cur = nil
		}
	}
	return out
}

// Account describes a fixture row whose password is stored verbatim.
type Account struct {
	ID       uint32
	Name     string
	Password string // Stored verbatim, including any precomputed hash.
	PremDays int
	LastDay  int
	GroupID  int
	Key      string
	Warnings int
}

// AddAccount inserts a fixture account, supplying the default group and recovery key when omitted.
func AddAccount(t testing.TB, d db.DB, a Account) {
	t.Helper()
	if a.GroupID == 0 {
		a.GroupID = 1
	}
	if a.Key == "" {
		a.Key = "0"
	}
	_, err := d.Exec("INSERT INTO `accounts` (`id`, `name`, `password`, `premdays`, `lastday`, `key`, `warnings`, `group_id`) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
		a.ID, a.Name, a.Password, a.PremDays, a.LastDay, a.Key, a.Warnings, a.GroupID)
	if err != nil {
		t.Fatalf("dbtest: account %q: %v", a.Name, err)
	}
}

// Player uses schema defaults for zero-valued numeric fields.
type Player struct {
	ID               uint32
	Name             string
	AccountID        uint32
	GroupID          int
	WorldID          int
	Level            int
	Vocation         int
	TownID           int
	PosX, PosY, PosZ int
	Deleted          int
	Save             int
}

// AddPlayer relies on oncreate_players to create the seven skill rows.
func AddPlayer(t testing.TB, d db.DB, p Player) {
	t.Helper()
	if p.GroupID == 0 {
		p.GroupID = 1
	}
	if p.Level == 0 {
		p.Level = 1
	}
	if p.TownID == 0 {
		p.TownID = 1
	}
	if p.Save == 0 {
		p.Save = 1
	}
	_, err := d.Exec("INSERT INTO `players` (`id`, `name`, `group_id`, `account_id`, `world_id`, `level`, `vocation`, `town_id`, `posx`, `posy`, `posz`, `conditions`, `rank_id`, `deleted`, `save`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?)",
		p.ID, p.Name, p.GroupID, p.AccountID, p.WorldID, p.Level, p.Vocation, p.TownID, p.PosX, p.PosY, p.PosZ, []byte{}, p.Deleted, p.Save)
	if err != nil {
		t.Fatalf("dbtest: player %q: %v", p.Name, err)
	}
}

// Count reads an aggregate from the column aliased as n and fails the test if it cannot query the count.
func Count(t testing.TB, d db.DB, q string) int64 {
	t.Helper()
	r, err := d.StoreQuery(q)
	if err != nil || r == nil {
		t.Fatalf("dbtest: %s: r=%v err=%v", q, r, err)
	}
	defer r.Close()
	return r.Int("n")
}

// Dump returns stable text for snapshot comparisons.
func Dump(t testing.TB, d db.DB, selectSQL string, cols ...string) string {
	t.Helper()
	r, err := d.StoreQuery(selectSQL)
	if err != nil {
		t.Fatalf("dbtest: %s: %v", selectSQL, err)
	}
	if r == nil {
		return ""
	}
	defer r.Close()
	var b strings.Builder
	for {
		for i, c := range cols {
			if i > 0 {
				b.WriteByte('|')
			}
			fmt.Fprintf(&b, "%s=%x", c, r.Blob(c))
		}
		b.WriteByte('\n')
		if !r.Next() {
			break
		}
	}
	return b.String()
}

// DumpTable defaults to rowid order when orderBy is empty.
func DumpTable(t testing.TB, d db.DB, table, orderBy string) string {
	t.Helper()
	r, err := d.StoreQuery("PRAGMA table_info(`" + table + "`)")
	if err != nil || r == nil {
		t.Fatalf("dbtest: table %q: %v", table, err)
	}
	var cols []string
	for {
		cols = append(cols, r.String("name"))
		if !r.Next() {
			break
		}
	}
	r.Close()
	if orderBy == "" {
		orderBy = "rowid"
	}
	return table + "\n" + Dump(t, d, "SELECT * FROM `"+table+"` ORDER BY "+orderBy, cols...)
}
