// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/otb"
	"github.com/bitebait/otz/internal/persist"
)

func (g *Game) bedAt(t *Tile) *Item {
	if t == nil || !t.HasFlag(TILESTATE_BED) {
		return nil
	}
	return t.redirectItem(kindBed)
}

func (g *Game) nextBedItem(bed *Item) *Item {
	pos := bed.Position()
	return g.bedAt(g.Map.TileAt(nextPosition(bed.Type().BedPartnerDir, pos)))
}

func (g *Game) bedSleeperName(guid uint32) (string, bool) {
	if g.PlayerNameByGUID != nil {
		return g.PlayerNameByGUID(guid)
	}
	if g.Directory == nil {
		return "", false
	}
	return g.Directory.GetNameByGUID(guid, false)
}

func (g *Game) readHouseItemAttrs(item *Item, ps *otb.PropStream, requireEnd bool) (map[uint32]*Item, bool) {
	if item.kind != kindBed {
		return nil, item.unserializeAttr(ps, requireEnd, false)
	}
	// The item reader registers sleepers synchronously, even for detached beds.
	live := g.bedSleepers
	g.bedSleepers = make(map[uint32]*Item)
	defer func() { g.bedSleepers = live }()
	if !item.unserializeAttr(ps, requireEnd, false) {
		return nil, false
	}
	return g.bedSleepers, true
}

func (g *Game) canUseBed(bed *Item, p *Player) bool {
	if bed.tile == nil || bed.tile.House() == nil || p == nil || p.IsRemoved() ||
		(!p.IsPremium() && g.cfgBool(config.BedRequirePremium)) || p.HasCondition(conditionInFight, anyConditionSubID) {
		return false
	}
	house := bed.tile.House()
	access := house.AccessLevel(p)
	if access == HouseNoInvited {
		return false
	}
	if bed.Sleeper() == 0 || access == HouseOwner {
		return bed.Type().IsBed()
	}
	sleeper, virtual := g.playerByGuidEx(bed.Sleeper())
	if sleeper == nil {
		return bed.Type().IsBed()
	}
	allowed := house.AccessLevel(sleeper) <= access
	if virtual {
		g.releaseVirtual(sleeper)
	}
	return allowed
}

func (g *Game) sleepInBed(bed *Item, p *Player) {
	if bed.Sleeper() != 0 {
		if bed.Type().TransformToFree == 0 {
			p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
			return
		}
		g.wakeUpBed(bed)
		g.addMagicEffect(p.Position(), uint8(enums.MAGIC_EFFECT_POFF))
		return
	}
	g.bedSleepers[p.guid] = bed
	g.setSleeper(bed, p)
	next := g.nextBedItem(bed)
	if next != nil {
		g.setSleeper(next, p)
	}
	g.updateBedAppearance(nil, bed, p)
	if next != nil {
		g.updateBedAppearance(nil, next, p)
	}
	g.moveCreatureTile(nil, &p.Creature, p.tile, bed.tile, false)
	g.addMagicEffect(p.Position(), uint8(enums.MAGIC_EFFECT_SLEEP))
	id := p.id
	g.addEvent(schedulerMinTicks, func() { g.KickPlayer(id, false) })
}

func (g *Game) setSleeper(bed *Item, p *Player) {
	bed.ext.sleeper = p.guid
	bed.attrs.SetInt("sleepstart", g.bedTime())
	bed.attrs.SetString("description", p.name+" is sleeping there.")
}

// bedTime converts the millisecond game clock to signed 32-bit Unix seconds.
func (g *Game) bedTime() int32 { return int32(time.UnixMilli(g.now()).Unix()) }

// stageWakeUpBeds frees every occupied bed and saves the sleepers in the same image.
func (h *House) stageWakeUpBeds(st *stage) error {
	for _, entry := range h.beds {
		if entry.item != nil && entry.item.Sleeper() != 0 {
			if err := h.g.stageWakeUpBed(st, entry.item); err != nil {
				return err
			}
		}
	}
	return nil
}

func (g *Game) wakeUpBed(bed *Item) {
	if bed.tile == nil || bed.tile.House() == nil {
		return
	}
	h := bed.tile.House()
	outcome, err := g.durable(func(st *stage) (persist.TransferBatch, error) {
		if err := g.stageWakeUpBed(st, bed); err != nil {
			return persist.TransferBatch{}, err
		}
		if !h.quarantined {
			st.house(h).items = true
		}
		return st.build()
	})
	g.durableOK(outcome, err, "wake up bed", h.id)
}

func (g *Game) wakeLoginBed(p *Player, bed *Item) bool {
	var st *stage
	id := persist.SessionWriteID{GUID: p.guid, AccountID: p.authAccountID, Generation: uint64(p.id)}
	prepare := func() (persist.TransferBatch, error) {
		if p.IsRemoved() || bed.tile == nil || bed.tile.House() == nil || g.bedSleepers[p.guid] != bed {
			return persist.TransferBatch{}, nil
		}
		h := bed.tile.House()
		st = &stage{g: g}
		return st.prepare(func(st *stage) (persist.TransferBatch, error) {
			if err := g.stageWakeUpBed(st, bed); err != nil {
				return persist.TransferBatch{}, err
			}
			if !h.quarantined {
				st.house(h).items = true
			}
			batch, err := st.build()
			if err == nil {
				err = g.closeBatch(&batch, st)
			}
			if err == nil && len(batch.Players)+len(batch.Houses) == 0 {
				st.flush()
				st = nil
			}
			return batch, err
		})
	}
	finish := func(outcome persist.WorldSaveOutcome) {
		if st != nil {
			switch outcome {
			case persist.WorldSaveCommitted:
				st.flush()
			case persist.WorldSaveRolledBack:
				st.rollback()
			default:
				st.done()
			}
		}
		p.finishPlayerAppearance()
	}
	return g.queueSessionTransfer(id, true, prepare, finish)
}

func (g *Game) stageWakeUpBed(st *stage, bed *Item) error {
	if bed.tile == nil || bed.tile.House() == nil {
		return nil
	}
	sleeper := bed.Sleeper()
	if sleeper != 0 {
		player, virtual, err := g.lookupPlayerByGUID(sleeper)
		if err != nil {
			return err
		}
		if player != nil {
			slept := g.sleptSeconds(bed)
			switch {
			case !virtual:
				st.after(func() {
					g.regenerateSleeper(player, slept)
					g.addCreatureHealth(&player.Creature)
				})
			default:
				st.release(func() { g.releaseVirtual(player) })
				g.regenerateSleeper(player, slept)
				if player.saving {
					st.player(player, true, nil)
				}
			}
		}
	}
	g.stageFreeBed(st, bed)
	return nil
}

func (g *Game) stageFreeBed(st *stage, bed *Item) {
	sleeper := bed.Sleeper()
	beds := []*Item{bed}
	if next := g.nextBedItem(bed); next != nil {
		beds = append(beds, next)
	}
	for _, b := range beds {
		attrs, owner := b.attrs.clone(), b.ext.sleeper
		st.onUndo(func() { b.attrs, b.ext.sleeper = attrs, owner })
	}
	if previous, ok := g.bedSleepers[sleeper]; ok {
		st.onUndo(func() { g.bedSleepers[sleeper] = previous })
	}
	delete(g.bedSleepers, sleeper)
	for _, b := range beds {
		removeSleeper(b)
	}
	for _, b := range beds {
		g.updateBedAppearance(st, b, nil)
	}
}

func removeSleeper(bed *Item) {
	bed.ext.sleeper = 0
	bed.attrs.Erase("sleepstart")
	bed.attrs.SetString("description", "Nobody is sleeping there.")
}

func (g *Game) updateBedAppearance(st *stage, bed *Item, p *Player) {
	typ := bed.Type()
	if typ.Type != items.TypeBed {
		return
	}
	id := typ.TransformToFree
	if p != nil && typ.TransformUseTo[p.Sex(false)] != 0 {
		id = typ.TransformUseTo[p.Sex(false)]
	}
	if id == 0 || g.Items.Get(int32(id)).Type != items.TypeBed {
		return
	}
	if st != nil {
		st.transformItem(bed, id, -1)
		return
	}
	g.transformItem(bed, id, -1)
}

// Elapsed time uses signed seconds. Heal one HP and mana per 30 seconds and one soul per 900 seconds.
func (g *Game) sleptSeconds(bed *Item) int32 {
	start, _ := bed.attrs.Int("sleepstart")
	return g.bedTime() - start
}

func (g *Game) regenerateSleeper(p *Player, slept int32) {
	if slept <= 0 {
		return
	}
	if a := p.getCondition(conditionRegeneration, enums.CONDITIONID_DEFAULT, 0); a != nil {
		amount := slept / 30
		if a.Ticks != -1 {
			remaining := a.Ticks
			amount = min(remaining/1000, slept) / 30
			if tmp := remaining - amount*30000; tmp <= 0 {
				p.removeConditionInstance(a)
			} else {
				a.setTicks(g.now(), tmp)
			}
		}
		p.changeHealth(amount)
		p.changeMana(amount)
	}
	p.changeSoul(int32(max(float32(0), float32(slept)/(60*15))))
}
