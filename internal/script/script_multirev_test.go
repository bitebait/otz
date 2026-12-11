// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"errors"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

func TestMultiRevBeforeDataLib(t *testing.T) {
	f := newFixture(t)
	f.write("data/lib/000-constant.lua", `
		assert(type(isInArray) == "function" and type(std.vahash) == "function")
		assert(isInArray({name = "Zero"}, "zero") and not db.connected())
		assert(CONST_PROP_MOVABLE == 6 and CONST_PROP_BLOCKINGANDNOTMOVABLE == 7)
		assert(STACKPOS_TOP_MOVABLE_ITEM_OR_CREATURE == 255 and RETURNVALUE_NOTMOVABLE == 10)
		assert(SKILL_FIRST == 0 and SKILL_LAST == 6 and SKILL__LAST == 8)
		assert(GUILD_MEMBER == 1 and GUILD_VICE == 2 and GUILD_LEADER == 3)
		assert(DATABASE_NONE == 0 and DATABASE_MYSQL == 1 and DATABASE_SQLITE == 2)
		assert(DATABASE_POSTGRESQL == 3 and DATABASE_ODBC == 4)
		checkedBeforeLib = true
		GUILD_MEMBER = 99
	`)
	f.write("data/lib/050-function.lua", `
		function isInArray(t, v) return t[1] == v end
	`)
	m := NewScriptManager(f.d)
	in := m.Actions.Interface()
	if !in.LoadBuffer(`
		assert(checkedBeforeLib and GUILD_MEMBER == 99)
		assert(isInArray({"x"}, "x") and not isInArray({a = "x"}, "x"))
	`) {
		t.Fatal(f.log.String())
	}
}

type multiRevTestHost struct {
	*fakeHost
	recipient, speaker uint32
	channel            uint16
	speakType          uint8
	message            string
	moved              uint32
	destination        position.Position
	maxNodes           uint16
	guid               uint32
	oldName, newName   string
}

func (h *multiRevTestHost) OpenChannel(pid uint32, channel uint16) bool {
	h.recipient, h.channel = pid, channel
	return true
}

func (h *multiRevTestHost) SteerCreature(cid uint32, dest position.Position, maxNodes uint16) bool {
	h.moved, h.destination, h.maxNodes = cid, dest, maxNodes
	return true
}

func (h *multiRevTestHost) ChannelList() []MultiRevChannel {
	return []MultiRevChannel{{ID: 9, Name: "Public", Flags: 10, Level: 11, Access: 12}}
}

func (h *multiRevTestHost) GroupIDs() []uint32 { return []uint32{2, 9} }

func (h *multiRevTestHost) ChangePlayerName(guid uint32, oldName, newName string) bool {
	h.guid, h.oldName, h.newName = guid, oldName, newName
	return true
}

func (h *multiRevTestHost) CreatureStorageList(uint32) []persist.StorageEntry {
	return []persist.StorageEntry{{Key: persist.NumericStorageKey(7), Value: "ignored"}, {Key: persist.NumericStorageKey(4294967295)}}
}

func (h *multiRevTestHost) CreatureChannelSay(target, source uint32, text string, speakType uint8, channel uint16) bool {
	h.recipient, h.speaker, h.message, h.speakType, h.channel = target, source, text, speakType, channel
	return true
}

func (h *multiRevTestHost) PlayerClientVersion(uint32) uint16   { return 860 }
func (h *multiRevTestHost) PlayerOperatingSystem(uint32) uint16 { return 10 }

func (h *multiRevTestHost) MonsterType(name string) (*datapack.MonsterType, bool) {
	return h.fakeHost.MonsterType(strings.ToLower(name))
}

type multiRevTestDB struct{ fakeDB }

func (*multiRevTestDB) Connected() bool               { return true }
func (*multiRevTestDB) TableExists(table string) bool { return table == "players" }
func (*multiRevTestDB) TransBegin() error             { return nil }
func (*multiRevTestDB) TransCommit() error            { return errors.New("commit") }
func (*multiRevTestDB) TransRollback() error          { return nil }

func TestMultiRevLuaBindings(t *testing.T) {
	w := newTestWorld(t)
	host := &multiRevTestHost{fakeHost: w.host}
	setTestPorts(w.d, host)
	w.d.OpenChannel = host.OpenChannel
	w.d.SteerCreature = host.SteerCreature
	w.d.ChannelList = host.ChannelList
	w.d.GroupIDs = host.GroupIDs
	w.d.ChangePlayerName = host.ChangePlayerName
	w.d.CreatureStorageList = host.CreatureStorageList
	w.d.CreatureChannelSay = host.CreatureChannelSay
	w.d.PlayerClientVersion = host.PlayerClientVersion
	w.d.PlayerOperatingSystem = host.PlayerOperatingSystem
	w.d.DB = &multiRevTestDB{}
	host.groups = map[uint32]*datapack.Group{2: {ID: 2, Name: "Two"}, 9: {ID: 9, Name: "Nine"}}
	vocations := w.d.Vocations.(*datapack.Vocations)
	host.vocations = map[uint32]*datapack.Vocation{}
	for _, id := range vocations.IDs() {
		host.vocations[id] = vocations.Get(id)
	}
	host.monsters = map[string]*datapack.MonsterType{"rat": {}}
	monster := host.add(newFakePlayer(0x40000001, "Rat", testPos))
	monster.isPlayer, monster.monster, monster.dir = false, true, position.NORTH
	w.loadSpells(t, `<spells>
		<instant name="Multi Rev" words="multi rev" level="1000" direction="1" script="cdata"><![CDATA[
			cast = {cid, var.pos.x, var.pos.y, var.pos.z}
			return true
		]]></instant>
		<instant name="Multi Rev False" words="multi rev false" script="cdata"><![CDATA[
			return false
		]]></instant>
	</spells>`)
	w.run(t, `
		assert(not isInArray({a = "x"}, "x"), "050-function.lua did not replace isInArray")
		local player, monster = 0x10000001, 0x40000001
		assert(doPlayerOpenChannel(player, 65545))
		assert(doSteerCreature(monster, {x = 33, y = 44, z = 7}))
		assert(doPlayerChangeName(919, "Old Name", "New Name"))
		local channels = getChannelList()
		assert(#channels == 1 and channels[1].id == 9 and channels[1].name == "Public")
		assert(channels[1].flags == 10 and channels[1].level == 11 and channels[1].access == 12)
		local groups, vocations = getGroupList(), getVocationList()
		assert(#groups == 2 and groups[1].name == "Two" and groups[2].id == 9)
		assert(vocations[1].id == 0 and vocations[2].name == "Sorcerer")
		local keys = getCreatureStorageList(monster)
		assert(#keys == 2 and keys[1] == "7" and keys[2] == "4294967295")
		doSetStorage(17, "a")
		doSetStorage(6, "b")
		assert(table.concat(getStorageList(), ",") == "6,17")
		assert(doSetStorage("06", "literal") and doSetStorage("-1", "literal"))
		assert(doSetStorage("6", "updated") and getStorage(6) == "updated")
		assert(table.concat(getStorageList(), ",") == "6,17,-1,06")
		assert(db.connected() and db.tableExists("players") and not db.tableExists("missing"))
		assert(db.transBegin() and not db.transCommit() and db.transRollback())
		assert(isItemDoor(1210) and not isItemDoor(2148) and not isItemDoor(65536) and not isItemDoor(0))
		assert(existMonsterByName("RAT") and not existMonsterByName("missing"))
		assert(getPlayerClientVersion(player) == 860 and getPlayerOperatingSystem(player) == 10)
		assert(getHouseFromPosition == getHouseFromPos and getThingFromPosition == getThingFromPos)
		assert(hasCreatureCondition == getCreatureCondition and doSendPlayerExtendedOpcode == doPlayerSendExtendedOpcode)
		assert(type(isContainer) == "function" and type(doSendAnimatedText) == "function")
		assert(type(getHighscoreString) == "function" and type(doAddStatement) == "function")
		assert(doCreatureCastSpell(monster, "multi rev"))
		assert(not doCreatureCastSpell(monster, "Multi Rev False"))
	`)
	if host.recipient != w.p.ID() || host.channel != 9 ||
		host.moved != monster.ID() || host.destination != position.New(33, 44, 7) || host.maxNodes != 0 ||
		host.guid != 919 || host.oldName != "Old Name" || host.newName != "New Name" {
		t.Fatalf("port arguments: %+v", host)
	}
	if !w.m.Spells.Interface().LoadBuffer(`assert(cast[1] == 0x40000001 and cast[2] == 100 and cast[3] == 99 and cast[4] == 7)`) {
		t.Fatal(w.log.String())
	}
	log := w.run(t, `
		assert(doCreatureChannelSay(0x10000001, 0x40000001, "hello", 262, 65599))
		assert(not doCreatureChannelSay(0x40000001, 0x40000001, "", 1, 9))
		assert(not doCreatureChannelSay(0x10000001, 0, "", 1, 9))
		assert(not doPlayerOpenChannel(0, 9) and not getCreatureStorageList(0))
		assert(not getPlayerClientVersion(0) and not getPlayerOperatingSystem(0))
		assert(not doCreatureCastSpell(0x40000001, "missing"))
		assert(not getContainerItems(0))
		local bag = doCreateItemEx(1987)
		assert(doAddContainerItem(bag, 2148, 10))
		local contents = getContainerItems(bag)
		assert(#contents == 1 and contents[1].itemid == 2148 and contents[1].type == 10)
		assert(doItemSetActionId(bag, 123) and getThing(bag).actionid == 123)
		assert(doSetItemActionId(bag, 456) and getThing(bag).actionid == 456)
	`)
	for _, message := range []string{"Player not found", "Creature not found", "Spell not found", "Container not found"} {
		if !strings.Contains(log, message) {
			t.Errorf("missing Lua message: %q", message)
		}
	}
	if host.recipient != w.p.ID() || host.speaker != monster.ID() || host.message != "hello" || host.speakType != 6 || host.channel != 63 {
		t.Fatalf("speech arguments: %+v", host)
	}
}

func TestMultiRevXMLAliases(t *testing.T) {
	f := newFixture(t)
	m := NewScriptManager(f.d)
	parse := func(xml string, load func(*tools.XMLNode, string, bool) bool) {
		t.Helper()
		doc, err := tools.ParseXML("multirev.xml", []byte(xml))
		if err != nil {
			t.Fatal(err)
		}
		for _, node := range doc.Root.Children {
			if node.Type == tools.ElementNode && !load(node, "", false) {
				t.Fatalf("%s:%d: %s", node.Name, node.Line, f.log.String())
			}
		}
	}
	parse(`<actions>
		<action aid="21" script="cdata"><![CDATA[return true]]></action>
		<action actionid="22" aid="23" script="cdata"><![CDATA[return true]]></action>
	</actions>`, m.Actions.ParseEventNode)
	if m.Actions.ByActionID(21) == nil || m.Actions.ByActionID(22) == nil || m.Actions.ByActionID(23) != nil {
		t.Fatal("actions did not honor the aid alias or actionid precedence")
	}
	parse(`<movements>
		<movevent type="Equip" aid="21" slot="any" event="function" value="onEquipItem"/>
		<movevent type="Equip" actionid="22" aid="23" slot="wherever" event="function" value="onEquipItem"/>
	</movements>`, m.MoveEvents.ParseEventNode)
	for _, id := range []int32{21, 22} {
		list := m.MoveEvents.actionIDMap[id]
		if list == nil || list.moveEvent[MoveEventEquip][0].Slot() != items.SlotpWhereever {
			t.Fatalf("missing wildcard mask or aid for %d", id)
		}
	}
	if m.MoveEvents.actionIDMap[23] != nil || strings.Contains(f.log.String(), "Unknown slot type") {
		t.Fatal(f.log.String())
	}
	parse(`<creaturescripts>
		<event type="channeljoin" name="j" script="cdata"><![CDATA[return true]]></event>
		<event type="channelleave" name="l" script="cdata"><![CDATA[return true]]></event>
		<event type="mailreceive" name="r" script="cdata"><![CDATA[return true]]></event>
		<event type="mailsend" name="s" script="cdata"><![CDATA[return true]]></event>
	</creaturescripts>`, m.CreatureEvents.ParseEventNode)
	for name, want := range map[string]string{"j": "onJoinChannel", "l": "onLeaveChannel", "r": "onReceiveMail", "s": "onSendMail"} {
		if event := m.CreatureEvents.GetEventByName(name); event == nil || event.scriptEventName() != want {
			t.Errorf("%s did not register %s", name, want)
		}
	}
}
