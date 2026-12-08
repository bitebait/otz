// SPDX-License-Identifier: GPL-3.0-or-later

package script

import "github.com/bitebait/otz/internal/world"

// ReloadSystem reloads the script system selected by the reload kind.
func (h *Hooks) ReloadSystem(kind world.ReloadKind) bool {
	switch kind {
	case world.RELOAD_ACTIONS:
		return h.m.Actions.Reload()
	case world.RELOAD_CREATUREEVENTS:
		return h.m.CreatureEvents.Reload()
	case world.RELOAD_GLOBALEVENTS:
		return h.m.GlobalEvents.Reload()
	case world.RELOAD_MOVEEVENTS:
		return h.m.MoveEvents.Reload()
	case world.RELOAD_SPELLS:
		return h.m.Spells.Reload()
	case world.RELOAD_TALKACTIONS:
		return h.m.TalkActions.Reload()
	case world.RELOAD_MODS:
		return h.m.ReloadMods()
	}
	return false
}
