// SPDX-License-Identifier: GPL-3.0-or-later

package world

type removeDuringFollow struct {
	*stateHooks
	remove func(actor, target *Creature)
}

func (s removeDuringFollow) OnFollow(actor, target *Creature) bool {
	s.remove(actor, target)
	return true
}
