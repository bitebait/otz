// SPDX-License-Identifier: GPL-3.0-or-later

package luavm

import (
	"errors"

	lua "github.com/yuin/gopher-lua"
)

// ErrorCode identifies an error reported by a Lua API function.
type ErrorCode int

const (
	ErrorPlayerNotFound ErrorCode = iota
	ErrorMonsterNotFound
	ErrorNpcNotFound
	ErrorCreatureNotFound
	ErrorItemNotFound
	ErrorThingNotFound
	ErrorTileNotFound
	ErrorHouseNotFound
	ErrorCombatNotFound
	ErrorConditionNotFound
	ErrorAreaNotFound
	ErrorContainerNotFound
	ErrorVariantNotFound
	ErrorVariantUnknown
	ErrorSpellNotFound
)

// GetError returns the Lua API message for an error code.
func GetError(code ErrorCode) string {
	switch code {
	case ErrorPlayerNotFound:
		return "Player not found"
	case ErrorMonsterNotFound:
		return "Monster not found"
	case ErrorNpcNotFound:
		return "NPC not found"
	case ErrorCreatureNotFound:
		return "Creature not found"
	case ErrorItemNotFound:
		return "Item not found"
	case ErrorThingNotFound:
		return "Thing not found"
	case ErrorTileNotFound:
		return "Tile not found"
	case ErrorHouseNotFound:
		return "House not found"
	case ErrorCombatNotFound:
		return "Combat not found"
	case ErrorConditionNotFound:
		return "Condition not found"
	case ErrorAreaNotFound:
		return "Area not found"
	case ErrorContainerNotFound:
		return "Container not found"
	case ErrorVariantNotFound:
		return "Variant not found"
	case ErrorVariantUnknown:
		return "Unknown variant type"
	case ErrorSpellNotFound:
		return "Spell not found"
	}
	return "Invalid error code!"
}

// ErrNotImplemented identifies a registered Lua API missing an implementation.
var ErrNotImplemented = errors.New("lua function not implemented")

// NotImplementedText formats an unsupported API error with the qualified function name.
func NotImplementedText(qualified string) string {
	return qualified + ": " + ErrNotImplemented.Error()
}

// NotImplemented returns a Lua function that raises an error naming the unsupported API.
func NotImplemented(qualified string) lua.LGFunction {
	return func(L *lua.LState) int {
		L.RaiseError("%s", NotImplementedText(qualified))
		return 0
	}
}
