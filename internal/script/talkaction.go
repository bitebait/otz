// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"sort"
	"strconv"
	"strings"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

// TalkActionFilter selects how speech is split into command words and parameters.
type TalkActionFilter int

const (
	TalkFilterQuotation TalkActionFilter = iota
	TalkFilterWord
	TalkFilterWordSpaced
	TalkFilterLast
)

// TalkAction describes a handler triggered by a player's speech.
type TalkAction struct {
	Event
	words        string
	functionName string
	filter       TalkActionFilter
	access       uint32
	channel      int32
	logged       bool
	hidden       bool
	sensitive    bool
	exceptions   []string
}

func newTalkAction(d *Deps, iface *luavm.Interface) *TalkAction {
	return &TalkAction{Event: newEvent(d, iface), filter: TalkFilterWord, channel: -1, sensitive: true}
}

func (t *TalkAction) clone() *TalkAction {
	c := *t
	c.exceptions = append([]string(nil), t.exceptions...)
	return &c
}

// Words returns the words that trigger the talk action.
func (t *TalkAction) Words() string { return t.words }

// FunctionName returns the name of the native handler configured for the talk action.
func (t *TalkAction) FunctionName() string { return t.functionName }

// Filter returns the rule used to split the command from its parameters.
func (t *TalkAction) Filter() TalkActionFilter { return t.filter }

// Access returns the minimum access level required to run the talk action.
func (t *TalkAction) Access() uint32 { return t.access }

// Channel returns the chat channel configured for the talk action.
func (t *TalkAction) Channel() int32 { return t.channel }

// IsLogged reports whether the talk action is configured to be logged.
func (t *TalkAction) IsLogged() bool { return t.logged }

// IsHidden reports whether the talk action is configured to hide the triggering speech.
func (t *TalkAction) IsHidden() bool { return t.hidden }

// IsSensitive reports whether the talk action matches its words case-sensitively.
func (t *TalkAction) IsSensitive() bool { return t.sensitive }

// Exceptions returns a copy of the talk action's configured exceptions.
func (t *TalkAction) Exceptions() []string { return append([]string(nil), t.exceptions...) }

func (t *TalkAction) scriptEventName() string   { return "onSay" }
func (t *TalkAction) scriptEventParams() string { return "cid, words, param, channel" }

func (t *TalkAction) configureEvent(p *tools.XMLNode) bool {
	if v, ok := p.ReadString("words"); ok {
		t.words = v
	} else if d, ok := p.ReadString("default"); !ok || !tools.BooleanString(d) {
		t.logf("[Error - TalkAction::configureEvent] No words for TalkAction.\n")
		return false
	}

	if v, ok := p.ReadString("filter"); ok {
		switch tools.AsLowerCaseString(v) {
		case "quotation":
			t.filter = TalkFilterQuotation
		case "word":
			t.filter = TalkFilterWord
		case "word-spaced":
			t.filter = TalkFilterWordSpaced
		default:
			t.logf("[Warning - TalkAction::configureEvent] Unknown filter for TalkAction: " + v + ", using default.\n")
		}
	}

	if v, ok := p.ReadInteger("access"); ok {
		t.access = uint32(v)
	}
	if v, ok := p.ReadInteger("channel"); ok {
		t.channel = v
	}
	if v, ok := p.ReadString("log"); ok {
		t.logged = tools.BooleanString(v)
	} else if v, ok := p.ReadString("logged"); ok {
		t.logged = tools.BooleanString(v)
	}
	if v, ok := p.ReadString("hide"); ok {
		t.hidden = tools.BooleanString(v)
	} else if v, ok := p.ReadString("hidden"); ok {
		t.hidden = tools.BooleanString(v)
	}
	if v, ok := p.ReadString("case-sensitive"); ok {
		t.sensitive = tools.BooleanString(v)
	} else if v, ok := p.ReadString("casesensitive"); ok {
		t.sensitive = tools.BooleanString(v)
	} else if v, ok := p.ReadString("sensitive"); ok {
		t.sensitive = tools.BooleanString(v)
	}
	if v, ok := p.ReadString("exception"); ok {
		t.exceptions = tools.ExplodeString(tools.AsLowerCaseString(v), ";")
	}
	return true
}

var talkFunctions = map[string]bool{
	"housebuy": true, "housesell": true, "housekick": true, "housedoorlist": true, "houseguestlist": true,
	"housesubownerlist": true, "guildjoin": true, "guildcreate": true, "thingproporties": true,
	"banishmentinfo": true, "diagnostics": true, "addskill": true, "ghost": true, "software": true,
}

func (t *TalkAction) loadFunction(functionName string) bool {
	t.functionName = tools.AsLowerCaseString(functionName)
	if !talkFunctions[t.functionName] {
		t.logf("[Warning - TalkAction::loadFunction] Function \"" + t.functionName + "\" does not exist.\n")
		return false
	}
	t.scripted = eventScriptFalse
	return true
}

// TalkActions registers talk actions and owns their Lua interface.
type TalkActions struct {
	baseEvents
	iface *luavm.Interface

	defaultTalkAction *TalkAction
	talksMap          map[string]*TalkAction
}

// NewTalkActions initializes the talk action registry and Lua interface.
func NewTalkActions(d *Deps) *TalkActions {
	t := &TalkActions{baseEvents: baseEvents{deps: d}, talksMap: map[string]*TalkAction{}}
	t.iface = d.newInterface("TalkAction Interface")
	t.iface.InitState()
	return t
}

// LoadFromXml loads talk actions from their XML definitions.
func (t *TalkActions) LoadFromXml() bool { return t.loadFromXml(t) }

// Reload reloads the talk action definitions and scripts.
func (t *TalkActions) Reload() bool { return t.reload(t) }

// ParseEventNode parses and registers a talk action from an XML node.
func (t *TalkActions) ParseEventNode(p *tools.XMLNode, scriptsPath string, override bool) bool {
	return parseEventNode(t, p, scriptsPath, override)
}

// Interface returns the Lua interface used by talk actions.
func (t *TalkActions) Interface() *luavm.Interface { return t.iface }

// Close clears the talk action registrations and closes the Lua interface.
func (t *TalkActions) Close() {
	clear(t.talksMap)
	t.defaultTalkAction = nil
	t.iface.Close()
}

// Count returns the number of talk actions indexed by their trigger words.
func (t *TalkActions) Count() int { return len(t.talksMap) }

// Default returns the talk action used when no registered command matches.
func (t *TalkActions) Default() *TalkAction { return t.defaultTalkAction }

// ByWords looks up a talk action by its registered trigger words.
func (t *TalkActions) ByWords(w string) *TalkAction { return t.talksMap[w] }

// Words returns the registered talk action triggers in sorted order.
func (t *TalkActions) Words() []string {
	out := make([]string, 0, len(t.talksMap))
	for w := range t.talksMap {
		out = append(out, w)
	}
	sort.Strings(out)
	return out
}

func (t *TalkActions) scriptBaseName() string { return "talkactions" }

func (t *TalkActions) clear() {
	t.talksMap = map[string]*TalkAction{}
	t.iface.ReInitState()
	t.defaultTalkAction = nil
}

func (t *TalkActions) getInterface() *luavm.Interface { return t.iface }

func (t *TalkActions) getEvent(nodeName string) event {
	if tools.AsLowerCaseString(nodeName) == "talkaction" {
		return newTalkAction(t.deps, t.iface)
	}
	return nil
}

func (t *TalkActions) registerEvent(ev event, p *tools.XMLNode, override bool) bool {
	talkAction, ok := ev.(*TalkAction)
	if !ok {
		return false
	}

	if v, ok := p.ReadString("default"); ok && tools.BooleanString(v) {
		switch {
		case t.defaultTalkAction == nil:
			talkAction.resources.retain()
			t.defaultTalkAction = talkAction
		case override:
			talkAction.resources.retain()
			t.defaultTalkAction.resources.release()
			t.defaultTalkAction = talkAction
		default:
			t.deps.log("[Warning - TalkAction::registerEvent] You cannot define more than one default talkAction.\n")
		}
		return true
	}

	sep, ok := p.ReadString("separator")
	if !ok || sep == "" {
		sep = ";"
	}
	for _, w := range tools.ExplodeString(talkAction.words, sep) {
		w = tools.TrimString(w)
		talkAction.words = w
		if t.deps.autoLootEnabled() && isAutoLootTalkCollision(w, talkAction.sensitive) {
			t.deps.log("[Warning - AutoLoot] Datapack talkaction \"" + w + "\" takes precedence over !autoloot.\n")
		}
		if _, dup := t.talksMap[w]; dup && !override {
			t.deps.log("[Warning - TalkAction::registerEvent] Duplicate registered talkaction with words: " + w + "\n")
			continue
		}
		bindEvent(t.talksMap, w, talkAction.clone())
	}
	return true
}

func (t *TalkAction) executeSay(cr Creature, words, param string, channel uint16, selector AuditSelector, source tools.NameSource) bool {
	param = tools.TrimString(param)
	return t.execEvent("TalkAction::executeSay", cr.Position(),
		func(env *scriptEnv) string {
			env.talkParam, env.talkSource = cString(param), source
			return "local cid = " + strconv.FormatUint(uint64(env.addThing(creatureThing(cr))), 10) + "\n" +
				"local words = " + addQuoted(words) + "\n" +
				"local param = " + addQuoted(param) + "\n" +
				"local channel = " + strconv.FormatUint(uint64(channel), 10) + "\n"
		},
		func(L *lua.LState, env *scriptEnv) int {
			env.talkParam, env.talkSource = cString(param), source
			L.Push(lua.LNumber(env.addThing(creatureThing(cr))))
			L.Push(lua.LString(cString(words)))
			L.Push(lua.LString(cString(param)))
			L.Push(lua.LNumber(channel))
			return 4
		}, selector)
}

func (t *TalkActions) onPlayerSay(cr Creature, channelID uint16, words string, ignoreAccess bool) bool {
	return t.onPlayerSayFrom(cr, channelID, words, ignoreAccess, tools.NameSourceInternal)
}

func (t *TalkActions) onPlayerSayFrom(cr Creature, channelID uint16, words string, ignoreAccess bool, source tools.NameSource) bool {
	cmd := [TalkFilterLast]string{words, words, words}
	var param [TalkFilterLast]string
	if loc := strings.Index(words, "\""); loc >= 0 {
		cmd[TalkFilterQuotation] = tools.TrimString(words[:loc])
		param[TalkFilterQuotation] = words[loc+1:]
	}
	if loc := strings.Index(words, " "); loc >= 0 {
		cmd[TalkFilterWord] = words[:loc]
		param[TalkFilterWord] = words[loc+1:]
		if sp := strings.Index(words[loc+1:], " "); sp >= 0 {
			sp += loc + 1
			cmd[TalkFilterWordSpaced] = words[:sp]
			param[TalkFilterWordSpaced] = words[sp+1:]
		}
	}

	autoLoot := cmd[TalkFilterWord] == world.AutoLootTalkAction && t.deps.autoLootEnabled()
	var talkAction *TalkAction
	selector := AuditSelector{Kind: "default"}
	for w, ta := range t.talksMap {
		if autoLoot && isAutoLootTalkCollision(w, ta.sensitive) {
			autoLoot = false
		}
		if talkAction != nil && w >= selector.Name {
			continue
		}
		c := cmd[ta.filter]
		if w == c || (!ta.sensitive && equalASCIIFold(w, c)) {
			talkAction = ta
			selector = AuditSelector{Kind: "words", Name: w}
		}
	}
	if talkAction == nil && autoLoot && t.deps.WorldAdmin != nil &&
		t.deps.WorldAdmin.TalkFunction("autoloot", cr, world.AutoLootTalkAction, param[TalkFilterWord]) {
		return true
	}
	if talkAction == nil && t.defaultTalkAction != nil {
		talkAction = t.defaultTalkAction
	}
	if talkAction == nil || (talkAction.channel != -1 && talkAction.channel != int32(channelID)) {
		return false
	}

	p := cr.AsPlayer()
	exception := false
	for _, e := range talkAction.exceptions {
		if e == tools.AsLowerCaseString(cr.Name()) {
			exception = true
			break
		}
	}
	if p != nil && ((!ignoreAccess && !exception && talkAction.access > uint32(p.Access())) || p.IsAccountManager()) {
		if p.HasCustomFlag(enums.PlayerCustomFlag_GamemasterPrivileges) {
			p.SendTextMessage(enums.MSG_STATUS_SMALL, "You cannot execute this talkaction.")
			return true
		}
		return false
	}

	if talkAction.logged {
		if p != nil {
			p.SendTextMessage(enums.MSG_STATUS_CONSOLE_RED, words)
		}
		if t.deps.EFile != nil {
			t.deps.EFile("talkactions/"+cr.Name()+".log", words, true)
		}
	}

	if talkAction.IsScripted() {
		return talkAction.executeSay(cr, cmd[talkAction.filter], param[talkAction.filter], channelID, selector, source)
	}
	if talkAction.functionName != "" && t.deps.WorldAdmin != nil {
		return auditNative(&talkAction.Event, selector, cr.Position(), func() bool {
			if admin, ok := t.deps.WorldAdmin.(TalkActionSourceHost); ok {
				return admin.TalkFunctionFrom(talkAction.functionName, cr, cmd[talkAction.filter], param[talkAction.filter], source)
			}
			return t.deps.WorldAdmin.TalkFunction(talkAction.functionName, cr, cmd[talkAction.filter], param[talkAction.filter])
		})
	}
	return false
}

func equalASCIIFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		x, y := a[i], b[i]
		if 'A' <= x && x <= 'Z' {
			x += 'a' - 'A'
		}
		if 'A' <= y && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}
