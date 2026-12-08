// SPDX-License-Identifier: GPL-3.0-or-later

package world_test

import (
	"github.com/bitebait/otz/internal/script"
)

// The forced move has no actor and uses only the item MoveEvents bridge.
type moveTraceHost struct{ script.Host }
