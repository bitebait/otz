// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !tfsdiff

package world

func (*Game) accountRandRange(lo, hi int32) int32 {
	return nativeAccountRandRange(lo, hi)
}

func accountDiffRNGEnabled() bool { return false }

func accountDiffRNGConstant() bool { return false }
