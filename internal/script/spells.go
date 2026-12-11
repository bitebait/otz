// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"slices"

	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/tools"
)

// Spells registers rune, instant, and monster spells and owns their Lua interface.
type Spells struct {
	baseEvents
	iface *luavm.Interface

	runes    map[uint32]*RuneSpell
	instants map[string]*InstantSpell

	instantOrder       []string
	instantByFirstByte [256]instantSpellBucket
	emptyInstant       *InstantSpell

	monsterScripts    map[uint64]monsterScript
	lastMonsterScript uint64
}

type instantSpellBucket struct {
	single       *InstantSpell
	bySecondByte map[byte][]*InstantSpell
}

// NewSpells initializes the spell registry and its Lua interface.
func NewSpells(d *Deps) *Spells {
	s := &Spells{baseEvents: baseEvents{deps: d}}
	s.iface = d.newInterface("Spell Interface")
	s.iface.InitState()
	s.runes, s.instants = map[uint32]*RuneSpell{}, map[string]*InstantSpell{}
	return s
}

// LoadFromXml loads the spell registrations from their XML definitions.
func (s *Spells) LoadFromXml() bool { return s.loadFromXml(s) }

// Reload reloads the spell definitions and scripts.
func (s *Spells) Reload() bool { return s.reload(s) }

// ParseEventNode parses and registers a spell from an XML node.
func (s *Spells) ParseEventNode(p *tools.XMLNode, scriptsPath string, override bool) bool {
	return parseEventNode(s, p, scriptsPath, override)
}

// Interface returns the Lua interface used to run spell scripts.
func (s *Spells) Interface() *luavm.Interface { return s.iface }

// Close clears the spell registrations and closes the Lua interface.
func (s *Spells) Close() {
	s.runes, s.instants, s.instantOrder, s.monsterScripts = nil, nil, nil, nil
	clear(s.instantByFirstByte[:])
	s.emptyInstant = nil
	s.iface.Close()
}

// Counts returns the numbers of rune, instant, and conjuration spell registrations.
func (s *Spells) Counts() (runes, instants, conjures int) {
	for _, i := range s.instants {
		if i.conjure != nil {
			conjures++
		}
	}
	return len(s.runes), len(s.instants), conjures
}

// GetRuneSpell looks up a rune spell by item ID.
func (s *Spells) GetRuneSpell(id uint32) *RuneSpell { return s.runes[id] }

// GetInstantSpellByWords looks up an instant spell by its incantation.
func (s *Spells) GetInstantSpellByWords(words string) *InstantSpell { return s.instants[words] }

// GetInstantSpellByName finds an instant spell by its display name regardless of case.
func (s *Spells) GetInstantSpellByName(name string) *InstantSpell {
	lower := tools.AsLowerCaseString(name)
	for _, words := range s.instantWords() {
		if spell := s.instants[words]; tools.AsLowerCaseString(spell.name) == lower {
			return spell
		}
	}
	return nil
}

// SpellExists reports whether a rune or instant spell has the given name.
func (s *Spells) SpellExists(name string) bool {
	return s.getRuneSpellByName(name) != nil || s.GetInstantSpellByName(name) != nil
}

func (s *Spells) getRuneSpellByName(name string) *RuneSpell {
	lower := tools.AsLowerCaseString(name)
	var first *RuneSpell
	for _, rune := range s.runes {
		if (first == nil || rune.runeID < first.runeID) && tools.AsLowerCaseString(rune.name) == lower {
			first = rune
		}
	}
	return first
}

// Match the byte order of the original std::map.
func (s *Spells) instantWords() []string {
	if s.instantOrder == nil {
		s.indexInstantSpells()
	}
	return s.instantOrder
}

func (s *Spells) indexInstantSpells() {
	words := make([]string, 0, len(s.instants))
	for w := range s.instants {
		words = append(words, w)
	}
	slices.Sort(words)

	clear(s.instantByFirstByte[:])
	s.emptyInstant = s.instants[""]
	for _, w := range words {
		if w == "" {
			continue
		}
		bucket := &s.instantByFirstByte[foldSpellByte(w[0])]
		if len(w) == 1 {
			if bucket.single == nil {
				bucket.single = s.instants[w]
			}
			continue
		}
		if bucket.bySecondByte == nil {
			bucket.bySecondByte = make(map[byte][]*InstantSpell)
		}
		second := foldSpellByte(w[1])
		bucket.bySecondByte[second] = append(bucket.bySecondByte[second], s.instants[w])
	}
	// Keep the registry's byte order when equally long incantations fold to the same prefix.
	for _, bucket := range s.instantByFirstByte[:] {
		for _, spells := range bucket.bySecondByte {
			slices.SortStableFunc(spells, func(a, b *InstantSpell) int { return len(b.words) - len(a.words) })
		}
	}
	s.instantOrder = words
}
