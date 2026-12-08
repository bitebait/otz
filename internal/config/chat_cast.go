// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"fmt"
	"math"
	"strings"

	"github.com/yuin/gopher-lua"
)

// ChatCast holds broadcast chat policy, including moderation and viewer limits.
type ChatCast struct {
	ShadowMute           bool
	ExpBonusPercent      int
	MaxViewers           int
	StableModeration     bool
	ChatIntervalMS       int
	advertising          []string
	normalizeAdvertising bool
}

// ChatCast returns the broadcast chat policy with the current advertising normalization setting.
func (c *Config) ChatCast() ChatCast {
	if c == nil {
		return ChatCast{ShadowMute: true}
	}
	chat := c.chatCast
	chat.normalizeAdvertising = c.worldShield.AntiAdvertisingNormalize
	return chat
}

// BlocksSpeech reports whether the message matches a blocked advertising term.
func (c ChatCast) BlocksSpeech(text string) bool {
	return MatchesAdvertising(text, c.advertising, c.normalizeAdvertising)
}

func readChatCast(g *globalReader) (ChatCast, error) {
	c := ChatCast{ShadowMute: true}
	var filter bool
	for _, flag := range []struct {
		key  string
		into *bool
	}{
		{"antiAdvertising", &filter},
		{"castStableModeration", &c.StableModeration},
	} {
		if value := g.get(flag.key); value != lua.LNil {
			enabled, ok := value.(lua.LBool)
			if !ok {
				return c, fmt.Errorf("%s: expected a Lua boolean", flag.key)
			}
			*flag.into = bool(enabled)
		}
	}
	if filter {
		if value := g.get("antiAdvertisingShadowMute"); value != lua.LNil {
			enabled, ok := value.(lua.LBool)
			if !ok {
				return c, fmt.Errorf("antiAdvertisingShadowMute: expected a Lua boolean")
			}
			c.ShadowMute = bool(enabled)
		}
		if value := g.get("antiAdvertisingList"); value != lua.LNil {
			list, ok := value.(lua.LString)
			if !ok {
				return c, fmt.Errorf("antiAdvertisingList: expected a Lua string")
			}
			seen := map[string]bool{}
			for term := range strings.SplitSeq(string(list), ",") {
				term = strings.TrimSpace(lowerAdvertisingText(term))
				if term != "" && !seen[term] {
					seen[term] = true
					c.advertising = append(c.advertising, term)
				}
			}
		}
	}
	for _, limit := range []struct {
		key  string
		into *int
		max  int
	}{
		{"castExpBonusPercent", &c.ExpBonusPercent, 100},
		{"castMaxViewers", &c.MaxViewers, 255},
		{"castChatIntervalMs", &c.ChatIntervalMS, 60000},
	} {
		if value := g.get(limit.key); value != lua.LNil {
			num, ok := value.(lua.LNumber)
			n := float64(num)
			if !ok || n < 0 || n > float64(limit.max) || math.Trunc(n) != n {
				return c, fmt.Errorf("%s: expected a Lua integer from 0 to %d", limit.key, limit.max)
			}
			*limit.into = int(num)
		}
	}
	return c, nil
}
