// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"time"

	"github.com/bitebait/otz/internal/enums"
)

const (
	lightInterval   = 10 * time.Second
	lightHourDelta  = 1440 * 10 / 3600
	lightLevelDay   = 250
	lightLevelNight = 40
	sunrise         = 430
	sunset          = 1305
)

func (g *Game) checkLight() {
	g.addEvent(lightInterval, g.checkLight)
	g.lightHour += lightHourDelta
	if g.lightHour > 1440 {
		g.lightHour -= 1440
	}
	const step = (lightLevelDay - lightLevelNight) / 30
	switch {
	case abs32(g.lightHour-sunrise) < 2*lightHourDelta:
		g.lightStep = step
	case abs32(g.lightHour-sunset) < 2*lightHourDelta:
		g.lightStep = -step
	}
	if g.lightStep == 0 {
		return
	}
	level := int32(g.lightLevel) + g.lightStep
	if level <= lightLevelNight || level >= lightLevelDay {
		level = max(lightLevelNight, min(lightLevelDay, level))
		g.lightStep = 0
	}
	g.lightLevel = uint32(level)
	light := g.WorldLight()
	for _, p := range g.playerOrder {
		if p.client == nil {
			continue
		}
		p.client.SendWorldLight(light)
		for _, viewer := range p.cast.viewers {
			viewer.client.SendWorldLight(light)
		}
	}
}

// InitialWorldTime is in game minutes and is also used while loading Lua libraries.
const InitialWorldTime int32 = sunrise + (sunset-sunrise)/2

// WorldTime returns game minutes.
func (g *Game) WorldTime() int32 {
	g.assertOnQueue("WorldTime")
	return g.lightHour
}

// WorldLight returns the current ambient light level and color.
func (g *Game) WorldLight() enums.LightInfo {
	return enums.LightInfo{Level: g.lightLevel, Color: 0xD7}
}
