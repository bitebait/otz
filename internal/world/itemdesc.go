// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/textlog"
	"github.com/bitebait/otz/internal/tools"
)

// Name returns the item's display name.
func (it *Item) Name() string {
	if v, ok := it.attrs.String("name"); ok {
		return v
	}
	return it.Type().Name
}

func (it *Item) pluralName() string {
	if v, ok := it.attrs.String("pluralname"); ok {
		return v
	}
	return it.Type().PluralName
}

func (it *Item) article() string {
	if v, ok := it.attrs.String("article"); ok {
		return v
	}
	return it.Type().Article
}

func (it *Item) intAttr(key string, def int32) int32 {
	if v, ok := it.attrs.Int(key); ok {
		return v
	}
	return def
}

func (it *Item) attackValue() int32       { return it.intAttr("attack", it.Type().Attack) }
func (it *Item) extraAttackValue() int32  { return it.intAttr("extraattack", it.Type().ExtraAttack) }
func (it *Item) defenseValue() int32      { return it.intAttr("defense", it.Type().Defense) }
func (it *Item) extraDefenseValue() int32 { return it.intAttr("extradefense", it.Type().ExtraDefense) }
func (it *Item) armorValue() int32        { return it.intAttr("armor", it.Type().Armor) }
func (it *Item) hitChanceValue() int32    { return it.intAttr("hitchance", it.Type().HitChance) }
func (it *Item) shootRangeValue() int32   { return it.intAttr("shootrange", int32(it.Type().ShootRange)) }

func (it *Item) isDualWield() bool {
	if v, ok := it.attrs.Bool("dualwield"); ok {
		return v
	}
	return it.Type().DualWield
}

func (it *Item) text() string {
	if v, ok := it.attrs.String("text"); ok {
		return v
	}
	return it.Type().Text
}

func (it *Item) writer() string { v, _ := it.attrs.String("writer"); return v }

func (it *Item) date() int64 {
	if v, ok := it.attrs.Int("date"); ok {
		return int64(v)
	}
	return int64(it.Type().Date)
}

// Text returns the item's written text or the type's default text.
func (it *Item) Text() string { return it.text() }

// Writer returns the author of the text written on the item.
func (it *Item) Writer() string { return it.writer() }

// Date returns the timestamp of the item's written text.
func (it *Item) Date() int64 { return it.date() }

func (it *Item) specialDescription() string { v, _ := it.attrs.String("description"); return v }

func showpos(n int32) string { return fmt.Sprintf("%+d", n) }

func skillName(i int) string {
	switch enums.Skills(i) {
	case enums.SKILL_FIST:
		return "fist fighting"
	case enums.SKILL_CLUB:
		return "club fighting"
	case enums.SKILL_SWORD:
		return "sword fighting"
	case enums.SKILL_AXE:
		return "axe fighting"
	case enums.SKILL_DIST:
		return "distance fighting"
	case enums.SKILL_SHIELD:
		return "shielding"
	case enums.SKILL_FISH:
		return "fishing"
	}
	return "unknown"
}

var combatTypes = [...]enums.CombatType{
	enums.COMBAT_PHYSICALDAMAGE, enums.COMBAT_ENERGYDAMAGE, enums.COMBAT_EARTHDAMAGE, enums.COMBAT_FIREDAMAGE,
	enums.COMBAT_UNDEFINEDDAMAGE, enums.COMBAT_LIFEDRAIN, enums.COMBAT_MANADRAIN, enums.COMBAT_HEALING,
	enums.COMBAT_DROWNDAMAGE, enums.COMBAT_ICEDAMAGE, enums.COMBAT_HOLYDAMAGE, enums.COMBAT_DEATHDAMAGE,
}

func reflectWord(percent int16) string {
	switch {
	case percent > 99:
		return "whole"
	case percent >= 75:
		return "huge"
	case percent >= 50:
		return "medium"
	case percent >= 25:
		return "small"
	}
	return "tiny"
}

func itemNameDescription(it *items.ItemType, item *Item, subType int32, addArticle bool) string {
	if item != nil {
		subType = int32(item.SubType())
	}
	name := it.Name
	if item != nil {
		name = item.Name()
	}
	if it.Name == "" && name == "" {
		return "an item of type " + strconv.Itoa(int(it.ID)) + ", please report it to gamemaster"
	}
	if subType > 1 && it.Stackable && it.ShowCount {
		plural := it.PluralName
		if item != nil {
			plural = item.pluralName()
		}
		return strconv.Itoa(int(subType)) + " " + plural
	}
	var s string
	if addArticle {
		art := it.Article
		if item != nil && item.article() != "" {
			art = item.article()
		}
		if art != "" {
			s = art + " "
		}
	}
	return s + name
}

func weightDescription(weight float64, stackable bool, count uint32) string {
	if weight <= 0 {
		return ""
	}
	if stackable && count > 1 {
		return fmt.Sprintf("They weigh %.2f oz.", weight)
	}
	return fmt.Sprintf("It weighs %.2f oz.", weight)
}

type itemDescriptionText struct {
	strings.Builder
	showSign bool
}

func (s *itemDescriptionText) number(n int32) string {
	if s.showSign {
		return showpos(n)
	}
	return strconv.Itoa(int(n))
}

func abilitiesText(s *itemDescriptionText, it *items.ItemType, begin bool) bool {
	open := func() {
		if begin {
			begin = false
			s.WriteString(" (")
		} else {
			s.WriteString(", ")
		}
	}
	ab := &it.Abilities
	for i := int(enums.SKILL_FIRST); i <= int(enums.SKILL_LAST); i++ {
		if ab.Skills[i] == 0 {
			continue
		}
		open()
		s.WriteString(skillName(i) + " " + showpos(ab.Skills[i]))
		s.showSign = false
	}
	if ab.Stats[enums.STAT_MAGICLEVEL] != 0 {
		open()
		s.WriteString("magic level " + showpos(ab.Stats[enums.STAT_MAGICLEVEL]))
		s.showSign = false
	}
	protectionText(&s.Builder, ab, func() {
		open()
		s.showSign = false
	})
	reflectionText(s, ab, open)
	if ab.Speed != 0 {
		open()
		s.WriteString("speed " + showpos(ab.Speed/2))
		s.showSign = false
	}
	if ab.Invisible {
		open()
		s.WriteString("invisibility")
	}
	if ab.Regeneration {
		open()
		s.WriteString("faster regeneration")
	}
	if ab.ManaShield {
		open()
		s.WriteString("mana shield")
	}
	if ab.ConditionSuppressions&enums.ConditionDrunk != 0 {
		open()
		s.WriteString("hard drinking")
	}
	return begin
}

func protectionText(s *strings.Builder, ab *items.Abilities, open func()) {
	base := ab.Absorb(enums.COMBAT_NONE)
	uniform := base != 0
	for _, c := range combatTypes {
		if ab.Absorb(c) != base {
			uniform = false
			break
		}
	}
	if uniform {
		open()
		s.WriteString("protection all " + showpos(int32(base)) + "%")
		return
	}
	first := true
	for _, c := range combatTypes {
		value := ab.Absorb(c)
		if value == 0 {
			continue
		}
		if first {
			first = false
			open()
			s.WriteString("protection ")
		} else {
			s.WriteString(", ")
		}
		s.WriteString(tools.GetCombatName(c) + " " + showpos(int32(value)) + "%")
	}
}

func reflectionText(s *itemDescriptionText, ab *items.Abilities, open func()) {
	baseChance := ab.Reflect(enums.REFLECT_CHANCE, enums.COMBAT_NONE)
	basePercent := ab.Reflect(enums.REFLECT_PERCENT, enums.COMBAT_NONE)
	uniformChance, uniformPercent := baseChance != 0, basePercent != 0
	for _, c := range combatTypes {
		uniformChance = uniformChance && ab.Reflect(enums.REFLECT_CHANCE, c) == baseChance
		uniformPercent = uniformPercent && ab.Reflect(enums.REFLECT_PERCENT, c) == basePercent
	}
	if uniformChance {
		open()
		word := "mixed"
		if uniformPercent {
			word = reflectWord(basePercent)
		}
		fmt.Fprintf(s, "reflect: %s%% for %s damage", s.number(int32(baseChance)), word)
		return
	}

	first := true
	for _, c := range combatTypes {
		chance, percent := ab.Reflect(enums.REFLECT_CHANCE, c), ab.Reflect(enums.REFLECT_PERCENT, c)
		if chance == 0 || percent == 0 {
			continue
		}
		if first {
			first = false
			open()
			s.WriteString("reflect: ")
		} else {
			s.WriteString(", ")
		}
		fmt.Fprintf(s, "%s%% for %s%s", s.number(int32(chance)), reflectWord(percent), tools.GetCombatName(c))
	}
	if !first {
		s.WriteString(" damage")
	}
}

func (g *Game) itemDescription(it *items.ItemType, lookDistance int32, item *Item, subType int32, addArticle bool) string {
	var s itemDescriptionText
	s.WriteString(itemNameDescription(it, item, subType, addArticle))
	if item != nil {
		subType = int32(item.SubType())
	}
	dot := g.itemAttributeText(&s, it, item, subType, lookDistance)
	chargeAndDurationText(&s, it, item, subType)
	if dot {
		s.WriteString(".")
	}
	wieldText(&s, it)
	weightAndEnchantmentText(&s, it, item, subType, lookDistance)
	s.WriteString(g.specialItemText(it, item, lookDistance))
	return s.String()
}

func (g *Game) itemAttributeText(s *itemDescriptionText, it *items.ItemType, item *Item, subType, lookDistance int32) bool {
	switch {
	case it.IsRune():
		runeText(s, it)
	case it.WeaponType != enums.WEAPON_NONE:
		g.weaponText(s, it, item)
	case it.Armor != 0 || (item != nil && item.armorValue() != 0) || it.ShowAttributes:
		armorText(s, it, item)
	case it.IsContainer():
		s.WriteString(" (Vol:" + strconv.Itoa(int(it.MaxItems)) + ")")
	case it.IsKey():
		aid := int32(0)
		if item != nil {
			aid = item.ActionID()
		}
		s.WriteString(" (Key:" + strconv.Itoa(int(aid)) + ")")
	case it.IsFluidContainer():
		if subType > 0 {
			name := g.Items.Get(subType).Name
			if name == "" {
				name = "unknown"
			}
			s.WriteString(" of " + name)
		} else {
			s.WriteString(". It is empty")
		}
	case it.IsSplash():
		s.WriteString(" of ")
		if name := g.Items.Get(subType).Name; subType > 0 && name != "" {
			s.WriteString(name)
		} else {
			s.WriteString("unknown")
		}
	case it.AllowDistRead:
		return readableText(s, item, lookDistance)
	case it.LevelDoor != 0 && item != nil && item.ActionID() >= int32(it.LevelDoor) &&
		item.ActionID() <= int32(it.LevelDoor)+g.cfgNum(config.MaximumDoorLevel):
		s.WriteString(" for level " + strconv.Itoa(int(item.ActionID()-int32(it.LevelDoor))))
	}
	return true
}

func runeText(s *itemDescriptionText, it *items.ItemType) {
	if it.RuneSpellName != "" {
		s.WriteString("(\"" + it.RuneSpellName + "\")")
	}
	if it.RuneLevel > 0 || it.RuneMagLevel > 0 || (it.VocationString != "" && it.WieldInfo == 0) {
		s.WriteString(".\nIt can only be used")
		if it.VocationString != "" && it.WieldInfo == 0 {
			s.WriteString(" by " + it.VocationString)
		}
		begin := true
		if it.RuneLevel > 0 {
			begin = false
			s.WriteString(" with level " + strconv.Itoa(int(it.RuneLevel)))
		}
		if it.RuneMagLevel > 0 {
			w := "and"
			if begin {
				w = "with"
			}
			begin = false
			s.WriteString(" " + w + " magic level " + strconv.Itoa(int(it.RuneMagLevel)))
		}
		if !begin {
			s.WriteString(" or higher")
		}
	}
}

func armorText(s *itemDescriptionText, it *items.ItemType, item *Item) {
	begin := true
	arm := it.Armor
	if item != nil {
		arm = item.armorValue()
	}
	if arm != 0 {
		s.WriteString(" (Arm:" + strconv.Itoa(int(arm)))
		begin = false
	}
	if !abilitiesText(s, it, begin) {
		s.WriteString(")")
	}
}

func readableText(s *itemDescriptionText, item *Item, lookDistance int32) bool {
	s.WriteString(".\n")
	if item != nil && item.text() != "" {
		if lookDistance <= 4 {
			if w := item.writer(); w != "" {
				s.WriteString(w + " wrote")
				if d := item.date(); d > 0 {
					s.WriteString(" on " + textlog.FormatDate(time.Unix(d, 0)))
				}
				s.WriteString(": ")
			} else {
				s.WriteString("You read: ")
			}
			text := item.text()
			s.WriteString(text)
			if e := text[len(text)-1]; e == '?' || e == '!' || e == '.' {
				return false
			}
		} else {
			s.WriteString("You are too far away to read it")
		}
	} else {
		s.WriteString("Nothing is written on it")
	}
	return true
}

func chargeAndDurationText(s *itemDescriptionText, it *items.ItemType, item *Item, subType int32) {
	if it.ShowCharges {
		plural := "s"
		if subType == 1 {
			plural = ""
		}
		s.WriteString(" that has " + s.number(subType) + " charge" + plural + " left")
	}
	if it.ShowDuration {
		if item != nil && item.attrs.HasInt("duration") {
			d := item.Duration() / 1000
			s.WriteString(" that has energy for ")
			switch {
			case d >= 120:
				s.WriteString(s.number(d/60) + " minutes left")
			case d > 60:
				s.WriteString("1 minute left")
			default:
				s.WriteString(" less than a minute left")
			}
		} else {
			s.WriteString(" that is brand-new")
		}
	}
}

func wieldText(s *itemDescriptionText, it *items.ItemType) {
	if it.WieldInfo != 0 {
		s.WriteString("\nIt can only be wielded properly by ")
		if it.WieldInfo&8 != 0 {
			s.WriteString("premium ")
		}
		if it.WieldInfo&4 != 0 {
			s.WriteString(it.VocationString)
		} else {
			s.WriteString("players")
		}
		if it.WieldInfo&1 != 0 {
			s.WriteString(" of level " + s.number(int32(it.MinReqLevel)) + " or higher")
		}
		if it.WieldInfo&2 != 0 {
			if it.WieldInfo&1 != 0 {
				s.WriteString(" and")
			} else {
				s.WriteString(" of")
			}
			s.WriteString(" magic level " + s.number(int32(it.MinReqMagicLevel)) + " or higher")
		}
		s.WriteString(".")
	}
}

func weightAndEnchantmentText(s *itemDescriptionText, it *items.ItemType, item *Item, subType, lookDistance int32) {
	if lookDistance <= 1 && it.Pickupable {
		var tmp string
		if item == nil {
			tmp = weightDescription(float64(it.Weight), it.Stackable && it.ShowCount, uint32(subType))
		} else {
			tmp = weightDescription(item.Weight(), it.Stackable && it.ShowCount, uint32(item.ItemCount()))
		}
		if tmp != "" {
			s.WriteString("\n" + tmp)
		}
	}

	if it.Abilities.ElementType != enums.COMBAT_NONE && it.DecayTo > 0 {
		atk := it.Attack
		if item != nil {
			atk = item.attackValue()
		}
		s.WriteString("\nIt is temporarily enchanted with " + tools.GetCombatName(it.Abilities.ElementType) + " (")
		s.WriteString(s.number(max(0, atk-int32(it.Abilities.ElementDamage))))
		if ex := it.ExtraAttack; ex != 0 || (item != nil && item.extraAttackValue() != 0) {
			if item != nil {
				ex = item.extraAttackValue()
			}
			s.WriteString(" " + showpos(ex))
			s.showSign = false
		}
		s.WriteString(" physical + " + s.number(int32(it.Abilities.ElementDamage)) + " " + tools.GetCombatName(it.Abilities.ElementType) + " damage).")
	}
}

func (g *Game) specialItemText(it *items.ItemType, item *Item, lookDistance int32) string {
	str := ""
	if item != nil && item.specialDescription() != "" {
		str = item.specialDescription()
	} else if it.Description != "" && lookDistance <= 1 {
		str = it.Description
	}
	if str == "" {
		return ""
	}
	if strings.Contains(str, "|PLAYERNAME|") {
		who := "You"
		if item != nil {
			if p := g.holdingPlayer(item); p != nil {
				who = p.name
			}
		}
		str = strings.ReplaceAll(str, "|PLAYERNAME|", who)
	}
	return "\n" + replaceTimeTokens(str)
}

func (g *Game) weaponText(s *itemDescriptionText, it *items.ItemType, item *Item) {
	begin := true
	attack, extraAtk, defense, extraDef := it.Attack, it.ExtraAttack, it.Defense, it.ExtraDefense
	shootRange, hit := int32(it.ShootRange), it.HitChance
	if item != nil {
		attack, extraAtk = item.attackValue(), item.extraAttackValue()
		defense, extraDef = item.defenseValue(), item.extraDefenseValue()
		shootRange, hit = item.shootRangeValue(), item.hitChanceValue()
	}
	itemHasAtk := item != nil && (item.attackValue() != 0 || item.extraAttackValue() != 0)
	switch {
	case it.WeaponType == enums.WEAPON_DIST && it.AmmoType != enums.AMMO_NONE:
		begin = false
		s.WriteString(" (Range:" + strconv.Itoa(int(shootRange)))
		if it.Attack != 0 || it.ExtraAttack != 0 || itemHasAtk {
			s.WriteString(", Atk " + showpos(attack))
			s.showSign = true
			if it.ExtraAttack != 0 || (item != nil && item.extraAttackValue() != 0) {
				s.WriteString(" " + showpos(extraAtk))
				s.showSign = false
			}
		}
		if it.HitChance != -1 || (item != nil && item.hitChanceValue() != -1) {
			s.WriteString(", Hit% " + showpos(hit))
			s.showSign = false
		}
	case it.WeaponType != enums.WEAPON_AMMO && it.WeaponType != enums.WEAPON_WAND:
		if it.Attack != 0 || it.ExtraAttack != 0 || itemHasAtk {
			begin = false
			s.WriteString(" (Atk:")
			if it.Abilities.ElementType != enums.COMBAT_NONE && it.DecayTo < 1 {
				s.WriteString(strconv.Itoa(int(max(0, attack-int32(it.Abilities.ElementDamage)))))
				if it.ExtraAttack != 0 || (item != nil && item.extraAttackValue() != 0) {
					s.WriteString(" " + showpos(extraAtk))
				}
				s.WriteString(" physical + " + strconv.Itoa(int(it.Abilities.ElementDamage)) + " " + tools.GetCombatName(it.Abilities.ElementType))
			} else {
				s.WriteString(strconv.Itoa(int(attack)))
				if it.ExtraAttack != 0 || (item != nil && item.extraAttackValue() != 0) {
					s.WriteString(" " + showpos(extraAtk))
				}
			}
		}
		if it.Defense != 0 || it.ExtraDefense != 0 || (item != nil && (item.defenseValue() != 0 || item.extraDefenseValue() != 0)) {
			if begin {
				begin = false
				s.WriteString(" (")
			} else {
				s.WriteString(", ")
			}
			s.WriteString("Def:" + strconv.Itoa(int(defense)))
			if it.ExtraDefense != 0 || (item != nil && item.extraDefenseValue() != 0) {
				s.WriteString(" " + showpos(extraDef))
			}
		}
	}
	begin = abilitiesText(s, it, begin)
	if it.DualWield || (item != nil && item.isDualWield()) {
		if begin {
			begin = false
			s.WriteString(" (")
		} else {
			s.WriteString(", ")
		}
		s.WriteString("dual wielding")
	}
	if !begin {
		s.WriteString(")")
	}
}

func replaceTimeTokens(str string) string {
	tokens := []string{"|TIME|", "|DATE|", "|DAY|", "|MONTH|", "|YEAR|", "|HOUR|", "|MINUTES|", "|SECONDS|", "|WEEKDAY|", "|YEARDAY|"}
	found := false
	for _, t := range tokens {
		if strings.Contains(str, t) {
			found = true
			break
		}
	}
	if !found {
		return str
	}
	now := time.Now()
	r := strings.NewReplacer(
		"|SECONDS|", strconv.Itoa(now.Second()),
		"|MINUTES|", strconv.Itoa(now.Minute()),
		"|HOUR|", strconv.Itoa(now.Hour()),
		"|DAY|", strconv.Itoa(now.Day()),
		"|MONTH|", strconv.Itoa(int(now.Month())),
		"|YEAR|", strconv.Itoa(now.Year()),
		"|WEEKDAY|", strconv.Itoa(int(now.Weekday())),
		"|YEARDAY|", strconv.Itoa(now.YearDay()-1),
	)
	str = r.Replace(str)
	str = strings.ReplaceAll(str, "|TIME|", strconv.Itoa(now.Hour())+":"+strconv.Itoa(now.Minute())+":"+strconv.Itoa(now.Second()))
	return strings.ReplaceAll(str, "|DATE|", formatDateEx(now.Unix()))
}

func (g *Game) holdingPlayer(it *Item) *Player {
	return rootItem(it).parentPlayer()
}

func rootItem(it *Item) *Item {
	for it.parentContainer() != nil {
		it = it.parentContainer()
	}
	return it
}
