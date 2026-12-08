// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/script"
	"github.com/bitebait/otz/internal/world"
	lua "github.com/yuin/gopher-lua"
)

type bootNPCObserver struct {
	world.GameScripts
	npc *world.NPC
}

func (h *bootNPCObserver) LoadNPC(n *world.NPC, def *datapack.NpcType) bool {
	if def.Key() == "watch" {
		h.npc = n
	}
	return h.GameScripts.LoadNPC(n, def)
}

func TestBootReleasesLuaAndDatapackObservers(t *testing.T) {
	env := newReservedEnv(t, "")
	npcFile := filepath.Join(env.dir, "watch.xml")
	npcScript := filepath.Join(env.dir, "npc", "scripts", "watch.lua")
	spawnFile := filepath.Join(env.dir, "spawns.xml")
	const pendingTimer = `assert(addEvent(function() end, 3600000) > 0)`
	if err := os.MkdirAll(filepath.Dir(npcScript), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(npcScript, []byte("getNpcId()\n"+pendingTimer), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(npcFile, []byte(`<npc name="Boot Watch" script="watch.lua"/>`), 0o600); err != nil {
		t.Fatal(err)
	}

	npcPos := position.Position{X: 110, Y: 365, Z: 5}
	var ratPos position.Position
	var npcVms []*luavm.Interface
	var observer *bootNPCObserver
	env.opts.beforeLoadSpawns = func(s *Server, hdr *otbm.Header) {
		clean := unoccupiedCombatTile(s)
		x, y, z, ok := findCombatFixtureTile(s, func(x, y, z int32) bool {
			return gameTestPosition(x, y, z) != npcPos && clean(x, y, z)
		})
		if !ok {
			t.Fatal("no free tile for the spawn fixture")
		}
		ratPos = gameTestPosition(x, y, z)
		xml := fmt.Sprintf(`<spawns>
<spawn centerx="%d" centery="%d" centerz="%d" radius="1"><monster name="Rat" x="0" y="0" z="%d" spawntime="60"/></spawn>
<spawn centerx="110" centery="365" centerz="5" radius="1"><npc name="watch" x="0" y="0" z="5" spawntime="60"/></spawn>
</spawns>`, x, y, z, z)
		if err := os.WriteFile(spawnFile, []byte(xml), 0o600); err != nil {
			t.Fatal(err)
		}
		hdr.SpawnFile = spawnFile
		load := s.Game.NPCLoader
		s.Game.NPCLoader = func(key, liveName string) (*datapack.NpcType, error) {
			if key != "watch" {
				return load(key, liveName)
			}
			def, _, err := datapack.LoadNpc(npcFile, datapack.NpcOptions{DataDir: env.dir, LiveName: liveName})
			return def, err
		}
		observer = &bootNPCObserver{GameScripts: s.Game.Scripts}
		s.Game.Scripts = observer
		if err := s.scriptDeps.Binder.Set("npc", "getNpcId", func(_ *lua.LState) int {
			npcVms = append(npcVms, s.scriptDeps.Stack.Env().Interface)
			return 0
		}); err != nil {
			t.Fatal(err)
		}
	}

	s, err := Boot(env.opts)
	if err != nil {
		t.Fatalf("Boot: %v\n%s", err, env.out.String())
	}
	t.Cleanup(s.Close)
	if !slices.Equal(s.Spawns, []position.Position{ratPos, npcPos}) {
		t.Fatalf("startup spawn centers = %v", s.Spawns)
	}
	if !slices.ContainsFunc(s.Game.Map.TileAt(ratPos).Creatures(), func(c *world.Creature) bool {
		return c.IsMonster() && c.Name() == "Rat"
	}) {
		t.Fatal("Rat did not spawn at its configured position")
	}
	if !slices.Equal(s.Npcs, []string{"watch"}) || observer.npc == nil || len(npcVms) != 1 {
		t.Fatalf("NPC startup: keys=%v npc=%t VMs=%d", s.Npcs, observer.npc != nil, len(npcVms))
	}

	vms := []*luavm.Interface{s.Scripts.Actions.Interface(), s.Scripts.MoveEvents.Interface(), s.Scripts.Weapons.Interface()}
	s.Queue.Initialize(func() {
		npc, before := observer.npc, observer.npc.Definition()
		s.Game.AdminReload(int8(world.RELOAD_NPCS))
		if observer.npc != npc || npc.Definition() == before || !slices.Equal(s.Npcs, []string{"watch"}) {
			t.Fatal("NPC reload must replace its live definition and preserve its identity and startup key")
		}
		if len(npcVms) != 2 || npcVms[0].State() != nil || len(npcVms[0].Timers) != 0 || len(npcVms[1].Timers) != 1 {
			t.Fatalf("NPC reload did not replace the VM and its timers: captured %d VMs", len(npcVms))
		}
		for _, vm := range vms {
			if !vm.LoadBuffer(pendingTimer) || len(vm.Timers) != 1 {
				t.Fatalf("%s: expected a pending Lua timer", vm.Name)
			}
		}
	})
	vms = append(vms, npcVms[1])
	drained := false
	if !s.Queue.Post(func() {
		drained = true
		for _, vm := range vms {
			if vm.State() == nil || len(vm.Timers) != 1 {
				t.Errorf("%s: released before the queue drained", vm.Name)
			}
		}
	}) {
		t.Fatal("queue refused the final task")
	}
	s.Close()
	if !drained {
		t.Fatal("Close did not drain the queue")
	}
	for _, vm := range vms {
		if vm.State() != nil || len(vm.Timers) != 0 {
			t.Errorf("%s: retained state or timers after Close", vm.Name)
		}
	}
	if s.Npcs != nil || s.Spawns != nil || s.Game.Spawns != nil {
		t.Error("Close retained a startup observation or spawn registry")
	}
}

func TestBootCloseAfterPartialScriptStartup(t *testing.T) {
	s := &Server{Scripts: script.NewScriptRuntime(&script.Deps{Stack: luavm.NewEnvStack(io.Discard)})}
	s.Close()
	s.Close()
}

func TestBootCloseClearsLoggerOutputHook(t *testing.T) {
	env := newReservedEnv(t, "")
	s, err := Boot(env.opts)
	if err != nil {
		t.Fatalf("Boot: %v\n%s", err, env.out.String())
	}
	t.Cleanup(s.Close)
	logger := s.Logger
	hook := reflect.ValueOf(logger).Elem().FieldByName("hook")
	if hook.IsNil() {
		t.Fatal("Boot did not attach manager output to the logger")
	}
	var attachedWhileDraining bool
	if !s.Queue.Post(func() { attachedWhileDraining = !hook.IsNil() }) {
		t.Fatal("queue refused the final task")
	}
	s.Close()
	if !attachedWhileDraining || !hook.IsNil() {
		t.Fatalf("manager output hook attached during drain=%t, after Close=%t", attachedWhileDraining, !hook.IsNil())
	}
}
