// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"fmt"
	"iter"
	"maps"
	"path/filepath"
	"slices"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/tools"
)

const (
	MonsterLootMsgIgnore int32 = -1
	MonsterLootMsgNone   int32 = 0
	MonsterLootMsgPlayer int32 = 1
	MonsterLootMsgParty  int32 = 2
	MonsterLootMsgBoth   int32 = 3
)

// MonsterMaxLootChance represents certainty on the monster loot probability scale.
const MonsterMaxLootChance = 100000

const monsterMaxViewportX = 11

// MonsterSummon specifies which creature may be summoned and the limits for spawning it.
type MonsterSummon struct {
	Name                     string
	Chance, Interval, Amount uint32
}

// MonsterVoice defines a sentence a monster can speak and whether it is yelled.
type MonsterVoice struct {
	Text string
	Yell bool
}

// MonsterLoot defines an item roll, quantity, and any nested container loot.
type MonsterLoot struct {
	IDs                         []uint16
	Count                       uint16
	SubType, ActionID, UniqueID int32
	Chance                      uint32
	Text                        string
	Children                    []MonsterLoot
}

// MonsterType holds a creature definition shared by instances of the same monster.
type MonsterType struct {
	ID uint32

	RegisteredName string

	Name, NameDescription string

	IsSummonable, IsIllusionable, IsConvinceable, IsAttackable, IsHostile, IsLureable,
	IsWalkable, CanPushItems, CanPushCreatures, Pushable, HideName, HideHealth bool
	// Stock monsters cross energy, fire, and poison fields unless XML turns a flag off.
	CanWalkOnEnergy, CanWalkOnFire, CanWalkOnPoison bool

	Outfit      enums.Outfit
	Race        enums.RaceType
	Skull       enums.Skulls
	PartyShield enums.PartyShields
	GuildEmblem enums.GuildEmblems
	LootMessage int32

	Defense, Armor, Health, HealthMax, BaseSpeed, LookCorpse, CorpseUnique, CorpseAction,
	MaxSummons, TargetDistance, RunAwayHealth, ConditionImmunities, DamageImmunities,
	LightLevel, LightColor, ChangeTargetSpeed, ChangeTargetChance int32

	YellChance, YellSpeedTicks, StaticAttackChance, ManaCost uint32
	Experience                                               uint64

	Summons  []MonsterSummon
	Loot     []MonsterLoot
	Elements map[enums.CombatType]int32

	Attacks, Defenses []MonsterSpell
	Voices            []MonsterVoice

	Scripts []string
}

func newMonsterType() *MonsterType {
	return &MonsterType{
		IsAttackable: true, IsHostile: true, Pushable: true,
		CanWalkOnEnergy: true, CanWalkOnFire: true, CanWalkOnPoison: true,
		MaxSummons:         -1,
		TargetDistance:     1,
		StaticAttackChance: 95,
		Health:             100,
		HealthMax:          100,
		BaseSpeed:          200,
		Race:               enums.RACE_BLOOD,
		Skull:              enums.SKULL_NONE,
		PartyShield:        enums.SHIELD_NONE,
		GuildEmblem:        enums.EMBLEM_NONE,
		LootMessage:        MonsterLootMsgIgnore,
		Elements:           map[enums.CombatType]int32{},
	}
}

// Element retrieves the configured damage modifier and reports whether that combat type was defined.
func (t *MonsterType) Element(c enums.CombatType) (int32, bool) {
	v, ok := t.Elements[c]
	return v, ok
}

// Monsters indexes registered monster definitions by name and one-based ID.
type Monsters struct {
	types  []*MonsterType
	byName map[string]uint32
}

// Len counts the registered monster definitions.
func (m *Monsters) Len() int { return len(m.types) }

// IDByName looks up the case-insensitive name and returns zero if it is not registered.
func (m *Monsters) IDByName(name string) uint32 { return m.byName[tools.AsLowerCaseString(name)] }

// Get retrieves a monster definition by name, returning nil if it is not registered.
func (m *Monsters) Get(name string) *MonsterType { return m.ByID(m.IDByName(name)) }

// ByID retrieves a definition by its one-based ID, returning nil for an invalid ID.
func (m *Monsters) ByID(id uint32) *MonsterType {
	if id == 0 || int(id) > len(m.types) {
		return nil
	}
	return m.types[id-1]
}

// ForEach calls f for every registered definition in ID order.
func (m *Monsters) ForEach(f func(*MonsterType)) {
	for _, t := range m.types {
		f(t)
	}
}

// All iterates over registered definitions in ID order and supports early termination.
func (m *Monsters) All() iter.Seq[*MonsterType] {
	return func(yield func(*MonsterType) bool) {
		for _, t := range m.types {
			if !yield(t) {
				return
			}
		}
	}
}

func (m *Monsters) clone() *Monsters {
	if m == nil {
		return &Monsters{byName: make(map[string]uint32)}
	}
	out := &Monsters{types: slices.Clone(m.types), byName: maps.Clone(m.byName)}
	if out.byName == nil {
		out.byName = make(map[string]uint32)
	}
	return out
}

// MonsterOptions provides the XML reader and runtime lookups needed to resolve monster definitions.
type MonsterOptions struct {
	ReadXML XMLLoader
	Prior   *Monsters

	SpellExists func(name string) bool

	LoadSpellScript func(*MonsterSpell) (bool, []Warning)
}

type monsterLoader struct {
	warner
	cat       *items.Catalog
	reloading bool
	opt       MonsterOptions
	ms        *Monsters
}

// LoadMonsters loads the monster index and uses the item catalog to resolve loot.
func LoadMonsters(monstersXMLPath string, cat *items.Catalog) (*Monsters, []Warning, error) {
	return LoadMonstersWith(monstersXMLPath, cat, MonsterOptions{})
}

// LoadMonstersWith loads definitions using the supplied hooks and optional prior registry.
func LoadMonstersWith(monstersXMLPath string, cat *items.Catalog, opt MonsterOptions) (*Monsters, []Warning, error) {
	return opt.Prior.loadIndex(monstersXMLPath, cat, opt, false)
}

// Reload reads the index into a new registry based on the current definitions.
func (m *Monsters) Reload(path string, cat *items.Catalog, opt MonsterOptions) (*Monsters, []Warning, error) {
	return m.loadIndex(path, cat, opt, m != nil)
}

// LoadMonster reads one named definition into a copy of the registry and reports whether it loaded.
func (m *Monsters) LoadMonster(file, name string, cat *items.Catalog, opt MonsterOptions) (*Monsters, []Warning, bool) {
	l := &monsterLoader{warner: warner{xml: opt.ReadXML}, cat: cat, opt: opt, ms: m.clone(), reloading: true}
	ok := l.loadMonster(file, name)
	return l.ms, l.list, ok
}

func (m *Monsters) loadIndex(monstersXMLPath string, cat *items.Catalog, opt MonsterOptions, reloading bool) (*Monsters, []Warning, error) {
	l := &monsterLoader{warner: warner{xml: opt.ReadXML}, cat: cat, opt: opt, ms: m.clone(), reloading: reloading}
	err := l.walkMonsterIndex(monstersXMLPath, func(file, name string) error {
		l.loadMonster(file, name)
		return nil
	})
	if err != nil {
		return nil, l.list, err
	}
	return l.ms, l.list, nil
}

func (w *warner) walkMonsterIndex(path string, visit func(file, name string) error) error {
	root, err := w.openDoc(path,
		"[Warning - Monsters::loadFromXml] Cannot load monsters file.",
		"[Error - Monsters::loadFromXml] Malformed monsters file.", "monsters")
	if err != nil {
		return err
	}

	dir, _ := filepath.Split(path)
	for _, p := range root.Children {
		if p.Type != tools.ElementNode {
			continue
		}

		if !p.NameIs("monster") {
			w.warn("[Warning - Monsters::loadFromXml] Unknown node name (%s).", p.Name)
			continue
		}

		file, ok := p.ReadString("file")
		if !ok {
			continue
		}
		name, ok := p.ReadString("name")
		if !ok {
			continue
		}

		if err := visit(dir+file, name); err != nil {
			return err
		}
	}
	return nil
}

func (l *monsterLoader) monsterWarn(file, desc string) {
	l.warn("[Warning - Monsters::loadMonster] %s. (%s)", desc, file)
}

func (l *monsterLoader) monsterError(file, desc string) {
	l.warn("[Error - Monsters::loadMonster] %s. (%s)", desc, file)
}

func monsterDocErrors(name, file string) (cannot, malformed string) {
	return fmt.Sprintf("[Warning - Monsters::loadMonster] Cannot load monster (%s) file (%s).", name, file),
		fmt.Sprintf("[Error - Monsters::loadMonster] Malformed monster (%s) file (%s).", name, file)
}
