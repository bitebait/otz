// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

// NpcResponseParam is a bit mask of conditions that select an NPC response.
type NpcResponseParam uint32

const (
	NpcRespondMale NpcResponseParam = 1 << iota
	NpcRespondFemale
	NpcRespondPZBlock
	NpcRespondLowMoney
	NpcRespondNoAmount
	NpcRespondLowAmount
	NpcRespondPremium
	NpcRespondDruid
	NpcRespondKnight
	NpcRespondPaladin
	NpcRespondSorcerer
	NpcRespondLowLevel
)

// NpcStorageComparison is how an NPC storage check compares the stored value.
type NpcStorageComparison uint8

const (
	NpcStorageLess NpcStorageComparison = iota
	NpcStorageLessOrEqual
	NpcStorageEqual
	NpcStorageNotEqual
	NpcStorageGreaterOrEqual
	NpcStorageGreater
)

// NpcActionKind is the action an NPC response runs.
type NpcActionKind uint8

const (
	NpcActionNone NpcActionKind = iota
	NpcActionSetTopic
	NpcActionSetLevel
	NpcActionSetPrice
	NpcActionSetBuyPrice
	NpcActionSetSellPrice
	NpcActionTakeMoney
	NpcActionGiveMoney
	NpcActionSellItem
	NpcActionBuyItem
	NpcActionGiveItem
	NpcActionTakeItem
	NpcActionSetAmount
	NpcActionSetItem
	NpcActionSetSubtype
	NpcActionSetEffect
	NpcActionSetSpell
	NpcActionSetListName
	NpcActionSetListPluralName
	NpcActionTeachSpell
	NpcActionUnteachSpell
	NpcActionSetStorage
	NpcActionTeleport
	NpcActionScript
	NpcActionScriptParam
	NpcActionAddQueue
	NpcActionSetIdle
)

// NpcAction carries the original signed operands and the string, including placeholders.
type NpcAction struct {
	Kind     NpcActionKind
	Line     int
	Key      int32
	IntValue int32
	StrValue string
	Pos      position.Position

	fromList  bool
	listIndex int
}

// NpcListItem holds a server item ID. Absent prices and subtype are -1 before materialization.
type NpcListItem struct {
	ItemID, Subtype, SellPrice, BuyPrice int32
	HasSubtype                           bool
	Keywords, Name, PluralName           string
}

// NpcItemList is the first definition of a list ID, in file order.
type NpcItemList struct {
	ID    string
	Items []NpcListItem
}

// NpcResponse is an ordered definition with alternatives, conditions and continuations.
type NpcResponse struct {
	XMLFile                 string
	Line                    int
	Inputs                  []string
	Event, Public, Function bool
	Topic, Focus, StorageID int32
	StorageComp             NpcStorageComparison
	StorageValue, KnowSpell string
	Params                  NpcResponseParam
	Output                  string
	B1, B2, B3              bool
	ListItems               []NpcListItem
	Actions                 []NpcAction
	SubResponses            []NpcResponse
}

// Responses returns a deep copy of the response tree in execution order.
func (t *NpcType) Responses() []NpcResponse { return cloneNpcResponses(t.responses, nil) }

// ItemLists returns copies of the named lists in declaration order.
func (t *NpcType) ItemLists() []NpcItemList {
	lists := slices.Clone(t.itemLists)
	for i := range lists {
		lists[i].Items = slices.Clone(lists[i].Items)
	}
	return lists
}

// HasBusyReply reports whether the dialogue defines a response for an NPC already in conversation.
func (t *NpcType) HasBusyReply() bool { return t.hasBusyReply }

// MaterializeResponses copies the response tree for an instance and resolves defaults from Items.
func (t *NpcType) MaterializeResponses(catalog *items.Catalog) []NpcResponse {
	return cloneNpcResponses(t.responses, catalog)
}

func cloneNpcResponses(responses []NpcResponse, catalog *items.Catalog) []NpcResponse {
	out := slices.Clone(responses)
	for i := range out {
		r := &out[i]
		r.Inputs = slices.Clone(r.Inputs)
		r.ListItems = slices.Clone(r.ListItems)
		r.Actions = slices.Clone(r.Actions)
		r.SubResponses = cloneNpcResponses(r.SubResponses, catalog)
		if catalog != nil {
			r.materializeItems(catalog)
		}
	}
	return out
}

// The Lua item list keeps the raw item name. listname and listpname actions can use names from the item catalog.
// name, while listname/listpname actions can use names from the catalog.
func (r *NpcResponse) materializeItems(catalog *items.Catalog) {
	for i := range r.ListItems {
		entry := &r.ListItems[i]
		if entry.HasSubtype {
			continue
		}
		if item := catalog.Get(entry.ItemID); item != nil {
			switch {
			case item.Stackable:
				entry.Subtype = 1
			case item.IsFluidContainer() || item.IsSplash():
				entry.Subtype = 0
			}
		}
	}
	for i := range r.Actions {
		action := &r.Actions[i]
		if !action.fromList {
			continue
		}
		entry := r.ListItems[action.listIndex]
		// Both name actions reuse the subtype action operand.
		action.IntValue = entry.Subtype
		if action.Kind == NpcActionSetSubtype {
			continue
		}
		item := catalog.Get(entry.ItemID)
		switch action.Kind {
		case NpcActionSetListName:
			if entry.Name == "" && item != nil && item.ID != 0 {
				action.StrValue = item.Article + " " + item.Name
			}
		case NpcActionSetListPluralName:
			if entry.PluralName == "" {
				// C++ reuses the action just used for the singular name.
				action.StrValue = entry.Name
				if item != nil && item.ID != 0 {
					action.StrValue = item.PluralName
				}
			}
		}
	}
}

type npcInteractionLoader struct {
	*warner
	npc            *NpcType
	opt            NpcOptions
	listIndex      map[string]int
	activeIncludes []os.FileInfo
}

func (l *npcInteractionLoader) load(nodes []*tools.XMLNode) []NpcResponse {
	return l.loadXML(l.npc.file, nodes)
}

func (l *npcInteractionLoader) loadXML(file string, nodes []*tools.XMLNode) []NpcResponse {
	var responses []NpcResponse
	for _, node := range nodes {
		switch node.Name {
		case "include":
			if file, ok := node.ReadString("file"); ok {
				responses = append(responses, l.include(file)...)
			}
		case "itemlist":
			l.readList(node)
		case "interact":
			responses = append(responses, l.readInteract(file, node)...)
		}
	}
	return responses
}

func (l *npcInteractionLoader) include(file string) []NpcResponse {
	path := l.opt.dataDir() + "npc/lib/" + file
	// A recursive include would exhaust the stack in the original.
	info, _ := os.Stat(path)
	if info != nil {
		for _, active := range l.activeIncludes {
			if os.SameFile(active, info) {
				l.warn("[Warning - Npc::loadInteraction] Cyclic interaction include (%s).", path)
				return nil
			}
		}
	}
	root, err := l.openDoc(path,
		"[Warning - Npc::loadInteraction] Cannot load interaction file ("+file+").",
		"[Error - Npc::loadInteraction] Malformed interaction file ("+file+").", "interaction")
	if err != nil {
		return nil
	}
	if info != nil {
		l.activeIncludes = append(l.activeIncludes, info)
		defer func() { l.activeIncludes = l.activeIncludes[:len(l.activeIncludes)-1] }()
	}
	return l.loadXML(path, root.Children)
}

func (l *npcInteractionLoader) readList(node *tools.XMLNode) {
	id, ok := node.ReadString("listid")
	if !ok {
		return
	}
	if _, exists := l.listIndex[id]; exists {
		l.warn("[Warning - Npc::loadInteraction] NPC Name: %s - Duplicate listId found: %s", l.npc.name, id)
		return
	}
	if l.listIndex == nil {
		l.listIndex = make(map[string]int)
	}
	l.listIndex[id] = len(l.npc.itemLists)
	list := NpcItemList{ID: id}
	for _, child := range node.Children {
		if !child.Is("item") {
			continue
		}
		id, ok := child.ReadInteger("id")
		if !ok {
			l.warn("[Warning - Npc::loadInteraction] NPC Name: %s - Missing list item itemId", l.npc.name)
			continue
		}
		keywords, ok := child.ReadString("keywords")
		if !ok {
			l.warn("[Warning - Npc::loadInteraction] NPC Name: %s - Missing list item keywords", l.npc.name)
			continue
		}
		entry := NpcListItem{ItemID: id, Keywords: keywords, Subtype: -1, SellPrice: -1, BuyPrice: -1}
		if v, ok := child.ReadInteger("subtype"); ok {
			entry.Subtype, entry.HasSubtype = v, true
		}
		if v, ok := child.ReadInteger("sellprice"); ok {
			entry.SellPrice = v
		}
		if v, ok := child.ReadInteger("buyprice"); ok {
			entry.BuyPrice = v
		}
		entry.Name, _ = child.ReadString("name")
		entry.PluralName, _ = child.ReadString("pname")
		list.Items = append(list.Items, entry)
	}
	l.npc.itemLists = append(l.npc.itemLists, list)
}

var npcResponseParams = map[string]NpcResponseParam{
	"male": NpcRespondMale, "female": NpcRespondFemale, "pzblock": NpcRespondPZBlock,
	"lowmoney": NpcRespondLowMoney, "noamount": NpcRespondNoAmount, "lowamount": NpcRespondLowAmount,
	"premium": NpcRespondPremium, "druid": NpcRespondDruid, "knight": NpcRespondKnight,
	"paladin": NpcRespondPaladin, "sorcerer": NpcRespondSorcerer, "lowlevel": NpcRespondLowLevel,
}

func (l *npcInteractionLoader) readParams(node *tools.XMLNode) NpcResponseParam {
	var params NpcResponseParam
	if value, ok := node.ReadString("param"); ok {
		for _, part := range tools.ExplodeString(value, ";") {
			if p, ok := npcResponseParams[tools.AsLowerCaseString(part)]; ok {
				params |= p
			} else {
				l.warn("[Warning - Npc::loadParams] NPC Name: %s - Unknown param %s", l.npc.name, part)
			}
		}
	}
	return params
}

var npcStorageComparisons = map[string]NpcStorageComparison{
	"less": NpcStorageLess, "lessorequal": NpcStorageLessOrEqual, "equal": NpcStorageEqual,
	"notequal": NpcStorageNotEqual, "greaterorequal": NpcStorageGreaterOrEqual, "greater": NpcStorageGreater,
}

func (l *npcInteractionLoader) readInteract(file string, node *tools.XMLNode) []NpcResponse {
	prop := NpcResponse{
		XMLFile: file,
		Public:  l.npc.defaultPublic, Topic: -1, Focus: -1, StorageID: -1, StorageComp: NpcStorageEqual,
	}
	if v, ok := node.ReadString("keywords"); ok {
		prop.Inputs = []string{tools.AsLowerCaseString(v)}
	} else if v, ok := node.ReadString("event"); ok {
		event := tools.AsLowerCaseString(v)
		prop.Event = true
		prop.Inputs = []string{event}
		l.npc.hasBusyReply = l.npc.hasBusyReply || event == "onbusy"
	}
	if v, ok := node.ReadInteger("topic"); ok {
		prop.Topic = v
	}
	if v, ok := node.ReadInteger("focus"); ok {
		prop.Focus = v
	}
	if v, ok := node.ReadInteger("storageId"); ok {
		prop.StorageID = v
	}
	prop.StorageValue, _ = node.ReadString("storageValue")
	params := l.readParams(node)
	if v, ok := node.ReadString("storageComp"); ok {
		if comp, ok := npcStorageComparisons[tools.AsLowerCaseString(v)]; ok {
			prop.StorageComp = comp
		}
	}
	for _, child := range node.Children {
		if !child.Is("keywords") && !child.Is("list") {
			continue
		}
		for _, part := range child.Children {

			if part.Type == tools.CDataNode || !part.NameIs("text") {
				continue
			}
			value, ok := part.ReadContentString()
			if !ok {
				continue
			}
			if child.Is("keywords") {
				prop.Inputs = append(prop.Inputs, tools.AsLowerCaseString(value))
			} else if i, ok := l.listIndex[value]; ok {
				prop.ListItems = append(prop.ListItems, l.npc.itemLists[i].Items...)
			} else {
				l.warn("[Warning - Npc::loadInteraction] NPC Name: %s - Could not find a list id called: %s", l.npc.name, value)
			}
		}
	}

	var responses []NpcResponse
	// ResponseProperties is shared across sibling <response> nodes in C++.

	for _, child := range node.Children {
		if !child.Is("response") {
			continue
		}
		prop.Line = child.Line
		prop.Output = ""
		prop.Params = params | l.readParams(child)
		prop.KnowSpell, _ = child.ReadString("knowspell")
		if v, ok := child.ReadString("text"); ok {
			prop.Output, prop.Function = v, false
		} else if v, ok := child.ReadString("function"); ok {
			prop.Output, prop.Function = v, true
		}
		if v, ok := child.ReadInteger("public"); ok {
			prop.Public = v == 1
		}
		b1, _ := child.ReadInteger("b1")
		b2, _ := child.ReadInteger("b2")
		b3, _ := child.ReadInteger("b3")
		prop.B1, prop.B2, prop.B3 = b1 == 1, b2 == 1, b3 == 1
		prop.Actions = nil
		prop.SubResponses = nil
		for i, sub := range child.Children {
			switch sub.Name {
			case "action":
				if action := l.readAction(sub); action.Kind != NpcActionNone {
					prop.Actions = append(prop.Actions, action)
				}
			case "interact":
				if len(prop.SubResponses) == 0 {
					prop.SubResponses = l.loadXML(file, child.Children[i:])
				}
			}
		}
		responses = appendNpcResponse(responses, prop)
	}
	return responses
}

var npcActionKinds = map[string]NpcActionKind{
	"topic": NpcActionSetTopic, "level": NpcActionSetLevel, "price": NpcActionSetPrice,
	"takemoney": NpcActionTakeMoney, "givemoney": NpcActionGiveMoney, "sell": NpcActionSellItem,
	"buy": NpcActionBuyItem, "giveitem": NpcActionGiveItem, "takeitem": NpcActionTakeItem,
	"amount": NpcActionSetAmount, "item": NpcActionSetItem, "subtype": NpcActionSetSubtype,
	"effect": NpcActionSetEffect, "spell": NpcActionSetSpell, "listname": NpcActionSetListName,
	"listpname": NpcActionSetListPluralName, "teachspell": NpcActionTeachSpell,
	"unteachspell": NpcActionUnteachSpell, "storage": NpcActionSetStorage,
	"teleport": NpcActionTeleport, "script": NpcActionScript, "scriptparam": NpcActionScriptParam,
	"addqueue": NpcActionAddQueue, "idle": NpcActionSetIdle,
}

func (l *npcInteractionLoader) readAction(node *tools.XMLNode) NpcAction {
	name, ok := node.ReadString("name")
	if !ok {
		return NpcAction{}
	}
	kind, ok := npcActionKinds[tools.AsLowerCaseString(name)]
	if !ok {
		l.warn("[Warning - Npc::loadInteraction] Unknown action %s", name)
		return NpcAction{}
	}
	value, hasValue := node.ReadString("value")
	action := NpcAction{Kind: kind, Line: node.Line}
	action.Key, _ = node.ReadInteger("key")
	switch kind {
	case NpcActionSetStorage:
		if seconds, ok := node.ReadString("time"); ok {
			// A storage action with a time offset stores the load-time Unix timestamp plus that signed number of seconds.
			action.StrValue = strconv.FormatInt(time.Now().Unix()+int64(tools.Atoi(seconds)), 10)
			return action
		}
	case NpcActionScript:
		if !hasValue {
			hasValue = tools.ParseContentString(node.Children, &value)
		}
	}
	if !hasValue {
		return NpcAction{}
	}
	switch kind {
	case NpcActionSetTopic, NpcActionSetItem, NpcActionSetSubtype, NpcActionSetIdle:
		action.IntValue, _ = node.ReadInteger("value")
	case NpcActionSetPrice, NpcActionSetAmount, NpcActionSellItem, NpcActionBuyItem,
		NpcActionTakeMoney, NpcActionGiveMoney, NpcActionSetLevel, NpcActionGiveItem,
		NpcActionTakeItem, NpcActionAddQueue:
		action.StrValue, action.IntValue = value, tools.Atoi(value)
	case NpcActionSetEffect:
		action.IntValue = int32(tools.GetMagicEffect(value))
	case NpcActionTeleport:
		action.StrValue = value
		if coords := tools.ExplodeString(value, ";"); len(coords) >= 3 {
			// A teleport position uses uint16 on all three axes.
			action.Pos = position.New(uint16(tools.Atoi(coords[0])), uint16(tools.Atoi(coords[1])), uint16(tools.Atoi(coords[2])))
		}
	case NpcActionSetSpell, NpcActionTeachSpell, NpcActionUnteachSpell:
		action.StrValue = value
		if value != "|SPELL|" && l.opt.InstantSpellExists != nil && !l.opt.InstantSpellExists(value) {
			l.warn("[Warning - Npc::loadInteraction] NPC Name: %s - Could not find an instant spell called: %s", l.npc.name, value)
		}
	default:
		action.StrValue = value
	}
	return action
}

func appendNpcResponse(responses []NpcResponse, prop NpcResponse) []NpcResponse {
	hasList := slices.ContainsFunc(prop.Inputs, func(input string) bool {
		return strings.Contains(input, "|list|")
	})
	if !hasList || len(prop.ListItems) == 0 {
		return append(responses, prop)
	}
	for i, entry := range prop.ListItems {
		expanded := prop
		expanded.Inputs = slices.Clone(prop.Inputs)
		var prefix []NpcAction
		for j, input := range expanded.Inputs {
			replaced, ok := tools.ReplaceString(input, "|list|", entry.Keywords)
			if !ok {
				continue
			}
			expanded.Inputs[j] = replaced
			// Each shop-list alternative is inserted in front of the response, and the subtype action is inserted twice.
			// It snapshots a response after each alternative that contains |list|.
			subtype := NpcAction{Kind: NpcActionSetSubtype, IntValue: entry.Subtype, fromList: true, listIndex: i}
			prefix = append([]NpcAction{
				{Kind: NpcActionSetListPluralName, IntValue: entry.Subtype, StrValue: entry.PluralName, fromList: true, listIndex: i},
				{Kind: NpcActionSetListName, IntValue: entry.Subtype, StrValue: entry.Name, fromList: true, listIndex: i},
				subtype, subtype,
				{Kind: NpcActionSetBuyPrice, IntValue: entry.BuyPrice},
				{Kind: NpcActionSetSellPrice, IntValue: entry.SellPrice},
				{Kind: NpcActionSetItem, IntValue: entry.ItemID},
			}, prefix...)
			snapshot := expanded
			snapshot.Inputs = slices.Clone(expanded.Inputs)
			snapshot.Actions = slices.Concat(prefix, prop.Actions)
			responses = append(responses, snapshot)
		}
	}
	return responses
}
