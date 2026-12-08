// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !tfsdiff

package tools

func diffRange(int32, int32, Distribution) (int32, bool) { return 0, false }
