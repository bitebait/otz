// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"strconv"
	"strings"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

type thing struct {
	c  *Creature
	it *Item
}

func (t thing) ok() bool { return t.c != nil || t.it != nil }

func (t *Tile) topVisibleThing(p *Player) thing {
	for _, c := range t.Creatures() {
		if p.CanSeeCreature(c) {
			return thing{c: c}
		}
	}
	for _, it := range t.DownItems() {
		if !it.Type().LookThrough {
			return thing{it: it}
		}
	}
	top := t.TopItems()
	for i := len(top) - 1; i >= 0; i-- {
		if !top[i].Type().LookThrough {
			return thing{it: top[i]}
		}
	}
	return thing{it: t.ground}
}

// PlayerLookAt sends the description of the item or creature selected by the client.
func (g *Game) PlayerLookAt(playerID uint32, pos position.Position, spriteID uint16, stackpos int16) {
	p := g.livePlayer(playerID)
	if p == nil {
		return
	}
	item, creature := g.internalGetThing(p, pos, int32(stackpos), uint32(spriteID), stackposLook)
	th := thing{it: item, c: creature}
	if !th.ok() {
		p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
		return
	}
	thingPos := pos
	if pos.X == 0xFFFF {
		if th.c != nil {
			thingPos = th.c.Position()
		} else {
			thingPos = th.it.Position()
		}
	}
	if !p.CanSee(thingPos) {
		p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
		return
	}
	my := p.Position()
	lookDistance := int32(-1)
	if th.c != &p.Creature {
		lookDistance = max(abs32(int32(my.X)-int32(thingPos.X)), abs32(int32(my.Y)-int32(thingPos.Y)))
		if my.Z != thingPos.Z {
			lookDistance += 9 + 6
		}
	}
	if g.Scripts != nil && !g.Scripts.OnLook(p, Thing{Creature: th.c, Item: th.it}, thingPos, stackpos, lookDistance) {
		return
	}

	var s strings.Builder
	s.WriteString("You see ")
	if th.c != nil {
		s.WriteString(g.creatureDescription(th.c, lookDistance))
	} else {
		s.WriteString(g.itemDescription(th.it.Type(), lookDistance, th.it, -1, true))
	}
	if p.HasCustomFlag(enums.PlayerCustomFlag_CanSeeItemDetails) && th.it != nil {
		it, t := th.it, th.it.Type()
		s.WriteString("\nItemID: [" + strconv.Itoa(int(it.ID)) + "]")
		if a := it.ActionID(); a > 0 {
			s.WriteString(", ActionID: [" + strconv.Itoa(int(a)) + "]")
		}
		if u := it.UniqueID(); u > 0 {
			s.WriteString(", UniqueID: [" + strconv.Itoa(int(u)) + "]")
		}
		s.WriteString(".")
		switch {
		case t.TransformEquipTo != 0:
			s.WriteString("\nTransformTo: [" + strconv.Itoa(int(t.TransformEquipTo)) + "] (onEquip).")
		case t.TransformDeEquipTo != 0:
			s.WriteString("\nTransformTo: [" + strconv.Itoa(int(t.TransformDeEquipTo)) + "] (onDeEquip).")
		case t.DecayTo != -1:
			s.WriteString("\nDecayTo: [" + strconv.Itoa(int(t.DecayTo)) + "].")
		}
	}
	if p.HasCustomFlag(enums.PlayerCustomFlag_CanSeeCreatureDetails) && th.c != nil {
		c := th.c
		s.WriteString("\nHealth: [" + strconv.Itoa(int(c.Health())) + " / " + strconv.Itoa(int(c.MaxHealth())) + "]")
		if c.MaxMana() > 0 {
			s.WriteString(", Mana: [" + strconv.Itoa(int(c.Mana())) + " / " + strconv.Itoa(int(c.MaxMana())) + "]")
		}
		s.WriteString(".")
		if dp := c.player; dp != nil {
			s.WriteString("\nIP: " + ipString(dp.IP()) + ", Client: " + strconv.Itoa(int(dp.ClientVersion())) + ".")
			if dp.IsGhost() {
				s.WriteString("\n* Ghost mode *")
			}
		}
	}
	if p.HasCustomFlag(enums.PlayerCustomFlag_CanSeePosition) {
		s.WriteString("\nPosition: [X: " + strconv.Itoa(int(thingPos.X)) + "] [Y: " + strconv.Itoa(int(thingPos.Y)) +
			"] [Z: " + strconv.Itoa(int(thingPos.Z)) + "].")
	}
	p.SendTextMessage(enums.MSG_INFO_DESCR, s.String())
}

func ipString(ip uint32) string {
	return strconv.Itoa(int(ip&0xFF)) + "." + strconv.Itoa(int(ip>>8&0xFF)) + "." +
		strconv.Itoa(int(ip>>16&0xFF)) + "." + strconv.Itoa(int(ip>>24))
}

func (g *Game) creatureDescription(c *Creature, lookDistance int32) string {
	p := c.player
	if p == nil {
		return c.NameDescription() + "."
	}
	var s strings.Builder
	pronoun := "She"
	if p.sex%2 != 0 {
		pronoun = "He"
	}
	groupName := ""
	if p.group != nil {
		groupName = p.group.Name
	}
	voc := ""
	if p.vocation != nil {
		voc = p.vocation.Description
	}
	if lookDistance == -1 {
		s.WriteString("yourself.")
		switch {
		case p.HasFlag(enums.PlayerFlag_ShowGroupNameInsteadOfVocation):
			s.WriteString(" You are " + groupName)
		case p.vocationID != 0:
			s.WriteString(" You are " + voc)
		default:
			s.WriteString(" You have no vocation")
		}
	} else {
		s.WriteString(p.nameDesc)
		if !p.HasCustomFlag(enums.PlayerCustomFlag_HideLevel) {
			s.WriteString(" (Level " + strconv.Itoa(int(p.level)) + ")")
		}
		s.WriteString(". " + pronoun)
		switch {
		case p.HasFlag(enums.PlayerFlag_ShowGroupNameInsteadOfVocation):
			s.WriteString(" is " + groupName)
		case p.vocationID != 0:
			s.WriteString(" is " + voc)
		default:
			s.WriteString(" has no vocation")
		}
		s.WriteString(p.SpecialDescription())
	}
	if p.rec != nil && p.rec.Marriage != 0 && g.Directory != nil {
		if name, ok := g.Directory.GetNameByGUID(p.rec.Marriage, false); ok {
			s.WriteString(", ")
			if p.vocationID == 0 {
				if lookDistance == -1 {
					s.WriteString("and you are")
				} else {
					s.WriteString("and is")
				}
				s.WriteString(" ")
			}
			role := "wife"
			if p.sex%2 != 0 {
				role = "husband"
			}
			s.WriteString(role + " of " + name)
		}
	}
	s.WriteString(".")
	if p.guildID != 0 {
		if lookDistance == -1 {
			s.WriteString(" You are ")
		} else {
			s.WriteString(" " + pronoun + " is ")
		}
		rank := p.guild.rankName
		if rank == "" {
			rank = "a member"
		}
		s.WriteString(rank + " of the " + p.guild.name)
		if p.guild.nick != "" {
			s.WriteString(" (" + p.guild.nick + ")")
		}
		s.WriteString(".")
	}
	return s.String()
}
