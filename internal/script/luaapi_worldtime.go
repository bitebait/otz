// SPDX-License-Identifier: GPL-3.0-or-later

package script

import lua "github.com/yuin/gopher-lua"

// WorldTimeHost exposes the game world's clock to scripts.
type WorldTimeHost interface {
	WorldTime() int32
}

// PlayerPartnerHost supplies the stored partner relationship for a player.
type PlayerPartnerHost interface {
	SetPlayerPartner(p Player, guid uint32)
}

func registerWorldTimePartnerAPI(a *luaAPI) {
	b := a.d.Binder
	if host := a.d.WorldTime; host != nil {
		_ = b.Set("", "getWorldTime", func(L *lua.LState) int {
			return pushNum(L, float64(host.WorldTime()))
		})
	}
	if host := a.d.PlayerPartner; host != nil {
		_ = b.Set("", "doPlayerSetPartner", func(L *lua.LState) int {
			args := newPopper(L)
			guid := args.uid() // GUID zero clears the partner.
			p := a.popPlayer(L, args, "luaDoPlayerSetPartner")
			if p == nil {
				return pushBool(L, false)
			}
			host.SetPlayerPartner(p, guid)
			return pushBool(L, true)
		})
	}
}
