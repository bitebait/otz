// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"log"
	"math"
	"math/bits"
	"slices"
	"strconv"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

func (g *Game) newPlayer(name string, client GameClient) *Player {
	p := &Player{}
	p.player = p
	g.initCreature(&p.Creature, name)
	p.client = client
	p.saving = true
	p.level = 1
	p.capacity = 400
	p.stamina = STAMINA_MAX
	now := g.now()
	p.lastLoad, p.lastPing, p.lastPong = now, now, now
	for i := range p.skills {
		p.skills[i][SKILL_LEVEL] = 10
	}
	for i := range p.lossPercent {
		p.lossPercent[i] = 100
	}
	for i := range p.skillRates {
		p.skillRates[i] = 1.0
	}
	p.setVocation(0)
	return p
}

func (p *Player) setVocation(id uint32) {
	p.vocationID = id
	if p.g.Vocations != nil {
		p.vocation = p.g.Vocations.Get(id)
	}
	if v := p.vocation; v != nil {
		if regen := p.getCondition(conditionRegeneration, enums.CONDITIONID_DEFAULT, 0); regen != nil {
			regen.HealthGain, regen.HealthTicks = v.GainAmount[datapack.GainHealth], v.GainTicks[datapack.GainHealth]*1000
			regen.ManaGain, regen.ManaTicks = v.GainAmount[datapack.GainMana], v.GainTicks[datapack.GainMana]*1000 // Vocation ticks are configured in seconds and stored in milliseconds.
		}
	}
	p.g.publishPlayers()
}

func expForLevel(lv uint32) uint64 {
	lv--
	l := uint64(lv)
	return (50*l*l*l - 150*l*l + 400*l) / 3
}

// percentLevel keeps the uint32 quotient without overflowing the intermediate product.
func percentLevel(count, next uint64) int32 {
	if next == 0 {
		return 0
	}
	hi, lo := bits.Mul64(count, 100)
	if hi >= next {
		// Reducing the high word modulo next preserves the low quotient bits.
		hi %= next
	}
	quotient, _ := bits.Div64(hi, lo, next)
	return int32(min(uint32(100), uint32(quotient)))
}

// skipVocationCycle skips repeated steps after one full cycle has already been applied.
func skipVocationCycle(seen map[uint32]uint64, id uint32, step, end uint64) uint64 {
	if previous, ok := seen[id]; ok {
		period := step - previous
		return step + (end-step)/period*period
	}
	seen[id] = step
	return step
}

func (p *Player) setPromotionLevel(level uint32) {
	g := p.g
	if g.Vocations == nil {
		return
	}
	if level > p.promotion {
		cur := p.vocationID
		seen := make(map[uint32]uint64)
		step, end := uint64(p.promotion), uint64(level)
		for step < end {
			step = skipVocationCycle(seen, cur, step, end)
			if step == end {
				break
			}
			// Vocations::getPromotedVocation returns int32. The original tests it for zero after converting to uint32.
			cur = uint32(g.Vocations.PromotedVocation(cur))
			if cur == 0 {
				break
			}
			step++
			voc := g.Vocations.Get(cur)
			if voc != nil && voc.NeedPremium && !p.IsPremium() && g.cfgBool(config.PremiumForPromotion) {
				continue
			}
			p.vocationID = cur
		}
		p.promotion = uint32(step)
	} else if level < p.promotion {
		cur := p.vocationID
		seen := make(map[uint32]uint64)
		step, end := uint64(level), uint64(p.promotion)
		fallback := false
		for step < end {
			step = skipVocationCycle(seen, cur, step, end)
			if step == end {
				break
			}
			voc := g.Vocations.Get(cur)
			if voc == nil {
				break
			}
			fallback = fallback || voc.ID != cur
			if voc.FromVocation == cur {
				if !fallback {
					step = end
				}
				break
			}
			step++
			cur = voc.FromVocation
			p.vocationID = cur
		}
		p.promotion -= uint32(step - uint64(level))
	}
	p.setVocation(p.vocationID)
}

func (p *Player) baseVocationID() int32 {
	voc := p.vocation
	if voc == nil || p.g.Vocations == nil {
		return int32(p.vocationID)
	}
	// The inclusive loop needs promotion+1 steps, even at the uint32 limit.
	end := uint64(p.promotion) + 1
	seen := make(map[uint32]uint64)
	for step := uint64(0); step < end; step++ {
		step = skipVocationCycle(seen, voc.FromVocation, step, end)
		if step == end {
			break
		}
		voc = p.g.Vocations.Get(voc.FromVocation)
	}
	return int32(voc.ID)
}

func (p *Player) updateBaseSpeed() {
	if p.HasFlag(enums.PlayerFlag_SetMaxSpeed) {
		p.baseSpeed = SPEED_MAX
		return
	}
	var base uint32
	if p.vocation != nil {
		base = p.vocation.BaseSpeed
	}
	p.baseSpeed = base + 2*(p.level-1)
}

func (p *Player) updateInventoryWeight() {
	p.inventoryWt = 0
	if p.HasFlag(enums.PlayerFlag_HasInfiniteCapacity) {
		return
	}
	for s := SLOT_FIRST; s < SLOT_LAST; s++ {
		if it := p.inventory[s]; it != nil {
			p.inventoryWt += it.Weight()
		}
	}
}

func (p *Player) updateItemsLight(internal bool) {
	var best enums.LightInfo
	for s := SLOT_FIRST; s < SLOT_LAST; s++ {
		it := p.inventory[s]
		if it == nil {
			continue
		}
		t := it.Type()
		if cur := (enums.LightInfo{Level: uint32(t.LightLevel), Color: uint32(t.LightColor)}); cur.Level > best.Level {
			best = cur
		}
	}
	if p.itemsLight != best {
		p.itemsLight = best
		if !internal {
			p.g.changeCreatureLight(&p.Creature)
		}
	}
}

func (g *Game) changeCreatureLight(c *Creature) {
	for _, s := range g.spectators(c.Position()) {
		p := s.player
		if p == nil || p.client == nil || !p.CanSee(c.Position()) || !p.CanSeeCreature(c) {
			continue
		}
		p.client.SendCreatureLight(c)
		for _, viewer := range p.cast.viewers {
			viewer.client.SendCreatureLight(c)
		}
	}
}

func (p *Player) setSkullEnd(t int64, login bool, sk enums.Skulls) {
	if p.g.WorldType() != WORLDTYPE_OPEN || p.HasFlag(enums.PlayerFlag_NotGainInFight) ||
		p.HasCustomFlag(enums.PlayerCustomFlag_NotGainSkull) {
		return
	}
	update := false
	if t > p.g.nowSeconds() {
		update = true
		p.skull = sk
	} else if p.skull == sk {
		update = true
		p.skull = enums.SKULL_NONE
		t = 0
	}
	if update {
		p.skullEnd = t
		if !login {
			p.g.updateCreatureSkull(&p.Creature)
		}
	}
}

// Game clock in milliseconds, converted to Unix seconds for persistence.
func (g *Game) nowSeconds() int64 { return g.now() / 1000 }

// The synchronous shop callback can change state before the save.
func (p *Player) closeLogoutShop() bool {
	p.g.closeShop(p, true)
	return !p.IsRemoved() && p.tile != nil
}

// Close trade before leaving the party.
func (p *Player) closeLogoutTradeAndParty() {
	if p.trade.phase != tradeNone {
		p.g.closeTrade(p)
	}
	p.clearParty()
}

// Persist the player before publishing their departure.
func (p *Player) saveForLogout() bool {
	_, saved := p.saveForLogoutRecord()
	return saved
}

func (p *Player) saveForLogoutRecord() (persist.TransferPlayer, bool) {
	// The synchronous shop callback can remove this player again.
	if p.shopClosing || p.g.WaitForWorldPersistence() != nil {
		return persist.TransferPlayer{}, false
	}
	var tp persist.TransferPlayer
	if p.g.Players != nil {
		// The shop callback can update loginPos via doPlayerSave.
		p.loginPos = p.Position()
		lastLogout := p.g.nowSeconds()
		if !p.closeLogoutShop() {
			return tp, false
		}
		tp = p.logoutRecord(lastLogout)
		rec := &tp.Record
		if p.g.storeOwners(logoutCommits, tp) == persist.WorldSaveCommitted {
			p.loginPos, p.lastLogout = rec.LoginPos, rec.LastLogout
			p.health, p.mana = rec.Health, rec.Mana
			return tp, true
		}
	}
	log.Printf("Error while saving player: %s.", p.name)
	return tp, false
}

func (p *Player) logoutRecord(lastLogout int64) persist.TransferPlayer {
	tp := p.transferRecord(true)
	rec := &tp.Record
	rec.LastLogout, rec.Mode, rec.RequireItemSave = lastLogout, persist.PlayerSaveFull, false
	p.preSaveVitals(rec)
	return tp
}

func (p *Player) addList() {
	g := p.g
	for _, other := range g.playerOrder {
		if !p.IsGhost() || other.CanSeeCreature(&p.Creature) {
			other.notifyLogIn(p)
		}
	}
	g.playerOrder = append(g.playerOrder, p)
	p.listed = true
	p.indexClient()
	g.publishPlayers()
	if g.presenceObserver != nil {
		g.presenceObserver.PlayerAdded(p.id, p.name)
	}
}

func (p *Player) removeList() {
	g := p.g
	p.unindexClient()
	if g.presenceObserver != nil {
		g.presenceObserver.PlayerRemoved(p.id)
	}
	for i, o := range g.playerOrder {
		if o == p {
			g.playerOrder = slices.Delete(g.playerOrder, i, i+1)
			p.listed = false
			break
		}
	}
	for _, other := range g.playerOrder {
		if !p.IsGhost() || other.CanSeeCreature(&p.Creature) {
			other.notifyLogOut(p)
		}
	}
	g.publishPlayers()
}

// Publish all online players, including the expiry needed to filter ghosts at query time.
func (g *Game) publishPlayers() {
	if g.Status == nil {
		return
	}
	count := len(g.playerOrder)
	var list []PlayerInfo
	if count > 0 {
		list = make([]PlayerInfo, count)
	}
	byName := make(map[string]struct{}, count)
	for i, p := range g.playerOrder {
		if p.statusNameSource != p.name {
			p.statusNameSource = p.name
			p.statusNameLower = tools.AsLowerCaseString(p.name)
		}
		ghost, until := p.ghostState()
		list[i] = PlayerInfo{Name: p.name, Level: p.level, Vocation: p.vocationID, Ghost: ghost, GhostUntil: until}
		byName[p.statusNameLower] = struct{}{}
	}
	g.Status.publishPlayers(list, byName)
	g.Status.SetPlayersOnline(uint32(count))
}

// PlayersOnline returns the number of players currently online.
func (g *Game) PlayersOnline() uint32 { return uint32(len(g.playerOrder)) }
func (p *Player) regainOfflineStamina() {
	g := p.g
	ticks := g.nowSeconds() - p.lastLogout - 600
	if ticks <= 0 {
		return
	}
	gain := g.cfgDouble(config.RateStaminaGain)
	if !(gain > 0) {
		return
	}
	ticks = int64(float64(ticks*1000) / gain) // Offline seconds become stamina milliseconds.
	premium := int64(g.cfgNum(config.StaminaLimitTop)) * STAMINA_MULTIPLIER
	period := ticks
	if int64(p.stamina) <= premium {
		period += int64(p.stamina)
		if period > premium {
			period -= premium
		} else {
			period = 0
		}
		p.useStamina(ticks - period)
	}
	if threshold := g.cfgDouble(config.RateStaminaThreshold); period > 0 && threshold > 0 {
		ticks = int64(gain * float64(period) / threshold)
		if int64(p.stamina)+ticks > STAMINA_MAX {
			ticks = STAMINA_MAX - int64(p.stamina)
		}
		p.useStamina(ticks)
	}
	p.sendStatusToCast(PlayerStatusClient.SendStats)
}

func (p *Player) useStamina(v int64) {
	n := int64(p.stamina) + v
	p.stamina = uint64(min(int64(STAMINA_MAX), max(0, n)))
}

func (g *Game) checkPlayersRecord(p *Player) {
	count := g.PlayersOnline()
	if count <= g.playersRecord {
		return
	}
	if g.Scripts != nil {
		g.Scripts.OnRecord(count, g.playersRecord, p)
	}
	g.playersRecord = count
	if g.Status != nil {
		g.Status.SetPlayersRecord(count)
	}
}

// Publish logout only after persistence commits.
func (p *Player) finishLogout() {
	p.finishLogoutThen(func() {})
}

func (p *Player) finishLogoutThen(done func()) {
	if p.cast.active {
		p.closeCast()
	}
	g := p.g
	// Channel leave callbacks need the creature ID, so the player is visible to them.
	loggingOut := p.loggingOut
	p.loggingOut = false
	g.chatOnLogout(p)
	p.loggingOut = loggingOut
	finish := func() {
		if g.cfgBool(config.DisplayLogging) {
			g.logPlayerSession(p.name, false)
		}
		done()
	}
	if p.IsGhost() {
		finish()
	} else {
		g.writePlayerPresenceThen(p, false, finish)
	}
}

func (p *Player) discard() {
	if p.provisionalLogin {
		if registry, ok := p.g.Scripts.(interface{ RemoveUniqueThingIfCurrent(*Item) }); ok {
			var roots []*Item
			for _, item := range p.inventory {
				if item != nil {
					roots = append(roots, item)
				}
			}
			for _, depot := range p.depots {
				roots = append(roots, depot.locker)
			}
			if p.transferContainer != nil {
				roots = append(roots, p.transferContainer)
			}
			for len(roots) != 0 {
				item := roots[len(roots)-1]
				roots = roots[:len(roots)-1]
				if item.UniqueID() != 0 {
					registry.RemoveUniqueThingIfCurrent(item)
				}
				roots = append(roots, item.Contents()...)
			}
		}
	}
	p.setWriteItem(nil, 0)
	for slot, item := range p.inventory {
		if item != nil {
			item.setWorldParent(nil, nil, nil)
			p.inventory[slot] = nil
			item.releaseContents()
		}
	}
	clear(p.abilityEnabled[:])
	p.weapon = nil
	p.openContainers, p.containerOrder = nil, nil
	p.setNextWalkActionTask(nil)
	if locker := p.transferContainer; locker != nil {
		locker.setWorldParent(nil, nil, nil)
		locker.releaseContents()
		p.transferContainer = nil
	}
	for _, depot := range p.depots {
		locker := depot.locker
		locker.ext.depotOwner = nil
		locker.setWorldParent(nil, nil, nil)
		locker.releaseContents()
	}
	p.depots = nil
	p.g.releaseAutoID(&p.Creature)
}

// Ping every five seconds and log out after sixty seconds without a pong when allowed.
func (p *Player) onThink(interval uint32) {
	g := p.g
	if g.sessionPlayerReserved(p) {
		return
	}
	now := g.now()
	if now-p.lastPing >= 5000 {
		p.lastPing = now
		if p.client != nil {
			// Ping cast viewers before the owner.
			for _, viewer := range p.cast.viewers {
				viewer.client.SendPing()
			}
			p.client.SendPing()
		} else if g.cfgBool(config.StopAttackAtExit) {
			p.clearTarget()
		}
	}
	if now-p.lastPong >= 60000 && p.tile != nil && !p.tile.HasFlag(TILESTATE_NOLOGOUT) &&
		!p.isConnecting && !p.pzLocked && !p.HasCondition(conditionInFight, anyConditionSubID) {
		if p.client != nil {
			g.logoutPlayer(p, true, true)
		} else if g.Scripts == nil || g.Scripts.OnLogout(p, false) {
			p.removeDetached()
		}
	}
	p.messageTicks += interval
	if p.messageTicks >= 1500 {
		p.messageTicks = 0
		p.addMessageBuffer()
	}
}

func (p *Player) kickPlayer(displayEffect, forceLogout bool) {
	g := p.g
	if g.saves.session.departureBlocked(p) {
		return
	}
	if p.client == nil {
		if g.Scripts == nil || g.Scripts.OnLogout(p, forceLogout) {
			p.removeDetached()
		}
		return
	}
	g.logoutPlayer(p, displayEffect, forceLogout)
}

func (p *Player) removeDetached() {
	g := p.g
	if g.saves.ordered != nil {
		g.queueDeparture(p, departureLogout, false, func(bool) {})
		return
	}
	g.removeCreature(&p.Creature, false)
}

func (p *Player) addMessageBuffer() {
	if !p.HasFlag(enums.PlayerFlag_CannotBeMuted) && p.g.cfgNum(config.MaxMessagebuffer) != 0 && p.messageBuffer > 0 {
		p.messageBuffer--
	}
}

// The mute lasts five times the square of the previous mute count, in seconds.
func (p *Player) removeMessageBuffer() {
	if p.IsAccountManager() || p.HasFlag(enums.PlayerFlag_CannotBeMuted) {
		return
	}
	g := p.g
	maxBuf := g.cfgNum(config.MaxMessagebuffer)
	if maxBuf == 0 || p.messageBuffer > maxBuf+1 {
		return
	}
	p.messageBuffer++
	if p.messageBuffer <= maxBuf {
		return
	}
	count := uint32(1)
	if c, ok := g.muteCount[p.guid]; ok {
		count = c
	}
	square := uint64(count) * uint64(count)
	ticks := uint64(math.MaxInt32)
	if square <= ticks/5000 {
		ticks = 5000 * square
	}
	g.muteCount[p.guid] = uint32(min(math.MaxUint32, uint64(count)+1))
	p.addCondition(ConditionSpec{Type: conditionMuted, ID: enums.CONDITIONID_DEFAULT, Ticks: int32(ticks)})
	p.SendTextMessage(enums.MSG_STATUS_SMALL, "You are muted for "+strconv.FormatUint(ticks/1000, 10)+" seconds.")
}

// isMuted returns the longest remaining mute in seconds.
func (p *Player) isMuted(channelID uint16, t enums.SpeakClasses) (seconds uint32, mute bool) {
	if p.HasFlag(enums.PlayerFlag_CannotBeMuted) {
		return 0, false
	}
	var ticks int32
	for _, a := range p.conditions {
		if a.Type == conditionMuted && a.SubID == 0 && a.Ticks > ticks {
			ticks = a.Ticks
		}
	}
	seconds = uint32(ticks) / 1000
	// Guild and private channels bypass the mute for SPEAK_CHANNEL_Y.
	mute = t != enums.SPEAK_PRIVATE_PN && (t != enums.SPEAK_CHANNEL_Y || (channelID != channelGuildID && !p.g.chatIsPrivate(channelID)))
	return seconds, mute
}

// SetIdleTime sets the time the player has been idle.
func (p *Player) SetIdleTime(amount uint32) { p.idleTime = amount }

// SkullEnd returns the expiry time of the player's skull.
func (p *Player) SkullEnd() int64 { return p.skullEnd }

// SetSkullEnd sets the expiry time of the player's skull.
func (p *Player) SetSkullEnd(t int64, login bool, sk enums.Skulls) {
	p.setSkullEnd(t, login, sk)
}

// SetLossPercent sets the death loss percentage for the selected loss type.
func (p *Player) SetLossPercent(kind enums.LossTypes, percent uint32) {
	if kind >= 0 && int(kind) < len(p.lossPercent) {
		p.lossPercent[kind] = percent
	}
}

// Kick disconnects the player through the game.
func (p *Player) Kick(displayEffect, forceLogout bool) { p.kickPlayer(displayEffect, forceLogout) }

// SendMagicEffect sends a visual effect directly to the player's client.
func (p *Player) SendMagicEffect(pos position.Position, effect uint8) {
	sendMapToCast(p, mapMagicEffect{pos: pos, effect: effect}, sendMapMagicEffect)
}

func (p *Player) updateOutfitAttributes() {
	p.outfitAttributes = false
	if outfits := p.g.Outfits; outfits != nil {
		if outfit, ok := outfits.ByLookType(uint32(p.defaultOutfit.LookType)); ok {
			p.outfitAttributes = p.applyOutfitAttributes(outfit.OutfitID, false)
		}
	}
}

// GroupID returns the player's permission group identifier.
func (p *Player) GroupID() uint32 { return uint32(p.groupID) }

// Food returns remaining default regeneration in seconds.
func (p *Player) Food() int32 {
	if a := p.getCondition(conditionRegeneration, enums.CONDITIONID_DEFAULT, 0); a != nil {
		return a.Ticks / 1000
	}
	return 0
}

// Each unit of food adds three seconds of default regeneration.
func (p *Player) Feed(food int32) {
	if food > 0 {
		p.addDefaultRegeneration(int64(food) * 3000)
	}
}

// Extend existing regeneration without a packet, or start it with the vocation's millisecond periods.
func (p *Player) addDefaultRegeneration(addTicks int64) {
	if a := p.getCondition(conditionRegeneration, enums.CONDITIONID_DEFAULT, 0); a != nil {
		if a.Ticks != -1 {
			ticks := addTicks + max(0, int64(a.Ticks))
			a.setTicks(p.g.now(), int32(min(math.MaxInt32, ticks)))
		}
		return
	}
	spec := ConditionSpec{Type: conditionRegeneration, ID: enums.CONDITIONID_DEFAULT, Ticks: int32(min(math.MaxInt32, addTicks))}
	if v := p.vocation; v != nil {
		spec.HealthGain, spec.HealthTicks = v.GainAmount[datapack.GainHealth], v.GainTicks[datapack.GainHealth]*1000
		spec.ManaGain, spec.ManaTicks = v.GainAmount[datapack.GainMana], v.GainTicks[datapack.GainMana]*1000
	}
	p.addCondition(spec)
}

// A large enough experience gain refreshes the soul condition for 240000 ms.
func (p *Player) gainExperienceSoul(gainExp float64) {
	if gainExp < float64(p.level) || p.vocation == nil {
		return
	}
	p.addCondition(ConditionSpec{
		Type: conditionSoul, ID: enums.CONDITIONID_DEFAULT, Ticks: 4 * 60 * 1000,
		SoulGain: p.vocation.GainAmount[datapack.GainSoul], SoulTicks: p.vocation.GainTicks[datapack.GainSoul] * 1000,
	})
}

// GuildID returns the identifier of the player's guild.
func (p *Player) GuildID() uint32 { return p.guildID }

// RankID returns the identifier of the player's guild rank.
func (p *Player) RankID() uint32 { return p.rankID }

// GuildLevel returns the player's authority level within the guild.
func (p *Player) GuildLevel() enums.GuildLevel { return p.guildLevel }
