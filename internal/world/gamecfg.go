// SPDX-License-Identifier: GPL-3.0-or-later

package world

import "github.com/bitebait/otz/internal/config"

func (g *Game) cfg() *config.Config {
	if g.ConfigHolder != nil {
		return g.ConfigHolder.Load()
	}
	return g.Config
}

func (g *Game) cfgBool(k config.BoolKey) bool {
	c := g.cfg()
	return c != nil && c.Bool(k)
}

func (g *Game) cfgNum(k config.NumberKey) int32 {
	c := g.cfg()
	if c == nil {
		return 0
	}
	return c.Number(k)
}

func (g *Game) cfgDouble(k config.DoubleKey) float64 {
	c := g.cfg()
	if c == nil {
		return 1
	}
	return c.Double(k)
}
