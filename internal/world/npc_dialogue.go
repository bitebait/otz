// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

const npcMaxItemAmount = 1000

func (g *Game) npcRoll(lo, hi int32) int32 {
	if lo == hi {
		return lo
	}
	if g.npcRandom != nil {
		return g.npcRandom(lo, hi)
	}
	return tools.RandomRange(lo, hi, tools.DistroUniform)
}

func (g *Game) npcThink(n *NPC) {
	if g.Scripts != nil {
		g.Scripts.OnNPCThink(n)
	}
	const maxRand = 10000000
	var players []*Player
	for _, c := range g.spectators(n.Position()) {
		if c.player != nil && !c.IsRemoved() {
			players = append(players, c.player)
		}
	}
	now := g.now()
	if len(players) > 0 {
		for _, voice := range n.voices {
			if voice.Interval == 0 || now < n.lastVoice+int64(voice.Margin) || maxRand/voice.Interval < uint32(g.npcRoll(0, maxRand)) {
				continue
			}
			var pid uint32
			if voice.RandomSpectator {
				i := g.npcRoll(0, int32(len(players)))
				if int(i) < len(players) {
					pid = players[i].id
				}
			}
			g.NPCSay(n, voice.Text, voice.Type, pid)
			n.lastVoice = now
			break
		}
	}
	interval := n.idleInterval
	idleReply := interval > 0 && maxRand/interval >= g.npcRoll(0, maxRand)
	if n.timeSinceLastMove() >= int64(n.walkTicks) {
		n.addEventWalk(false)
	}
	n.idle = true
	removedState := false
	for _, pid := range slices.Clone(n.stateOrder) {
		s := n.states[pid]
		if s == nil {
			continue
		}
		p := g.livePlayer(pid)
		var closeConversation, timeout bool
		if !s.IsQueued {
			if s.lastInteraction == 0 {
				s.lastInteraction = now
			}
			idleTime := n.idleTime
			if len(n.waiting) > 0 && s.IsIdle && s.pending == "" {
				closeConversation = true
			} else if idleTime > 0 && uint64(now-s.lastInteraction) > uint64(idleTime*1000) {
				closeConversation, timeout = true, true
			}
		}
		if idleReply && p != nil {
			var candidates []*datapack.NpcResponse
			for i := range n.responses {
				r := &n.responses[i]
				if r.Event && npcEventInput(r) == "onidle" {
					candidates = append(candidates, r)
				}
			}
			if len(candidates) > 0 {
				g.npcRespond(n, p, s, candidates[g.npcRoll(0, int32(len(candidates)-1))], -1)
			}
			idleReply = false
		}
		if p == nil || closeConversation {
			if len(n.waiting) == 0 && p != nil && timeout {
				g.npcLeave(n, p)
			}
			delete(n.states, pid)
			for len(n.waiting) > 0 {
				next := n.waiting[0]
				n.waiting = n.waiting[1:]
				if q := n.states[next]; q != nil && g.livePlayer(next) != nil {
					q.pending, q.IsQueued = q.previous, false
					break
				}
			}
			if len(n.waiting) == 0 {
				n.waiting = nil
			}
			removedState = true
			continue
		}
		if s.pending != "" {
			if n.hasBusyReply() && !n.idle {
				g.npcEvent(n, p, "onbusy")
			} else {
				var reply *datapack.NpcResponse
				var amount int32
				if s.last != nil {
					reply, amount = g.npcFind(p, s, s.last.SubResponses, s.pending, false)
				}
				if reply == nil {
					reply, amount = g.npcFind(p, s, n.responses, s.pending, false)
				}
				if reply != nil {
					g.npcFocus(n, &p.Creature)
					g.npcRespond(n, p, s, reply, amount)
				}
			}
			s.previous, s.pending = s.pending, ""
		}
		g.npcEvent(n, p, "onthink")
		if !s.IsIdle {
			n.idle = false
			if n.hasBusyReply() {
				g.npcFocus(n, &p.Creature)
			}
		}
	}
	if removedState {
		order := n.stateOrder[:0]
		for i, pid := range n.stateOrder {
			// A callback can recreate a deleted state at the end of the order.
			if s := n.states[pid]; s != nil && s.orderIndex == i {
				s.orderIndex = len(order)
				order = append(order, pid)
			}
		}
		n.stateOrder = order
	}
	if n.idle && !n.scriptedFocus {
		g.npcFocus(n, nil)
	}
}

func (g *Game) npcWalkStep(n *NPC) (position.Direction, bool) {
	if n.cannotMove || n.walkTicks == 0 || !n.idle || n.focus != 0 || n.timeSinceLastMove() < int64(n.walkTicks) {
		return 0, false
	}
	from := n.Position()
	radius := int32(n.masterRadius) // Spawn radius narrows from uint32 to int32.
	cx, cy := int32(n.masterPos.X), int32(n.masterPos.Y)
	var choices []position.Direction
	for _, dir := range []position.Direction{position.NORTH, position.SOUTH, position.EAST, position.WEST} {
		to := nextPosition(dir, from)
		x, y := int32(to.X), int32(to.Y)
		if radius != -1 && (x < cx-radius || x > cx+radius || y < cy-radius || y > cy+radius) {
			continue
		}
		t := g.Map.TileAt(to)
		if t == nil || npcSwimmingPool(n.tile) != npcSwimmingPool(t) || !n.allowsIdleWalkTransition(t) || t.queryAddCreature(&n.Creature, FLAG_PATHFINDING) != enums.RET_NOERROR {
			continue
		}
		choices = append(choices, dir)
	}
	if len(choices) == 0 {
		return 0, false
	}
	// Shuffle offsets before choosing an index, without the weapon RNG hook.
	g.randShuffle(len(choices), func(i, j int) { choices[i], choices[j] = choices[j], choices[i] })
	return choices[g.npcRoll(0, int32(len(choices)-1))], true
}

// Check floor changes before general tile validation.
func (n *NPC) allowsIdleWalkTransition(t *Tile) bool {
	return n.floorChange || (!t.floorChange(items.ChangeNone) && !t.positionChange())
}

func npcSwimmingPool(t *Tile) bool {
	if t == nil || !t.HasFlag(TILESTATE_TRASHHOLDER) {
		return false
	}
	item := t.redirectItem(kindTrashHolder)
	return item != nil && item.trashEffect() == enums.MAGIC_EFFECT_LOSE_ENERGY
}

func (g *Game) npcEvent(n *NPC, p *Player, event string) {
	s := n.interaction(p.id)
	r, amount := g.npcFind(p, s, n.responses, event, true)
	g.npcRespond(n, p, s, r, amount)
}

func npcEventInput(r *datapack.NpcResponse) string {
	if len(r.Inputs) == 0 {
		return ""
	}
	return r.Inputs[0]
}

func (g *Game) npcFind(p *Player, s *npcInteraction, list []datapack.NpcResponse, text string, exactMatch bool) (*datapack.NpcResponse, int32) {
	text = tools.AsLowerCaseString(text)
	words := strings.Split(text, " ")
	var best *datapack.NpcResponse
	bestScore, ties, amount := int32(0), 0, int32(-1)
	for i := range list {
		r := &list[i]
		score, a, ok := g.npcResponseScore(r, p, s, text, words, exactMatch)
		if !ok {
			continue
		}
		if score > bestScore {
			best, bestScore, ties, amount = r, score, 0, a
		} else if bestScore > 0 && score == bestScore {
			ties++
		}
	}
	if ties > 1 {
		return nil, -1
	}
	return best, amount
}

func (g *Game) npcResponseScore(r *datapack.NpcResponse, p *Player, s *npcInteraction, text string, words []string, exactMatch bool) (int32, int32, bool) {
	score, ok := g.npcResponseConditions(r, p, s)
	if !ok || ((!r.Event || r.Focus != -1) && s.IsIdle != (r.Focus == 1)) || (s.Topic == -1 && r.Topic != -1) {
		return 0, -1, false
	}
	if s.Topic != -1 && s.Topic == r.Topic {
		score += 1000
	}
	a := int32(-1)
	if r.Event {
		if npcEventInput(r) != text {
			return 0, -1, false
		}
		score++
	} else {
		match, cur, found := npcMatch(r.Inputs, words, exactMatch)
		if !found {
			return 0, -1, false
		}
		score += match * 100000
		a = cur
	}
	return score, a, true
}

func npcMatch(inputs, words []string, exactMatch bool) (score, amount int32, found bool) {
	var best, wildcard, total int32
	amount = -1
	for _, input := range inputs {
		keys := strings.Split(input, ";")
		start, count := 0, int32(0)
		for _, key := range keys {
			if start == len(words) {
				break
			}
			switch {
			case !exactMatch && key == "|*|":
				wildcard++
			case tools.AsLowerCaseString(key) == "|amount|":
				parsed := tools.Atoll(words[start])
				amount = int32(min(max(1, parsed), npcMaxItemAmount))
				if parsed <= 0 {
					continue
				}
			default:
				found := false
				for i, w := range words[start:] {
					pos := strings.IndexAny(w, "!\"#�%&/()=?\x60{[]}\\^*><,.-_~")
					if strings.HasPrefix(w[max(0, pos):], key) {
						start += i + 1
						found = true
						break
					}
				}
				if !found {
					continue
				}
			}
			count++
			if count > best {
				best, total = count, int32(len(keys))
			}
		}
	}
	if best > 0 {
		return 2*(best-wildcard) + wildcard - total, amount, true
	}
	return 0, amount, false
}

func (g *Game) npcResponseConditions(r *datapack.NpcResponse, p *Player, s *npcInteraction) (int32, bool) {
	vocID := p.vocationID
	if g.Vocations != nil && p.vocation != nil {
		v := p.vocation
		for i := uint32(0); i <= p.promotion; i++ {
			next := g.Vocations.Get(v.FromVocation)
			if next == v {
				break
			}
			v = next
		}
		vocID = v.ID
	}
	var score int32
	for _, c := range []struct {
		mask   datapack.NpcResponseParam
		passes bool
	}{
		{datapack.NpcRespondMale, p.sex != 0}, {datapack.NpcRespondFemale, p.sex == 0},
		{datapack.NpcRespondPZBlock, p.pzLocked}, {datapack.NpcRespondPremium, p.IsPremium()},
		{datapack.NpcRespondDruid, vocID == 2}, {datapack.NpcRespondKnight, vocID == 4},
		{datapack.NpcRespondPaladin, vocID == 3}, {datapack.NpcRespondSorcerer, vocID == 1},
		{datapack.NpcRespondLowLevel, int32(p.level) < s.Level},
	} {
		if r.Params&c.mask != 0 {
			if !c.passes {
				return 0, false
			}
			score++
		}
	}
	if r.Params&datapack.NpcRespondLowMoney != 0 {
		if price, valid := s.totalPrice(); valid && g.getMoney(cyl{p: p}) >= uint64(price) {
			return 0, false
		}
		score++
	}
	if r.Params&(datapack.NpcRespondNoAmount|datapack.NpcRespondLowAmount) != 0 {
		if int32(p.itemTypeCount(uint16(s.ItemID), -1)) >= s.Amount {
			return 0, false
		}
		if r.Params&datapack.NpcRespondNoAmount != 0 {
			if s.Amount > 1 {
				return 0, false
			}
			score++
		}
		if r.Params&datapack.NpcRespondLowAmount != 0 {
			if s.Amount == 1 {
				return 0, false
			}
			score++
		}
	}
	if r.KnowSpell != "" {
		spell := r.KnowSpell
		if spell == "|SPELL|" {
			spell = s.SpellName
		}
		if !p.learnedSpell(spell) {
			return 0, false
		}
		score++
	}
	for _, b := range [][2]bool{{r.B1, s.B1}, {r.B2, s.B2}, {r.B3, s.B3}} {
		if b[0] {
			if !b[1] {
				return 0, false
			}
			score++
		}
	}
	if r.StorageID != -1 {
		value, ok := p.Storage(uint32(r.StorageID))
		if !ok {
			value = "-1"
		}
		want := r.StorageValue
		if tools.AsLowerCaseString(want) == "_time" {
			want = strconv.FormatInt(g.nowSeconds(), 10)
		}
		a, b := tools.Atoi(value), tools.Atoi(want)
		conditions := [...]bool{a < b, a <= b, value == want, value != want, a >= b, a > b}
		if int(r.StorageComp) >= len(conditions) || !conditions[r.StorageComp] {
			return 0, false
		}
		score++
	}
	return score, true
}

func (g *Game) npcRespond(n *NPC, p *Player, s *npcInteraction, r *datapack.NpcResponse, amount int32) {
	if r == nil {
		return
	}
	s.last, s.IsIdle = r, r.Focus == 0
	if amount != -1 {
		s.Amount = amount
	}
	context := NPCActionContext{Text: s.pending, XMLFile: r.XMLFile, IdleTime: n.idleTime, IdleInterval: n.idleInterval}
	for _, list := range r.ListItems {
		context.Items = append(context.Items, NPCListItem{ItemID: list.ItemID, SubType: list.Subtype, BuyPrice: list.BuyPrice, SellPrice: list.SellPrice, Keywords: list.Keywords, Name: list.Name, PluralName: list.PluralName})
	}
	resetTopic, refused := g.applyNPCActions(n, p, s, r.Actions, &context)
	if refused {
		p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
	} else if r.Function {
		if g.Scripts != nil {
			context.Code, context.State = r.Output, s.NPCState
			context.Line = r.Line
			if state, ok := g.Scripts.RunNPCAction(n, p, context); ok {
				s.NPCState = state
			}
		}
	} else if text := g.formatNPCReply(n, p, s, r.Output); text != "" {
		if r.Public {
			g.NPCSay(n, text, enums.SPEAK_SAY, 0)
		} else {
			g.NPCSay(n, text, enums.SPEAK_PRIVATE_NP, p.id)
		}
	}
	if resetTopic && r.Topic == s.Topic {
		s.Topic = -1
	}
	s.lastInteraction = g.now()
}

// applyNPCActions reports refused when a charge failed, which skips the rest of the response.
func (g *Game) applyNPCActions(n *NPC, p *Player, s *npcInteraction, actions []datapack.NpcAction, context *NPCActionContext) (resetTopic, refused bool) {
	resetTopic = true
	for i, a := range actions {
		switch a.Kind {
		case datapack.NpcActionSetTopic:
			s.Topic, resetTopic = a.IntValue, false
		case datapack.NpcActionSetLevel:
			s.Level = a.IntValue
			if a.StrValue == "|SPELLLEVEL|" {
				s.Level = -1
				if g.NPCSpellLevel != nil {
					if level, ok := g.NPCSpellLevel(s.SpellName); ok {
						s.Level = level
					}
				}
			}
		case datapack.NpcActionSetPrice:
			s.Price = a.IntValue
			switch a.StrValue {
			case "|BUYPRICE|":
				s.Price = s.BuyPrice
			case "|SELLPRICE|":
				s.Price = s.SellPrice
			}
		case datapack.NpcActionSetBuyPrice:
			s.BuyPrice = a.IntValue
		case datapack.NpcActionSetSellPrice:
			s.SellPrice = a.IntValue
		case datapack.NpcActionSetAmount:
			if a.StrValue != "|AMOUNT|" {
				s.Amount = a.IntValue
			}
		case datapack.NpcActionSetItem:
			s.ItemID = a.IntValue
		case datapack.NpcActionSetSubtype:
			s.SubType = a.IntValue
		case datapack.NpcActionSetEffect:
			g.addMagicEffect(p.Position(), uint8(a.IntValue))
		case datapack.NpcActionSetSpell:
			s.SpellName = ""
			if g.NPCSpellLevel != nil {
				if _, ok := g.NPCSpellLevel(a.StrValue); ok {
					s.SpellName = a.StrValue
				}
			}
		case datapack.NpcActionSetListName:
			s.ListName = a.StrValue
		case datapack.NpcActionSetListPluralName:
			s.ListPluralName = a.StrValue
		case datapack.NpcActionSetIdle:
			s.IsIdle = a.IntValue != 0
		case datapack.NpcActionSetStorage:
			if a.Key > 0 {
				p.SetStorage(uint32(a.Key), a.StrValue)
			}
		case datapack.NpcActionTeleport:
			pos := a.Pos
			if a.StrValue == "|TEMPLE|" {
				pos = p.masterPos
			}
			g.internalTeleport(&p.Creature, nil, pos, false, FLAG_NOLIMIT, true)
		case datapack.NpcActionTeachSpell, datapack.NpcActionUnteachSpell:
			spell := a.StrValue
			if spell == "|SPELL|" {
				spell = s.SpellName
			}
			if p.rec == nil {
				continue
			}
			learned := p.learnedSpell(spell)
			if a.Kind == datapack.NpcActionTeachSpell {
				if !learned {
					p.rec.Spells = append(p.rec.Spells, spell)
				}
			} else if learned {
				if i := slices.Index(p.rec.Spells, spell); i >= 0 {
					p.rec.Spells = slices.Delete(p.rec.Spells, i, i+1)
				}
			}
		case datapack.NpcActionAddQueue:
			if !slices.Contains(n.waiting, p.id) {
				n.waiting = append(n.waiting, p.id)
				s.IsQueued = true
			}
		case datapack.NpcActionScript:
			if g.Scripts != nil {
				ctx := *context
				ctx.Action = &actions[i]
				ctx.Code, ctx.State, ctx.Temporary = a.StrValue, s.NPCState, true
				ctx.Line = a.Line
				if state, ok := g.Scripts.RunNPCAction(n, p, ctx); ok {
					s.NPCState = state
				}
			}
		case datapack.NpcActionScriptParam:
			context.Params = append(context.Params, a.StrValue)
		case datapack.NpcActionTakeMoney, datapack.NpcActionGiveMoney, datapack.NpcActionBuyItem, datapack.NpcActionSellItem, datapack.NpcActionGiveItem, datapack.NpcActionTakeItem:
			if !g.npcItemAction(&n.Creature, p, s, a) {
				return resetTopic, true
			}
		}
	}
	return resetTopic, false
}

func (g *Game) formatNPCReply(n *NPC, p *Player, s *npcInteraction, text string) string {
	num := func(n int32) string { return strconv.FormatInt(int64(n), 10) }
	itemName := "|ITEMNAME|"
	if s.ItemID != -1 {
		t := g.Items.Get(s.ItemID)
		itemName = t.PluralName
		if s.Amount <= 1 {
			itemName = t.Article + " " + t.Name
		}
	}
	for _, pair := range [][2]string{
		{"|PRICE|", strconv.FormatInt(int64(s.Price)*int64(s.Amount), 10)}, {"|AMOUNT|", num(s.Amount)}, {"|LEVEL|", num(s.Level)},
		{"|N1|", num(s.N1)}, {"|N2|", num(s.N2)}, {"|N3|", num(s.N3)},
		{"|S1|", s.S1}, {"|S2|", s.S2}, {"|S3|", s.S3},
		{"|ITEMNAME|", itemName}, {"|NAME|", p.name}, {"|NPCNAME|", n.name},
	} {
		text = strings.ReplaceAll(text, pair[0], pair[1])
	}
	return text
}

func (s *npcInteraction) validAmount() bool {
	return s.Amount > 0 && s.Amount <= npcMaxItemAmount
}

func (s *npcInteraction) totalPrice() (int64, bool) {
	total := int64(s.Price) * int64(s.Amount)
	return total, s.validAmount() && s.Price >= 0 && total <= math.MaxInt32
}

// npcItemAction reports false when a price could not be charged, so the rest of
// the response must not deliver a service the player did not pay for.
func (g *Game) npcItemAction(actor *Creature, p *Player, s *npcInteraction, a datapack.NpcAction) bool {
	d := cyl{p: p}
	money := int64(a.IntValue)
	if a.StrValue == "|PRICE|" {
		var valid bool
		money, valid = s.totalPrice()
		if !valid {
			return false
		}
	}
	switch a.Kind {
	case datapack.NpcActionTakeMoney:
		return money >= 0 && g.removeMoney(d, money, 0)
	case datapack.NpcActionGiveMoney:
		if money >= 0 {
			g.addMoney(d, money, 0)
		}
		return true
	}
	if !s.validAmount() {
		return a.Kind != datapack.NpcActionBuyItem
	}
	id := s.ItemID
	if (a.Kind == datapack.NpcActionTakeItem || a.Kind == datapack.NpcActionGiveItem) && a.StrValue != "|ITEM|" {
		id = a.IntValue
	}
	itemType := g.Items.Get(id)
	if a.Kind == datapack.NpcActionTakeItem {
		itemType = g.Items.Get(s.ItemID)
	}
	if itemType.ID == 0 {
		return true
	}
	sub := int32(-1)
	if itemType.HasSubType() {
		sub = s.SubType
	}
	switch a.Kind {
	case datapack.NpcActionSellItem:
		if money >= 0 && g.removeItemOfType(p, uint16(id), s.Amount, sub, s.Ignore) {
			g.addMoney(d, money, FLAG_NOLIMIT)
		}
	case datapack.NpcActionTakeItem:
		g.removeItemOfType(p, uint16(id), s.Amount, sub, false)
	case datapack.NpcActionGiveItem:
		for i := int32(0); i < s.Amount; i++ {
			if !g.npcGiveItem(actor, p, uint16(id), sub) {
				break
			}
		}
	case datapack.NpcActionBuyItem:
		// The full price is taken before anything is delivered: delivered items merge into stacks or
		// fall to the floor, so they cannot be reliably taken back if a later charge fails.
		if money < 0 || !g.removeMoney(d, money, 0) {
			return false
		}
		amount := s.Amount
		if itemType.Stackable {
			amount = 0
			for amount < s.Amount {
				stack := min(int32(100), s.Amount-amount)
				if !g.npcGiveItem(actor, p, uint16(id), stack) {
					break
				}
				amount += stack
			}
		} else {
			for i := int32(0); i < amount; i++ {
				if !g.npcGiveItem(actor, p, uint16(id), sub) {
					amount = i
					break
				}
			}
		}
		if amount == 0 {
			g.addMoney(d, money, FLAG_NOLIMIT)
			return false
		}
		if a.StrValue == "|PRICE|" {
			g.addMoney(d, int64(s.Price)*int64(s.Amount-amount), FLAG_NOLIMIT)
		}
	}
	return true
}

func (g *Game) npcGiveItem(actor *Creature, p *Player, id uint16, sub int32) bool {
	item := g.CreateItem(id, uint16(sub))
	if item == nil {
		return false
	}
	ret, _ := g.addPlayerItem(actor, p, item, true, SLOT_WHEREEVER)
	return ret == enums.RET_NOERROR
}

// RemoveItemOfType removes the requested quantity of an item type from a player.
func (g *Game) RemoveItemOfType(p *Player, id uint16, count uint32, sub int32, ignoreEquipped bool) bool {
	g.assertOnQueue("RemoveItemOfType")
	if count > math.MaxInt32 {
		return false
	}
	return g.removeItemOfType(p, id, int32(count), sub, ignoreEquipped)
}

func (g *Game) removeItemOfType(p *Player, id uint16, count int32, sub int32, ignoreEquipped bool) bool {
	if p == nil || count < 0 {
		return false
	}
	if count == 0 {
		return true
	}
	var candidates []*Item
	var available int64
	p.visitInventoryItems(ignoreEquipped, func(it *Item) {
		if it.ID != id || !it.canRemove() {
			return
		}
		matches := sub == -1 || int32(it.SubType()) == sub
		if matches {
			available += int64(it.ItemCount())
		}
		if matches || it.IsStackable() {
			candidates = append(candidates, it)
		}
	})
	if available < int64(count) {
		return false
	}
	if candidates[0].IsContainer() {
		// Sell matching descendants before their parents so removing a bag
		// cannot also discard the remaining units in the order.
		depth := func(it *Item) int {
			n := 0
			for it.parentContainer() != nil {
				it = it.parentContainer()
				n++
			}
			return n
		}
		slices.SortStableFunc(candidates, func(a, b *Item) int { return depth(b) - depth(a) })
	}
	for _, it := range candidates {
		if it.HoldingPlayer() != p || (ignoreEquipped && it.parentPlayer() == p) {
			continue
		}
		n := min(count, int32(it.ItemCount()))
		if g.internalRemoveItem(it, n) == enums.RET_NOERROR {
			count -= n
			if count == 0 {
				return true
			}
		}
	}
	return false
}
