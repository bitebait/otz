// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"fmt"
	"maps"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/tools"
)

// LoadGlobalStorage reads persisted global script storage into the runtime.
func (h *Hooks) LoadGlobalStorage() bool {
	if h.d.storageLoadFailed {
		return false
	}
	if h.d.GlobalStorage == nil {
		return true
	}
	values, ok := h.d.GlobalStorage.LoadGlobalStorage()
	if !ok {
		// A later save must not replace rows that this process never loaded.
		h.d.storageLoadFailed = true
		h.d.log("> ERROR: Failed to load global storage!\n")
		return false
	}
	maps.Copy(h.d.runtime().storage, values)
	return true
}

// GlobalStorageValues returns a copy of the current global script storage.
func (h *Hooks) GlobalStorageValues() map[uint32]string {
	return maps.Clone(h.d.runtime().storage)
}

// SnapshotGlobalStorage returns a copy of global script storage when it can be loaded successfully.
func (h *Hooks) SnapshotGlobalStorage() (map[uint32]string, bool) {
	if !h.recoverGlobalStorage() {
		return nil, false
	}
	if cfg := h.d.cfg(); cfg != nil && !cfg.Bool(config.SaveGlobalStorage) || h.d.GlobalStorage == nil {
		return nil, false
	}
	return h.GlobalStorageValues(), true
}

// SaveGlobalStorage saves global script storage through the configured persistence interface.
func (h *Hooks) SaveGlobalStorage() bool {
	if !h.recoverGlobalStorage() {
		return false
	}
	if cfg := h.d.cfg(); cfg != nil && !cfg.Bool(config.SaveGlobalStorage) {
		return true
	}
	if h.d.GlobalStorage == nil {
		return true
	}
	return h.d.GlobalStorage.SaveGlobalStorage(h.d.runtime().storage)
}

func (h *Hooks) recoverGlobalStorage() bool {
	d := h.d
	if !d.storageLoadFailed {
		return true
	}

	storage := d.runtime().storage
	if d.GlobalStorage != nil {
		if values, ok := d.GlobalStorage.LoadGlobalStorage(); ok {
			for key, value := range values {
				_, updated := storage[key]
				_, removed := d.storagePendingDeletes[key]
				if !updated && !removed {
					storage[key] = value
				}
			}
			d.storageLoadFailed = false
			d.storagePendingDeletes = nil
			return true
		}
	}
	d.log(fmt.Sprintf("> ERROR: Skipped global storage save after a failed reload; %d keys have unpersisted changes.\n", len(storage)+len(d.storagePendingDeletes)))
	return false
}

func (d *Deps) getStorage(L *lua.LState) int {
	p := newPopper(L)
	key := p.uid() // Narrow the Lua storage key to uint32.
	value, ok := d.runtime().storage[key]
	if !ok {
		return pushNum(L, -1)
	}
	if n := tools.Atoi(value); n != 0 || value == "0" {
		return pushNum(L, float64(n))
	}
	L.Push(lua.LString(cString(value)))
	return 1
}

func (d *Deps) setStorage(L *lua.LState) int {
	p := newPopper(L)
	storage := d.runtime().storage
	if p.isNilTop() {
		p.discard()
		key := p.uid()
		delete(storage, key)
		if d.storageLoadFailed {
			if d.storagePendingDeletes == nil {
				d.storagePendingDeletes = make(map[uint32]struct{})
			}
			d.storagePendingDeletes[key] = struct{}{}
		}
	} else {
		value := p.str()
		key := p.uid()
		storage[key] = value
		delete(d.storagePendingDeletes, key)
	}
	return pushBool(L, true)
}
