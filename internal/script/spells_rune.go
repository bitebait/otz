// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
)

func (r *RuneSpell) native() string           { return "" }
func (r *RuneSpell) hasOwnErrorHandler() bool { return true }

func (r *RuneSpell) executeUse(p Player, item *world.Item, from, to position.PositionEx, _ bool, creatureID uint32, _ ...AuditSelector) bool {
	host := r.deps.Spell
	rules := r.rules()
	if !host.CheckRuneSpell(p.ID(), rules, to.Position) {
		return false
	}
	var result bool
	switch {
	case r.IsScripted():
		v := luaVariant{kind: variantPosition, pos: to.Position, stackpos: to.StackPos}
		if creatureID != 0 && r.needTarget {
			v = luaVariant{kind: variantNumber, number: creatureID}
		}
		result = r.execVariant("RuneSpell::executeCastSpell", p, v)
	case r.runeFunction == "convince":
		result = auditNative(&r.Event, AuditSelector{}, to.Position, func() bool { return r.deps.Monster.ConvinceSpell(p.ID(), rules, to.Position) })
	case r.runeFunction == "illusion":
		result = auditNative(&r.Event, AuditSelector{}, to.Position, func() bool { return host.ChameleonSpell(p.ID(), to.Position) })
	}
	if result {
		host.PostSpell(p.ID(), rules)
		removeCharges := true
		if cfg := r.deps.cfg(); cfg != nil {
			removeCharges = cfg.Bool(config.RemoveRuneCharges)
		}
		if r.hasCharges && item != nil && removeCharges {
			r.deps.WorldItems.TransformItem(item, item.ID, max(0, int32(item.ItemCount())-1))
		}
	}
	return result
}

var (
	_ actionEvent = (*Action)(nil)
	_ actionEvent = (*RuneSpell)(nil)
)
