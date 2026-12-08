// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"database/sql"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/tools"
)

var (
	gameplayPackRoot, gameplayPackRootErr = filepath.Abs("../../reference/3777")
	gameplayPackOnce                      sync.Once
	gameplayPack                          *bootDatapack
	gameplayPackErr                       error
	gameplayPackLoads                     int
)

func newGameplayEnv(t *testing.T, extra string) *testEnv {
	t.Helper()
	root := refRoot(t)
	t.Chdir(root)
	return newGameplayTestEnv(t, root, extra)
}

func newGameplayTestEnv(t *testing.T, root, extra string) *testEnv {
	t.Helper()
	gameplayPackOnce.Do(func() {
		gameplayPackLoads++
		gameplayPackErr = gameplayPackRootErr
		if gameplayPackErr == nil {
			gameplayPack, gameplayPackErr = prepareGameplayDatapack(gameplayPackRoot)
		}
	})
	if gameplayPackErr != nil {
		t.Fatalf("canonical datapack preparation: %v", gameplayPackErr)
	}
	env := newTestEnv(t, root, extra, true)
	env.opts.preparedDatapack = gameplayPack
	return env
}

type preparedXMLFile struct {
	info fs.FileInfo
	doc  *tools.XMLDoc
}

func prepareGameplayDatapack(root string) (*bootDatapack, error) {
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	otb := filepath.Join(root, "data/items/items.otb")
	xml := filepath.Join(root, "data/items/items.xml")
	randomization := filepath.Join(root, "data/items/randomization.xml")
	mapPath := filepath.Join(root, "data/world/forgotten.otbm")
	files := make(map[string]fs.FileInfo, 4)
	for _, path := range []string{otb, xml, randomization, mapPath} {
		info, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		files[path] = info
	}
	opt := items.Options{SkipItemsVersion: true, RandomizeTiles: true}
	catalog, warnings, err := items.Load(otb, xml, opt)
	if err != nil {
		return nil, err
	}
	level, err := otbm.PrepareMap(mapPath)
	if err != nil {
		return nil, err
	}

	docs := make(map[string]preparedXMLFile)
	for _, dir := range []string{"data", "mods"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || filepath.Ext(path) != ".xml" || path == xml || path == randomization {
				return nil
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			doc, err := tools.ParseXMLFile(path)
			if err != nil {
				return err
			}
			docs[path] = preparedXMLFile{info: info, doc: doc}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("XML in %s: %w", dir, err)
		}
	}

	canonicalPath := func(path string) string {
		abs, err := filepath.Abs(path)
		if err != nil {
			return ""
		}
		if rel, err := filepath.Rel(gameplayPackRoot, abs); err == nil && filepath.IsLocal(rel) {
			return filepath.Join(root, rel)
		}
		return abs
	}
	sameInput := func(path string, original fs.FileInfo) bool {
		now, err := os.Stat(path)
		return err == nil && os.SameFile(now, original) && now.Size() == original.Size() &&
			now.ModTime().Equal(original.ModTime())
	}
	return &bootDatapack{
		newCatalog: func(otbPath, xmlPath string, options items.Options) (*items.Catalog, []items.Warning) {
			if options != opt || canonicalPath(otbPath) != otb || canonicalPath(xmlPath) != xml ||
				!sameInput(otbPath, files[otb]) || !sameInput(xmlPath, files[xml]) ||
				!sameInput(filepath.Join(filepath.Dir(xmlPath), "randomization.xml"), files[randomization]) {
				return nil, nil
			}
			return catalog.Clone(), warnings
		},
		mapFile: func(path string) *otbm.PreparedMap {
			if canonicalPath(path) == mapPath && sameInput(path, files[mapPath]) {
				return level
			}
			return nil
		},
		xml: func(path string) (*tools.XMLDoc, error) {
			if entry, ok := docs[canonicalPath(path)]; ok && sameInput(path, entry.info) {
				return entry.doc, nil
			}
			return tools.ParseXMLFile(path)
		},
	}, nil
}

func stopTestRun(t *testing.T, s *Server, done <-chan error) func() {
	t.Helper()
	stop := sync.OnceFunc(func() {
		s.Shutdown()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(10 * time.Second):
			t.Error("server did not stop")
		}
	})
	t.Cleanup(stop)
	return stop
}

func spawnCount(t *testing.T, s *Server) int {
	t.Helper()
	count := make(chan int, 1)
	if !s.Queue.Post(func() { count <- len(s.Spawns) }) {
		t.Fatal("queue rejected spawn reading")
	}
	select {
	case n := <-count:
		return n
	case <-time.After(5 * time.Second):
		t.Fatal("queue did not respond to spawns reading")
		return 0
	}
}

func testPreparedDatapackIsolation(t *testing.T) {
	root := refRoot(t)
	t.Chdir(root)
	start := func(emptySpawns bool) (*Server, *testEnv, *sql.DB, func()) {
		t.Helper()
		env := newGameplayTestEnv(t, root, combatTestConfig)
		catalogUsed, mapUsed := false, false
		source := env.opts.preparedDatapack
		prepared := *source
		prepared.newCatalog = func(otb, xml string, opt items.Options) (*items.Catalog, []items.Warning) {
			catalog, warnings := source.newCatalog(otb, xml, opt)
			catalogUsed = catalog != nil
			return catalog, warnings
		}
		prepared.mapFile = func(path string) *otbm.PreparedMap {
			level := source.mapFile(path)
			mapUsed = level != nil
			return level
		}
		env.opts.preparedDatapack = &prepared
		if emptySpawns {
			path := filepath.Join(env.dir, "spawns.xml")
			if err := os.WriteFile(path, []byte("<spawns/>"), 0600); err != nil {
				t.Fatal(err)
			}
			env.opts.beforeLoadSpawns = func(_ *Server, hdr *otbm.Header) { hdr.SpawnFile = path }
		}
		d, err := sql.Open("sqlite", env.dbFile)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = d.Close() })
		seedAlice(t, d)
		execFixtureSQL(t, d, "INSERT INTO player_storage (player_id, key, value) VALUES (11, 30001, '1')")
		s, done := startRun(t, env)
		stop := stopTestRun(t, s, done)
		if !catalogUsed || !mapUsed {
			t.Fatal("boot did not materialize the catalog and canonical map")
		}
		return s, env, d, stop
	}

	state := func(s *Server, mutate bool) (uint32, int) {
		t.Helper()
		type values struct {
			decay uint32
			items int
		}
		read := make(chan values, 1)
		if !s.Queue.Post(func() {
			typ := s.Items.Get(2148)
			tile := s.Game.Map.TileAt(testTemplePosition)
			if tile == nil || s.Items.Element(2148) == nil {
				read <- values{items: -1}
				return
			}
			initial := values{typ.DecayTime, len(tile.Items())}
			if mutate {
				typ.DecayTime++
				tile.InternalAddItem(s.Game.CreateItem(2148, 1))
			}
			read <- initial
		}) {
			t.Fatal("queue rejected world reading")
		}
		select {
		case v := <-read:
			if v.items < 0 {
				t.Fatal("temple tile or missing coin on the canonical map")
			}
			return v.decay, v.items
		case <-time.After(5 * time.Second):
			t.Fatal("queue did not respond to world reading")
			return 0, 0
		}
	}

	a, envA, dbA, stopA := start(true)
	if n := spawnCount(t, a); n != 0 || strings.Contains(envA.out.String(), "Could not load spawn data.") {
		t.Fatalf("local spawns replacement in A: %d spawns", n)
	}
	decay, count := state(a, true)
	if gotDecay, gotCount := state(a, false); gotDecay != decay+1 || gotCount != count+1 {
		t.Fatalf("mutations in A: decay=%d, items=%d", gotDecay, gotCount)
	}
	execFixtureSQL(t, dbA, "UPDATE players SET level=21 WHERE id=11")

	b, envB, dbB, _ := start(false)
	if gameplayPackLoads != 1 || a.Items == b.Items || a.Game == b.Game || a.Queue == b.Queue ||
		a.Scripts.Actions.Interface() == b.Scripts.Actions.Interface() || envA.dbFile == envB.dbFile {
		t.Fatal("expected a canonical charge and two independent instances")
	}
	for _, portA := range envA.ports {
		for _, portB := range envB.ports {
			if portA == portB {
				t.Fatalf("shared door between boot: %d", portA)
			}
		}
	}
	if n := spawnCount(t, b); n == 0 || strings.Contains(envB.out.String(), "Could not load spawn data.") {
		t.Fatalf("canonical spawns in B: %d", n)
	}
	if gotDecay, gotCount := state(b, false); gotDecay != decay || gotCount != count {
		t.Fatalf("initial status of B: decay=%d, items=%d; expected %d, %d", gotDecay, gotCount, decay, count)
	}
	var levelA, levelB int
	if err := dbA.QueryRow("SELECT level FROM players WHERE id=11").Scan(&levelA); err != nil {
		t.Fatal(err)
	}
	if err := dbB.QueryRow("SELECT level FROM players WHERE id=11").Scan(&levelB); err != nil {
		t.Fatal(err)
	}
	if levelA != 21 || levelB != 20 {
		t.Fatalf("level SQLite of A=%d, B=%d", levelA, levelB)
	}
	stopA()
	dialAlice(t, b, envB.ports[1])
}
