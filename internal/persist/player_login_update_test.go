// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"math"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
)

// MySQL gets the login-only UPDATE as fixed text with typed decimals; SQLite keeps bound values.
func TestLoginUpdateStatement(t *testing.T) {
	const set = "UPDATE `players` SET `lastlogin` = "
	cases := []struct {
		name      string
		mysql     bool
		rec       PlayerRecord
		wantSQL   string
		wantArgs  []any
		wantStore [3]int64
	}{
		{"mysql typical", true, PlayerRecord{GUID: 100, LastLogin: 1700000000, LastIP: 0x0100007f},
			set + "1700000000, `lastip` = 16777343 WHERE `id` = 100 LIMIT 1;", nil, [3]int64{1700000000, 16777343, 100}},
		{"mysql maximum unsigned values", true, PlayerRecord{GUID: math.MaxUint32, LastLogin: math.MaxInt64, LastIP: math.MaxUint32},
			set + "9223372036854775807, `lastip` = 4294967295 WHERE `id` = 4294967295 LIMIT 1;", nil,
			[3]int64{math.MaxInt64, math.MaxUint32, math.MaxUint32}},
		{"mysql zero and negative login time", true, PlayerRecord{GUID: 2, LastLogin: -1},
			set + "-1, `lastip` = 0 WHERE `id` = 2 LIMIT 1;", nil, [3]int64{-1, 0, 2}},
		{"mysql minimum login time", true, PlayerRecord{GUID: 2, LastLogin: math.MinInt64, LastIP: 1},
			set + "-9223372036854775808, `lastip` = 1 WHERE `id` = 2 LIMIT 1;", nil, [3]int64{math.MinInt64, 1, 2}},
		{"sqlite keeps bound values", false, PlayerRecord{GUID: math.MaxUint32, LastLogin: -1, LastIP: math.MaxUint32},
			set + "?, `lastip` = ? WHERE `id` = ?;", []any{int64(-1), int64(math.MaxUint32), int64(math.MaxUint32)},
			[3]int64{-1, math.MaxUint32, math.MaxUint32}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			real := dbtest.New(t)
			dbtest.AddAccount(t, real, dbtest.Account{ID: 10, Name: "Conta10", Password: "pw"})
			dbtest.AddPlayer(t, real, dbtest.Player{ID: c.rec.GUID, Name: "A", AccountID: 10})
			var base db.Source = real
			if c.mysql {
				base = mysqlish{real}
			}
			tx, err := base.NewScope().Begin()
			if err != nil {
				t.Fatal(err)
			}
			q, args := loginUpdate(tx, &c.rec)
			if err := tx.Rollback(); err != nil { // SQLite has one connection; free it before the write below.
				t.Fatal(err)
			}
			if q != c.wantSQL {
				t.Errorf("SQL = %q, want %q", q, c.wantSQL)
			}
			if !reflect.DeepEqual(args, c.wantArgs) {
				t.Errorf("args = %#v, want %#v", args, c.wantArgs)
			}

			// The text form must store the same values as the bound form.
			run := strings.TrimSuffix(q, " LIMIT 1;")
			if _, err := real.Exec(run, args...); err != nil {
				t.Fatal(err)
			}
			r, err := real.StoreQuery("SELECT `lastlogin`, `lastip` FROM `players` WHERE `id` = " + strconv.FormatUint(uint64(c.rec.GUID), 10))
			if err != nil || r == nil {
				t.Fatalf("read back: %v", err)
			}
			defer r.Close()
			if got := [3]int64{r.Int("lastlogin"), r.Int("lastip"), int64(c.rec.GUID)}; got != c.wantStore {
				t.Errorf("stored = %v, want %v", got, c.wantStore)
			}
		})
	}
}

// The login-only save sends the text statement with no arguments on MySQL and bound ones on SQLite.
func TestSavePlayerLoginUpdateArguments(t *testing.T) {
	for _, mysql := range []bool{true, false} {
		name := "sqlite"
		if mysql {
			name = "mysql"
		}
		t.Run(name, func(t *testing.T) {
			real := dbtest.New(t)
			dbtest.AddAccount(t, real, dbtest.Account{ID: 10, Name: "Conta10", Password: "pw"})
			dbtest.AddPlayer(t, real, dbtest.Player{ID: 100, Name: "A", AccountID: 10})
			var base db.Source = real
			if mysql {
				base = mysqlish{real}
			}
			spy := dbtest.NewSpy(base)
			s := New(spy, testConfig())
			rec := PlayerRecord{GUID: 100, Name: "A", LastLogin: 5, LastIP: 7}
			spy.Reset()
			if !s.SavePlayer(&rec, false, false) {
				t.Fatal("SavePlayer failed")
			}
			var updates []dbtest.Statement
			for _, st := range spy.Statements() {
				if st.Kind == "exec" && strings.HasPrefix(st.SQL, "UPDATE `players`") {
					updates = append(updates, st)
				}
			}
			if len(updates) != 1 {
				t.Fatalf("player updates = %d, want 1", len(updates))
			}
			if mysql && len(updates[0].Args) != 0 {
				t.Errorf("MySQL update args = %#v, want none", updates[0].Args)
			}
			if !mysql && len(updates[0].Args) != 3 {
				t.Errorf("SQLite update args = %#v, want 3", updates[0].Args)
			}
		})
	}
}
