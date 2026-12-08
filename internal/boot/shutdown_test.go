// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/script"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

func isConnectionCloseEvent(op string) bool { return op == "net:conn-close" }

// Closing a retained server stops its raid VM and releases the Lua timer references.
func TestCloseClosesRetainedRaidVM(t *testing.T) {
	env := newReservedEnv(t, "")
	s, runDone := startRun(t, env)

	type state struct {
		open   bool
		timers int
		ran    bool
	}
	armed := make(chan state, 1)
	if !s.Queue.Post(func() {
		s.Scripts.ResetRaidVM()
		ran := s.Scripts.RunRaidScript(`held = { function() error('callback de raid preso') end }
			addEvent(held[1], 600000, 'p1', {})
			addEvent(function() error('timer de raid rodou') end, 700000)`)
		vm := s.Scripts.RaidInterface()
		armed <- state{open: vm != nil && vm.L != nil, timers: len(vm.Timers), ran: ran}
	}) {
		t.Fatal("queue rejected the preparation of the VM of raid")
	}
	var vm *luavm.Interface
	select {
	case got := <-armed:
		// Pre-shutdown control: the open VM holds both timers.
		if !got.ran || !got.open || got.timers != 2 {
			t.Fatalf("preparation of the VM of raid: %+v", got)
		}
		vm = s.Scripts.RaidInterface()
	case <-time.After(5 * time.Second):
		t.Fatal("the queue did not prepare the VM of raid")
	}
	if vm == nil {
		t.Fatal("without VM of raid after preparation")
	}

	s.Shutdown()
	select {
	case err := <-runDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run didn't finish")
	}

	// With the Server still retained, its raid VM and timers are released.
	if s.Scripts.RaidInterface() != nil {
		t.Error("the retained server still points to the VM of raid")
	}
	if vm.L != nil {
		t.Error("the state Lua of the VM of raid remains open")
	}
	if len(vm.Timers) != 0 {
		t.Errorf("the raid VM retains %d Lua timers", len(vm.Timers))
	}
}

type beforeCloseDB struct {
	db.Handle
	beforeClose func()
}

func (d beforeCloseDB) Close() error {
	d.beforeClose()
	return d.Handle.Close()
}

// Shutdown clears spawn links and raid schedules while creatures already on the map remain until the map is released.
func TestCloseReleasesSpawnAndRaidState(t *testing.T) {
	env := newReservedEnv(t, "statusTimeout=0\naccountManager=false\n")
	var spawnPos, raidPos position.Position
	var startupRat *world.Creature
	var ratID uint32
	spawnFile := filepath.Join(env.dir, "spawns.xml")
	env.opts.beforeLoadSpawns = func(s *Server, hdr *otbm.Header) {
		clean := unoccupiedCombatTile(s)
		sx, sy, sz, ok := findCombatFixtureTile(s, func(x, y, z int32) bool { return clean(x, y, z) })
		if !ok {
			t.Error("no clean tile for the spawn")
			return
		}
		rx, ry, rz, ok := findCombatFixtureTile(s, func(x, y, z int32) bool {
			return clean(x, y, z) && (x < sx-3 || x > sx+3 || y < sy-3 || y > sy+3)
		})
		if !ok {
			t.Error("no clean tile for the raid")
			return
		}
		spawnPos, raidPos = gameTestPosition(sx, sy, sz), gameTestPosition(rx, ry, rz)
		xml := fmt.Sprintf(`<spawns><spawn centerx="%d" centery="%d" centerz="%d" radius="1"><monster name="Rat" x="0" y="0" z="%d" spawntime="2"/></spawn></spawns>`, sx, sy, sz, sz)
		if err := os.WriteFile(spawnFile, []byte(xml), 0o600); err != nil {
			t.Error(err)
			return
		}
		hdr.SpawnFile = spawnFile
		afterNPC := s.Game.AfterNPCStartup
		s.Game.AfterNPCStartup = func() {
			// Spawns have started while the queue is still in INIT.
			if tile := s.Game.Map.TileAt(spawnPos); tile != nil {
				for _, c := range tile.Creatures() {
					if c.IsMonster() && !c.IsRemoved() && strings.EqualFold(c.Name(), "Rat") {
						startupRat, ratID = c, c.ID()
						break
					}
				}
			}
			afterNPC()
		}
	}
	s, runDone := startRun(t, env)
	if t.Failed() {
		t.FailNow()
	}

	index := filepath.Join(env.dir, "raids.xml")
	if err := os.WriteFile(filepath.Join(env.dir, "spawn_shutdown_raid.xml"), []byte(fmt.Sprintf(
		`<raid><itemspawn delay="600000" id="2148" x="%d" y="%d" z="%d"/></raid>`, raidPos.X, raidPos.Y, raidPos.Z)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(index, []byte(`<raids><raid name="spawn_shutdown_raid" file="spawn_shutdown_raid.xml" interval2="1" margin="0"/></raids>`), 0o600); err != nil {
		t.Fatal(err)
	}
	raids, warns, err := datapack.LoadRaids(index)
	if err != nil || len(warns) != 0 || raids.Len() != 1 {
		t.Fatalf("test raid: %v %v", err, warns)
	}

	type held struct {
		state world.LifecycleState
		ratAt position.Position
		err   error
	}
	armed := make(chan held, 1)
	if !s.Queue.Post(func() {
		g := s.Game
		g.SetRaids(raids)
		g.SetRaidsIndexLoaded(true)
		if started, missing := g.ExecuteRaid("spawn_shutdown_raid"); !started || missing {
			armed <- held{err: fmt.Errorf("raid started=%v missing=%v", started, missing)}
			return
		}
		if startupRat == nil || g.CreatureByID(ratID) != startupRat {
			armed <- held{err: fmt.Errorf("Spawn Rat (UID %d) absent from record before shutdown", ratID)}
			return
		}
		at := startupRat.Position()
		if tile := g.Map.TileAt(at); tile == nil || !slices.Contains(tile.Creatures(), startupRat) {
			armed <- held{err: fmt.Errorf("Rat UID %d absent from the current Tile %v before the shutdown", ratID, at)}
			return
		}
		armed <- held{state: g.LifecycleState(), ratAt: at}
	}) {
		t.Fatal("the queue rejected the preparation")
	}
	var beforeShutdown position.Position
	select {
	case got := <-armed:
		if got.err != nil {
			t.Fatal(got.err)
		}
		// Before shutdown, the server retains the group, the Rat link, the raid list and the active raid.
		if got.state.SpawnGroups != 1 || got.state.LinkedMonsters != 1 || !got.state.SpawnsStarted || !got.state.SpawnsLoaded ||
			got.state.Raids != 1 || !got.state.RaidRunning {
			t.Fatalf("status before shutdown: %+v", got.state)
		}
		beforeShutdown = got.ratAt
	case <-time.After(10 * time.Second):
		t.Fatal("the queue did not prepare the state")
	}

	// Close clears World state before closing the store and drops the map last.
	checkedRat := false
	s.DB = beforeCloseDB{Handle: s.DB, beforeClose: func() {
		checkedRat = true
		g := s.Game
		if got := g.LifecycleState(); got != (world.LifecycleState{}) {
			t.Errorf("spawn and raid state before discarding the map: %+v", got)
		}
		// The catalog is gone; use the UID captured at spawn.
		rat := g.CreatureByID(ratID)
		if rat != startupRat || startupRat.IsRemoved() {
			t.Errorf("Rat UID %d was not preserved in the record: origin=%v, before=%v, removed=%v",
				ratID, spawnPos, beforeShutdown, startupRat.IsRemoved())
			return
		}
		at := rat.Position()
		if g.Map == nil {
			t.Errorf("map discarded before checking the Rat UID %d in Tile %v", ratID, at)
			return
		}
		if tile := g.Map.TileAt(at); tile == nil || !slices.Contains(tile.Creatures(), rat) {
			t.Errorf("Rat UID %d in the register, but absent from the current Tile %v after cleaning", ratID, at)
		}
	}}

	s.Shutdown()
	select {
	case err := <-runDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("Run didn't finish")
	}

	if !checkedRat {
		t.Error("Close did not check the Rat before discarding the map")
	}
	if got := s.Game.LifecycleState(); got != (world.LifecycleState{}) {
		t.Errorf("spawn and raid state after Run: %+v, expected zero", got)
	}
	if s.Game.Map != nil {
		t.Error("Withheld server still points to the map after Run")
	}
}

// Closing a retained server clears both catalogs, including definitions loaded from mods.
// An item referencing the finished raid no longer retains its definition or events
// Catalog cleanup detaches retained raid items from the raid definition without removing existing map contents.
func TestCloseReleasesRetainedCatalogsAndRaidDefinition(t *testing.T) {
	const raidDelay = 100 // ms in the raid XML
	env := newReservedEnv(t, "statusTimeout=0\naccountManager=false\n")
	var clock *gameEventClock
	var raidPos position.Position
	spawnFile := filepath.Join(env.dir, "spawns.xml")
	env.opts.beforeLoadSpawns = func(s *Server, hdr *otbm.Header) {
		clock = &gameEventClock{Queue: s.Queue, now: time.Now().UnixMilli()}
		s.Game.Now = func() int64 { return clock.now }
		s.Game.SetEventScheduler(clock)
		clean := unoccupiedCombatTile(s)
		sx, sy, sz, ok := findCombatFixtureTile(s, func(x, y, z int32) bool { return clean(x, y, z) })
		if !ok {
			t.Error("no clean tile for the spawn")
			return
		}
		rx, ry, rz, ok := findCombatFixtureTile(s, func(x, y, z int32) bool {
			return clean(x, y, z) && (x < sx-3 || x > sx+3 || y < sy-3 || y > sy+3)
		})
		if !ok {
			t.Error("no clean tile for the raid")
			return
		}
		raidPos = gameTestPosition(rx, ry, rz)
		xml := fmt.Sprintf(`<spawns><spawn centerx="%d" centery="%d" centerz="%d" radius="1"><monster name="Rat" x="0" y="0" z="%d" spawntime="2"/></spawn></spawns>`, sx, sy, sz, sz)
		if err := os.WriteFile(spawnFile, []byte(xml), 0o600); err != nil {
			t.Error(err)
			return
		}
		hdr.SpawnFile = spawnFile
	}
	s, runDone := startRun(t, env)
	if t.Failed() {
		t.FailNow()
	}

	// The spawned item references the running raid (REF_BLOCK, ref="yes" on the event).
	if err := os.WriteFile(filepath.Join(env.dir, "catalog_shutdown_raid.xml"), []byte(fmt.Sprintf(
		`<raid><itemspawn delay="%d" id="2148" x="%d" y="%d" z="%d" ref="yes"/></raid>`, raidDelay, raidPos.X, raidPos.Y, raidPos.Z)), 0o600); err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(env.dir, "raids.xml")
	if err := os.WriteFile(index, []byte(`<raids><raid name="catalog_shutdown_raid" file="catalog_shutdown_raid.xml" interval2="1" margin="0" reftype="block"/></raids>`), 0o600); err != nil {
		t.Fatal(err)
	}
	raids, warns, err := datapack.LoadRaids(index)
	if err != nil || len(warns) != 0 || raids.Len() != 1 {
		t.Fatalf("test raid: %v %v", err, warns)
	}

	type held struct {
		err error
	}
	armed := make(chan held, 1)
	if !s.Queue.Post(func() {
		g := s.Game
		g.SetRaids(raids)
		g.SetRaidsIndexLoaded(true)
		if started, missing := g.ExecuteRaid("catalog_shutdown_raid"); !started || missing {
			armed <- held{err: fmt.Errorf("raid started=%v missing=%v", started, missing)}
			return
		}
		armed <- held{}
	}) {
		t.Fatal("the queue rejected the preparation")
	}
	if got := <-armed; got.err != nil {
		t.Fatal(got.err)
	}
	item := removedOnQueue(t, s, func() *world.Item {
		clock.advance(raidDelay)
		if tile := s.Game.Map.TileAt(raidPos); tile != nil {
			for _, i := range tile.DownItems() {
				if i.ID == 2148 {
					return i
				}
			}
		}
		return nil
	})
	if item == nil {
		t.Fatal("the raid did not create the item")
	}
	// Mods use the same managers; seed one mod entry in each for the control.
	s.modSpawns, s.modRaids = &datapack.Spawns{}, &datapack.Raids{}
	finished := make(chan world.RaidLink, 1)
	s.Queue.Post(func() { finished <- item.RaidLink() })
	if before := <-finished; !before.Linked || !before.HoldsDefinition || before.Events == 0 {
		t.Fatalf("before the shutdown the item should point to the raid and the definition: %+v", before)
	}
	if s.Raids == nil || len(s.Spawns) == 0 {
		t.Fatalf("before the shutdown the Server stores the catalogs: raids=%v spans=%d", s.Raids != nil, len(s.Spawns))
	}

	s.Shutdown()
	select {
	case err := <-runDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("Run didn't finish")
	}

	// Retain the Server: catalogs and definition are gone; the item stays on the map.
	if s.Spawns != nil || s.Raids != nil || s.modSpawns != nil || s.modRaids != nil {
		t.Errorf("retained catalogues: Spawns=%d Raids=%v modSpawns=%v modRaids=%v", len(s.Spawns), s.Raids != nil, s.modSpawns != nil, s.modRaids != nil)
	}
	if link := item.RaidLink(); link.HoldsDefinition || link.Events != 0 {
		t.Errorf("the item still retains the definition and events of the closed raid: %+v", link)
	}
	if item.IsRemoved() || item.Position() != raidPos {
		t.Errorf("the raid item should continue on the map: removed=%v in %v (was %v)", item.IsRemoved(), item.Position(), raidPos)
	}
}

type closeDrainScheduler struct {
	script.Scheduler
	onStop func(uint64)
}

func (s closeDrainScheduler) StopEvent(id uint64) bool {
	s.onStop(id)
	return s.Scheduler.StopEvent(id)
}

func TestCloseDrainsTalkActions(t *testing.T) {
	doc, err := tools.ParseXML("shutdown_talkactions.xml", []byte(`<talkactions>
		<talkaction words="!drain-probe" script="cdata"><![CDATA[return true]]></talkaction>
		<talkaction default="1" script="cdata"><![CDATA[return false]]></talkaction>
	</talkactions>`))
	if err != nil {
		t.Fatal(err)
	}
	env := newReservedEnv(t, "")
	s, runDone := startRun(t, env)
	talk := s.Scripts.TalkActions
	vm := talk.Interface()
	var drained atomic.Bool
	var stopCalls int
	var stopBeforeDrain bool
	var timerID uint64
	setup := make(chan error, 1)
	if !s.Queue.Post(func() {
		s.scriptDeps.Scheduler = closeDrainScheduler{
			Scheduler: s.scriptDeps.Scheduler,
			onStop: func(id uint64) {
				if id == timerID {
					stopCalls++
					stopBeforeDrain = stopBeforeDrain || !drained.Load()
				}
			},
		}
		for _, node := range doc.Root.Children {
			if node.Is("talkaction") && !talk.ParseEventNode(node, "", true) {
				setup <- fmt.Errorf("talkaction registration rejected")
				return
			}
		}
		if talk.ByWords("!drain-probe") == nil || talk.Default() == nil ||
			!vm.LoadBuffer(`shutdownProbeTimer = addEvent(function() error("shutdown probe timer fired") end, 600000)`) {
			setup <- fmt.Errorf("missing talkaction registration or timer")
			return
		}
		luaTimerID := uint32(vm.GlobalDouble("shutdownProbeTimer", 0))
		timer := vm.Timers[luaTimerID]
		if timer == nil || timer.EventID == 0 {
			setup <- fmt.Errorf("Lua timer has no scheduler event")
			return
		}
		timerID = timer.EventID
		s.Shutdown()
		if !s.Queue.Post(func() {
			drained.Store(s.Queue.OnQueue() && vm.State() != nil && talk.ByWords("!drain-probe") != nil &&
				talk.Default() != nil && vm.Timers[luaTimerID] == timer &&
				vm.LoadBuffer(`assert(shutdownProbeTimer > 0)`))
		}) {
			setup <- fmt.Errorf("queue rejected last task Lua")
			return
		}
		setup <- nil
	}) {
		t.Fatal("queue rejected the preparation of the talkaction")
	}
	select {
	case err := <-setup:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("queue did not prepare the talkaction")
	}
	select {
	case err := <-runDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run didn't finish")
	}

	if !drained.Load() || stopBeforeDrain {
		t.Error("the last task must run with registrations and the Lua VM still active before timer cancellation")
	}
	if talk.Count() != 0 || talk.Default() != nil || vm.State() != nil || len(vm.Timers) != 0 {
		t.Error("Close retained talkaction registrations, Lua state, or timers")
	}
	if stopCalls != 1 {
		t.Errorf("requests for cancellation of the talkaction timer = %d, expected 1", stopCalls)
	}
	if s.Queue.StopEvent(dispatch.EventID(timerID)) {
		t.Error("the scheduler still retained the timer after Close")
	}
}

func TestCloseDiscardsCombatRegistryAfterQueueDrain(t *testing.T) {
	env := newReservedEnv(t, "")
	synctest.Test(t, func(t *testing.T) {
		s := bootTestServer(t, env)
		queueDone := make(chan struct{})
		s.queueDone = queueDone
		go func() {
			defer close(queueDone)
			s.Queue.Run()
		}()
		defer s.Queue.Shutdown()
		vm := s.Scripts.Spells.Interface()
		eventVMs := []*luavm.Interface{s.Scripts.CreatureEvents.Interface(), s.Scripts.GlobalEvents.Interface()}
		entered := make(chan bool, 1)
		resume := make(chan struct{})
		release := sync.OnceFunc(func() { close(resume) })
		defer release()
		var combatID string
		if !s.Queue.Post(func() {
			ready := vm.LoadBuffer(`shutdownCombat = createCombatObject(); assert(shutdownCombat > 0)
addEvent(function() error("timer executado no shutdown") end, 3600000)`)
			combatID = vm.State().GetGlobal("shutdownCombat").String()
			for _, eventVM := range eventVMs {
				loaded := eventVM.LoadBuffer(`addEvent(function() error("timer executado no shutdown") end, 3600000)`)
				ready = ready && loaded && len(eventVM.Timers) == 1
			}
			entered <- ready
			<-resume
		}) {
			t.Fatal("queue rejected the creation of combat")
		}
		select {
		case ok := <-entered:
			if !ok {
				t.Fatal("did not create combat Lua")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the queue did not start the creation of combat")
		}

		used := make(chan bool, 1)
		drained := make(chan struct{})
		if !s.Queue.Post(func() {
			defer close(drained)
			ready := s.Monsters != nil && s.Monsters == s.Game.Monsters && len(vm.Timers) == 1 &&
				vm.LoadBuffer(`assert(setCombatParam(shutdownCombat, COMBAT_PARAM_AGGRESSIVE, false))`)
			for _, eventVM := range eventVMs {
				loaded := eventVM.LoadBuffer(`assert(type(addEvent) == "function")`)
				ready = ready && loaded && len(eventVM.Timers) == 1
			}
			used <- ready
		}) {
			t.Fatal("queue rejected last task Lua")
		}
		closed := make(chan bool, 2)
		closeServer := func() {
			s.Close()
			select {
			case <-drained:
				closed <- true
			default:
				closed <- false
			}
		}
		go closeServer()
		synctest.Wait()
		if s.Queue.Post(func() {}) {
			t.Error("Close still allows queue tasks")
		}
		select {
		case <-closed:
			t.Error("Close returned while the queued task was blocked")
		default:
		}
		go closeServer()
		release()
		timeout := time.After(5 * time.Second)
		for range cap(closed) {
			select {
			case afterDrain := <-closed:
				if !afterDrain {
					t.Fatal("Competing Close returned before drain")
				}
			case <-timeout:
				t.Fatal("Close did not return after draining")
			}
		}
		select {
		case ok := <-used:
			if !ok {
				t.Fatal("Last task Lua lost combat before drain")
			}
		default:
			t.Fatal("Close returned before the last task Lua")
		}
		<-queueDone

		s.Close()
		for _, eventVM := range append(eventVMs, vm) {
			if eventVM.State() != nil || len(eventVM.Timers) != 0 {
				t.Errorf("%s: Close kept state Lua or timers", eventVM.Name)
			}
		}
		if s.Monsters != nil || s.Game.Monsters != nil || s.modMonsters != nil {
			t.Fatal("Close kept monster catalogs")
		}

		// Probe the shared combat registry with a fresh Lua VM.
		probe := script.NewActions(s.scriptDeps).Interface()
		defer probe.Close()
		if !probe.LoadBuffer(`assert(not setCombatParam(` + combatID + `, COMBAT_PARAM_AGGRESSIVE, false))`) {
			t.Fatal("Close retained combat state from the stopped server")
		}
	})
}

func TestCloseBeforeRunDrainsStartupTask(t *testing.T) {
	env := newReservedEnv(t, "")
	s := bootTestServer(t, env)
	vm := s.Scripts.CreatureEvents.Interface()

	var drained, futureRan bool
	var accepted bool
	s.Queue.Initialize(func() {
		accepted = s.Queue.Post(func() {
			drained = s.Queue.OnQueue() && vm.State() != nil
		})
	})
	if !accepted {
		t.Fatal("queue rejected task during startup")
	}
	if id := s.Queue.AddEvent(time.Hour, func() { futureRan = true }); id == 0 {
		t.Fatal("queue rejected future task during startup")
	}

	s.Close()
	s.Close()
	if !drained || futureRan || vm.State() != nil {
		t.Fatalf("drained with VM open=%v; future executed=%v; VM closed=%v", drained, futureRan, vm.State() == nil)
	}
}
