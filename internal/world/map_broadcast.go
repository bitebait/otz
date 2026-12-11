// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

func sendMapToCast[T any](p *Player, arg T, send func(MapCreatureClient, *Player, T)) {
	if p.g.staging() {
		// Resolve the owner and viewers when the effect is delivered.
		p.g.deferFx(func() { sendMapToCast(p, arg, send) })
		return
	}
	if p.client == nil {
		return
	}
	send(p.client, p, arg)
	for _, viewer := range p.cast.viewers {
		send(viewer.client, p, arg)
	}
}

type mapMagicEffect struct {
	pos    position.Position
	effect uint8
}

func sendMapMagicEffect(client MapCreatureClient, _ *Player, arg mapMagicEffect) {
	client.SendMagicEffect(arg.pos, arg.effect)
}

type mapCombatImpact struct {
	spectator *Creature
	effect    mapMagicEffect
}

func sendMapCombatImpact(client MapCreatureClient, p *Player, arg mapCombatImpact) {
	if !arg.spectator.IsRemoved() && p.CanSee(arg.effect.pos) {
		sendMapMagicEffect(client, p, arg.effect)
	}
}

type mapDistanceShoot struct {
	from, to position.Position
	effect   uint8
}

func sendMapDistanceShoot(client MapCreatureClient, _ *Player, arg mapDistanceShoot) {
	client.SendDistanceShoot(arg.from, arg.to, arg.effect)
}

type mapAnimatedText struct {
	pos   position.Position
	color uint8
	text  string
}

func sendMapAnimatedText(client MapCreatureClient, _ *Player, arg mapAnimatedText) {
	client.SendAnimatedText(arg.pos, arg.color, arg.text)
}

func sendMapCancelTarget(client MapCreatureClient, _ *Player, _ struct{}) {
	client.SendCancelTarget()
}

func sendMapCreatureHealth(client MapCreatureClient, _ *Player, c *Creature) {
	client.SendCreatureHealth(c)
}

func sendMapCreatureSkull(client MapCreatureClient, _ *Player, c *Creature) {
	client.SendCreatureSkull(c)
}

func sendMapCreatureShield(client MapCreatureClient, _ *Player, c *Creature) {
	client.SendCreatureShield(c)
}

func sendMapCreatureSpeed(client MapCreatureClient, _ *Player, c *Creature) {
	client.SendChangeSpeed(c, uint32(c.StepSpeed()))
}

type mapCreatureSquare struct {
	creature *Creature
	color    uint8
}

func sendMapCreatureSquare(client MapCreatureClient, _ *Player, arg mapCreatureSquare) {
	client.SendCreatureSquare(arg.creature, arg.color)
}

type mapCreatureOutfit struct {
	creature *Creature
	outfit   enums.Outfit
}

func sendMapCreatureOutfit(client MapCreatureClient, _ *Player, arg mapCreatureOutfit) {
	client.SendCreatureOutfit(arg.creature, arg.outfit)
}

func sendMapCurrentOutfit(client MapCreatureClient, _ *Player, c *Creature) {
	client.SendCreatureOutfit(c, c.currentOutfit)
}

type mapCreatureEmblem struct {
	creature *Creature
	stack    uint32
}

func sendMapCreatureEmblem(client MapCreatureClient, _ *Player, arg mapCreatureEmblem) {
	client.SendCreatureEmblem(arg.creature, arg.creature.Position(), arg.stack)
}

type mapTileAt struct {
	tile *Tile
	pos  position.Position
}

func sendMapTileAt(client MapCreatureClient, _ *Player, arg mapTileAt) {
	client.SendUpdateTile(arg.tile, arg.pos)
}

func sendMapCurrentTile(client MapCreatureClient, _ *Player, t *Tile) {
	client.SendUpdateTile(t, t.pos)
}

type mapAddItem struct {
	tile *Tile
	pos  position.Position
	item *Item
}

func sendMapAddItem(client MapCreatureClient, p *Player, arg mapAddItem) {
	client.SendAddTileItem(arg.tile, arg.pos, uint32(arg.tile.clientIndexOfItem(arg.item, p)), arg.item)
}

type mapUpdateItem struct {
	tile  *Tile
	item  *Item
	stack uint32
}

func sendMapUpdateItem(client MapCreatureClient, _ *Player, arg mapUpdateItem) {
	client.SendUpdateTileItem(arg.tile, arg.tile.pos, arg.stack, arg.item)
}

type mapRemoveItem struct {
	tile  *Tile
	stack uint32
}

func sendMapRemoveItem(client MapCreatureClient, _ *Player, arg mapRemoveItem) {
	client.SendRemoveTileItem(arg.tile, arg.tile.pos, arg.stack)
}
