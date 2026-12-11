// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"github.com/bitebait/otz/internal/db"
	"maps"
	"testing"
)

func TestLoadGlobalStorageUnknownKeyType(t *testing.T) {
	s := &store{}
	if got, ok := s.LoadGlobalStorage(); ok || got != nil {
		t.Fatalf("load with unknown key type: values=%v, ok=%t", got, ok)
	}
}

func TestStorageLoadFailureAndRecovery(t *testing.T) {
	d := storageFixture(t)
	s := New(d, Config{})
	prior := map[StorageKey]string{"1": "number", "quest": "erase", "other": "keep"}
	if !s.SaveGlobalStorage(prior) {
		t.Fatal("could not save initial globals")
	}
	mustExec(t, d, "ALTER TABLE otz_global_storage_text RENAME TO unavailable_storage")
	if got, ok := s.LoadGlobalStorage(); ok || got != nil {
		t.Fatalf("incomplete load returned storage %v, loaded = %t", got, ok)
	}
	if s.SaveGlobalStorage(map[StorageKey]string{"1": "overwrite"}) {
		t.Fatal("save succeeded while literal storage was unavailable")
	}
	mustExec(t, d, "ALTER TABLE unavailable_storage RENAME TO otz_global_storage_text")
	recovered, ok := s.LoadGlobalStorage()
	if !ok || !maps.Equal(recovered, prior) {
		t.Fatalf("recovered storage = %v, loaded = %t", recovered, ok)
	}
	delete(recovered, "quest")
	if !s.SaveGlobalStorage(recovered) {
		t.Fatal("could not save the recovered snapshot with its pending deletion")
	}
	if got, ok := s.LoadGlobalStorage(); !ok || !maps.Equal(got, map[StorageKey]string{"1": "number", "other": "keep"}) {
		t.Fatalf("storage after recovery and deletion = %v, loaded = %t", got, ok)
	}
}

func BenchmarkPersistSaveGlobalStorage(b *testing.B) {
	benchmarkPersistBackends(b, func(b *testing.B, open func(*testing.B) db.Source) {
		d := open(b)
		s := preparedPersistBenchStore(b, d)
		key := NumericStorageKey(30002)
		values := map[StorageKey]string{NumericStorageKey(1): "0", key: "73"}
		value := "74"
		defer reportPersistBenchSQL(b, d)()
		b.ReportAllocs()
		for b.Loop() {
			value, values[key] = values[key], value
			if !s.SaveGlobalStorage(values) {
				b.Fatal("SaveGlobalStorage")
			}
		}
	})
}
