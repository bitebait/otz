// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"strconv"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

const firstLocalUID = 70000

// UIDs at or above 0x10000000 are creature IDs.
const creatureUIDBase = 0x10000000

type thing struct {
	creature Creature
	item     *world.Item
}

func creatureThing(c Creature) thing { return thing{creature: c} }
func itemThing(i *world.Item) thing  { return thing{item: i} }

func (t thing) valid() bool { return t.item != nil || t.creature != nil }

func (t thing) isRemoved() bool {
	switch {
	case t.item != nil:
		return t.item.IsRemoved()
	case t.creature != nil:
		return t.creature.IsRemoved() || t.creature.LoggingOut()
	}
	return true
}

func (t thing) same(o thing) bool {
	switch {
	case t.item != nil:
		return t.item == o.item
	case t.creature != nil:
		return o.item == nil && o.creature != nil && t.creature.ID() == o.creature.ID()
	}
	return false
}

// runtimeState holds the state shared across the script runtime's environments.
type runtimeState struct {
	globalMap    map[uint32]*world.Item
	storage      map[persist.StorageKey]string
	combats      map[uint32]*combatModel
	areas        map[uint32]*world.CombatArea
	conditions   map[uint32]conditionModel
	lastObject   uint32
	objects      map[*luavm.Interface]*luaVMObjects
	retired      int
	sweepBatches int
	sweepPending bool
	sweepCount   uint64
	normalKeeps  luavm.ReachabilityWitnesses
	timerKeepers map[*luavm.TimerEvent]struct{}
}

type luaVMObjects struct {
	objects []uint32
	retired []uint32
	events  map[*eventResources]struct{}
}

// Registrations, running calls and timers hold the resources of one script load.
type eventResources struct {
	rt      *runtimeState
	in      *luavm.Interface
	cast    int32
	refs    int
	objects []uint32
}

func (r *runtimeState) newEventResources(in *luavm.Interface) *eventResources {
	res := &eventResources{rt: r, in: in, refs: 1}
	ids := r.objectsFor(in)
	if ids.events == nil {
		ids.events = make(map[*eventResources]struct{})
	}
	ids.events[res] = struct{}{}
	return res
}

func (s *eventResources) retain() {
	if s != nil && s.in != nil {
		s.refs++
	}
}

func (s *eventResources) release() {
	if in := s.releaseReference(); in != nil {
		s.rt.requestSweep(in.Stack())
	}
}

func (s *eventResources) releaseReference() *luavm.Interface {
	if s == nil || s.in == nil {
		return nil
	}
	s.refs--
	if s.refs == 0 {
		in, rt := s.in, s.rt
		ids := rt.objects[in]
		ids.retired = append(ids.retired, s.objects...)
		rt.retired += len(s.objects)
		s.detach()
		return in
	}
	return nil
}

func (s *eventResources) detach() {
	if s.cast != 0 {
		s.in.DiscardEvent(s.cast)
	}
	delete(s.rt.objects[s.in].events, s)
	s.objects = nil
	s.in = nil
}

func (d *Deps) runtime() *runtimeState {
	if d.rt == nil {
		d.rt = &runtimeState{
			globalMap:  map[uint32]*world.Item{},
			storage:    map[persist.StorageKey]string{},
			combats:    map[uint32]*combatModel{},
			areas:      map[uint32]*world.CombatArea{},
			conditions: map[uint32]conditionModel{},
			objects:    map[*luavm.Interface]*luaVMObjects{},
			lastObject: firstScriptObjectID - 1,
		}
	}
	return d.rt
}

func (r *runtimeState) objectsFor(in *luavm.Interface) *luaVMObjects {
	ids := r.objects[in]
	if ids == nil {
		ids = new(luaVMObjects)
		r.objects[in] = ids
	}
	return ids
}

func (d *Deps) releaseLuaObjects(in *luavm.Interface) {
	r := d.rt
	if r == nil {
		return
	}
	ids := r.objects[in]
	if ids == nil {
		return
	}
	for scope := range ids.events {
		r.releaseObjects(scope.objects)
		scope.detach()
	}
	r.releaseObjects(ids.objects)
	r.releaseObjects(ids.retired)
	r.retired -= len(ids.retired)
	delete(r.objects, in)
	r.requestSweep(in.Stack())
}

func (r *runtimeState) releaseObjects(ids []uint32) {
	for _, id := range ids {
		r.releaseObject(id)
	}
}

func (r *runtimeState) releaseObject(id uint32) {
	if model := r.combats[id]; model != nil {
		params := &model.combat.Params
		discardCombatCallback(params.Value)
		discardCombatCallback(params.Tile)
		discardCombatCallback(params.Target)
	}
	delete(r.combats, id)
	delete(r.areas, id)
	delete(r.conditions, id)
}

type scriptEnv struct {
	d              *Deps
	realPos        position.Position
	npc            *world.NPC
	previousNPC    *world.NPC
	local          map[uint32]thing
	lastUID        uint32
	bufferParent   *scriptEnv
	talkParam      string
	talkSource     tools.NameSource
	autoLootLoad   *luavm.Interface
	runtimeBuffer  bool
	tempConditions []uint32
	resources      *eventResources

	npcSaleIgnoreEquipped bool

	// Virtual items have no world parent and remain alive until the environment resets.
	virtual map[*world.Item]struct{}
	// Reset releases pending db.storeQuery results.
	results map[uint32]db.Result
}

func newScriptEnv(d *Deps) *scriptEnv {
	return &scriptEnv{d: d, local: map[uint32]thing{}, lastUID: firstLocalUID}
}

func (e *scriptEnv) reset() {
	e.realPos = position.Position{}
	e.previousNPC = nil
	e.npcSaleIgnoreEquipped = false
	clear(e.local)
	e.bufferParent = nil
	e.talkParam, e.talkSource = "", tools.NameSourceInternal
	e.runtimeBuffer = false
	e.resources = nil
	for _, id := range e.tempConditions {
		delete(e.d.rt.conditions, id)
	}
	e.tempConditions = e.tempConditions[:0]
	clear(e.virtual)
	for _, r := range e.results {
		if r != nil {
			r.Close()
		}
	}
	clear(e.results)
}

func (e *scriptEnv) trackObject(in *luavm.Interface, id uint32) {
	if e.resources != nil && e.resources.in == in {
		e.resources.objects = append(e.resources.objects, id)
		return
	}
	ids := e.d.runtime().objectsFor(in)
	ids.objects = append(ids.objects, id)
}

// Result IDs reuse the lowest free slot, starting at zero.
func (e *scriptEnv) addResult(r db.Result) uint32 {
	if e.results == nil {
		e.results = map[uint32]db.Result{}
	}
	var id uint32
	for {
		if _, used := e.results[id]; !used {
			break
		}
		id++
	}
	e.results[id] = r
	return id
}

func (e *scriptEnv) getResultByID(id uint32) db.Result { return e.results[id] }

func (e *scriptEnv) removeResult(id uint32) bool {
	r, ok := e.results[id]
	if !ok {
		return false
	}
	if r != nil {
		r.Close()
	}
	delete(e.results, id)
	return true
}

func (e *scriptEnv) addVirtual(it *world.Item) {
	if it == nil {
		return
	}
	it.SetVirtualParent()
	if e.virtual == nil {
		e.virtual = map[*world.Item]struct{}{}
	}
	e.virtual[it] = struct{}{}
}

// An unparented item is live while it belongs to the virtual cylinder.
func (e *scriptEnv) removed(t thing) bool {
	if t.item != nil {
		if _, ok := e.virtual[t.item]; ok {
			return false
		}
	}
	return t.isRemoved()
}

func isScriptLoading(e *luavm.Env) bool {
	env, _ := e.Ext.(*scriptEnv)
	return e.ScriptID == luavm.EventIDLoading && (env == nil || env.bufferParent == nil)
}

func (d *Deps) installEnvHook() {
	if d.Stack == nil || d.hookInstalled {
		return
	}
	d.hookInstalled = true
	idle := d.Stack.IdleHook
	d.Stack.IdleHook = func() {
		if idle != nil {
			idle()
		}
		if d.rt != nil && d.rt.sweepPending {
			d.rt.collectRetired()
		}
	}
	released := d.Stack.ReleaseHook
	d.Stack.ReleaseHook = func(in *luavm.Interface, scriptID int32) {
		if released != nil {
			released(in, scriptID)
		}
		if rt := d.rt; rt != nil && !rt.sweepPending && rt.sweepBatches == 0 &&
			rt.normalKeeps.Lost(in, scriptID == luavm.EventIDLoading) {
			rt.sweepPending = true
		}
	}
	prev := d.Stack.ResetHook
	d.Stack.ResetHook = func(e *luavm.Env) {
		if prev != nil {
			prev(e)
		}
		if x, ok := e.Ext.(*scriptEnv); ok {
			if in := x.autoLootLoad; in != nil {
				x.autoLootLoad = nil
				d.checkAutoLootGlobal(in.State())
			}
			x.reset()
		}
		d.rollbackLuaTransaction()
	}
	beforeLoad := d.Stack.LoadHook
	d.Stack.LoadHook = func(e *luavm.Env) {
		if d.autoLootEnabled() {
			d.envOf(e).autoLootLoad = e.Interface
		}
		// By default, file and buffer loads reserve an environment with no current NPC.
		if x, ok := e.Ext.(*scriptEnv); ok {
			x.npc = nil
		}
		if beforeLoad != nil {
			beforeLoad(e)
		}
	}
}

func (d *Deps) forgetNPC(npc *world.NPC) {
	d.Stack.ForEachSlot(func(e *luavm.Env) {
		if x, ok := e.Ext.(*scriptEnv); ok {
			if x.npc == npc {
				x.npc = nil
			}
			if x.previousNPC == npc {
				x.previousNPC = nil
			}
		}
	})
}

func (d *Deps) envOf(e *luavm.Env) *scriptEnv {
	x, ok := e.Ext.(*scriptEnv)
	if !ok {
		x = newScriptEnv(d)
		e.Ext = x
	}
	return x
}

func (d *Deps) currentEnv() *scriptEnv {
	if d.Stack == nil || d.Stack.Depth() == 0 {
		return nil
	}
	return d.envOf(d.Stack.Env())
}

func (e *scriptEnv) addThing(t thing) uint32 {
	if !t.valid() || e.removed(t) {
		return 0
	}
	for uid, o := range e.local {
		if o.same(t) {
			return uid
		}
	}
	if t.creature != nil {
		e.local[t.creature.ID()] = t
		return t.creature.ID()
	}
	if uid := t.item.UniqueID(); uid != 0 {
		e.local[uint32(uid)] = t
		return uint32(uid)
	}
	for {
		if _, taken := e.local[e.lastUID]; !taken {
			break
		}
		e.lastUID++
	}
	e.local[e.lastUID] = t
	return e.lastUID
}

func (e *scriptEnv) getThingByUID(uid uint32) (thing, bool) {
	if t, ok := e.local[uid]; ok {
		if t.valid() && !e.removed(t) {
			return t, true
		}
	} else {
		e.local[uid] = thing{}
	}
	if it := e.d.runtime().globalMap[uid]; it != nil && !it.IsRemoved() {
		return itemThing(it), true
	}
	if uid >= creatureUIDBase && e.d.EntityLookup != nil {
		if c := e.d.EntityLookup.CreatureByID(uid); c != nil && !c.IsRemoved() && !c.LoggingOut() {
			t := creatureThing(c)
			e.local[uid] = t
			return t, true
		}
	}
	return thing{}, false
}

func (e *scriptEnv) getItemByUID(uid uint32) *world.Item {
	if t, ok := e.getThingByUID(uid); ok {
		return t.item
	}
	return nil
}

func (e *scriptEnv) getContainerByUID(uid uint32) *world.Item {
	if it := e.getItemByUID(uid); it != nil && it.IsContainer() {
		return it
	}
	return nil
}

func (e *scriptEnv) getCreatureByUID(uid uint32) Creature {
	if t, ok := e.getThingByUID(uid); ok {
		return t.creature
	}
	return nil
}

func (e *scriptEnv) getPlayerByUID(uid uint32) Player {
	if c := e.getCreatureByUID(uid); c != nil {
		return c.AsPlayer()
	}
	return nil
}

func (d *Deps) addUniqueThing(item *world.Item) {
	if item == nil {
		return
	}
	uid := item.UniqueID()
	if uid == 0 {
		return
	}
	m := d.runtime().globalMap
	if m[uint32(uid)] != nil {
		if item.ActionID() != 2000 {
			d.log("Duplicate uniqueId " + strconv.FormatInt(int64(uid), 10) + "\n")
		}
		return
	}
	m[uint32(uid)] = item
}

func (d *Deps) removeUniqueThing(item *world.Item) {
	if item == nil {
		return
	}
	if uid := item.UniqueID(); uid != 0 {
		delete(d.runtime().globalMap, uint32(uid))
	}
}

func (d *Deps) removeUniqueThingIfCurrent(item *world.Item) {
	if item == nil || item.UniqueID() == 0 {
		return
	}
	uid := uint32(item.UniqueID())
	items := d.runtime().globalMap
	if items[uid] == item {
		delete(items, uid)
	}
}
