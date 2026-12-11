// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/world"
)

func TestGlobalStorageInitialLoad(t *testing.T) {
	persisted := map[persist.StorageKey]string{"1": "first", "2": "", "remove": "literal to delete", "4294967295": "last", "keep": "literal"}
	for _, test := range []struct {
		name        string
		rows        map[persist.StorageKey]string
		failure     bool
		recoverWith string
	}{
		{name: "read failure", rows: persisted, failure: true},
		{name: "read recovers on direct save", rows: persisted, failure: true, recoverWith: "direct"},
		{name: "read recovers on world save", rows: persisted, failure: true, recoverWith: "world"},
		{name: "empty table"},
		{name: "mixed keys", rows: persisted},
	} {
		t.Run(test.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "world.sqlite")
			if err := os.WriteFile(file, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			database, err := db.Open(db.Options{Type: "sqlite", File: file, Logger: slog.New(slog.DiscardHandler)})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = database.Close() })
			if err := database.Query("CREATE TABLE global_storage (`key` INTEGER, world_id INTEGER, value TEXT, PRIMARY KEY (`key`, world_id))"); err != nil {
				t.Fatal(err)
			}
			if err := db.EnsureWorldSaveSchema(database); err != nil {
				t.Fatal(err)
			}
			seed := persist.New(database, persist.Config{})
			if len(test.rows) != 0 && !seed.SaveGlobalStorage(test.rows) {
				t.Fatal("failed to seed global storage")
			}
			source := &globalStorageReadFault{Source: database, fail: test.failure}
			spy := dbtest.NewSpy(source)
			var log bytes.Buffer
			deps := &Deps{Stack: luavm.NewEnvStack(&log), GlobalStorage: persist.New(spy, persist.Config{})}
			manager := NewScriptRuntime(deps)
			hooks := NewHooks(manager)
			if ok := hooks.LoadGlobalStorage(); ok != !test.failure {
				t.Fatalf("LoadGlobalStorage() = %t, want %t", ok, !test.failure)
			}
			wantLoaded := test.rows
			if test.failure {
				wantLoaded = nil
				source.fail = false
				if NewHooks(manager).LoadGlobalStorage() {
					t.Fatal("loading again cleared the startup failure")
				}
				source.fail = true
				if log.String() != "> ERROR: Failed to load global storage!\n" {
					t.Fatalf("startup log = %q", log.String())
				}
			}
			if got := hooks.GlobalStorageValues(); !maps.Equal(got, wantLoaded) {
				t.Fatalf("loaded = %v, want %v", got, wantLoaded)
			}
			vm := luavm.New(luavm.Options{Stack: deps.Stack, Register: deps.Binder.Register})
			vm.InitState()
			t.Cleanup(vm.Close)
			if err := vm.State().DoString(`
				assert(doSetStorage(7, "runtime"))
				assert(getStorage(7) == "runtime")
				assert(doSetStorage(1, "updated"))
				assert(doSetStorage(2, nil))
				assert(doSetStorage("remove", nil))
			`); err != nil {
				t.Fatal(err)
			}
			spy.Reset()
			skipped := test.failure && test.recoverWith == ""
			if skipped && hooks.SaveGlobalStorage() {
				t.Fatal("direct save succeeded while global storage could not be read")
			}
			if test.recoverWith != "" {
				source.fail = false
			}
			if test.recoverWith == "direct" {
				if !hooks.SaveGlobalStorage() {
					t.Fatal("direct save failed after the database recovered")
				}
			} else {
				writer := &globalStorageSaveRecorder{WorldSaveWriter: persist.NewWorldSaveWriter(globalStorageSaveSpy{Spy: spy}, persist.Config{})}
				g := world.NewGame(nil, slog.New(slog.DiscardHandler))
				g.Scripts = hooks
				g.SetWorldSaveWriter(writer, nil)
				g.SaveServerNow(false)
				if writer.globalsSaved != !skipped || writer.result.Outcome != persist.WorldSaveCommitted {
					t.Fatalf("world save: globals=%t, outcome=%+v", writer.globalsSaved, writer.result)
				}
			}
			if hooks.d.storageLoadFailed != skipped {
				t.Fatalf("storageLoadFailed = %t, want %t", hooks.d.storageLoadFailed, skipped)
			}
			wantSaved := maps.Clone(test.rows)
			if skipped {
				reads := 0
				for _, statement := range spy.Statements() {
					if !strings.Contains(statement.SQL, "`global_storage`") {
						continue
					}
					if statement.Kind != "store" || !strings.HasPrefix(statement.SQL, "SELECT ") {
						t.Fatalf("save tried to write global storage: %s", statement)
					}
					reads++
				}
				if reads != 2 {
					t.Fatalf("save retried the global storage read %d times, want 2", reads)
				}
				const skippedLog = "> ERROR: Skipped global storage save after a failed reload; 4 keys have unpersisted changes.\n"
				if got := strings.Count(log.String(), skippedLog); got != 2 {
					t.Fatalf("save logged %d errors with the pending key count, want 2; log = %q", got, log.String())
				}
			} else {
				if wantSaved == nil {
					wantSaved = make(map[persist.StorageKey]string)
				}
				wantSaved["7"] = "runtime"
				wantSaved["1"] = "updated"
				delete(wantSaved, "2")
				delete(wantSaved, "remove")
			}
			reloaded := NewHooks(NewScriptRuntime(&Deps{Stack: luavm.NewEnvStack(&log), GlobalStorage: seed}))
			if !reloaded.LoadGlobalStorage() {
				t.Fatal("global storage could not be loaded on restart")
			}
			if got := reloaded.GlobalStorageValues(); !maps.Equal(got, wantSaved) {
				t.Fatalf("stored = %v, want %v", got, wantSaved)
			}
		})
	}
}

type globalStorageReadFault struct {
	db.Source
	fail bool
}

func (d *globalStorageReadFault) StoreQuery(sql string, args ...any) (db.Result, error) {
	if d.fail && strings.HasPrefix(sql, "SELECT ") && strings.Contains(sql, " FROM `global_storage` ") {
		return nil, errors.New("injected global storage read failure")
	}
	return d.Source.StoreQuery(sql, args...)
}

type globalStorageSaveSpy struct {
	*dbtest.Spy
}

func (d globalStorageSaveSpy) BeginContext(context.Context) (db.Tx, error) {
	return d.NewScope().Begin()
}

type globalStorageSaveRecorder struct {
	persist.WorldSaveWriter
	globalsSaved bool
	result       persist.WorldSaveResult
}

func (w *globalStorageSaveRecorder) SaveWorld(ctx context.Context, batch persist.WorldSaveBatch) persist.WorldSaveResult {
	w.globalsSaved = batch.GlobalsSaved
	w.result = w.WorldSaveWriter.SaveWorld(ctx, batch)
	return w.result
}
