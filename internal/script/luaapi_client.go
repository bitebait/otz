// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/enums"
)

func (a *luaAPI) hasPlayerClient(L *lua.LState) int {
	return a.internalGetPlayerInfo(L, playerInfoClient)
}

func (a *luaAPI) isPlayerUsingOtclient(L *lua.LState) int {
	p, ok := a.env(L).getPlayerByUID(newPopper(L).uid()).(interface {
		OperatingSystem() enums.OperatingSystem
	})
	if !ok {
		return pushBool(L, false)
	}
	return pushBool(L, p.OperatingSystem() >= enums.CLIENTOS_OTCLIENT_LINUX)
}
