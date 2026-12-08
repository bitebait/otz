// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
)

type luaCallback struct {
	d          *Deps
	iface      *luavm.Interface
	generation uint64
	id         int32
	resources  *eventResources
}

func discardCombatCallback(cb any) {
	if c, ok := cb.(interface{ discard() }); ok {
		c.discard()
	}
}

func (c *luaCallback) discard() {
	if c.luaFunction() != nil {
		c.iface.DiscardEvent(c.id)
	}
}

func (c *luaCallback) luaFunction() *lua.LFunction {
	if c.iface.StateGeneration() == c.generation {
		return c.iface.EventFunction(c.id)
	}
	return nil
}

func (c *luaCallback) enter(who, overflow string) (env *scriptEnv, leave func(), ok bool) {
	in := c.iface
	if c.d.EntityLookup == nil || in.StateGeneration() != c.generation {
		return nil, nil, false
	}
	// A failed load leaves ID 0 installed so Lua reports the nil call.
	if c.id != 0 && in.EventFunction(c.id) == nil {
		return nil, nil, false
	}
	if !in.ReserveEnv() {
		c.d.log("[Error - " + who + "] " + overflow + "\n")
		return nil, nil, false
	}
	e := in.Env()
	if !e.SetCallbackID(c.id, in) {
		in.ReleaseEnv()
		return nil, nil, false
	}
	env = c.d.envOf(e)
	env.resources = c.resources
	c.resources.retain()
	return env, func() {
		e.ResetCallback()
		in.ReleaseEnv()
		c.resources.release()
	}, true
}

func (c *luaCallback) push() *lua.LState {
	if !c.iface.PushFunction(c.id) {
		c.iface.State().Push(lua.LNil)
	}
	return c.iface.State()
}

type valueCallback struct {
	luaCallback
	formula uint8
}

// Formula identifies the arguments passed to the combat value callback.
func (c *valueCallback) Formula() uint8 { return c.formula }

// Call invokes the Lua combat value callback and reads its two results.
func (c *valueCallback) Call(p *world.Player, args []float64) (r1, r2 float64, ok bool) {
	env, leave, entered := c.enter("ValueCallback::getMinMaxValues", "Callstack overflow.")
	if !entered {
		return 0, 0, false
	}
	defer leave()
	L := c.push()
	L.Push(lua.LNumber(env.addThing(creatureThing(c.d.EntityLookup.WrapPlayer(p)))))
	for _, a := range args {
		L.Push(lua.LNumber(a))
	}
	values, ok := c.iface.CallRaw(1+len(args), 2)
	if !ok {
		return 0, 0, false
	}
	return float64(int32(luavm.ToNumber(values[0]))), float64(int32(luavm.ToNumber(values[1]))), true
}

type tileCallback struct{ luaCallback }

// OnTile invokes the Lua combat callback for a tile.
func (c *tileCallback) OnTile(caster *world.Creature, pos position.Position) {
	env, leave, ok := c.enter("TileCallback::onTileCombat", "Call stack overflow.")
	if !ok {
		return
	}
	defer leave()
	L := c.push()
	var cid uint32
	if caster != nil {
		cid = env.addThing(creatureThing(c.d.EntityLookup.WrapCreature(caster)))
	}
	L.Push(lua.LNumber(cid))
	L.Push(pushPosition(L, pos, 0))
	c.iface.CallFunction(2)
}

type targetCallback struct{ luaCallback }

// OnTarget invokes the Lua combat callback for a targeted creature.
func (c *targetCallback) OnTarget(caster, target *world.Creature) {
	env, leave, ok := c.enter("TargetCallback::onTargetCombat", "Call stack overflow.")
	if !ok {
		return
	}
	defer leave()
	var cid uint32
	if caster != nil {
		cid = env.addThing(creatureThing(c.d.EntityLookup.WrapCreature(caster)))
	}
	L := c.push()
	L.Push(lua.LNumber(cid))
	L.Push(lua.LNumber(env.addThing(creatureThing(c.d.EntityLookup.WrapCreature(target)))))
	c.iface.CallRaw(2, 0)
}

var (
	_ world.ValueCallback  = (*valueCallback)(nil)
	_ world.TileCallback   = (*tileCallback)(nil)
	_ world.TargetCallback = (*targetCallback)(nil)
)
