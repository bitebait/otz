// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/world"
)

var _ world.RaidBufferScripts = (*scriptHooks)(nil)

func TestRaidFilesExecuteRegisteredCallbacks(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{
		manualTime:      true,
		noAmbientSpawns: true,
		place:           func(*Server) []gameTestCharacter { return []gameTestCharacter{} },
	})
	dir := t.TempDir()
	write := func(name, text string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	index := write("raids.xml", `<raids><raid name="Probe" file="probe.xml" interval2="1" margin="0"/></raids>`)
	write("probe.xml", `<raid>
		<script delay="100">record(996500, "inline")</script>
		<script delay="200" file="first.lua">doSetStorage(996503, "shadowed")</script>
		<script delay="300" file="second.lua"/>
		<script delay="400">doSetStorage(996503, "after veto")</script>
	</raid>`)
	write("lib/helpers.lua", `function record(k, v) doSetStorage(k, v) end`)
	first := write("scripts/first.lua", `local value = "first"
		function onRaid() record(996501, value); return true end`)
	write("scripts/second.lua", `function onRaid() record(996502, "second"); return false end`)

	var catalog *datapack.Raids
	var warnings []datapack.Warning
	var err error
	w.onQueue(func(g *world.Game) {
		catalog, warnings, err = datapack.LoadRaidsWith(index, w.s.raidOptions(nil))
	})
	if err != nil || len(warnings) != 0 || catalog.Len() != 1 || len(catalog.At(0).Events()) != 4 {
		t.Fatalf("Raid load: %v, %v, %v", catalog, warnings, err)
	}
	if err := os.Remove(first); err != nil {
		t.Fatal(err)
	}
	var started, missing bool
	w.onQueue(func(g *world.Game) {
		g.SetRaids(catalog)
		started, missing = g.ExecuteRaid("Probe")
	})
	if !started || missing {
		t.Fatalf("beginning of the raid: %v, %v", started, missing)
	}
	check := func(want map[uint32]string) {
		t.Helper()
		got := make(map[uint32]string)
		w.onQueue(func(g *world.Game) {
			for _, entry := range g.GlobalStorageList() {
				if key, numeric := entry.Key.Uint32(); numeric && key >= 996500 && key <= 996503 {
					got[key] = entry.Value
				}
			}
		})
		if !maps.Equal(got, want) {
			t.Fatalf("script values: %v, expected %v", got, want)
		}
	}
	check(nil)
	w.advance(100)
	check(map[uint32]string{996500: "inline"})
	w.advance(100)
	check(map[uint32]string{996500: "inline", 996501: "first"})
	w.advance(100)
	w.advance(100)
	check(map[uint32]string{996500: "inline", 996501: "first", 996502: "second"})

	var reloading, oldCallback bool
	w.onQueue(func(g *world.Game) { reloading = g.ReloadInfo(world.RELOAD_RAIDS, 0) })
	w.advance(50)
	w.onQueue(func(*world.Game) {
		oldCallback = w.s.Scripts.RunRaidScriptFile(catalog.At(0).Events()[1].(datapack.RaidScriptEvent).File)
	})
	if !reloading || oldCallback {
		t.Fatalf("reload did not discard the old callback: reload=%v, callback=%v", reloading, oldCallback)
	}
}
