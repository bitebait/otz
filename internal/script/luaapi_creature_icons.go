// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/enums"
)

// CreatureIconsHost exposes creature icon operations to scripts.
type CreatureIconsHost interface {
	CreatureShield(Creature) enums.PartyShields
	CreaturePartyShield(observer, target Creature) enums.PartyShields
	SetCreaturePartyShield(Creature, enums.PartyShields)
	SetCreatureSkullType(Creature, enums.Skulls)
}

func registerCreatureIconsAPI(a *luaAPI) {
	host := a.d.CreatureIcons
	if host == nil {
		return
	}
	b := a.d.Binder
	_ = b.Set("", "getCreaturePartyShield", func(L *lua.LState) int {
		args := newPopper(L)
		var tid uint32
		if L.GetTop() > 1 {
			tid = args.uid()
		}
		observer := a.popCreature(L, args, "luaGetCreaturePartyShield")
		if observer == nil {
			return pushBool(L, false)
		}
		if tid == 0 {
			return pushNum(L, float64(uint32(host.CreatureShield(observer))))
		}
		target := a.env(L).getCreatureByUID(tid)
		if target == nil {
			a.notFound("luaGetCreaturePartyShield", luaErrCreatureNotFound)
			return pushBool(L, false)
		}
		return pushNum(L, float64(uint32(host.CreaturePartyShield(observer, target))))
	})
	_ = b.Set("", "doCreatureSetPartyShield", func(L *lua.LState) int {
		args := newPopper(L)
		shield := enums.PartyShields(args.number())
		c := a.popCreature(L, args, "luaDoCreatureSetPartyShield")
		if c == nil {
			return pushBool(L, false)
		}
		host.SetCreaturePartyShield(c, shield)
		return pushBool(L, true)
	})
	_ = b.Set("", "doCreatureSetSkullType", func(L *lua.LState) int {
		args := newPopper(L)
		skull := enums.Skulls(args.number())
		c := a.popCreature(L, args, "luaDoCreatureSetSkullType")
		if c == nil {
			return pushBool(L, false)
		}
		host.SetCreatureSkullType(c, skull)
		return pushBool(L, true)
	})
}
