// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"errors"
	"maps"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/testclient"
)

func (p *realPlayer) merchantObservable() bool {
	for _, window := range []uint8{bagWindow, depotWindow, lockerWindow} {
		c := p.game.V.Containers[window]
		if c == nil {
			continue
		}
		for _, item := range c.Items {
			t := itemType(p.r.catalog, item.ClientID)
			if t == nil || t.IsContainer() && (window != lockerWindow || t.ID != uint16(enums.ITEM_DEPOT)) {
				if !p.stockBlind {
					p.failure("merchant_storage_unobservable", "storage", errors.New("container contents could not be accounted for"))
				}
				p.stockBlind = true
				return false
			}
		}
	}
	return true
}

func (p *realPlayer) depotOpen() bool {
	if p.game.V.Containers[depotWindow] != nil {
		return true
	}
	if p.game.V.Containers[lockerWindow] == nil {
		pos, sprite, ok := p.terrainItem(func(i *testclient.Item) bool {
			t := itemType(p.r.catalog, i.ClientID)
			return t != nil && t.IsDepot()
		})
		if !ok || !p.openContainer(lockerWindow, func() error { return p.game.UseAt(pos, sprite, lockerWindow) }) {
			return false
		}
	}
	locker := p.game.V.Containers[lockerWindow]
	if locker == nil {
		return false
	}
	for i, item := range locker.Items {
		t := itemType(p.r.catalog, item.ClientID)
		if t != nil && t.ID == uint16(enums.ITEM_DEPOT) {
			return p.openContainer(depotWindow, func() error {
				return p.game.UseItem(testclient.ContainerPos(lockerWindow, i), item.ClientID, int8(i), depotWindow)
			}) && p.game.V.Containers[depotWindow] != nil
		}
	}
	return false
}

type depotSnapshot struct {
	container *testclient.Container
	items     stock
}

func (p *realPlayer) depotStockDelta() stock {
	var delta stock
	for i, window := range [...]int{depotWindow, lockerWindow} {
		c := p.game.V.Containers[uint8(window)]
		last := p.depotStock[i]
		if c == nil {
			p.depotStock[i] = depotSnapshot{}
			continue
		}
		current := p.stock(window)
		if c == last.container && !maps.Equal(current, last.items) {
			if delta == nil {
				delta = make(stock)
			}
			delta.add(current.after(last.items), 1)
		}
		p.depotStock[i] = depotSnapshot{c, current}
	}
	return delta
}

func (p *realPlayer) depotObservable(m *depotMove) bool {
	windows := p.game.V.Containers
	return windows[bagWindow] != nil && windows[depotWindow] != nil && (!m.lockerOpen || windows[lockerWindow] != nil)
}

func (p *realPlayer) reconcileDepot(m *depotMove) {
	current := p.stock(bagWindow, depotWindow)
	if m.lockerOpen {
		current.add(p.stock(lockerWindow), 1)
	}
	delta := current.after(m.before)
	p.compare("depot", m.name, "combined backpack, depot and locker stock", delta, nil)
	p.merchantStock = p.carried()
	p.depotStockDelta()
}

func (p *realPlayer) inspectDepot() bool {
	if pending := p.depotReconcile; pending != nil {
		if !p.depotObservable(pending) {
			return false
		}
		p.reconcileDepot(pending)
		p.depotReconcile = nil
	}
	if delta := p.depotStockDelta(); len(delta) != 0 {
		p.compare("depot", "idle", "unexpected depot or locker stock change", delta, nil)
	}
	return true
}
