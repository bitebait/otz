// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"github.com/bitebait/otz/internal/persist"
)

// Trade scenarios without house persistence fixtures assume a successful save.
func (*fakeStore) SaveHouse(persist.HouseRecord) bool { return true }
