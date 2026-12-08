// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/tools"
)

// NpcOptions supplies XML and spell lookups, search paths, and the live name used during reload.
type NpcOptions struct {
	ReadXML XMLLoader
	DataDir string

	ModsDir string

	InstantSpellExists func(name string) bool

	LiveName string
}

// DefaultNpcOptions selects the conventional data and mods directories for NPC lookups.
func DefaultNpcOptions() NpcOptions { return NpcOptions{DataDir: "data/", ModsDir: "mods/"} }

func npcDir(d, def string) string {
	if d == "" {
		return def
	}
	if !strings.HasSuffix(d, "/") {
		d += "/"
	}
	return d
}

func (o NpcOptions) dataDir() string { return npcDir(o.DataDir, "data/") }
func (o NpcOptions) modsDir() string { return npcDir(o.ModsDir, "mods/") }

// NpcVoice defines what an NPC says, when it may speak, and how the message is delivered.
type NpcVoice struct {
	Text            string
	Interval        uint32
	Margin          uint32
	Type            enums.SpeakClasses
	RandomSpectator bool
}

// NpcParam pairs an XML parameter name with its script-facing value.
type NpcParam struct{ Key, Value string }

type npcLookFields uint8

const (
	npcLookPresent npcLookFields = 1 << iota
	npcLookType
	npcLookTypeEx
	npcLookHead
	npcLookBody
	npcLookLegs
	npcLookFeet
	npcLookAddons
)

// NpcRootAttribute identifies an NPC setting that was explicitly present in the root element.
type NpcRootAttribute uint8

const (
	NpcNameAttribute NpcRootAttribute = 1 << iota
	NpcNameDescriptionAttribute
	NpcHideNameAttribute
	NpcHideHealthAttribute
	NpcSkullAttribute
	NpcShieldAttribute
	NpcEmblemAttribute
	npcWalkableAttribute
)

// NpcType holds the parsed appearance, movement, scripts, and dialogue for an NPC.
type NpcType struct {
	key, file       string
	name            string
	nameDescription string
	rootAttributes  NpcRootAttribute
	script          string
	hideName        bool
	hideHealth      bool
	baseSpeed       uint32
	attackable      bool
	walkable        bool
	walkTicks       uint32
	floorChange     bool
	skull           enums.Skulls
	shield          enums.PartyShields
	emblem          enums.GuildEmblems
	health          int32
	healthMax       int32
	hasHealth       bool
	outfit          enums.Outfit
	lookFields      npcLookFields
	voices          []NpcVoice
	params          []NpcParam
	paramMap        map[string]string
	hasInteraction  bool
	talkRadius      int32
	idleTime        int32
	idleInterval    int32
	defaultPublic   bool
	responses       []NpcResponse
	itemLists       []NpcItemList
	hasBusyReply    bool
}

// Key returns the name used to index the NPC definition.
func (t *NpcType) Key() string { return t.key }

// File returns the source XML filename.
func (t *NpcType) File() string { return t.file }

// Name returns the displayed creature name.
func (t *NpcType) Name() string { return t.name }

// NameDescription returns the text used when describing the NPC.
func (t *NpcType) NameDescription() string { return t.nameDescription }

// HasRootAttribute reports whether any requested setting was explicitly defined on the root element.
func (t *NpcType) HasRootAttribute(attr NpcRootAttribute) bool { return t.rootAttributes&attr != 0 }

// Script returns the configured Lua script path.
func (t *NpcType) Script() string { return t.script }

// HasScript reports whether the definition names a Lua script.
func (t *NpcType) HasScript() bool { return t.script != "" }

// HideName reports whether the NPC is displayed without its overhead name label.
func (t *NpcType) HideName() bool { return t.hideName }

// HideHealth reports whether the NPC's health bar is hidden.
func (t *NpcType) HideHealth() bool { return t.hideHealth }

// BaseSpeed returns the movement speed before effects are applied.
func (t *NpcType) BaseSpeed() uint32 { return t.baseSpeed }

// Attackable reports whether the NPC can be attacked.
func (t *NpcType) Attackable() bool { return t.attackable }

// Walkable reports whether creatures can walk through the NPC.
func (t *NpcType) Walkable() bool { return t.walkable }

// WithPreviousWalkability preserves the previous setting when the new XML did not specify walkability.
func (t *NpcType) WithPreviousWalkability(previous *NpcType) *NpcType {
	if t.HasRootAttribute(npcWalkableAttribute) || previous == nil || t.walkable == previous.walkable {
		return t
	}
	def := *t
	def.walkable = previous.walkable
	return &def
}

// WalkTicks returns the idle walking interval in milliseconds.
func (t *NpcType) WalkTicks() uint32 { return t.walkTicks }

// FloorChange reports whether the NPC may use tiles that change floors.
func (t *NpcType) FloorChange() bool { return t.floorChange }

// Skull returns the NPC's configured skull marker.
func (t *NpcType) Skull() enums.Skulls { return t.skull }

// Shield returns the NPC's configured party shield marker.
func (t *NpcType) Shield() enums.PartyShields { return t.shield }

// Emblem returns the NPC's configured guild emblem marker.
func (t *NpcType) Emblem() enums.GuildEmblems { return t.emblem }

// Health returns the configured starting hit points.
func (t *NpcType) Health() int32 { return t.health }

// HealthMax returns the configured hit point limit.
func (t *NpcType) HealthMax() int32 { return t.healthMax }

// HasHealth reports whether the definition supplies health settings.
func (t *NpcType) HasHealth() bool { return t.hasHealth }

// Outfit returns the appearance held in the definition.
func (t *NpcType) Outfit() enums.Outfit { return t.outfit }

// ApplyOutfit overlays only explicitly configured appearance fields and reports whether a look was specified.
func (t *NpcType) ApplyOutfit(outfit enums.Outfit) (enums.Outfit, bool) {
	fields := t.lookFields
	if fields&npcLookType != 0 {
		outfit.LookType = t.outfit.LookType
	}
	if fields&npcLookTypeEx != 0 {
		outfit.LookTypeEx = t.outfit.LookTypeEx
	}
	if fields&npcLookHead != 0 {
		outfit.LookHead = t.outfit.LookHead
	}
	if fields&npcLookBody != 0 {
		outfit.LookBody = t.outfit.LookBody
	}
	if fields&npcLookLegs != 0 {
		outfit.LookLegs = t.outfit.LookLegs
	}
	if fields&npcLookFeet != 0 {
		outfit.LookFeet = t.outfit.LookFeet
	}
	if fields&npcLookAddons != 0 {
		outfit.LookAddons = t.outfit.LookAddons
	}
	return outfit, fields&npcLookPresent != 0
}

// Voices returns a copy of the configured idle speech entries in XML order.
func (t *NpcType) Voices() []NpcVoice { return append([]NpcVoice(nil), t.voices...) }

// Params returns an independent copy of the script parameters in definition order.
func (t *NpcType) Params() []NpcParam { return append([]NpcParam(nil), t.params...) }

// NumParams counts parameter entries, including repeated keys.
func (t *NpcType) NumParams() int { return len(t.params) }

// Param looks up a script parameter by its key and reports whether it is present.
func (t *NpcType) Param(key string) (string, bool) {
	v, ok := t.paramMap[key]
	return v, ok
}

// ParamMap returns an independent copy of the parameter lookup map.
func (t *NpcType) ParamMap() map[string]string {
	m := make(map[string]string, len(t.paramMap))
	for k, v := range t.paramMap {
		m[k] = v
	}
	return m
}

// HasInteraction reports whether the definition includes an interaction section.
func (t *NpcType) HasInteraction() bool { return t.hasInteraction }

// TalkRadius returns the distance limit for interaction with a player.
func (t *NpcType) TalkRadius() int32 { return t.talkRadius }

// IdleTime returns the configured conversation inactivity limit.
func (t *NpcType) IdleTime() int32 { return t.idleTime }

// IdleInterval returns the interval for idle interaction processing.
func (t *NpcType) IdleInterval() int32 { return t.idleInterval }

// DefaultPublic reports whether interactions default to public speech.
func (t *NpcType) DefaultPublic() bool { return t.defaultPublic }

// NpcFilePath prefers the data directory, then an existing definition in the mods directory.
func NpcFilePath(name string, opt NpcOptions) string {
	file := opt.dataDir() + "npc/" + name + ".xml"
	if !npcFileExists(file) {
		if tmp := opt.modsDir() + "npc/" + name + ".xml"; npcFileExists(tmp) {
			return tmp
		}
	}
	return file
}

func npcFileExists(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	f.Close()
	return true
}

// LoadNpcByName resolves the XML file location before loading a named NPC.
func LoadNpcByName(name string, opt NpcOptions) (*NpcType, []Warning, error) {
	return LoadNpc(NpcFilePath(name, opt), opt)
}

// LoadNpc reads one NPC definition, retaining warnings from XML and script resolution.
func LoadNpc(path string, opt NpcOptions) (*NpcType, []Warning, error) {
	w := warner{xml: opt.ReadXML}
	t, err := npcLoadFromXML(&w, path, opt)
	if err != nil {
		return nil, w.list, err
	}
	return t, w.list, nil
}

func npcLoadFromXML(w *warner, path string, opt NpcOptions) (*NpcType, error) {
	root, err := w.openDoc(path,
		"[Warning - Npc::loadFromXml] Cannot load npc file ("+path+").",
		"[Error - Npc::loadFromXml] Malformed npc file ("+path+").",
		"npc")
	if err != nil {
		return nil, err
	}

	t := &NpcType{
		key:           npcKey(path),
		file:          path,
		walkTicks:     1500,
		talkRadius:    2,
		idleInterval:  5 * 60,
		defaultPublic: true,
		health:        1000,
		healthMax:     1000,
		paramMap:      map[string]string{},
	}

	scriptFile := readNpcAttributes(w, t, root, opt.LiveName)
	readNpcNodes(w, t, root, opt)

	if t.idleInterval == 0 {
		w.warn("[Warning - Npc::loadFromXml] NPC Name: %s - idleinterval is zero (%s).", t.name, path)
	}
	t.script = npcResolveScript(scriptFile, opt)
	return t, nil
}

func readNpcAttributes(w *warner, t *NpcType, root *tools.XMLNode, liveName string) string {
	var scriptFile string
	if v, ok := root.ReadString("script"); ok {
		scriptFile = v
	}
	if v, ok := root.ReadString("name"); ok {
		t.name = v
		t.rootAttributes |= NpcNameAttribute
	}

	t.nameDescription = t.name
	if v, ok := root.ReadString("namedescription"); ok {
		t.nameDescription = v
		t.rootAttributes |= NpcNameDescriptionAttribute
	} else if v, ok := root.ReadString("nameDescription"); ok {
		t.nameDescription = v
		t.rootAttributes |= NpcNameDescriptionAttribute
	}

	if v, ok := root.ReadString("hidename"); ok {
		t.hideName = tools.BooleanString(v)
		t.rootAttributes |= NpcHideNameAttribute
	} else if v, ok := root.ReadString("hideName"); ok {
		t.hideName = tools.BooleanString(v)
		t.rootAttributes |= NpcHideNameAttribute
	}

	if v, ok := root.ReadString("hidehealth"); ok {
		t.hideHealth = tools.BooleanString(v)
		t.rootAttributes |= NpcHideHealthAttribute
	} else if v, ok := root.ReadString("hideHealth"); ok {
		t.hideHealth = tools.BooleanString(v)
		t.rootAttributes |= NpcHideHealthAttribute
	}

	t.baseSpeed = 110
	if v, ok := root.ReadInteger("speed"); ok {
		t.baseSpeed = uint32(v)
	}

	if v, ok := root.ReadString("attackable"); ok {
		t.attackable = tools.BooleanString(v)
	}
	if v, ok := root.ReadString("walkable"); ok {
		t.walkable = tools.BooleanString(v)
		t.rootAttributes |= npcWalkableAttribute
	}

	if _, ok := root.ReadInteger("autowalk"); ok {
		name := t.name
		if !t.HasRootAttribute(NpcNameAttribute) {
			name = liveName
		}
		w.warn("[Notice - Npc::Npc] NPC Name: %s - autowalk has been deprecated, use walkinterval.", name)
		t.walkTicks = 2000
	}
	if v, ok := root.ReadInteger("walkinterval"); ok {
		t.walkTicks = uint32(v)
	}

	if v, ok := root.ReadString("floorchange"); ok {
		t.floorChange = tools.BooleanString(v)
	}
	if v, ok := root.ReadString("skull"); ok {
		t.skull = tools.GetSkulls(v)
		t.rootAttributes |= NpcSkullAttribute
	}
	if v, ok := root.ReadString("shield"); ok {
		t.shield = tools.GetShields(v)
		t.rootAttributes |= NpcShieldAttribute
	}
	if v, ok := root.ReadString("emblem"); ok {
		t.emblem = tools.GetEmblems(v)
		t.rootAttributes |= NpcEmblemAttribute
	}
	return scriptFile
}

func readNpcNodes(w *warner, t *NpcType, root *tools.XMLNode, opt NpcOptions) {
	interaction := npcInteractionLoader{warner: w, npc: t, opt: opt}
	for _, p := range root.Children {
		switch {
		case p.NameIs("health"):
			t.hasHealth = true
			if v, ok := p.ReadInteger("now"); ok {
				t.health = v
			} else {
				t.health = 100
			}
			if v, ok := p.ReadInteger("max"); ok {
				t.healthMax = v
			} else {
				t.healthMax = 100
			}

		case p.NameIs("look"):
			readNpcLook(t, p)

		case p.NameIs("voices"):
			readNpcVoices(w, t, p)

		case p.NameIs("parameters"):
			readNpcParameters(t, p)

		case p.NameIs("interaction"):
			interaction.readInteraction(p)
		}
	}
}

func readNpcLook(t *NpcType, p *tools.XMLNode) {
	t.lookFields |= npcLookPresent
	if v, ok := p.ReadInteger("type"); ok {
		t.outfit.LookType = uint16(v)
		t.lookFields |= npcLookType
		if v, ok := p.ReadInteger("head"); ok {
			t.outfit.LookHead = uint8(v)
			t.lookFields |= npcLookHead
		}
		if v, ok := p.ReadInteger("body"); ok {
			t.outfit.LookBody = uint8(v)
			t.lookFields |= npcLookBody
		}
		if v, ok := p.ReadInteger("legs"); ok {
			t.outfit.LookLegs = uint8(v)
			t.lookFields |= npcLookLegs
		}
		if v, ok := p.ReadInteger("feet"); ok {
			t.outfit.LookFeet = uint8(v)
			t.lookFields |= npcLookFeet
		}
		if v, ok := p.ReadInteger("addons"); ok {
			t.outfit.LookAddons = uint8(v)
			t.lookFields |= npcLookAddons
		}
	} else if v, ok := p.ReadInteger("typeex"); ok {
		t.outfit.LookTypeEx = uint16(v)
		t.lookFields |= npcLookTypeEx
	}
}

func readNpcVoices(w *warner, t *NpcType, p *tools.XMLNode) {
	for _, q := range p.Children {
		if !q.NameIs("voice") {
			continue
		}
		text, ok := q.ReadString("text")
		if !ok {
			continue
		}
		voice := NpcVoice{Text: text, Interval: 60, Type: enums.SPEAK_SAY}
		if v, ok := q.ReadInteger("interval2"); ok {
			voice.Interval = uint32(v)
			if voice.Interval == 0 {
				w.warn("[Warning - Npc::loadFromXml] NPC Name: %s - interval2 is zero (%s:%d).", t.name, t.file, q.Line)
			}
		}
		if v, ok := q.ReadInteger("margin"); ok {
			voice.Margin = uint32(v)
		}
		if v, ok := q.ReadInteger("type"); ok {
			voice.Type = enums.SpeakClasses(v)
		} else if y, ok := q.ReadString("yell"); ok && tools.BooleanString(y) {
			voice.Type = enums.SPEAK_YELL
		}
		if v, ok := q.ReadString("randomspectator"); ok {
			voice.RandomSpectator = tools.BooleanString(v)
		} else if v, ok := q.ReadString("randomSpectator"); ok {
			voice.RandomSpectator = tools.BooleanString(v)
		}
		t.voices = append(t.voices, voice)
	}
}

func readNpcParameters(t *NpcType, p *tools.XMLNode) {
	for _, q := range p.Children {
		if !q.NameIs("parameter") {
			continue
		}
		key, ok := q.ReadString("key")
		if !ok {
			continue
		}
		value, ok := q.ReadString("value")
		if !ok {
			continue
		}
		t.params = append(t.params, NpcParam{Key: key, Value: value})
		t.paramMap[key] = value
	}
}

func (interaction *npcInteractionLoader) readInteraction(p *tools.XMLNode) {
	t := interaction.npc
	t.hasInteraction = true
	if v, ok := p.ReadInteger("talkradius"); ok {
		t.talkRadius = v
	}
	if v, ok := p.ReadInteger("idletime"); ok {
		t.idleTime = v
	}
	if v, ok := p.ReadInteger("idleinterval"); ok {
		t.idleInterval = v
	}
	if v, ok := p.ReadInteger("defaultpublic"); ok {
		t.defaultPublic = v != 0
	}
	t.responses = interaction.load(p.Children)
}

func npcResolveScript(scriptFile string, opt NpcOptions) string {
	if scriptFile == "" {
		return ""
	}
	data := opt.dataDir()
	scriptFile, _ = tools.ReplaceString(scriptFile, "|DATA|", data+"npc/scripts")
	scriptFile, _ = tools.ReplaceString(scriptFile, "|MODS|", opt.modsDir()+"npc")
	if !strings.Contains(scriptFile, "/") {
		scriptFile = data + "npc/scripts/" + scriptFile
	}
	return scriptFile
}

func npcKey(path string) string {
	_, base := filepath.Split(path)
	return strings.TrimSuffix(base, ".xml")
}

// NpcLoadFailure records a definition that could not be loaded during a directory scan.
type NpcLoadFailure struct {
	Key, File string
	Err       error
}

// NpcTypes holds loaded NPC definitions and the failures encountered during the scan.
type NpcTypes struct {
	byKey  map[string]*NpcType
	list   []*NpcType
	failed []NpcLoadFailure
}

// Get retrieves an NPC definition by its registry key.
func (s *NpcTypes) Get(key string) *NpcType { return s.byKey[key] }

// Len counts successfully loaded NPC definitions.
func (s *NpcTypes) Len() int { return len(s.list) }

// All returns a copy of the successfully loaded definitions in directory order.
func (s *NpcTypes) All() []*NpcType { return append([]*NpcType(nil), s.list...) }

// Failed returns a copy of the failures recorded during the directory scan.
func (s *NpcTypes) Failed() []NpcLoadFailure { return append([]NpcLoadFailure(nil), s.failed...) }

// LoadNpcs reads an NPC directory in filename order and collects per-definition failures.
func LoadNpcs(dir string, opt NpcOptions) (*NpcTypes, []Warning, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, fmt.Errorf("npcs: %w", err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })

	// Preserve the directory components already resolved by ReadDir.
	prefix := filepath.FromSlash(dir)
	if !os.IsPathSeparator(prefix[len(prefix)-1]) {
		prefix += string(filepath.Separator)
	}
	set := &NpcTypes{byKey: map[string]*NpcType{}}
	w := warner{xml: opt.ReadXML}
	for _, e := range entries {
		fname := e.Name()
		if !strings.HasSuffix(fname, ".xml") {
			continue
		}
		path := prefix + fname
		if e.IsDir() {
			continue
		}
		if e.Type()&os.ModeSymlink != 0 {
			if st, err := os.Stat(path); err != nil || st.IsDir() {
				continue
			}
		}
		t, err := npcLoadFromXML(&w, path, opt)
		if err != nil {
			set.failed = append(set.failed, NpcLoadFailure{Key: npcKey(path), File: path, Err: err})
			continue
		}
		set.byKey[t.key] = t
		set.list = append(set.list, t)
	}
	return set, w.list, nil
}
