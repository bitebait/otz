// SPDX-License-Identifier: GPL-3.0-or-later

//go:build tfsdiff

package world

import (
	"os"
	"strings"

	"github.com/bitebait/otz/internal/tools"
)

// Snapshot the mode with the shared RNG before scripts can change the environment.
var accountDiffRNGIsConstant = accountDiffRNGEnabled() && strings.HasPrefix(os.Getenv("TFS_DIFF_RNG"), "const:")

func (g *Game) accountRandRange(lo, hi int32) int32 {
	if accountDiffRNGEnabled() {
		return g.randRange(lo, hi)
	}
	return nativeAccountRandRange(lo, hi)
}

func accountDiffRNGEnabled() bool {
	rng, err := tools.DiffRNGFromEnv()
	return err == nil && rng.Enabled()
}

func accountDiffRNGConstant() bool { return accountDiffRNGIsConstant }
