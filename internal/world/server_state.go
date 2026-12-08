// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/tools"
)

type waitEntry struct {
	ip       uint32
	name     string
	premium  bool
	deadline int64 // Millisecond game clock.
}

func waitRetry(slot uint32) uint8 {
	switch {
	case slot < 5:
		return 5
	case slot < 10:
		return 10
	case slot < 20:
		return 20
	case slot < 50:
		return 60
	default:
		return 120
	}
}

func (g *Game) loginCapacity() uint32 {
	if cfg := g.cfg(); cfg != nil {
		return uint32(cfg.Number(config.MaxPlayers))
	}
	return 1000
}

func (g *Game) waitForLogin(p *Player, ip uint32) (uint32, uint8) {
	premium := p.IsPremium()
	bypass := p.HasFlag(enums.PlayerFlag_CanAlwaysLogin) || p.IsAccountManager() || premium && g.cfgBool(config.PremiumSkipWait)
	return g.waitForLoginProfile(p.name, ip, premium, bypass, 0)
}

func (g *Game) waitForLoginProfile(name string, ip uint32, premium, bypass bool, reserved uint32) (uint32, uint8) {
	maxPlayers, online := g.loginCapacity(), uint32(len(g.playerOrder))+reserved
	if bypass || len(g.waitingList) == 0 && online < maxPlayers {
		return 0, 0
	}
	now := g.now()
	g.waitingList = slices.DeleteFunc(g.waitingList, func(entry waitEntry) bool { return entry.deadline <= now })
	name = tools.AsLowerCaseString(name)
	for i, entry := range g.waitingList {
		if entry.ip != ip || entry.name != name {
			continue
		}
		slot := uint32(i + 1)
		if online+slot <= maxPlayers {
			g.waitingList = slices.Delete(g.waitingList, i, i+1)
			return 0, 0
		}
		retry := waitRetry(slot)
		g.waitingList[i].deadline = now + (int64(retry)+15)*1000
		return slot, retry
	}
	i := len(g.waitingList)
	if premium {
		for j, entry := range g.waitingList {
			if !entry.premium {
				i = j
				break
			}
		}
	}
	slot := uint32(i + 1)
	retry := waitRetry(slot)
	g.waitingList = slices.Insert(g.waitingList, i, waitEntry{
		ip: ip, name: name, premium: premium, deadline: now + (int64(retry)+15)*1000,
	})
	return slot, retry
}

var highscoreSkills = [...]string{
	"fist fighting", "club fighting", "sword fighting", "axe fighting",
	"distance fighting", "shielding", "fishing", "magic level", "level",
}

func (g *Game) reloadHighscores() {
	g.highscoreTime = g.nowSeconds()
	if g.Metadata != nil {
		for skill := range g.highscores {
			g.highscores[skill] = g.Metadata.Highscore(uint16(skill), g.cfgNum(config.HighscoresTop))
		}
	}
}

func (g *Game) checkHighscores() {
	g.reloadHighscores()
	if cfg := g.cfg(); cfg != nil && cfg.HighscoreIntervalMS() > 0 {
		g.addEvent(time.Duration(cfg.HighscoreIntervalMS())*time.Millisecond, g.checkHighscores)
	}
}

// HighscoreString returns the display text for the selected high-score category.
func (g *Game) HighscoreString(skill uint16) (string, bool) {
	g.assertOnQueue("HighscoreString")
	if int(skill) >= len(highscoreSkills) {
		return "", false
	}
	var out strings.Builder
	fmt.Fprintf(&out, "Highscore for %s\n\nRank Level - Player Name", highscoreSkills[skill])
	for i, entry := range g.highscores[skill] {
		fmt.Fprintf(&out, "\n%d.  %d  -  %s", i+1, entry.Value, entry.Name)
	}
	fmt.Fprintf(&out, "\n\nLast updated on:\n%s\n", time.Unix(g.highscoreTime, 0).Local().Format(time.ANSIC))
	return out.String(), true
}

// RefreshMap restores eligible map items on registered refresh tiles.
func (g *Game) RefreshMap() {
	g.assertOnQueue("RefreshMap")
	for _, tile := range g.refreshOrder {
		for _, item := range slices.Backward(slices.Clone(tile.DownItems())) {
			if item.tile == tile {
				g.internalRemoveItem(item, -1)
			}
		}
		g.cleanup()
		for _, original := range slices.Backward(g.refreshTiles[tile].List) {
			item := original.Clone()
			var remainder uint32
			var stack *Item
			if g.internalAddItem(cyl{t: tile}, item, indexWhereever, FLAG_NOLIMIT, &remainder, &stack) != enums.RET_NOERROR {
				g.warn(fmt.Sprintf("> WARNING: Could not refresh item: %d at position: %s", item.ID, tile.pos))
				continue
			}
			if item.UniqueID() != 0 {
				item.addUniqueThing()
			}
			g.startDecay(item)
		}
	}
}
