// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
)

type sqliteFake struct{ batchFake }

func (f *sqliteFake) MultiInsert() bool { return false }

func TestInserterSQLiteGroupBoundary(t *testing.T) {
	run := func(t *testing.T, cols, rows int) (per []int, args []any) {
		t.Helper()
		f := &sqliteFake{}
		ins := newInserter(f, "INSERT INTO t VALUES ")
		for r := range rows {
			row := make([]any, cols)
			for c := range row {
				row[c] = int64(r*cols + c)
			}
			if err := ins.addRow(row...); err != nil {
				t.Fatal(err)
			}
		}
		if err := ins.flushRows(); err != nil {
			t.Fatal(err)
		}
		for i, s := range f.stmts {
			per = append(per, rowsIn(s))
			if got := strings.Count(s, "?"); got != len(f.args[i]) || got > sqliteParamBudget && rowsIn(s) > 1 {
				t.Fatalf("statement %d: %d placeholders, %d args", i, got, len(f.args[i]))
			}
			args = append(args, f.args[i]...)
		}
		return per, args
	}
	cases := []struct {
		name       string
		cols, rows int
		want       []int
	}{
		{"fills one batch exactly at two columns", 2, 450, []int{450}},
		{"spills one row past two columns", 2, 451, []int{450, 1}},
		{"fills one batch exactly at six columns", 6, 150, []int{150}},
		{"spills one row past six columns", 6, 151, []int{150, 1}},
		{"splits a seven column batch under the budget", 7, 129, []int{128, 1}},
		{"writes rows wider than the budget one by one", 901, 2, []int{1, 1}},
		{"writes nothing for zero rows", 3, 0, nil},
		{"writes a single row alone", 3, 1, []int{1}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			per, args := run(t, c.cols, c.rows)
			if !slices.Equal(per, c.want) {
				t.Errorf("%d cols, %d rows: batches %v, want %v", c.cols, c.rows, per, c.want)
			}
			for i, a := range args {
				if a != int64(i) {
					t.Fatalf("%d cols, %d rows: argument %d is %v, order changed", c.cols, c.rows, i, a)
				}
			}
		})
	}
}

// head returns at most the first root so a failure message never panics on an empty list.
func head(roots []ItemRecord) []ItemRecord { return roots[:min(len(roots), 1)] }

// A failed flush leaves the incoming row out of the batch.
func TestInserterSQLiteFailedFlushDropsNewRow(t *testing.T) {
	f := &sqliteFake{batchFake{fail: map[int]bool{0: true}}}
	ins := newInserter(f, "INSERT INTO t VALUES ")
	for range 450 {
		if err := ins.addRow(int64(1), int64(2)); err != nil {
			t.Fatal(err)
		}
	}
	if err := ins.addRow(int64(3), int64(4)); err == nil {
		t.Fatal("full batch failure was not reported")
	}
	if err := ins.flushRows(); err != nil || len(f.stmts) != 1 {
		t.Fatalf("rejected row was written again: %d executions, %v", len(f.stmts), err)
	}
}

func TestSQLiteSavePlayerGroupsRows(t *testing.T) {
	s, d := env(t)
	world(t, s, d)
	cppRows(t, d)
	rec := antiExploitLoad(t, s, "Heroi")
	rec.Saving = true
	rec.Spells = nil
	for i := range 1000 {
		rec.Spells = append(rec.Spells, fmt.Sprintf("spell %04d", i))
	}
	kids := make([]ItemRecord, 0, 300)
	for i := range 300 {
		kids = append(kids, item(0, 2148, uint16(i%100+1), []byte{byte(i)}))
	}
	rec.Depots = []ItemRecord{item(5, 2591, 1, []byte{1}, kids...)}
	for i := range 400 {
		rec.Depots = append(rec.Depots, item(int32(6+i%90), 2160, 1, []byte{byte(i), 7}))
	}

	spy := dbtest.NewSpy(d)
	if !New(spy, testConfig()).SavePlayer(&rec, false, false) {
		t.Fatal("SavePlayer failed")
	}
	inserts := map[string]int{}
	for _, st := range spy.Statements() {
		if st.Kind == "exec" && strings.HasPrefix(st.SQL, "INSERT INTO `player_") {
			inserts[strings.Fields(st.SQL)[2]]++
		}
	}
	// 1000 spells at 2 columns and 701 depot rows at 6 columns.
	if inserts["`player_spells`"] != 3 || inserts["`player_depotitems`"] != 5 {
		t.Fatalf("grouped inserts: %v", inserts)
	}
	got := antiExploitLoad(t, s, "Heroi")
	if !slices.Equal(got.Spells, rec.Spells) {
		t.Fatalf("spells changed: %d stored, %d saved", len(got.Spells), len(rec.Spells))
	}
	if want := renumber(rec.Depots); !reflect.DeepEqual(got.Depots, want) {
		t.Fatalf("depot changed: %d roots stored, %d saved; first %+v vs %+v", len(got.Depots), len(want), head(got.Depots), head(want))
	}
}

// A row rejected inside a group rolls the whole save back.
func TestSQLiteGroupedInsertFailureRollsBack(t *testing.T) {
	s, d := env(t)
	world(t, s, d)
	cppRows(t, d)
	before := antiExploitLoad(t, s, "Heroi")
	rec := before
	rec.Saving = true
	rec.Spells = []string{"a", "b", "a"}
	if s.SavePlayer(&rec, false, false) {
		t.Fatal("duplicate spell acknowledged")
	}
	if got := antiExploitLoad(t, s, "Heroi"); !reflect.DeepEqual(got, before) {
		t.Fatal("failed save left rows behind")
	}
	var _ db.DB = d
}
