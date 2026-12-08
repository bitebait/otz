// SPDX-License-Identifier: GPL-3.0-or-later

package world

type loginUIDHooks struct {
	*recScripts
	items map[int32]*Item
}

func (h *loginUIDHooks) AddUniqueThing(it *Item) {
	if uid := it.UniqueID(); uid != 0 && h.items[uid] == nil {
		h.items[uid] = it
	}
}

func (h *loginUIDHooks) RemoveUniqueThing(it *Item) { delete(h.items, it.UniqueID()) }

func (h *loginUIDHooks) RemoveUniqueThingIfCurrent(it *Item) {
	if h.items[it.UniqueID()] == it {
		delete(h.items, it.UniqueID())
	}
}

type reconnectClient struct {
	recClient
	closing bool
}

func (c *reconnectClient) Closing() bool { return c.closing }
