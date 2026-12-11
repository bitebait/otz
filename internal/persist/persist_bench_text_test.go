// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"strconv"
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
)

const benchLoginPlayers = 10

// mysqlStatementCounters reads the server counters that show how many prepared-statement
// round trips a benchmark used. It returns nil for other engines.
func mysqlStatementCounters(b *testing.B, d db.Source) map[string]int64 {
	b.Helper()
	if d.Engine() != db.EngineMySQL {
		return nil
	}
	r, err := d.StoreQuery("SHOW GLOBAL STATUS WHERE `Variable_name` IN ('Com_stmt_prepare', 'Com_stmt_execute', 'Com_stmt_close')")
	if err != nil {
		b.Fatal(err)
	}
	counters := map[string]int64{}
	if r == nil {
		return counters
	}
	defer r.Close()
	for {
		n, err := strconv.ParseInt(r.String("Value"), 10, 64)
		if err != nil {
			b.Fatal(err)
		}
		counters[r.String("Variable_name")] = n
		if !r.Next() {
			return counters
		}
	}
}

// reportMySQLStatementCounters reports server-side prepare, execute and close commands per operation.
// The counters are global, so run it only against a disposable instance with no other clients.
func reportMySQLStatementCounters(b *testing.B, d db.Source) func() {
	before := mysqlStatementCounters(b, d)
	if before == nil {
		return func() {}
	}
	return func() {
		after := mysqlStatementCounters(b, d)
		ops := float64(b.N)
		b.ReportMetric(float64(after["Com_stmt_prepare"]-before["Com_stmt_prepare"])/ops, "stmt-prepare/op")
		b.ReportMetric(float64(after["Com_stmt_execute"]-before["Com_stmt_execute"])/ops, "stmt-execute/op")
		b.ReportMetric(float64(after["Com_stmt_close"]-before["Com_stmt_close"])/ops, "stmt-close/op")
	}
}

// Login-only save: the save flag read plus the lastlogin and lastip UPDATE.
func BenchmarkPersistSavePlayerLogin(b *testing.B) {
	benchmarkPersistBackends(b, func(b *testing.B, open func(*testing.B) db.Source) {
		d := open(b)
		s, rec := persistPlayerBenchOn(b, d)
		rec.Saving = false
		defer reportPersistBenchSQL(b, d)()
		defer reportMySQLStatementCounters(b, d)()
		b.ReportAllocs()
		for b.Loop() {
			rec.LastLogin ^= 1
			if !s.SavePlayer(&rec, false, false) {
				b.Fatal("SavePlayer")
			}
		}
	})
}

// World save with login-only players: per player, the world-scoped save flag read and the login UPDATE.
func BenchmarkPersistSaveWorldLoginPlayers(b *testing.B) {
	benchmarkPersistBackends(b, func(b *testing.B, open func(*testing.B) db.Source) {
		d := open(b)
		if spy, ok := d.(*dbtest.Spy); ok {
			d = spy.Source // The world writer needs the context-aware source.
		}
		if err := db.EnsureWorldSaveSchema(d); err != nil {
			b.Fatal(err)
		}
		dbtest.AddAccount(b, d, dbtest.Account{ID: benchAccountID, Name: "Conta10", Password: "pw10"})
		batch := WorldSaveBatch{ID: 1, HouseItems: HouseItemsRelational}
		for k := range benchLoginPlayers {
			guid := uint32(100 + k)
			dbtest.AddPlayer(b, d, dbtest.Player{ID: guid, Name: "Bench" + strconv.Itoa(k), AccountID: benchAccountID})
			batch.Players = append(batch.Players, PlayerRecord{GUID: guid, AccountID: benchAccountID, LastLogin: 1700000000, LastIP: 0x0100007f})
		}
		w := NewWorldSaveWriter(d.(db.ContextSource), Config{})
		if got := w.SaveWorld(b.Context(), batch); got.Outcome != WorldSaveCommitted {
			b.Fatalf("baseline save = %+v", got)
		}
		defer reportMySQLStatementCounters(b, d)()
		b.ReportAllocs()
		for b.Loop() {
			batch.ID++
			for k := range batch.Players {
				batch.Players[k].LastLogin ^= 1
			}
			if got := w.SaveWorld(b.Context(), batch); got.Outcome != WorldSaveCommitted {
				b.Fatalf("save = %+v", got)
			}
		}
	})
}
