// SPDX-License-Identifier: GPL-3.0-or-later

// Package luavm hosts Lua 5.1 script interfaces. Each VM has one owner goroutine.
package luavm

// MaxEnvDepth matches the 21 slots in LuaInterface::m_scriptEnv.
const MaxEnvDepth = 21
