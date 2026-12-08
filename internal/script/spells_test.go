// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
)

func TestNativeSpells(t *testing.T) {
	w := newTestWorld(t)
	w.loadSpells(t, `<spells>
		<instant name="Search" words="fixture search" params="1" function="searchplayer"/>
		<instant name="Levitate" words="fixture levitate" params="1" function="levitate"/>
		<instant name="Illusion" words="fixture illusion" params="1" function="illusion"/>
		<rune name="Chameleon" id="2291" charges="1" function="chameleon"/>
	</spells>`)
	accepted := []string{"post", "say"}
	for _, tc := range []struct {
		name, param, action string
		refuse              bool
		want                enums.ReturnValue
		followup            []string
	}{
		{"search", "Target Name", "searchplayer", false, enums.RET_NOERROR, accepted},
		{"levitate", "up", "levitate", false, enums.RET_NOERROR, accepted},
		{"illusion", "Rat", "illusion", false, enums.RET_NOERROR, accepted},
		{"levitate", "sideways", "levitate", true, enums.RET_NEEDEXCHANGE, nil},
	} {
		w.host.refuseNative = tc.refuse
		w.host.spellCalls = nil
		got := w.hooks.OnSpellSay(nil, "fixture "+tc.name+` "`+tc.param+`"`)
		wantCalls := append([]string{"checkspell", tc.action}, tc.followup...)
		if got != tc.want || w.host.nativeParam != tc.param || !slices.Equal(w.host.spellCalls, wantCalls) {
			t.Fatalf("%s %q: return=%v param=%q calls=%v log=%s", tc.name, tc.param, got, w.host.nativeParam, w.host.spellCalls, w.log.String())
		}
	}

	rune := w.m.Spells.GetRuneSpell(2291)
	item := w.host.CreateItem(2291, 1)
	to := position.PositionEx{Position: testPos, StackPos: 2}
	w.host.spellCalls = nil
	if rune.executeUse(w.p, item, to, to, false, 0) || len(w.host.transforms) != 0 ||
		!slices.Equal(w.host.spellCalls, []string{"checkrune", "chameleon"}) {
		t.Fatalf("rune rejected: calls=%v charges=%v", w.host.spellCalls, w.host.transforms)
	}
	w.host.refuseNative = false
	w.host.spellCalls = nil
	if !rune.executeUse(w.p, item, to, to, false, 0) || w.host.chameleonPos != testPos || len(w.host.transforms) != 1 ||
		!slices.Equal(w.host.spellCalls, []string{"checkrune", "chameleon", "post"}) {
		t.Fatalf("rune accepted: calls=%v target=%v charges=%v", w.host.spellCalls, w.host.chameleonPos, w.host.transforms)
	}
}

func TestOriginalSelfSpells(t *testing.T) {
	w := newTestWorld(t)
	h := w.host
	cast := func(words string, want enums.ReturnValue, calls ...string) {
		t.Helper()
		h.spellCalls = nil
		if got := w.hooks.OnSpellSay(nil, words); got != want || !slices.Equal(h.spellCalls, calls) {
			t.Fatalf("%q: return %v, calls %v, log %s", words, got, h.spellCalls, w.log.String())
		}
	}

	cast("  UTEVO lux  ", enums.RET_NOERROR, "check", "combat", "post", "say")
	light := h.postRules[0]
	if light.Name != "Light" || !light.Enabled || light.Mana != 20 || light.Level != 8 || light.Exhaustion != 1000 ||
		light.Aggressive || light.Premium || len(light.Vocations) == 0 {
		t.Fatalf("Light rules: %+v", light)
	}
	info := h.combats[0]
	if info.caster != w.p.id || info.variant.Number != w.p.id || info.combat.Params.Aggressive || info.combat.Params.Impact != 12 ||
		len(info.combat.Params.Conditions) != 1 || !reflect.DeepEqual(info.combat.Params.Conditions[0], world.ConditionSpec{
		Type: conditionLight, ID: enums.CONDITIONID_COMBAT, LightLevel: 6, LightColor: 215, Ticks: 370000,
	}) {
		t.Fatalf("Light combat: %+v", info)
	}
	if say := h.spoken[0]; say.id != w.p.id || say.class != enums.SPEAK_SAY || say.text != "UTEVO lux" || say.pos != nil {
		t.Fatalf("spoken spell words: %+v", say)
	}

	h.refuseSpell = true
	cast("utani hur", enums.RET_NEEDEXCHANGE, "check")
	h.refuseSpell = false
	cfg, err := w.d.Config.(*config.Config).WithBool(config.EmoteSpells, true)
	if err != nil {
		t.Fatal(err)
	}
	w.d.Config, err = cfg.WithBool(config.SpellNameInsteadWords, true)
	if err != nil {
		t.Fatal(err)
	}
	cast("utani hur", enums.RET_NOERROR, "check", "combat", "post", "say")
	haste := h.postRules[1]
	if haste.Name != "Haste" || !haste.Premium || haste.Level != 14 || haste.Mana != 60 || haste.Exhaustion != 1000 || haste.Aggressive {
		t.Fatalf("Haste rules: %+v", haste)
	}
	info = h.combats[1]
	if info.combat.Params.Impact != 12 || len(info.combat.Params.Conditions) != 1 || !reflect.DeepEqual(info.combat.Params.Conditions[0], world.ConditionSpec{
		Type: conditionHaste, Ticks: 33000, MinA: 0.3, MinB: -24, MaxA: 0.3, MaxB: -24,
	}) {
		t.Fatalf("Haste combat: %+v", info)
	}
	if say := h.spoken[1]; say.class != enums.SPEAK_MONSTER_SAY || say.text != "Haste" || say.pos == nil || *say.pos != testPos {
		t.Fatalf("speech by name: %+v", say)
	}

	h.refuseCombat = true
	cast("utani hur", enums.RET_NEEDEXCHANGE, "check", "combat")
	h.refuseCombat, h.refuseSpeech = false, true
	cast("utani hur", enums.RET_NOTPOSSIBLE, "check", "combat", "post", "say")
	h.refuseSpeech = false

	w.loadSpells(t, `<spells>
		<instant name="Decline" words="fixture no" manapercent="50" soul="9" selftarget="1" script="cdata"><![CDATA[
			assert(var.type == 1 and var.number == cid)
			return false
		]]></instant>
		<instant name="Error" words="fixture error" mana="10" selftarget="1" script="cdata"><![CDATA[
			error("fixture cast error")
		]]></instant>
	</spells>`)
	cast("fixture no", enums.RET_NEEDEXCHANGE, "check")
	cast("fixture error", enums.RET_NEEDEXCHANGE, "check")
	if !strings.Contains(w.log.String(), "fixture cast error") {
		t.Fatal("missing protected onCastSpell error")
	}

	stack := w.d.Stack
	for stack.Reserve() {
	}
	cast("utevo lux", enums.RET_NEEDEXCHANGE, "check")
	for stack.Depth() != 0 {
		stack.Release()
	}
	cast("utevo lux", enums.RET_NOERROR, "check", "combat", "post", "say")
}

func TestRuneDatapackScripts(t *testing.T) {
	w := newTestWorld(t)
	use := func(id, count uint16) combatCall {
		t.Helper()
		w.host.combats, w.host.spellCalls = nil, nil
		w.log.Reset()
		if ret := w.hooks.UseItemEx(nil, w.host.CreateItem(id, count), runeFrom, runeTarget, false, 0); ret != enums.RET_NOERROR || w.log.Len() != 0 {
			t.Fatalf("rune %d: %v, log: %s", id, ret, w.log.String())
		}
		return w.lastCombat(t)
	}
	uh := use(2273, 1)
	if uh.combat.Params.Type != enums.COMBAT_HEALING || uh.combat.Params.Aggressive || uh.combat.Params.Dispel != conditionParalyze ||
		uh.combat.Formula != (world.CombatFormula{Type: world.FORMULA_LEVELMAGIC, MinA: 1, MaxA: 1, MinL: 5, MaxL: 5, MinM: 10, MaxM: 12}) ||
		w.host.runes[len(w.host.runes)-1].rules.Aggressive {
		t.Errorf("ultimate healing: %+v", uh.combat)
	}
	gfb := use(2304, 4)
	circle := world.NewCombatArea([][]uint32{
		{0, 0, 1, 1, 1, 0, 0}, {0, 1, 1, 1, 1, 1, 0}, {1, 1, 1, 1, 1, 1, 1}, {1, 1, 1, 3, 1, 1, 1},
		{1, 1, 1, 1, 1, 1, 1}, {0, 1, 1, 1, 1, 1, 0}, {0, 0, 1, 1, 1, 0, 0}}, nil)
	if !reflect.DeepEqual(gfb.combat.Area, circle) || gfb.combat.Params.Type != enums.COMBAT_FIREDAMAGE ||
		gfb.combat.Formula != (world.CombatFormula{Type: world.FORMULA_LEVELMAGIC, MinA: -1, MaxA: -1, MinL: 5, MaxL: 5, MinM: 1.4, MaxM: 2.8, MinC: -40, MaxC: -70}) ||
		gfb.variant.Kind != world.VARIANT_POSITION {
		t.Errorf("great fireball: %+v", gfb.combat)
	}
	field := use(2301, 3)
	if field.combat.Params.CreateItem != 1492 || field.combat.Params.Type != enums.COMBAT_FIREDAMAGE {
		t.Errorf("fire field: %+v", field.combat.Params)
	}
}

func TestConjureSpells(t *testing.T) {
	w := newTestWorld(t)
	cast := func(words string, want enums.ReturnValue, calls ...string) {
		t.Helper()
		w.host.spellCalls, w.host.conjures, w.host.rules = nil, nil, nil
		w.log.Reset()
		if got := w.hooks.OnSpellSay(nil, words); got != want || !slices.Equal(w.host.spellCalls, calls) || w.log.Len() != 0 {
			t.Fatalf("%q: %v, calls %v, log: %s", words, got, w.host.spellCalls, w.log.String())
		}
	}
	cast("adori min vis", enums.RET_NOERROR, "conjure", "say")
	rune := w.host.conjures[0]
	if rune.spec != (world.ConjureSpec{ID: 2287, ReagentID: 2260, Count: 10}) || rune.rules.Name != "Light Magic Missile" ||
		rune.rules.Rune || rune.rules.Mana != 120 || rune.rules.Soul != 1 || rune.rules.Level != 15 || rune.rules.Aggressive {
		t.Errorf("conjuring a rune: %+v", rune)
	}
	cast("exevo con", enums.RET_NOERROR, "conjure", "say")
	if w.host.conjures[0].spec != (world.ConjureSpec{ID: 2544, Count: 10}) {
		t.Errorf("conjuring an arrow: %+v", w.host.conjures[0].spec)
	}
	w.host.refuseConjure = true
	cast("adori min vis", enums.RET_NEEDEXCHANGE, "conjure")
	w.host.refuseConjure = false

	w.loadSpells(t, `<spells><conjure name="Wide Reagent" words="fixture wide reagent" reagentId="67796" conjureId="2287" conjureCount="10" function="conjureRune"/></spells>`)
	cast("fixture wide reagent", enums.RET_NOERROR, "conjure", "say")
	if got := w.host.conjures[0].spec.ReagentID; got != 67796 {
		t.Errorf("dispatched reagentId = %d, want 67796", got)
	}

	w.loadSpells(t, `<spells><conjure name="Conjure Test" words="fixture conj" mana="5" script="cdata"><![CDATA[
		assert(var.type == 4)
		return true
	]]></conjure></spells>`)
	cast("fixture conj", enums.RET_NOERROR, "checkspell", "say")
	w.host.refuseSpell = true
	cast("fixture conj", enums.RET_NEEDEXCHANGE, "checkspell")
}

func TestNeedTargetSpells(t *testing.T) {
	w := newTestWorld(t)
	target := w.host.add(newFakePlayer(0x10000002, "Alvo", position.New(103, 100, 7)))
	w.host.targetID = target.id
	cast := func(words string, want enums.ReturnValue, calls ...string) {
		t.Helper()
		w.host.spellCalls, w.host.combats, w.host.rules = nil, nil, nil
		w.log.Reset()
		if got := w.hooks.OnSpellSay(nil, words); got != want || !slices.Equal(w.host.spellCalls, calls) || w.log.Len() != 0 {
			t.Fatalf("%q: %v, calls %v, log: %s", words, got, w.host.spellCalls, w.log.String())
		}
	}
	cast("exori hur", enums.RET_NOERROR, "checktarget", "combat", "post", "say")
	rules := w.host.rules[0]
	if rules.Name != "Whirlwind Throw" || !rules.NeedTarget || !rules.NeedWeapon || !rules.Premium || rules.Range != 5 ||
		!rules.BlockWalls || rules.LimitRange != 0 || rules.Exhaustion != 2000 || rules.Rune {
		t.Errorf("rules: %+v", rules)
	}
	if got := w.lastCombat(t); got.caster != w.p.id || got.variant != (world.CombatVariant{Kind: world.VARIANT_NUMBER, Number: target.id}) {
		t.Errorf("variant: %+v", got)
	}
	w.host.targetID = 0
	cast("exori hur", enums.RET_NEEDEXCHANGE, "checktarget")
	w.host.targetID = 0x10000099
	cast("exori hur", enums.RET_NEEDEXCHANGE, "checktarget", "combat")
}

func TestSpellParam(t *testing.T) {
	spell := &InstantSpell{hasParam: true}
	spell.words = "exura sio"
	for _, c := range []struct{ said, want string }{
		{"exura sio", ""}, {"exura sio Bob", "Bob"}, {`exura sio "Bob Smith"`, "Bob Smith"}, {`exura sio "Bob`, "Bob"},
		{"exura sio Bob Smith", ""}, {"exura sio  \"x\" ", "x"}, {`exura sio ""`, ""},
	} {
		if got := spellParam(c.said, spell); got != c.want {
			t.Errorf("spellParam(%q) = %q, want %q", c.said, got, c.want)
		}
	}
	spell.hasParam = false
	if got := spellParam("exura sio Bob", spell); got != "" {
		t.Errorf("without hasParam: %q", got)
	}
}

func TestSpellsOfDatapack(t *testing.T) {
	w := newTestWorld(t)
	rage := w.castCombatSpell(t, "utito tempo").combat.Params
	if len(rage.Conditions) != 1 || rage.Aggressive {
		t.Fatalf("blood rage: %+v", rage)
	}
	attr := rage.Conditions[0]
	if attr.Type != uint32(enums.ConditionAttributes) || attr.Ticks != 10000 || !attr.Buff ||
		attr.SkillsPercent != [7]int32{0, 135, 135, 135, 0, 0, 0} {
		t.Errorf("blood rage: %+v", attr)
	}
	protector := w.castCombatSpell(t, "utamo tempo").combat.Params
	if len(protector.Conditions) != 3 || protector.Conditions[0].SkillsPercent[enums.SKILL_SHIELD] != 220 ||
		protector.Conditions[1].Type != uint32(enums.ConditionPacified) || protector.Conditions[2].Type != uint32(enums.ConditionExhaust) ||
		protector.Conditions[2].SubID != 1 || protector.Conditions[2].Ticks != 10000 {
		t.Errorf("protector: %+v", protector.Conditions)
	}
	shooter := w.castCombatSpell(t, "utito tempo san").combat.Params
	if len(shooter.Conditions) != 3 || shooter.Conditions[0].SkillsPercent[enums.SKILL_DIST] != 150 ||
		shooter.Conditions[1].Type != conditionParalyze || shooter.Conditions[1].MinA != float32(-0.7) || shooter.Conditions[1].MinB != 56 ||
		shooter.Conditions[2].SubID != 2 {
		t.Errorf("sharpshooter: %+v", shooter.Conditions)
	}
	invisible := w.castCombatSpell(t, "utana vid").combat.Params
	if len(invisible.Conditions) != 1 || invisible.Conditions[0].Type != uint32(enums.ConditionInvisible) || invisible.Conditions[0].Ticks != 200000 {
		t.Errorf("invisible: %+v", invisible.Conditions)
	}
}
