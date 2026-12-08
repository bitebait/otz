// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !tfsdiff

package script

import lua "github.com/yuin/gopher-lua"

func registerDiffAPI(*lua.LState) {}
