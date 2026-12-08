// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"strings"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/tools"
)

func registerBanAndDBAPI(a *luaAPI) {
	b := a.d.Binder
	_ = b.Set("", "isIpBanished", a.isIPBanished)
	_ = b.Set("", "isPlayerBanished", a.isPlayerBanished)
	_ = b.Set("", "isAccountBanished", a.isAccountBanished)
	_ = b.Set("", "doRemoveIpBanishment", a.doRemoveIPBanishment)
	_ = b.Set("", "doRemovePlayerBanishment", a.doRemovePlayerBanishment)
	_ = b.Set("", "doRemoveAccountBanishment", a.doRemoveAccountBanishment)
	_ = b.Set("", "doRemoveNotations", a.doRemoveNotations)
	_ = b.Set("", "doRemoveStatements", a.doRemoveStatements)
	_ = b.Set("", "getNotationsCount", a.getNotationsCount)
	_ = b.Set("", "getStatementsCount", a.getStatementsCount)
	_ = b.Set("", "getBanData", a.getBanData)
	_ = b.Set("", "getBanReason", a.getBanReason)
	_ = b.Set("", "getBanAction", a.getBanAction)
	_ = b.Set("", "getBanList", a.getBanList)
	_ = b.Set("db", "query", a.withDB("db.query", a.dbQuery))
	_ = b.Set("db", "storeQuery", a.withDB("db.storeQuery", a.dbStoreQuery))
	_ = b.Set("db", "escapeString", a.withDB("db.escapeString", a.dbEscapeString))
	_ = b.Set("db", "escapeBlob", a.withDB("db.escapeBlob", a.dbEscapeBlob))
	_ = b.Set("db", "lastInsertId", a.withDB("db.lastInsertId", a.dbLastInsertID))
	_ = b.Set("db", "stringComparer", a.withDB("db.stringComparer", a.dbStringComparer))
	_ = b.Set("db", "updateLimiter", a.withDB("db.updateLimiter", a.dbUpdateLimiter))
	_ = b.Set("result", "getDataInt", a.withDB("result.getDataInt", a.resultGetDataInt))
	_ = b.Set("result", "getDataLong", a.withDB("result.getDataLong", a.resultGetDataLong))
	_ = b.Set("result", "getDataString", a.withDB("result.getDataString", a.resultGetDataString))
	_ = b.Set("result", "getDataStream", a.withDB("result.getDataStream", a.resultGetDataStream))
	_ = b.Set("result", "next", a.withDB("result.next", a.resultNext))
	_ = b.Set("result", "free", a.withDB("result.free", a.resultFree))
}

func (a *luaAPI) withDB(name string, fn lua.LGFunction) lua.LGFunction {
	unavailable := a.d.Binder.stub(name)
	return func(L *lua.LState) int {
		if a.d.DB == nil {
			return unavailable(L)
		}
		return fn(L)
	}
}

func (a *luaAPI) moderation() ModerationStore { return a.d.CurrentModeration() }

func (a *luaAPI) isIPBanished(L *lua.LState) int {
	mask := persist.MaskAll
	params := L.GetTop()
	p := newPopper(L)
	if params > 1 {
		mask = uint32(p.number())
	}
	return pushBool(L, a.moderation().IsIPBanished(uint32(p.number()), mask))
}

func (a *luaAPI) isPlayerBanished(L *lua.LState) int {
	p := newPopper(L)
	typ := persist.PlayerBan(p.number())
	if luavm.IsNumber(p.top()) {
		return pushBool(L, a.moderation().IsPlayerBanished(uint32(p.number()), typ))
	}
	return pushBool(L, a.moderation().IsPlayerBanishedByName(p.str(), typ))
}

func (a *luaAPI) isAccountBanished(L *lua.LState) int {
	var playerID uint32
	params := L.GetTop()
	p := newPopper(L)
	if params > 1 {
		playerID = uint32(p.number())
	}
	return pushBool(L, a.moderation().IsAccountBanished(uint32(p.number()), playerID))
}

func (a *luaAPI) doRemoveIPBanishment(L *lua.LState) int {
	mask := persist.MaskAll
	params := L.GetTop()
	p := newPopper(L)
	if params > 1 {
		mask = uint32(p.number())
	}
	return pushBool(L, a.moderation().RemoveIPBanishment(uint32(p.number()), mask))
}

func (a *luaAPI) doRemovePlayerBanishment(L *lua.LState) int {
	p := newPopper(L)
	typ := persist.PlayerBan(p.number())
	if luavm.IsNumber(p.top()) {
		return pushBool(L, a.moderation().RemovePlayerBanishment(uint32(p.number()), typ))
	}
	return pushBool(L, a.moderation().RemovePlayerBanishmentByName(p.str(), typ))
}

func (a *luaAPI) doRemoveAccountBanishment(L *lua.LState) int {
	var playerID uint32
	params := L.GetTop()
	p := newPopper(L)
	if params > 1 {
		playerID = uint32(p.number())
	}
	return pushBool(L, a.moderation().RemoveAccountBanishment(uint32(p.number()), playerID))
}

func (a *luaAPI) doRemoveNotations(L *lua.LState) int {
	var playerID uint32
	params := L.GetTop()
	p := newPopper(L)
	if params > 1 {
		playerID = uint32(p.number())
	}
	return pushBool(L, a.moderation().RemoveNotations(uint32(p.number()), playerID))
}

func (a *luaAPI) doRemoveStatements(L *lua.LState) int {
	channel := int16(-1)
	params := L.GetTop()
	p := newPopper(L)
	if params > 1 {
		channel = int16(p.number())
	}
	if luavm.IsNumber(p.top()) {
		return pushBool(L, a.moderation().RemoveStatements(uint32(p.number()), channel))
	}
	return pushBool(L, a.moderation().RemoveStatementsByName(p.str(), channel))
}

func (a *luaAPI) getNotationsCount(L *lua.LState) int {
	var playerID uint32
	params := L.GetTop()
	p := newPopper(L)
	if params > 1 {
		playerID = uint32(p.number())
	}
	return pushNum(L, float64(a.moderation().GetNotationsCount(uint32(p.number()), playerID)))
}

func (a *luaAPI) getStatementsCount(L *lua.LState) int {
	channel := int16(-1)
	params := L.GetTop()
	p := newPopper(L)
	if params > 1 {
		channel = int16(p.number())
	}
	if luavm.IsNumber(p.top()) {
		return pushNum(L, float64(a.moderation().GetStatementsCount(uint32(p.number()), channel)))
	}
	return pushNum(L, float64(a.moderation().GetStatementsCountByName(p.str(), channel)))
}

func banTable(L *lua.LState, b persist.BanRecord) *lua.LTable {
	t := L.NewTable()
	setI32(t, "id", int64(b.ID))
	setI32(t, "type", int64(b.Type))
	setI32(t, "value", int64(b.Value))
	setI32(t, "param", int64(b.Param))
	setI32(t, "added", int64(b.Added))
	setI32(t, "expires", int64(b.Expires))
	setI32(t, "adminId", int64(b.AdminID))
	setI32(t, "reason", int64(b.Reason))
	setI32(t, "action", int64(b.Action))
	setStr(t, "comment", b.Comment)
	setStr(t, "statement", b.Statement)
	return t
}

func (a *luaAPI) getBanData(L *lua.LState) int {
	var tmp persist.BanRecord
	params := L.GetTop()
	p := newPopper(L)
	if params > 2 {
		tmp.Param = uint32(p.number())
	}
	if params > 1 {
		tmp.Type = persist.BanType(p.number())
	}
	tmp.Value = uint32(p.number())
	out, ok := a.moderation().GetBanData(tmp)
	if !ok {
		return pushBool(L, false)
	}
	L.Push(banTable(L, out))
	return 1
}

func (a *luaAPI) getBanReason(L *lua.LState) int {
	L.Push(lua.LString(tools.GetReason(int32(newPopper(L).number()))))
	return 1
}

func (a *luaAPI) getBanAction(L *lua.LState) int {
	ip := false
	params := L.GetTop()
	p := newPopper(L)
	if params > 1 {
		ip = p.number() != 0
	}
	L.Push(lua.LString(tools.GetAction(enums.ViolationAction(p.number()), ip)))
	return 1
}

// IOBan::getList receives the signed Lua parameter as uint32.
func (a *luaAPI) getBanList(L *lua.LState) int {
	var param int32
	var value uint32
	params := L.GetTop()
	p := newPopper(L)
	if params > 2 {
		param = int32(p.number())
	}
	if params > 1 {
		value = uint32(p.number())
	}
	bans := a.moderation().GetBanList(persist.BanType(p.number()), value, uint32(param))
	t := L.NewTable()
	for i, b := range bans {
		t.RawSetInt(i+1, banTable(L, b))
	}
	L.Push(t)
	return 1
}

func (a *luaAPI) dbStoreQuery(L *lua.LState) int {
	res, err := a.d.DB.StoreQuery(newPopper(L).str())
	if err != nil || res == nil {
		return pushBool(L, false)
	}
	return pushNum(L, float64(a.env(L).addResult(res)))
}

func (a *luaAPI) dbEscapeString(L *lua.LState) int {
	L.Push(lua.LString(a.d.DB.EscapeString(newPopper(L).str())))
	return 1
}

func (a *luaAPI) dbEscapeBlob(L *lua.LState) int {
	p := newPopper(L)
	length := uint32(p.number())
	s := p.str()
	switch {
	case uint64(length) > uint64(len(s))+1:
		return pushBool(L, false)
	case s == "" && a.d.DB.Engine() == db.EngineMySQL:
		L.Push(lua.LString(a.d.DB.EscapeBlob(nil)))
	case uint64(length) == uint64(len(s))+1:
		L.Push(lua.LString(a.d.DB.EscapeBlob(append([]byte(s), 0))))
	default:
		L.Push(lua.LString(a.d.DB.EscapeBlob([]byte(s[:length]))))
	}
	return 1
}

func (a *luaAPI) dbLastInsertID(L *lua.LState) int {
	return pushNum(L, float64(a.d.DB.LastInsertID()))
}

func (a *luaAPI) dbStringComparer(L *lua.LState) int {
	L.Push(lua.LString(a.d.DB.StringComparer()))
	return 1
}

func (a *luaAPI) dbUpdateLimiter(L *lua.LState) int {
	L.Push(lua.LString(a.d.DB.UpdateLimiter()))
	return 1
}

func (a *luaAPI) resultGetData(L *lua.LState, push func(L *lua.LState, r db.Result, col string) int) int {
	p := newPopper(L)
	col := p.str()
	res := a.env(L).getResultByID(uint32(p.number()))
	if res == nil {
		return pushBool(L, false)
	}
	return push(L, res, col)
}

func (a *luaAPI) resultGetDataInt(L *lua.LState) int {
	return a.resultGetData(L, func(L *lua.LState, r db.Result, col string) int {
		return pushNum(L, float64(int32(r.Int(col))))
	})
}

func (a *luaAPI) resultGetDataLong(L *lua.LState) int {
	return a.resultGetData(L, func(L *lua.LState, r db.Result, col string) int {
		return pushNum(L, float64(r.Int(col)))
	})
}

func (a *luaAPI) resultGetDataString(L *lua.LState) int {
	return a.resultGetData(L, func(L *lua.LState, r db.Result, col string) int {
		s, _, _ := strings.Cut(r.String(col), "\x00")
		L.Push(lua.LString(s))
		return 1
	})
}

func (a *luaAPI) resultGetDataStream(L *lua.LState) int {
	return a.resultGetData(L, func(L *lua.LState, r db.Result, col string) int {
		blob := r.Blob(col)
		if blob == nil {
			L.Push(lua.LNil)
		} else {
			L.Push(lua.LString(cString(string(blob))))
		}
		L.Push(lua.LNumber(len(blob)))
		return 2
	})
}

func (a *luaAPI) resultNext(L *lua.LState) int {
	res := a.env(L).getResultByID(uint32(newPopper(L).number()))
	if res == nil {
		return pushBool(L, false)
	}
	return pushBool(L, res.Next())
}

func (a *luaAPI) resultFree(L *lua.LState) int {
	id := uint32(newPopper(L).number())
	env := a.env(L)
	if env.getResultByID(id) == nil {
		return pushBool(L, false)
	}
	return pushBool(L, env.removeResult(id))
}

func (a *luaAPI) dbQuery(L *lua.LState) int {
	return pushBool(L, a.d.DB.Query(newPopper(L).str()) == nil)
}
