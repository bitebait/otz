// SPDX-License-Identifier: GPL-3.0-or-later

package world

import "github.com/bitebait/otz/internal/tools"

type talkNativeFn func(g *Game, c *Creature, words, param string, source tools.NameSource) bool

var talkNatives = map[string]talkNativeFn{}

func registerTalkNative(name string, fn func(*Game, *Creature, string, string) bool) {
	registerNamedTalkNative(name, func(g *Game, c *Creature, words, param string, _ tools.NameSource) bool {
		return fn(g, c, words, param)
	})
}

func registerNamedTalkNative(name string, fn talkNativeFn) {
	name = tools.AsLowerCaseString(name)
	if _, dup := talkNatives[name]; dup {
		panic("world: talkaction nativa duplicada: " + name)
	}
	talkNatives[name] = fn
}

// TalkFunction dispatches a built-in talk action.
func (g *Game) TalkFunction(name string, c *Creature, words, param string) bool {
	return g.TalkFunctionFrom(name, c, words, param, tools.NameSourceInternal)
}

// TalkFunctionFrom dispatches a built-in talk action with the origin of its parameter.
func (g *Game) TalkFunctionFrom(name string, c *Creature, words, param string, source tools.NameSource) bool {
	g.assertOnQueue("TalkFunction")
	fn := talkNatives[tools.AsLowerCaseString(name)]
	if fn == nil || c == nil {
		return false
	}
	return fn(g, c, words, param, source)
}
