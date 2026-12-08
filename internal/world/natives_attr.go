// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"math"
	"strconv"
	"strings"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

func init() { registerTalkNative("thingProporties", nativeThingProporties) }

type attrTokens struct {
	list []string
	i    int
}

func newAttrTokens(param string) *attrTokens {
	t := &attrTokens{}
	for _, f := range strings.Split(param, " ") {
		if f != "" {
			t.list = append(t.list, f)
		}
	}
	return t
}

func (t *attrTokens) done() bool { return t.i >= len(t.list) }

// Tokens may span spaces when quoted.
func (t *attrTokens) next() string {
	if t.done() {
		return ""
	}
	tmp := t.list[t.i]
	t.i++
	if tmp[0] == '"' {
		tmp = tmp[1:]
		for !t.done() && (len(tmp) == 0 || tmp[len(tmp)-1] != '"') {
			tmp += " " + t.list[t.i]
			t.i++
		}
		if len(tmp) > 0 && tmp[len(tmp)-1] == '"' {
			tmp = tmp[:len(tmp)-1]
		}
	}
	return tmp
}

func (t *attrTokens) destination() (position.Position, bool) {
	args := *t
	first := args.next()
	parts := strings.Split(first, ",")
	if len(parts) != 3 {
		parts = []string{strings.TrimSuffix(first, ","), strings.TrimSuffix(args.next(), ","), args.next()}
	}
	var coords [3]uint16
	for i, part := range parts {
		value, err := strconv.ParseUint(part, 10, 16)
		if err != nil {
			return position.Position{}, false
		}
		coords[i] = uint16(value)
	}
	if coords[2] >= MapMaxLayers {
		return position.Position{}, false
	}
	*t = args
	return position.New(coords[0], coords[1], coords[2]), true
}

func cppLootDrop(v int32) lootDropKind {
	switch v {
	case 0:
		return lootDropFull
	case 1:
		return lootDropPrevent
	case 2:
		return lootDropNone
	}
	return lootDropKind(0xFF)
}

func nativeThingProporties(g *Game, c *Creature, words, param string) bool {
	player := c.player
	if player == nil {
		return false
	}
	pos := nextPosition(player.direction, player.Position())
	tile := g.Map.TileAt(pos)
	if tile == nil {
		player.SendTextMessage(enums.MSG_STATUS_SMALL, "No tile found.")
		g.addMagicEffect(player.Position(), uint8(enums.MAGIC_EFFECT_POFF))
		return true
	}
	th := tile.topVisibleThing(player)
	if !th.ok() {
		player.SendTextMessage(enums.MSG_STATUS_SMALL, "No object found.")
		g.addMagicEffect(player.Position(), uint8(enums.MAGIC_EFFECT_POFF))
		return true
	}

	tok := newAttrTokens(param)
	var invalid string
	for !tok.done() {
		action := tools.ToLower(tok.next())
		if it := th.it; it != nil {
			if !it.PrepareMutation() || !g.attrItemAction(it, action, tok) {
				invalid += action + " (" + tok.next() + ")"
				break
			}
		} else if cr := th.c; cr != nil {
			if !g.attrCreatureAction(player, cr, action, tok) {
				invalid += action + " (" + tok.next() + ")"
				break
			}
		}
	}

	for _, s := range g.spectators(pos) {
		if sp := s.player; sp != nil {
			sp.sendMapToCast(func(c MapCreatureClient) { c.SendUpdateTile(tile, pos) })
		}
	}
	g.addMagicEffect(pos, uint8(enums.MAGIC_EFFECT_WRAPS_GREEN))
	if invalid == "" {
		return true
	}
	player.SendTextMessage(enums.MSG_STATUS_CONSOLE_BLUE, "Following action was invalid: "+invalid)
	return true
}

func (g *Game) attrItemAction(it *Item, action string, tok *attrTokens) bool {
	switch action {
	case "set":
		key, value := tok.next(), tok.next()
		n := tools.Atoi(value)
		uidChanged := key == "uid" && n != it.UniqueID()
		if uidChanged {
			g.removeCurrentAttrUID(it)
		}
		// Preserve text when atoi returns zero unless the token is exactly "0".
		if n != 0 || value == "0" {
			it.attrs.SetInt(key, n)
		} else {
			it.attrs.SetString(key, value)
		}
		if uidChanged && n != 0 {
			it.addUniqueThing()
		}
	case "erase", "remove":
		key := tok.next()
		if key == "uid" {
			g.removeCurrentAttrUID(it)
		}
		it.attrs.Erase(key)
	case "action", "actionid", "aid":
		if tmp := tools.Atoi(tok.next()); tmp > 0 {
			g.setItemActionID(it, tmp)
		} else {
			g.resetItemActionID(it)
		}
	case "unique", "uniqueid", "uid":
		if uid := tools.Atoll(tok.next()); uid >= 1000 && uid <= 0xFFFF {
			it.SetUniqueID(int32(uid))
		}
	case "destination", "position", "pos", "dest":
		if !it.IsTeleport() {
			return false
		}
		dest, ok := tok.destination()
		if !ok {
			return false
		}
		it.ext.dest = dest
	default:
		return false
	}
	return true
}

func (g *Game) removeCurrentAttrUID(it *Item) {
	if registry, ok := g.Scripts.(interface{ RemoveUniqueThingIfCurrent(*Item) }); ok && it.UniqueID() != 0 {
		registry.RemoveUniqueThingIfCurrent(it)
	}
}

func (g *Game) attrCreatureAction(by *Player, cr *Creature, action string, tok *attrTokens) bool {
	switch action {
	case "health":
		cr.changeHealth(tools.Atoi(tok.next()))
	case "maxhealth":
		// The max-health setter receives unsigned 32 bits and stores signed 32 bits.
		cr.healthMax = tools.Atoi(tok.next())
	case "mana":
		cr.changeMana(tools.Atoi(tok.next()))
	case "maxmana":
		cr.manaMax = tools.Atoi(tok.next())
	case "basespeed":
		cr.baseSpeed = uint32(tools.Atoi(tok.next()))
	case "droploot":
		cr.lootDrop = cppLootDrop(tools.Atoi(tok.next()))
	case "lossskill":
		cr.skillLoss = tools.BooleanString(tok.next())
	case "cannotmove":
		cr.SetNoMove(tools.BooleanString(tok.next()))
	case "skull":
		cr.skull = tools.GetSkulls(tok.next())
		g.updateCreatureSkull(cr)
	case "speaktype":
		cr.speakType = enums.SpeakClasses(tools.Atoi(tok.next()))
	default:
		if p := cr.player; p != nil {
			return g.attrPlayerAction(p, action, tok)
		}
		return false
	}
	return true
}

func (g *Game) attrPlayerAction(p *Player, action string, tok *attrTokens) bool {
	switch action {
	case "fyi":
		p.SendFYIBox(tok.next())
	case "tutorial":
		p.SendTutorial(uint8(tools.Atoi(tok.next())))
	case "guildlevel":
		p.setGuildLevel(enums.GuildLevel(tools.Atoi(tok.next())), 0)
	case "guildrank":
		p.rankID = uint32(tools.Atoi(tok.next()))
	case "guildnick":
		p.guild.nick = tok.next()
	case "group":
		p.setGroupID(tools.Atoi(tok.next()))
	case "vocation":
		p.setVocation(uint32(tools.Atoi(tok.next())))
	case "sex", "gender":
		p.setSex(uint16(tools.Atoi(tok.next())))
	case "stamina":
		p.SetStaminaMinutes(uint32(tools.Atoi(tok.next())))
	case "town", "temple":
		if town := g.Towns.ByName(tok.next()); town != nil {
			p.masterPos, p.masterRadius, p.town = town.Position(), 1, town.ID()
		}
	case "balance":
		p.SetBalance(uint64(max(0, tools.Atoll(tok.next()))))
	case "marriage", "partner":
		if p.rec == nil {
			p.rec = &persist.PlayerRecord{}
		}
		p.rec.Marriage = uint32(tools.Atoi(tok.next()))
	case "rates":
		idx := tools.Atoll(tok.next())
		val := tools.Atof(tok.next())
		if idx >= 0 && idx < int64(len(p.skillRates)) && val >= 0 && !math.IsInf(val, 0) {
			p.skillRates[idx] = val
		}
	case "idle":
		p.idleTime = uint32(tools.Atoi(tok.next()))
	case "capacity", "cap":
		if g.sessionPlayerReserved(p) {
			return false
		}
		p.capacity = float64(tools.Atoi(tok.next()))
	case "execute":
		channel := uint16(tools.Atoi(tok.next()))
		text := tok.next()
		ignore := tools.BooleanString(tok.next())
		if g.Scripts != nil {
			g.Scripts.OnTalkAction(p, channel, text, ignore)
		}
	case "saving", "save":
		p.SwitchSaving()
	default:
		return false
	}
	return true
}

func (g *Game) setItemActionID(it *Item, aid int32) {
	tile := it.Tile()
	if tile != nil && it.ActionID() != 0 {
		g.notifyTileItem(tile, it, false)
	}
	it.attrs.SetInt("aid", aid)
	if tile != nil {
		g.notifyTileItem(tile, it, true)
	}
}

func (g *Game) resetItemActionID(it *Item) {
	if it.ActionID() == 0 {
		return
	}
	tile := it.Tile()
	it.attrs.Erase("aid")
	if tile != nil {
		g.notifyTileItem(tile, it, true)
	}
}

func (g *Game) notifyTileItem(tile *Tile, it *Item, added bool) {
	obs, ok := g.Scripts.(TileItemObserver)
	if !ok {
		return
	}
	if added {
		obs.OnTileItemAdded(tile, it)
	} else {
		obs.OnTileItemRemoved(tile, it)
	}
}
