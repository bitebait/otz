// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"strings"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

func foldSpellByte(b byte) byte {
	if 'A' <= b && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}

// Prefer the longest instant spell prefix, folding only ASCII case.
func (s *Spells) getInstantSpell(words string) *InstantSpell {
	s.instantWords()
	if words == "" {
		return s.emptyInstant
	}
	bucket := &s.instantByFirstByte[foldSpellByte(words[0])]
	result := bucket.single
	if bucket.bySecondByte != nil && len(words) >= 2 {
		for _, is := range bucket.bySecondByte[foldSpellByte(words[1])] {
			n := len(is.words)
			if len(words) >= n && equalASCIIFold(words[2:n], is.words[2:]) {
				result = is
				break
			}
		}
	}
	if result == nil {
		result = s.emptyInstant
	}
	if result != nil && len(words) > len(result.words) {
		param := words[len(result.words):]
		if param[0] != ' ' || (len(param) > 1 && (!result.hasParam || strings.Contains(param[1:], " ")) && param[1] != '"') {
			return nil
		}
	}
	return result
}

func (s *Spells) onPlayerSay(p Player, words string) enums.ReturnValue {
	reWords := tools.TrimString(words)
	instant := s.getInstantSpell(reWords)
	if instant == nil {
		return enums.RET_NOTPOSSIBLE
	}
	pos := p.Position()
	host := s.deps.Spell
	if !instant.castInstant(host, s.deps.Monster, p, p.ID(), instant.rules(), spellParam(reWords, instant)) {
		return enums.RET_NEEDEXCHANGE
	}

	class, text := enums.SPEAK_SAY, reWords
	var speakPos *position.Position
	if cfg := s.deps.cfg(); cfg != nil {
		if cfg.Bool(config.EmoteSpells) {
			class = enums.SPEAK_MONSTER_SAY
		}
		if cfg.Bool(config.SpellNameInsteadWords) {
			text, speakPos = instant.name, &pos
			if param := reWords[len(instant.words):]; len(param) != 0 {
				text += ": " + strings.TrimPrefix(tools.TrimString(param), "\"")
			}
		}
	}
	if host.SaySpell(p.ID(), class, text, speakPos) {
		return enums.RET_NOERROR
	}
	return enums.RET_NOTPOSSIBLE
}

func spellParam(reWords string, i *InstantSpell) string {
	param := reWords[len(i.words):]
	if !i.hasParam || param == "" || param[0] != ' ' {
		return ""
	}
	var reParam string
	if quote := strings.IndexByte(param[1:], '"'); quote >= 0 {
		quote++
		end := len(param)
		if tmp := strings.IndexByte(param[quote+1:], '"'); tmp >= 0 {
			end = quote + 1 + tmp
		}
		reParam = param[quote+1 : end]
	} else if !strings.Contains(param[1:], " ") {
		reParam = param[1:]
	}
	return tools.TrimString(reParam)
}

func (i *InstantSpell) castInstant(host SpellHost, monsters MonsterHost, p Creature, id uint32, rules world.SpellRules, param string) bool {
	if c := i.conjure; c != nil {
		if !c.IsScripted() {
			return auditNative(&i.Event, AuditSelector{}, p.Position(), func() bool {
				return host.ConjureItem(id, rules, world.ConjureSpec{
					ID:        uint16(c.conjureID),
					ReagentID: c.conjureReagentID, // Keep the XML value as uint32 through the world check.
					Count:     int32(c.conjureCount),
				})
			})
		}
		return host.CheckSpell(id, rules) && c.executeCast(p, luaVariant{kind: variantString, text: param})
	}
	var v luaVariant
	switch {
	case i.selfTarget:
		if !host.CheckSelfSpell(id, rules) {
			return false
		}
		v = luaVariant{kind: variantNumber, number: id}
	case i.needTarget || i.casterTargetOrDirection:
		target, ok := host.CheckInstantTarget(id, rules, param, i.hasParam, i.casterTargetOrDirection)
		if !ok {
			return false
		}
		if target != 0 {
			v = luaVariant{kind: variantNumber, number: target}
		} else {
			directed := rules
			directed.NeedDirection = true
			pos, ok := host.CheckPositionSpell(id, directed)
			if !ok {
				return false
			}
			v = luaVariant{kind: variantPosition, pos: pos}
		}
	case i.hasParam:
		if !host.CheckSpell(id, rules) {
			return false
		}
		v = luaVariant{kind: variantString, text: param}
	default:
		pos, ok := host.CheckPositionSpell(id, rules)
		if !ok {
			return false
		}
		v = luaVariant{kind: variantPosition, pos: pos}
	}
	var result bool
	if i.function == "" {
		result = i.executeCast(p, v)
	} else {
		result = i.castNative(host, monsters, p, id, rules, v.text)
	}
	if !result {
		return false
	}
	host.PostSpell(id, rules)
	return true
}

func (i *InstantSpell) castNative(host SpellHost, monsters MonsterHost, p interface{ Position() position.Position }, id uint32, rules world.SpellRules, param string) bool {
	switch i.function {
	case "summonmonster":
		return auditNative(&i.Event, AuditSelector{}, p.Position(), func() bool { return monsters.SummonSpell(id, rules, param) })
	case "searchplayer":
		return auditNative(&i.Event, AuditSelector{}, p.Position(), func() bool { return host.SearchPlayerSpell(id, param) })
	case "levitate":
		return auditNative(&i.Event, AuditSelector{}, p.Position(), func() bool { return host.LevitateSpell(id, param) })
	case "illusion":
		return auditNative(&i.Event, AuditSelector{}, p.Position(), func() bool { return host.IllusionSpell(id, param) })
	}
	return false
}

func (i *InstantSpell) executeCast(p Creature, v luaVariant) bool {
	return i.execVariant("InstantSpell::executeCastSpell", p, v)
}
