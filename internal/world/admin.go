// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"math"
	"strings"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/tools"
)

// AdminBroadcast sends a server-wide message without a player sender.
func (g *Game) AdminBroadcast(text string) {
	g.assertOnQueue("AdminBroadcast")
	g.broadcastMessage(text, enums.MSG_STATUS_WARNING)
}

// AdminPayHouses processes house rent on the game queue.
func (g *Game) AdminPayHouses() {
	g.AdminPayHousesAsync(func(error) {})
}

// AdminPayHousesAsync reports the rent operation's result through done.
func (g *Game) AdminPayHousesAsync(done func(error)) {
	g.assertOnQueue("AdminPayHouses")
	g.requestRent(func(err error) {
		if err == nil && g.saves.globalRent && g.saves.globalRentFailed {
			g.finishGlobalSave()
		}
		done(err)
	})
}

// AdminReload requests the specified runtime data reload.
func (g *Game) AdminReload(kind int8) {
	g.assertOnQueue("AdminReload")
	g.reloadInfo(ReloadKind(kind), 0)
}

// AdminKick disconnects the named online player and reports whether they were found.
func (g *Game) AdminKick(name string) bool {
	g.assertOnQueue("AdminKick")
	player, ret := g.PlayerByNameWildcard(name)
	if ret != enums.RET_NOERROR {
		return false
	}
	id := player.ID()
	g.addEvent(schedulerMinTicks, func() { g.KickPlayer(id, false) })
	return true
}

// AdminSendMail parses administrative mail XML and reports parsing and delivery separately.
func (g *Game) AdminSendMail(xml string) (parsed, sent bool) {
	g.assertOnQueue("AdminSendMail")
	item, name, town, unique := g.createMail(xml)
	if item == nil {
		return false, false
	}
	online := g.PlayerByName(name) != nil
	if online || g.Players != nil {
		sent = g.PlayerMail(nil, name, town, item)
	}
	if item.isVirtual() {
		item.setWorldParent(nil, nil, nil)
		item.releaseContents()
	}
	if online {
		for _, child := range unique {
			if !child.IsRemoved() || (item.HasParent() && rootItem(child) == rootItem(item)) {
				child.addUniqueThing()
			}
		}
	}
	return true, sent
}

func (g *Game) createMail(xml string) (*Item, string, uint32, []*Item) {
	doc, err := tools.ParseXML("admin mail", []byte(xml))
	if err != nil || !doc.Root.Is("mail") {
		return nil, "", 0, nil
	}

	root := doc.Root
	name, _ := root.ReadString("to")
	var townID uint32
	if townName, ok := root.ReadString("town"); ok {
		town := g.Towns.ByName(townName)
		if town == nil {
			return nil, "", 0, nil
		}
		townID = town.ID()
	} else {
		store, ok := g.Directory.(adminMailStore)
		if !ok {
			return nil, "", 0, nil
		}
		townID, ok = store.DefaultTownByName(name)
		if !ok {
			return nil, "", 0, nil
		}
	}

	id, ok := root.ReadInteger64("id")
	if !ok {
		id = int64(enums.ITEM_PARCEL)
	}
	item := g.createAdminMailItem(id)
	if item == nil {
		return nil, "", 0, nil
	}
	var unique []*Item
	if item.IsContainer() {
		for _, child := range root.Children {
			if child.Type != tools.ElementNode {
				continue
			}
			if !g.loadAdminMailItem(child, item, &unique) {
				item.releaseContents()
				return nil, "", 0, nil
			}
		}
	}
	item.SetVirtualParent()
	return item, name, townID, unique
}

func (g *Game) createAdminMailItem(id int64) *Item {
	if id <= 0 || id > math.MaxUint16 {
		return nil
	}
	return g.CreateItem(uint16(id), 0)
}

func (g *Game) loadAdminMailItem(node *tools.XMLNode, parent *Item, unique *[]*Item) bool {
	if !node.Is("item") {
		return false
	}
	id, _ := node.ReadInteger64("id")
	item := g.createAdminMailItem(id)
	if item == nil {
		return false
	}
	if attrs, ok := node.ReadString("attributes"); ok {
		for _, attr := range strings.Split(attrs, ";") {
			fields := strings.Split(attr, ",")
			if len(fields) < 2 {
				continue
			}
			if n := tools.Atoi(fields[1]); n != 0 || fields[1] == "0" {
				item.Attributes().SetInt(fields[0], n)
			} else {
				item.Attributes().SetString(fields[0], fields[1])
			}
		}
	}
	if value, ok := adminMailInteger(node, "subtype", "subType"); ok {
		item.SetSubType(uint16(value))
	}
	if value, ok := adminMailInteger(node, "actionId", "actionid", "aid"); ok {
		item.SetActionID(value)
	}
	if value, ok := adminMailInteger(node, "uniqueId", "uniqueid", "uid"); ok && item.UniqueID() == 0 {
		item.setUniqueID(value, false)
		if value != 0 {
			*unique = append(*unique, item)
		}
	}
	if value, ok := node.ReadString("text"); ok {
		item.Attributes().SetString("text", value)
	}
	if item.IsContainer() {
		for _, child := range node.Children {
			if child.Is("item") && !g.loadAdminMailItem(child, item, unique) {
				break
			}
		}
	}
	parent.AddItem(item)
	return true
}

func adminMailInteger(node *tools.XMLNode, names ...string) (int32, bool) {
	for _, name := range names {
		if value, ok := node.ReadInteger(name); ok {
			return value, true
		}
	}
	return 0, false
}
