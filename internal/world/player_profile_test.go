// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
)

func TestPlayerProfile(t *testing.T) {
	e := stateScenario(t, "", time.UnixMilli(1_776_000_000_123))
	e.s.must(func() {
		p := e.s.pl("Alice")
		p.capacity, p.inventoryWt = 20.25, 7.5
		mustEq(t, "free capacity before the Lua conversion", p.FreeCapacity(), 12.75)

		p.internalLight = enums.LightInfo{Level: 4, Color: 215}
		p.itemsLight = enums.LightInfo{Level: 4, Color: 299}
		mustEq(t, "luz de item vence o empate", p.CreatureLight(), p.itemsLight)

		p.AppendNameDescription(", the first")
		p.AppendNameDescription(", the second")
		mustEq(t, "name description", p.NameDescription(), "Alice, the first, the second")
		mustEq(t, "nome original", p.Name(), "Alice")
		mustEq(t, "saved description", p.toRecord().Description, ", the first, the second")

		p.lossPercent[0], p.lossPercent[4] = 13, 77
		mustEq(t, "experience loss", p.LossPercent(0), uint32(13))
		mustEq(t, "perda de itens", p.LossPercent(4), uint32(77))
		p.SetLossSkill(false)
		mustEq(t, "perda de skill desativada", p.LossSkill(), false)
		p.SetLossSkill(true)
		mustEq(t, "perda de skill restaurada", p.LossSkill(), true)

		p.SwitchSaving()
		mustEq(t, "save desativado na API", p.IsSaving(), false)
		mustEq(t, "save desativado no registro", p.toRecord().Saving, false)
		p.SwitchSaving()
		mustEq(t, "save stays disabled for the online session", p.IsSaving(), false)

		p.lastLoad = e.vs.now
		mustEq(t, "last load in milliseconds", p.LastLoad(), int64(1_776_000_000_123))
		p.skillRates[enums.SKILL__LAST] = 2.75
		rates := p.Rates()
		mustEq(t, "primeira taxa", rates[enums.SKILL_FIRST], 1.0)
		mustEq(t, "last rate", rates[enums.SKILL__LAST], 2.75)
		rates[enums.SKILL__LAST] = 0
		mustEq(t, "rates returns a copy", p.Rates()[enums.SKILL__LAST], 2.75)
	})
}
