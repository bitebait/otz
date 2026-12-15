// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"errors"
	"maps"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
)

func containerAppend(window int) position.Position { return testclient.ContainerPos(window, 255) }

func containerChange(window uint8) confirmation {
	return func(e testclient.Event) bool { return e.Op >= 0x70 && e.Op <= 0x72 && e.CID == window }
}

func inventoryChange(e testclient.Event) bool {
	return containerChange(bagWindow)(e) || e.Op == 0x78 || e.Op == 0x79
}

func (p *realPlayer) settle(observe func([]testclient.Event)) {
	end := time.Now().Add(min(150*time.Millisecond, p.r.timeout))
	for p.canReceive() {
		left := time.Until(end)
		if left <= 0 {
			return
		}
		events := p.poll(min(left, 25*time.Millisecond), "settle")
		if len(events) == 0 {
			return
		}
		if observe != nil {
			observe(events)
		}
	}
}

func (p *realPlayer) terrainItem(match func(*testclient.Item) bool) (position.Position, uint16, bool) {
	v := p.game.V
	for dx := -1; dx <= 1; dx++ {
		for dy := -1; dy <= 1; dy++ {
			pos := position.New(uint16(int(v.Pos.X)+dx), uint16(int(v.Pos.Y)+dy), v.Pos.Z)
			for _, thing := range v.Tiles[pos] {
				if thing.Item != nil && match(thing.Item) {
					return pos, thing.Item.ClientID, true
				}
			}
		}
	}
	return position.Position{}, 0, false
}

func (p *realPlayer) merchantTurn(peer *realPlayer) {
	if !p.canReceive() || !p.backpack() {
		return
	}
	p.depotOpen()
	if !p.merchantObservable() || !p.checkMerchant(false) || p.broken || p.r.pacer.ctx.Err() != nil {
		return
	}
	switch p.step % 7 {
	case 0:
		p.shop(true)
	case 1:
		p.shop(false)
	case 2:
		p.bank(true)
	case 3:
		p.bank(false)
	case 4:
		p.depot(true)
	case 5:
		p.depot(false)
	case 6:
		if peer != nil && peer.backpack() && peer.merchantObservable() && peer.checkMerchant(false) && peer.canReceive() {
			p.trade(peer)
		}
	}
}

type offerKey struct {
	buy      bool
	clientID uint16
	subType  uint8
}

type shopTrade struct {
	name               string
	price, cash, goods int64
	items              stock
	started, deadline  time.Time
	responded          time.Time
	clientID           uint16
	subType            uint8
	buy                bool
	sawGoods           bool
	refused            bool
}

func (p *realPlayer) checkMerchant(final bool) bool {
	if !p.checkDepot(final) {
		return false
	}
	if !p.inspectDepot() {
		return false
	}
	return p.checkShop(final)
}

func (p *realPlayer) checkShop(final bool) bool {
	pending := p.shopPending
	if p.game.V.Removed {
		if pending != nil {
			unchanged := p.merchantStock != nil && maps.Equal(p.carried(), p.merchantStock)
			if p.removalSettles(pending.refused, unchanged) {
				p.r.action(pending.name, true, false, time.Since(pending.started))
				p.r.noteNoEffect(pending.name, "removed")
				p.shopPending = nil
				return false
			}
			if final {
				p.r.action(pending.name, true, false, 0)
				p.failure("npc_missing_confirmation", pending.name, errors.New("shop settlement could not be confirmed"))
				p.shopPending = nil
			}
		}
		return false
	}
	if p.game.V.Containers[bagWindow] == nil {
		if final && pending != nil {
			p.r.action(pending.name, true, false, 0)
			p.failure("npc_missing_confirmation", pending.name, errors.New("shop settlement could not be confirmed"))
			p.shopPending = nil
		}
		return false
	}
	carried := p.carried()
	if p.merchantStock == nil {
		p.merchantStock = carried
		return true
	}
	if pending == nil {
		before := p.merchantStock
		// A pure loss can be the corpse drop. That drop is one frame ahead of
		// the removal opcode, the same gap the hunter already waits out.
		// A view fixture has no account and no socket, so it reports at once.
		if !maps.Equal(carried, before) && p.account.name != "" && coveredByDeath(carried.after(before), nil) {
			p.awaitDeath(deathDrainLimit)
			if p.noteRemoval() {
				p.merchantStock = p.carried()
				return false
			}
			carried = p.carried()
		}
		p.merchantStock = carried
		if maps.Equal(carried, before) {
			return true
		}
		gold, items := carried.after(before).split(p.r.catalog)
		p.recordMismatch(ledgerMismatch{Action: "npc", Stage: "idle", Note: "unexpected merchant stock change", GoldDelta: gold, ItemDelta: items})
		p.failure("merchant_unexpected_delta", "stock", errors.New("carried stock changed without a pending shop transaction"))
		return false
	}

	delta := carried.after(p.merchantStock)
	gold, items := delta.split(p.r.catalog)
	confirmed := pending.sawGoods && (pending.goods != pending.cash || len(delta) != 0)
	// The goods total can repeat the old cash before the coins move.
	// A coin delta that already matches the price is that sale or purchase.
	if confirmed && gold == pending.price && pending.goods != pending.cash {
		gold = pending.goods - pending.cash
	}
	refused := pending.refused && !confirmed && len(delta) == 0
	if !final && !refused && (!confirmed || gold != pending.price || !maps.Equal(items, pending.items)) && time.Now().Before(pending.deadline) {
		return false
	}
	p.r.action(pending.name, true, confirmed, time.Since(pending.started))
	if confirmed || len(delta) != 0 {
		p.reconcile(ledgerMismatch{Action: "npc", Stage: pending.name, Note: "shop settlement",
			GoldDelta: gold, ItemDelta: items, WantGold: pending.price, WantItems: pending.items}, false)
	}
	if !confirmed && !refused && (!pending.sawGoods || len(delta) != 0) {
		p.failure("npc_missing_confirmation", pending.name, errors.New("shop settlement could not be confirmed"))
	}
	// A silent window that is still unchanged at the deadline is a miss.
	// The offer is remembered so the same sale or purchase is not sent again.
	if !confirmed && !refused && pending.sawGoods && len(delta) == 0 && pending.goods == pending.cash {
		p.r.noteNoEffect(pending.name, "unchanged")
		p.rememberOffer(pending.buy, pending.clientID, pending.subType)
	}
	p.merchantStock = carried
	p.shopPending = nil
	return true
}

func (p *realPlayer) observeMerchant(event testclient.Event) {
	if pending := p.depotPending; pending != nil && depotRefusal(event) {
		pending.refused = true
	}
	if pending := p.shopPending; pending != nil {
		switch event.Op {
		case 0x7B:
			pending.goods = int64(event.Value)
			pending.sawGoods = true
			if pending.responded.IsZero() {
				pending.responded = time.Now()
			}
		case 0xB4:
			if event.Class == byte(enums.MSG_STATUS_SMALL) && event.Text == "Sorry, you have to wait." {
				pending.refused = true
			}
		}
	}
}

func (p *realPlayer) npc(name string) confirmation {
	return func(e testclient.Event) bool { return e.Op == 0xAA && strings.EqualFold(e.Name, name) }
}

func (p *realPlayer) beginNPC(name string) bool {
	if name == "" {
		return false
	}
	for id, pos := range p.game.V.CreaturePos {
		c := p.game.V.Creatures[id]
		if c != nil && strings.EqualFold(c.Name, name) && position.AreInRange3(3, 3, 0, p.game.V.Pos, pos) {
			return p.do("npc_greet", func() error { return p.game.Say(enums.SPEAK_SAY, "hi") }, p, p.npc(name))
		}
	}
	return false
}

func (p *realPlayer) endNPC() {
	if !p.broken && !p.game.V.Removed && p.r.pacer.ctx.Err() == nil {
		_ = p.game.SayToNPC("bye")
	}
}

func (p *realPlayer) shop(buy bool) {
	if !p.beginNPC(p.r.shopNPC) {
		return
	}
	defer p.endNPC()
	var offers []testclient.ShopOffer
	if !p.do("open_shop", func() error { return p.game.SayToNPC("trade") }, p, func(e testclient.Event) bool {
		if e.Op != 0x7A {
			return false
		}
		offers = e.ShopOffers
		return true
	}) {
		return
	}
	defer func() { _ = p.game.CloseShop() }()
	p.settle(nil)
	if !p.canReceive() || !p.checkMerchant(false) || p.r.pacer.ctx.Err() != nil {
		return
	}
	before := p.merchantStock
	cash, _ := before.split(p.r.catalog)
	for _, offer := range offers {
		kind := itemType(p.r.catalog, offer.ClientID)
		if kind == nil || kind.IsContainer() || kind.Worth != 0 {
			continue
		}
		if p.offerDead(buy, offer.ClientID, offer.SubType) {
			continue
		}
		name, price, amount := "sell", int64(offer.SellPrice), int64(-1)
		send := func() error { return p.game.SellItem(offer.ClientID, offer.SubType, 1, false) }
		if buy {
			name, price, amount = "purchase", -int64(offer.BuyPrice), 1
			send = func() error { return p.game.PurchaseItem(offer.ClientID, offer.SubType, 1, false, false) }
			if offer.BuyPrice <= 0 || -price > cash {
				continue
			}
		} else if offer.SellPrice <= 0 || before[offer.ClientID] == 0 {
			continue
		}
		started := time.Now()
		if err := send(); err != nil {
			p.broken = true
			p.failure("shop_send", name, err)
			p.r.action(name, false, false, 0)
			return
		}
		pending := &shopTrade{
			name: name, price: price, cash: cash, items: stock{kind.ID: amount}, started: started,
			clientID: offer.ClientID, subType: offer.SubType, buy: buy,
		}
		p.shopPending = pending
		var npcLines []string
		noteSpeech := func(events []testclient.Event) {
			for _, event := range events {
				if event.Op == 0xAA && event.Text != "" && strings.EqualFold(event.Name, p.r.shopNPC) {
					npcLines = append(npcLines, event.Text)
				}
			}
		}
		// Speech plus an unchanged window is a miss. A silent window can still
		// be followed by the coins and the item, so the sale or purchase stays
		// open until the deadline instead of looking like an idle stock change.
		p.wait(name, func(e testclient.Event) bool {
			return pending.refused || e.Op == 0x7B
		}, p.r.timeout, noteSpeech)
		p.settle(noteSpeech)
		if pending.sawGoods && !pending.refused && pending.goods == cash && len(p.carried().after(before)) == 0 && len(npcLines) > 0 {
			elapsed := time.Since(pending.started)
			if !pending.responded.IsZero() {
				elapsed = pending.responded.Sub(pending.started)
			}
			p.r.action(name, true, false, elapsed)
			p.r.noteNoEffect(name, "unchanged")
			p.rememberOffer(buy, offer.ClientID, offer.SubType)
			p.shopPending = nil
			for _, text := range npcLines {
				p.r.noteNPCMessage(text)
			}
			return
		}
		// Keep the baseline until a late reply can be attributed to this sale or purchase.
		pending.deadline = time.Now().Add(p.r.timeout)
		p.checkMerchant(false)
		return
	}
}

var goldAmount = regexp.MustCompile(`(?i)\b([0-9][0-9,]*)\s+gold(?:\s+coins?)?\b`)

func bankAmount(text string) (int64, bool) {
	words := strings.ToLower(text)
	if !strings.Contains(words, "balance") && !strings.Contains(words, "your account") {
		return 0, false
	}
	match := goldAmount.FindStringSubmatch(text)
	if len(match) == 0 {
		empty := strings.Contains(words, "no money") || strings.Contains(words, "do not have any money") || strings.Contains(words, "don't have any money")
		return 0, empty
	}
	value, err := strconv.ParseInt(strings.ReplaceAll(match[1], ",", ""), 10, 64)
	return value, err == nil
}

func (p *realPlayer) queryBalance() (int64, bool) {
	return p.readBalance(true)
}

// readBalance asks the banker for the current balance. respectCancel false
// still sends while the session can receive, including after the run ends.
// A missing answer leaves balanceOK false and the reconciliation fails.
func (p *realPlayer) readBalance(respectCancel bool) (int64, bool) {
	var value int64
	started := time.Now()
	if !p.deliver("bank_balance", func() error { return p.game.SayToNPC("balance") }, respectCancel) {
		return 0, false
	}
	ok := p.wait("bank_balance", func(e testclient.Event) bool {
		if !p.npc(p.r.bankNPC)(e) {
			return false
		}
		n, found := bankAmount(e.Text)
		if found {
			value = n
		}
		return found
	}, p.r.timeout)
	p.r.action("bank_balance", true, ok, time.Since(started))
	if !ok && !p.canReceive() {
		p.r.noteNoEffect("bank_balance", "session")
	}
	return value, ok
}

func (p *realPlayer) bank(deposit bool) {
	if !p.beginNPC(p.r.bankNPC) {
		return
	}
	defer p.endNPC()
	initial, ok := p.queryBalance()
	if !ok || !p.canReceive() || !p.checkMerchant(false) || p.r.pacer.ctx.Err() != nil {
		return
	}
	before := p.merchantStock
	cash, _ := before.split(p.r.catalog)
	name, want := "withdraw", int64(-1)
	if deposit {
		name, want = "deposit", 1
	}
	if (deposit && cash == 0) || (!deposit && initial == 0) {
		return
	}
	started := time.Now()
	if err := p.game.SayToNPC(name + " 1"); err != nil {
		p.broken = true
		p.failure("bank_send", name, err)
		return
	}
	var response string
	reply := func(e testclient.Event) bool {
		if !p.npc(p.r.bankNPC)(e) {
			return false
		}
		response = strings.ToLower(e.Text)
		return true
	}
	ok = p.wait(name, reply, p.r.timeout)
	if ok && p.canReceive() && strings.Contains(response, "how much") {
		ok = p.do("bank_amount", func() error { return p.game.SayToNPC("1") }, p, reply)
	}
	var confirmationSent bool
	if ok && p.canReceive() && (strings.Contains(response, "?") || strings.Contains(response, "confirm")) {
		ok = p.do("bank_confirm", func() error {
			err := p.game.SayToNPC("yes")
			confirmationSent = err == nil
			return err
		}, p, p.npc(p.r.bankNPC))
	}
	var final int64
	var balanceOK bool
	if p.canReceive() {
		final, balanceOK = p.readBalance(false)
		p.settle(nil)
	}
	after := p.carried()
	delta := after.after(before)
	if p.game.V.Containers[bagWindow] != nil {
		p.merchantStock = after
	}
	confirmed := ok && balanceOK && (final != initial || len(delta) != 0)
	p.r.action(name, true, confirmed, time.Since(started))
	p.reconcileBank(name, delta, final-initial, want, ok || confirmationSent, balanceOK)
}

func (p *realPlayer) reconcileBank(stage string, delta stock, bankChange, want int64, possiblyApplied, balanceOK bool) {
	// Death before the coins move is not a lost balance reading.
	if p.removalSettles(false, bankChange == 0 && len(delta) == 0) {
		p.r.noteNoEffect(stage, "removed")
		return
	}
	gold, other := delta.split(p.r.catalog)
	if !balanceOK {
		if possiblyApplied || len(delta) != 0 {
			m := ledgerMismatch{Action: "bank", Stage: stage, Note: "bank balance unobservable", GoldDelta: gold, ItemDelta: other}
			if len(delta) != 0 {
				p.recordMismatch(m)
			}
			m.GoldDelta = 0
			p.reconcile(m, false)
			p.failure("bank_balance_unobservable", stage, errors.New("bank balance could not be read after the transaction"))
		}
		return
	}
	if bankChange == 0 && len(delta) == 0 {
		return
	}
	p.reconcile(ledgerMismatch{Action: "bank", Stage: stage, Note: "combined cash and bank balance",
		GoldDelta: gold + bankChange, ItemDelta: other}, false)
	if gold+bankChange == 0 && bankChange != want {
		p.recordMismatch(ledgerMismatch{Action: "bank", Stage: stage, Note: "bank balance changed by the wrong amount",
			GoldDelta: bankChange, WantGold: want})
		p.failure("bank_wrong_amount", stage, errors.New("bank balance changed by the wrong amount"))
	}
}

type depotMove struct {
	name           string
	from, to       int
	sprite         uint16
	source, target int64
	before         stock
	started        time.Time
	deadline       time.Time
	lockerOpen     bool
	refused        bool
}

func depotRefusal(e testclient.Event) bool {
	if e.Op != 0xB4 || e.Class != byte(enums.MSG_STATUS_SMALL) {
		return false
	}
	switch e.Text {
	case "Sorry, not possible.", "You cannot move this object.", "You cannot take this object.",
		"You cannot put more items in this depot.", "You cannot put more objects in this container.",
		"There is not enough room.", "This object is too heavy for you to carry.",
		"Destination is out of reach.", "You cannot throw there.", "There is no way.",
		"First go upstairs.", "First go downstairs.", "This is impossible.":
		return true
	}
	return false
}

// removalSettles counts a death that closed a merchant action before the stock moved.
// A refusal or a real delta still follows the normal confirmation path.
func (p *realPlayer) removalSettles(refused, unchanged bool) bool {
	if refused || !unchanged || p.game == nil || !p.game.V.Removed {
		return false
	}
	p.noteRemoval()
	return true
}

func (p *realPlayer) checkDepot(final bool) bool {
	m := p.depotPending
	if m == nil {
		return true
	}
	if p.game.V.Removed {
		visible := p.depotObservable(m)
		confirmed := !m.refused && visible && m.moved(p)
		p.finishDepotMove(m, confirmed, false, visible)
		return true
	}
	visible := p.depotObservable(m)
	expired := !m.deadline.IsZero() && !time.Now().Before(m.deadline)
	confirmed := !expired && !m.refused && visible && m.moved(p)
	if !final && confirmed {
		p.settle(nil)
		visible = p.depotObservable(m)
		confirmed = !m.refused && visible && m.moved(p)
		if !confirmed {
			expired = !m.deadline.IsZero() && !time.Now().Before(m.deadline)
		}
	}
	if !final && !confirmed && !m.refused && !expired {
		return false
	}
	p.finishDepotMove(m, confirmed, expired, visible)
	return visible || m.refused
}

func (m *depotMove) moved(p *realPlayer) bool {
	return p.stock(m.from)[m.sprite] == m.source-1 && p.stock(m.to)[m.sprite] == m.target+1
}

func (p *realPlayer) finishDepotMove(m *depotMove, confirmed, expired, visible bool) {
	p.depotPending = nil
	unchanged := maps.Equal(p.stock(bagWindow, depotWindow, lockerWindow), m.before)
	if p.removalSettles(m.refused, unchanged) {
		p.r.action(m.name, true, false, time.Since(m.started))
		p.r.noteNoEffect(m.name, "removed")
		return
	}
	p.r.action(m.name, true, confirmed, time.Since(m.started))
	if !confirmed && !m.refused {
		p.failure("depot_missing_confirmation", m.name, errors.New("depot movement could not be confirmed"))
		if expired {
			p.broken = true
		}
		if !visible {
			p.failure("merchant_storage_unobservable", m.name, errors.New("container contents could not be accounted for"))
		}
	}
	if visible {
		p.reconcileDepot(m)
	} else {
		p.depotReconcile = m
	}
}

func (p *realPlayer) depot(store bool) {
	if !p.canReceive() || !p.depotOpen() {
		return
	}
	from, to, name := depotWindow, bagWindow, "depot_take"
	if store {
		from, to, name = to, from, "depot_store"
	}
	sourceContainer := p.game.V.Containers[uint8(from)]
	if sourceContainer == nil || p.game.V.Containers[uint8(to)] == nil ||
		!p.checkMerchant(false) || !p.canReceive() || p.r.pacer.ctx.Err() != nil {
		return
	}
	for i, item := range sourceContainer.Items {
		if kind := itemType(p.r.catalog, item.ClientID); kind == nil || kind.IsContainer() {
			continue
		}
		move := &depotMove{
			name: name, from: from, to: to, sprite: item.ClientID,
			source: p.stock(from)[item.ClientID], target: p.stock(to)[item.ClientID],
			before: p.stock(bagWindow, depotWindow, lockerWindow), started: time.Now(),
			lockerOpen: p.game.V.Containers[lockerWindow] != nil,
		}
		err := p.game.ThrowFromContainer(from, i, containerAppend(to), 1)
		if err != nil {
			p.broken = true
			p.failure("depot_send", name, err)
			return
		}
		p.depotPending = move
		p.wait(name, func(testclient.Event) bool { return p.checkDepot(false) }, p.r.timeout)
		move.deadline = time.Now().Add(p.r.timeout)
		return
	}
}

type offerItem struct {
	slot int
	item testclient.Item
}

func (p *realPlayer) tradeItems() []offerItem {
	c := p.game.V.Containers[bagWindow]
	if c == nil {
		return nil
	}
	var offers []offerItem
	for slot, item := range c.Items {
		t := itemType(p.r.catalog, item.ClientID)
		if t != nil && !t.IsContainer() {
			offers = append(offers, offerItem{slot, item})
		}
	}
	return offers
}

func (p *realPlayer) offer(to *realPlayer, item offerItem) error {
	return p.game.RequestTrade(testclient.ContainerPos(bagWindow, item.slot), item.item.ClientID, int8(item.slot), to.game.V.Self)
}

func (p *realPlayer) trade(peer *realPlayer) {
	if !position.AreInRange3(2, 2, 0, p.game.V.Pos, peer.game.V.Pos) {
		return
	}
	a, b := p.tradeItems(), peer.tradeItems()
	for _, x := range a {
		for _, y := range b {
			if x.item.ClientID == y.item.ClientID || p.tradeDead(x.item.ClientID, y.item.ClientID) {
				continue
			}
			p.exchange(peer, x, y)
			return
		}
	}
}

func (p *realPlayer) exchange(peer *realPlayer, x, y offerItem) {
	defer func() { _ = p.game.CloseTrade(); _ = peer.game.CloseTrade() }()
	if !p.do("trade_offer", func() error { return p.offer(peer, x) }, p, opIs(0x7D)) ||
		!p.canReceive() || !peer.canReceive() ||
		!peer.do("trade_offer", func() error { return peer.offer(p, y) }, p, opIs(0x7E)) {
		return
	}
	if !p.canReceive() || !peer.canReceive() || !p.checkMerchant(false) || !peer.checkMerchant(false) || p.r.pacer.ctx.Err() != nil {
		return
	}
	before, peerBefore := p.merchantStock, peer.merchantStock
	start := time.Now()
	if err := p.game.AcceptTrade(); err != nil {
		p.broken = true
		p.failure("trade_send", "trade", err)
		return
	}
	if err := peer.game.AcceptTrade(); err != nil {
		peer.broken = true
		peer.failure("trade_send", "trade", err)
		return
	}
	var ownError, peerError bool
	watchClose := func(flag *bool) confirmation {
		return func(e testclient.Event) bool {
			if e.Op == 0xB4 && tradeErrorText(e.Text) {
				*flag = true
			}
			return e.Op == 0x7F
		}
	}
	ok := p.wait("trade", watchClose(&ownError), p.r.timeout)
	otherOK := peer.wait("trade", watchClose(&peerError), p.r.timeout)
	wanted := stock{x.item.ClientID: -quantity(x.item, p.r.catalog), y.item.ClientID: quantity(y.item, p.r.catalog)}
	peerWanted := stock{x.item.ClientID: -wanted[x.item.ClientID], y.item.ClientID: -wanted[y.item.ClientID]}
	swap := func(a, b stock) bool { return maps.Equal(a, wanted) && maps.Equal(b, peerWanted) }
	// Both closes plus a trade error are the refusal. The stock wait is only for a move.
	if ok && otherOK && (ownError || peerError) {
		p.settle(nil)
		peer.settle(nil)
		if !swap(p.carried().after(before), peer.carried().after(peerBefore)) {
			p.r.action("trade", true, false, time.Since(start))
			p.r.noteNoEffect("trade", "refused")
			p.rememberTrade(x.item.ClientID, y.item.ClientID)
			peer.rememberTrade(x.item.ClientID, y.item.ClientID)
			return
		}
	}
	deadline := time.Now().Add(p.r.timeout)
	for !swap(p.carried().after(before), peer.carried().after(peerBefore)) {
		if !p.canReceive() && !peer.canReceive() || !time.Now().Before(deadline) {
			break
		}
		for _, player := range []*realPlayer{p, peer} {
			if left := time.Until(deadline); left > 0 && player.canReceive() {
				player.poll(min(left, 25*time.Millisecond), "trade")
			}
		}
	}
	after, peerAfter := p.carried(), peer.carried()
	a := after.after(before)
	b := peerAfter.after(peerBefore)
	if p.tradeClosedByDeath(peer, a, b) {
		return
	}
	if p.game.V.Containers[bagWindow] != nil {
		p.merchantStock = after
	}
	if peer.game.V.Containers[bagWindow] != nil {
		peer.merchantStock = peerAfter
	}
	swapped := swap(a, b)
	p.r.action("trade", true, ok && otherOK && swapped, time.Since(start))
	if ok || otherOK || len(a) != 0 || len(b) != 0 {
		total := maps.Clone(a)
		total.add(b, 1)
		p.compare("trade", "exchange", "combined stock of both players", total, nil)
		if !swapped && len(total) == 0 && (len(a) != 0 || len(b) != 0) {
			gold, other := a.split(p.r.catalog)
			wantGold, wantItems := wanted.split(p.r.catalog)
			p.recordMismatch(ledgerMismatch{Action: "trade", Stage: "exchange", Note: "wrong trade ownership",
				GoldDelta: gold, ItemDelta: other, WantGold: wantGold, WantItems: wantItems})
			p.failure("trade_wrong_ownership", "trade", errors.New("trade settled with incorrect item ownership"))
		}
	}
}

func (p *realPlayer) offerDead(buy bool, clientID uint16, subType uint8) bool {
	_, ok := p.deadOffers[offerKey{buy: buy, clientID: clientID, subType: subType}]
	return ok
}

func (p *realPlayer) rememberOffer(buy bool, clientID uint16, subType uint8) {
	if p.deadOffers == nil {
		p.deadOffers = make(map[offerKey]struct{})
	}
	p.deadOffers[offerKey{buy: buy, clientID: clientID, subType: subType}] = struct{}{}
}

func tradePair(a, b uint16) [2]uint16 {
	if a > b {
		a, b = b, a
	}
	return [2]uint16{a, b}
}

func (p *realPlayer) tradeDead(a, b uint16) bool {
	_, ok := p.deadTrades[tradePair(a, b)]
	return ok
}

func (p *realPlayer) rememberTrade(a, b uint16) {
	if p.deadTrades == nil {
		p.deadTrades = make(map[[2]uint16]struct{})
	}
	p.deadTrades[tradePair(a, b)] = struct{}{}
}

// tradeClosedByDeath records a removal when both packs are unchanged or only
// lost items. A gain is still compared. A loss on a player who stays in game
// is still compared. The drop can arrive one frame before the removal, so a
// live session waits the same window an idle shop uses for a corpse drop.
func (p *realPlayer) tradeClosedByDeath(peer *realPlayer, own, other stock) bool {
	if !coveredByDeath(own, nil) || !coveredByDeath(other, nil) {
		return false
	}
	p.awaitTradeRemoval(own)
	if peer != nil {
		peer.awaitTradeRemoval(other)
	}
	if !lossHasRemoval(p, own) || !lossHasRemoval(peer, other) {
		return false
	}
	ownGone := p.game != nil && p.game.V.Removed
	peerGone := peer != nil && peer.game != nil && peer.game.V.Removed
	if !ownGone && !peerGone {
		return false
	}
	if ownGone {
		p.noteRemoval()
	}
	if peerGone {
		peer.noteRemoval()
	}
	p.r.noteNoEffect("trade", "removed")
	return true
}

// awaitTradeRemoval waits for the removal that follows a corpse drop.
// A view fixture has no account and no socket, so it does not wait.
func (p *realPlayer) awaitTradeRemoval(delta stock) {
	if p == nil || len(delta) == 0 || p.account.name == "" {
		return
	}
	p.awaitDeath(deathDrainLimit)
}

// lossHasRemoval is true when a pack did not change, or its owner is already gone.
func lossHasRemoval(p *realPlayer, delta stock) bool {
	if len(delta) == 0 {
		return true
	}
	return p != nil && p.game != nil && p.game.V.Removed
}

// tradeErrorText is the refusal sent before both trade windows close.
// The shop exhaust text stays a shop refusal and is not a trade miss.
func tradeErrorText(text string) bool {
	switch {
	case text == "Sorry, you have to wait.":
		return false
	case strings.HasPrefix(text, "You do not have enough capacity to carry"),
		strings.HasPrefix(text, "You do not have enough room to carry"),
		strings.HasPrefix(text, "You cannot trade more than "),
		strings.HasPrefix(text, "Sorry, not possible."),
		text == "Trade could not be completed.",
		text == "Trade cancelled.",
		text == "This item is already being traded.",
		strings.Contains(text, " tells you to move closer."):
		return true
	default:
		return false
	}
}
