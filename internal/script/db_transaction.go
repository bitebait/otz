// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"errors"
	"fmt"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/luavm"
)

type multiRevTransactions interface {
	TransBegin() error
	TransCommit() error
	TransRollback() error
}

type luaDBTransaction struct {
	session multiRevTransactions
	depth   int
}

func (a *luaAPI) dbTransBegin(L *lua.LState) int {
	session, ok := a.d.DB.(multiRevTransactions)
	if !ok {
		return luavm.NotImplemented("db.transBegin")(L)
	}
	a.env(L) // Open transactions only when a script environment can close them.
	if err := session.TransBegin(); err != nil {
		return pushBool(L, false)
	}
	a.d.luaTransaction = luaDBTransaction{session: session, depth: a.d.luaDepth()}
	return pushBool(L, true)
}

func (a *luaAPI) dbTransactionEnd(name string, op func(multiRevTransactions) error) lua.LGFunction {
	return func(L *lua.LState) int {
		session, ok := a.d.DB.(multiRevTransactions)
		if !ok {
			return luavm.NotImplemented(name)(L)
		}
		err := op(session)
		if state, ok := session.(interface{ InTransaction() bool }); err == nil || ok && !state.InTransaction() {
			a.d.luaTransaction = luaDBTransaction{}
			if a.d.PersistenceReleased != nil {
				a.d.PersistenceReleased()
			}
		}
		return pushBool(L, err == nil)
	}
}

func (d *Deps) luaDepth() int { return d.Stack.Depth() + d.inlineLuaDepth }

func (d *Deps) rollbackLuaTransaction() {
	var session interface{ TransRollback() error }
	tx := d.luaTransaction
	if tx.session != nil {
		// Nested callbacks may use the transaction owned by the outer environment.
		if tx.depth != d.luaDepth() {
			return
		}
		d.luaTransaction = luaDBTransaction{}
		session = tx.session
	} else if d.luaDepth() == 1 {
		session, _ = d.DB.(interface {
			InTransaction() bool
			TransRollback() error
		})
	}
	if session == nil {
		return
	}
	if state, ok := session.(interface{ InTransaction() bool }); ok && !state.InTransaction() {
		return
	}
	// A failed commit may already have closed the transaction.
	if err := session.TransRollback(); err != nil && !errors.Is(err, db.ErrTxScope) {
		d.log(fmt.Sprintf("[Error - Lua DB transaction] Rollback: %v\n", err))
	}
	if d.PersistenceReleased != nil {
		d.PersistenceReleased()
	}
}
