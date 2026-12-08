// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
)

const (
	benchAccountID  = 10
	benchPlayerName = "Heroi"
)

func persistPlayerBenchFixture(t testing.TB) (*store, PlayerRecord) {
	t.Helper()
	d := dbtest.NewPureSchema(t)
	s := New(d, testConfig())
	dbtest.AddAccount(t, d, dbtest.Account{ID: benchAccountID, Name: "Conta10", Password: "pw10"})
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 100, Name: benchPlayerName, AccountID: benchAccountID})
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 101, Name: "Amigo1", AccountID: benchAccountID})
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 102, Name: "Amigo2", AccountID: benchAccountID})

	rec := fullRecord()
	if !s.SavePlayer(&rec, false, false) {
		t.Fatal("failed to save the player fixture")
	}
	return s, rec
}

func persistHouseBenchFixture(t testing.TB) (*store, []HouseRecord) {
	t.Helper()
	d := dbtest.NewPureSchema(t)
	s := New(d, testConfig())
	if _, err := d.Exec("INSERT INTO houses (id, owner, name) VALUES (10, 0, 'Casa 10'), (11, 0, 'Casa 11')"); err != nil {
		t.Fatalf("failed to insert the fixture houses: %v", err)
	}
	houses := []HouseRecord{
		{
			ID: 10, Owner: 100, Paid: 1700000000, Warnings: 1, LastWarning: 1699990000,
			Lists: []HouseAccessList{
				{ListID: 0x100, Text: "Amigo1\nAmigo2"},
				{ListID: 0x101, Text: "Amigo1"},
				{ListID: 5, Text: "Amigo2"},
			},
		},
		{
			ID: 11, Owner: 101, Paid: 1700000100,
			Lists: []HouseAccessList{{ListID: 0x100, Text: "Heroi"}},
		},
	}
	if !s.SaveHouses(houses) {
		t.Fatal("failed to save the house fixture")
	}
	return s, houses
}

func BenchmarkPersistLoadAccount(b *testing.B) {
	s, _ := persistPlayerBenchFixture(b)
	b.ReportAllocs()
	for b.Loop() {
		if a := s.LoadAccount(benchAccountID, false); a.Number != benchAccountID || len(a.Characters) != 3 {
			b.Fatalf("LoadAccount: id=%d, characters=%d", a.Number, len(a.Characters))
		}
	}
}

func BenchmarkPersistLoadPlayer(b *testing.B) {
	s, rec := persistPlayerBenchFixture(b)
	b.ReportAllocs()
	for b.Loop() {
		if got, ok := s.LoadPlayer(benchPlayerName, false); !ok || got.GUID != rec.GUID {
			b.Fatalf("LoadPlayer: guid=%d, ok=%t", got.GUID, ok)
		}
	}
}

func BenchmarkPersistSavePlayer(b *testing.B) {
	s, rec := persistPlayerBenchFixture(b)
	b.ReportAllocs()
	for b.Loop() {

		rec.LastLogin ^= 1
		if !s.SavePlayer(&rec, false, false) {
			b.Fatal("SavePlayer")
		}
	}
}

func BenchmarkPersistSaveHouses(b *testing.B) {
	s, houses := persistHouseBenchFixture(b)
	b.ReportAllocs()
	for b.Loop() {
		houses[0].Paid ^= 1
		if !s.SaveHouses(houses) {
			b.Fatal("SaveHouses")
		}
	}
}

func BenchmarkUpdateHouses(b *testing.B) {
	for _, mode := range []string{"new", "existing"} {
		b.Run(mode, func(b *testing.B) {
			d := dbtest.NewPureSchema(b)
			s := New(d, testConfig())
			houses := make([]HouseSync, 1500)
			for i := range houses {
				houses[i] = HouseSync{
					ID: uint32(i + 1), Name: strconv.Itoa(i + 1), TownID: 1, Price: 400, Tiles: 10,
					Flags: HouseSyncName | HouseSyncTown | HouseSyncPrice,
				}
			}
			if mode == "existing" {
				if _, ok := s.UpdateHouses(0, houses); !ok {
					b.Fatal("UpdateHouses setup failed")
				}
			}

			b.ReportAllocs()
			for b.Loop() {
				for i := range houses {
					houses[i].Doors ^= 1
				}
				if changed, ok := s.UpdateHouses(0, houses); !ok || len(changed) != len(houses) {
					b.Fatalf("UpdateHouses changed=%d, ok=%t", len(changed), ok)
				}
				if mode == "new" {
					b.StopTimer()
					if _, err := d.Exec("DELETE FROM `houses`"); err != nil {
						b.Fatal(err)
					}
					b.StartTimer()
				}
			}
		})
	}
}

func BenchmarkPersistConcurrentReadsAndSaves(b *testing.B) {
	b.Run("sqlite", func(b *testing.B) {
		benchmarkPersistSaveAndLoad(b, func(b *testing.B) db.Source {
			return dbtest.NewPureSchema(b)
		})
	})
	b.Run("mysql", func(b *testing.B) {
		spec := os.Getenv(mysqlEnvVar)
		if spec == "" {
			b.Skip("configure " + mysqlEnvVar + " with a disposable MariaDB instance on loopback")
		}
		at, slash := strings.LastIndexByte(spec, '@'), strings.LastIndexByte(spec, '/')
		if at < 0 || slash <= at {
			b.Fatal(mysqlEnvVar + " is invalid")
		}
		host, portText, err := net.SplitHostPort(spec[at+1 : slash])
		port, portErr := strconv.Atoi(portText)
		if err != nil || host != "127.0.0.1" || portErr != nil || port < 1 || port > 65535 {
			b.Fatal("MySQL benchmark requires 127.0.0.1 and an explicit port")
		}
		user, pass, _ := strings.Cut(spec[:at], ":")
		options := db.Options{Type: "mysql", Host: host, Port: port, User: user, Pass: pass,
			Name: spec[slash+1:], MaxConns: 2, ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second}
		benchmarkPersistSaveAndLoad(b, func(b *testing.B) db.Source {
			return openPersistBenchMySQL(b, options)
		})
	})
}

func openPersistBenchMySQL(b *testing.B, options db.Options) db.Source {
	b.Helper()
	raw, err := os.ReadFile(strings.Replace(dbtest.SchemaPath(), "sqlite.sql", "mysql.sql", 1))
	if err != nil {
		b.Fatal(err)
	}
	admin, err := db.Open(options)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = admin.Close() })
	name := fmt.Sprintf("tfs3777_bench_%d", time.Now().UnixNano())
	if err := admin.Query("CREATE DATABASE `" + name + "`"); err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		if err := admin.Query("DROP DATABASE `" + name + "`"); err != nil {
			b.Error(err)
		}
	})
	options.Name = name
	d, err := db.Open(options)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = d.Close() })
	for _, stmt := range splitMySQLSchema(string(raw)) {
		if err := d.Query(stmt); err != nil {
			b.Fatal(err)
		}
	}
	return d
}

func benchmarkPersistSaveAndLoad(b *testing.B, open func(*testing.B) db.Source) {
	for _, variant := range []struct {
		name string
		save int
	}{{"short-save", 0}, {"full-save", 1}} {
		b.Run(variant.name, func(b *testing.B) {
			d := open(b)
			s := New(d, testConfig())
			dbtest.AddAccount(b, d, dbtest.Account{ID: 10, Name: "writer", Password: "pw"})
			dbtest.AddAccount(b, d, dbtest.Account{ID: 11, Name: "reader", Password: "pw"})
			dbtest.AddPlayer(b, d, dbtest.Player{ID: 50, Name: "Writer", AccountID: 10})
			dbtest.AddPlayer(b, d, dbtest.Player{ID: 51, Name: "Reader", AccountID: 11})
			if _, err := d.Exec("UPDATE `players` SET `save` = ? WHERE `id` = ?", variant.save, 50); err != nil {
				b.Fatal(err)
			}
			rec, ok := s.LoadPlayer("Writer", false)
			if !ok {
				b.Fatal("save data is unavailable")
			}
			rec.Saving = true
			rec.Spells = []string{"exura", "exori"}
			rec.Inventory = []ItemRecord{{Slot: 3, ID: 1987, Count: 1}}
			rec.Depots = []ItemRecord{{Slot: 1, ID: 2594, Count: 1}}
			rec.Storage = []StorageEntry{{Key: 30002, Value: "73"}}
			rec.VIP = []uint32{51}
			if !s.SavePlayer(&rec, false, false) {
				b.Fatal("setup save failed")
			}
			if _, ok := s.LoadPlayer("Reader", false); !ok {
				b.Fatal("login data is unavailable")
			}

			read := make(chan struct{})
			loaded := make(chan bool, 1)
			stopped := make(chan struct{})
			go func() {
				defer close(stopped)
				for range read {
					_, ok := s.LoadPlayer("Reader", false)
					loaded <- ok
				}
			}()
			defer func() {
				close(read)
				<-stopped
			}()
			for b.Loop() {
				read <- struct{}{}

				rec.LastLogin ^= 1
				saved := s.SavePlayer(&rec, false, false)
				if ok := <-loaded; !saved || !ok {
					b.Fatalf("save=%v, load=%v", saved, ok)
				}
			}
		})
	}
}
