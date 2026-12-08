// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/tools"
)

func registerAdminAPI(a *luaAPI) {
	b := a.d.Binder
	_ = b.Set("", "getPlayerByGUID", a.getPlayerByGUID)
	_ = b.Set("", "getPlayersByAccountId", a.getPlayersByAccountID)
	_ = b.Set("", "getAccountByName", a.getAccountByName)
	_ = b.Set("", "getAccountByAccountId", a.getAccountByAccountID)
	_ = b.Set("", "doAddIpBanishment", a.doAddIPBanishment)
	_ = b.Set("", "doAddPlayerBanishment", a.doAddPlayerBanishment)
	_ = b.Set("", "doAddAccountBanishment", a.doAddAccountBanishment)
	_ = b.Set("", "doAddNotation", a.doAddNotation)
	_ = b.Set("", "doAddStatement", a.doAddStatement)
	_ = b.Set("", "getLogsDir", a.getLogsDir)
	_ = b.Set("", "getConfigFile", a.getConfigFile)
}

func (a *luaAPI) getPlayerByGUID(L *lua.LState) int {
	env := a.env(L)
	guid := newPopper(L).uid()
	if guid != 0 {
		for _, p := range a.d.EntityLookup.OnlinePlayers() {
			if !p.IsRemoved() && !p.LoggingOut() && p.GUID() == guid {
				return pushNum(L, float64(env.addThing(creatureThing(p))))
			}
		}
	}
	L.Push(lua.LNil)
	return 1
}

func (a *luaAPI) getPlayersByAccountID(L *lua.LState) int {
	accountID := newPopper(L).uid()
	return a.pushOnlinePlayers(L, func(p Player) bool {
		return !p.IsRemoved() && p.AccountID() == accountID
	})
}

func (a *luaAPI) getAccountByName(L *lua.LState) int {
	name := newPopper(L).str()
	if name != "" {
		folded := tools.AsLowerCaseString(name)
		for _, p := range a.d.EntityLookup.OnlinePlayers() {
			if !p.IsRemoved() && tools.AsLowerCaseString(p.Name()) == folded {
				L.Push(lua.LString(cString(p.AccountName())))
				return 1
			}
		}
	}
	var accountID uint32
	if st := a.d.Accounts; st != nil {
		accountID = st.GetAccountIDByName(name)
	}
	L.Push(lua.LString(cString(a.accountName(accountID))))
	return 1
}

func (a *luaAPI) getAccountByAccountID(L *lua.LState) int {
	L.Push(lua.LString(cString(a.accountName(newPopper(L).uid()))))
	return 1
}

func (a *luaAPI) accountName(id uint32) string {
	if id == 1 {
		return "1"
	}
	if st := a.d.Accounts; id != 0 && st != nil {
		return st.LoadAccount(id, true).Name
	}
	return ""
}

const defaultBanReason uint32 = 21

func popBanText(p *popper, beforeComment int) (comment string, admin uint32, statement string) {
	if p.i > beforeComment+2 {
		statement = p.str()
	}
	if p.i > beforeComment+1 {
		admin = p.uid()
	}
	if p.i > beforeComment {
		comment = p.str()
	}
	return
}

// banExpiry adds a config duration in seconds to a Unix timestamp in seconds.
func (a *luaAPI) banExpiry(key config.NumberKey) int64 {
	now := a.d.now().Unix()
	if cfg := a.d.cfg(); cfg != nil {
		now += int64(cfg.Number(key))
	}
	return now
}

func (a *luaAPI) doAddIPBanishment(L *lua.LState) int {
	st := a.d.Moderation
	if st == nil {
		return pushBool(L, false)
	}
	p := newPopper(L)
	comment, admin, statement := popBanText(p, 4)
	reason, mask := defaultBanReason, persist.MaskAll
	if p.i > 3 {
		reason = p.uid()
	}
	var expires int64
	if p.i > 2 {
		expires = p.number() // Unix timestamp in seconds.
	} else {
		expires = a.banExpiry(config.IpbanishmentLength)
	}
	if p.i > 1 {
		mask = p.uid()
	}
	return pushBool(L, st.AddIPBanishment(p.uid(), expires, reason, comment, admin, mask, statement))
}

func (a *luaAPI) doAddPlayerBanishment(L *lua.LState) int {
	st := a.d.Moderation
	if st == nil {
		return pushBool(L, false)
	}
	p := newPopper(L)
	comment, admin, statement := popBanText(p, 5)
	expires, reason := int64(-1), defaultBanReason
	action, banType := enums.ACTION_NAMELOCK, persist.PlayerBanLock
	if p.i > 4 {
		action = enums.ViolationAction(p.number())
	}
	if p.i > 3 {
		reason = p.uid()
	}
	if p.i > 2 {
		expires = p.number() // Unix timestamp in seconds. The default is −1.
	}
	if p.i > 1 {
		banType = persist.PlayerBan(p.number())
	}
	if luavm.IsNumber(p.top()) {
		return pushBool(L, st.AddPlayerBanishment(p.uid(), expires, reason, action, comment, admin, banType, statement))
	}
	return pushBool(L, st.AddPlayerBanishmentByName(p.str(), expires, reason, action, comment, admin, banType, statement))
}

func (a *luaAPI) doAddAccountBanishment(L *lua.LState) int {
	st := a.d.Moderation
	if st == nil {
		return pushBool(L, false)
	}
	p := newPopper(L)
	comment, admin, statement := popBanText(p, 5)
	reason, action := defaultBanReason, enums.ACTION_BANISHMENT
	if p.i > 4 {
		action = enums.ViolationAction(p.number())
	}
	if p.i > 3 {
		reason = p.uid()
	}
	var expires int64
	if p.i > 2 {
		expires = p.number() // Unix timestamp in seconds.
	} else {
		expires = a.banExpiry(config.BanLength)
	}
	var playerID uint32
	if p.i > 1 {
		playerID = p.uid()
	}
	return pushBool(L, st.AddAccountBanishment(p.uid(), expires, reason, action, comment, admin, playerID, statement))
}

func (a *luaAPI) doAddNotation(L *lua.LState) int {
	st := a.d.Moderation
	if st == nil {
		return pushBool(L, false)
	}
	p := newPopper(L)
	comment, admin, statement := popBanText(p, 3)
	reason := defaultBanReason
	if p.i > 2 {
		reason = p.uid()
	}
	var playerID uint32
	if p.i > 1 {
		playerID = p.uid()
	}
	return pushBool(L, st.AddNotation(p.uid(), reason, comment, admin, playerID, statement))
}

func (a *luaAPI) doAddStatement(L *lua.LState) int {
	st := a.d.Moderation
	if st == nil {
		return pushBool(L, false)
	}
	p := newPopper(L)
	comment, admin, statement := popBanText(p, 3)
	reason, channelID := defaultBanReason, int16(-1)
	if p.i > 2 {
		reason = p.uid()
	}
	if p.i > 1 {
		channelID = int16(p.number())
	}
	if luavm.IsNumber(p.top()) {
		return pushBool(L, st.AddStatement(p.uid(), reason, comment, admin, channelID, statement))
	}
	return pushBool(L, st.AddStatementByName(p.str(), reason, comment, admin, channelID, statement))
}

func (a *luaAPI) getLogsDir(L *lua.LState) int {
	return a.pushAdminConfigString(L, config.LogsDirectory)
}

func (a *luaAPI) getConfigFile(L *lua.LState) int {
	return a.pushAdminConfigString(L, config.ConfigFile)
}

func (a *luaAPI) pushAdminConfigString(L *lua.LState, key config.StringKey) int {
	var value string
	if cfg := a.d.cfg(); cfg != nil {
		value = cfg.String(key)
	}
	L.Push(lua.LString(cString(value)))
	return 1
}
