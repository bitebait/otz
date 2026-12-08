// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"strings"

	"github.com/bitebait/otz/internal/position"
)

// clockAt installs a controllable game clock and returns its time in milliseconds.
func clockAt(g *Game, start int64) *int64 {
	now := start
	g.Now = func() int64 { return now }
	return &now
}

func hexSlice(b []byte) string {
	var sb strings.Builder
	for _, v := range b {
		fmt.Fprintf(&sb, "%02x", v)
	}
	return sb.String()
}

var _ = position.Position{}
