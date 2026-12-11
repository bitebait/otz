// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"fmt"
	"maps"
	"math"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/persist"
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
func (h *Hooks) GlobalStorageValues() map[persist.StorageKey]string {
	return maps.Clone(h.d.runtime().storage)
}

// SnapshotGlobalStorage returns a copy of global script storage when it can be loaded successfully.
func (h *Hooks) SnapshotGlobalStorage() (map[persist.StorageKey]string, bool) {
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

func luaStorageKey(value lua.LValue) (persist.StorageKey, bool) {
	switch key := value.(type) {
	case lua.LNumber:
		n, ok := luaStorageNumber(key)
		if !ok {
			return "", false
		}
		return persist.NumericStorageKey(n), true
	case lua.LString:
		text := persist.StorageKey(key)
		return text, text.Valid()
	default:
		return "", false
	}
}

func luaStorageNumber(key lua.LNumber) (uint32, bool) {
	n := float64(key)
	if math.IsNaN(n) || n < -0x1p63 || n >= 0x1p63 {
		return 0, false
	}
	return uint32(int64(n)), true
}

func (d *Deps) getStorage(L *lua.LState) int {
	key, ok := luaStorageKey(L.Get(1))
	if !ok {
		return pushBool(L, false)
	}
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
	key, ok := luaStorageKey(L.Get(1))
	if !ok || L.GetTop() < 2 {
		return pushBool(L, false)
	}
	if _, numeric := key.Uint32(); !numeric && d.GlobalTextStorageDisabled {
		return pushBool(L, false)
	}
	storage := d.runtime().storage
	value := L.Get(2)
	if value == lua.LNil {
		delete(storage, key)
		if d.storageLoadFailed {
			if d.storagePendingDeletes == nil {
				d.storagePendingDeletes = make(map[persist.StorageKey]struct{})
			}
			d.storagePendingDeletes[key] = struct{}{}
		}
	} else {
		storage[key] = luavm.ToString(value)
		delete(d.storagePendingDeletes, key)
	}
	return pushBool(L, true)
}
