// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
)

// AutoLootTalkAction handles the built-in autoloot command.
const AutoLootTalkAction = "!autoloot"

func init() {
	registerTalkNative("autoloot", func(g *Game, c *Creature, _, args string) bool {
		if !g.cfg().AutoLootEnabled() || c.player == nil || c.player.IsAccountManager() {
			return false
		}
		g.autoLootCommand(c.player, args)
		return true
	})
}

// ValidateAutoLootConfig must run after datapack item overrides and before binding listeners.
func (g *Game) ValidateAutoLootConfig() error {
	return g.validateAutoLootConfig(g.cfg().AutoLoot())
}

func (g *Game) validateAutoLootConfig(opts config.AutoLootOptions) error {
	if opts.Enabled {
		for _, id := range opts.MoneyIDs {
			if !g.hasAutoLootItem(id) {
				return fmt.Errorf("autoLootMoneyIds: item ID %d is absent from the catalog", id)
			}
		}
	}
	return nil
}

func (g *Game) hasAutoLootItem(id uint16) bool {
	if id == 0 || g.Items == nil {
		return false
	}
	item := g.Items.Element(uint32(id))
	if item == nil || item.ID != id {
		return false
	}
	if item.ClientID != 100 {
		return true
	}
	// OTB gaps share a placeholder with the default client ID and are omitted from ForEach.
	found := false
	g.Items.ForEach(func(candidate *items.ItemType) {
		found = found || candidate == item
	})
	return found
}

type autoLootState struct {
	enabled bool
	ids     []uint16
}

func readAutoLootState(p *Player, key uint32) (autoLootState, bool) {
	var state autoLootState
	raw, present := p.Storage(key)
	if !present {
		return state, true
	}
	mode, ids, found := strings.Cut(strings.TrimPrefix(raw, "al1|"), "|")
	if !strings.HasPrefix(raw, "al1|") || !found || (mode != "0" && mode != "1") || len(raw) > 255 {
		return state, false
	}
	state.enabled = mode == "1"
	if ids != "" {
		for field := range strings.SplitSeq(ids, ",") {
			id, err := strconv.ParseUint(field, 10, 16)
			if err != nil || id == 0 || len(state.ids) == 40 || slices.Contains(state.ids, uint16(id)) {
				return autoLootState{}, false
			}
			state.ids = append(state.ids, uint16(id))
		}
	}
	return state, true
}

func (s autoLootState) write(p *Player, key uint32) bool {
	mode := "0"
	if s.enabled {
		mode = "1"
	}
	return p.SetStorage(key, "al1|"+mode+"|"+autoLootIDs(s.ids))
}

func autoLootIDs(ids []uint16) string {
	var text strings.Builder
	for i, id := range ids {
		if i != 0 {
			text.WriteByte(',')
		}
		text.WriteString(strconv.FormatUint(uint64(id), 10))
	}
	return text.String()
}

func autoLootLimit(p *Player, opts config.AutoLootOptions) int {
	if p.IsPremium() {
		return opts.MaxItemsPremium
	}
	return opts.MaxItems
}

func (g *Game) autoLootPlayer(cid uint32) (*Player, config.AutoLootOptions, autoLootState, bool) {
	opts := g.cfg().AutoLoot()
	p := g.livePlayer(cid)
	if !opts.Enabled || p == nil || p.IsAccountManager() || g.validateAutoLootConfig(opts) != nil {
		return nil, opts, autoLootState{}, false
	}
	state, ok := readAutoLootState(p, opts.StorageKey)
	return p, opts, state, ok
}

// AutoLootGet returns the online player's autoloot settings.
func (g *Game) AutoLootGet(cid uint32) (enabled bool, ids []uint16, ok bool) {
	g.assertOnQueue("AutoLootGet")
	_, _, state, ok := g.autoLootPlayer(cid)
	return state.enabled, state.ids, ok
}

// AutoLootSetEnabled changes an online player's autoloot toggle.
func (g *Game) AutoLootSetEnabled(cid uint32, enabled bool) bool {
	g.assertOnQueue("AutoLootSetEnabled")
	p, opts, state, ok := g.autoLootPlayer(cid)
	if !ok {
		return false
	}
	if state.enabled == enabled {
		return true
	}
	state.enabled = enabled
	return state.write(p, opts.StorageKey)
}

// AutoLootAdd adds an item type to an online player's autoloot list.
func (g *Game) AutoLootAdd(cid uint32, id uint16) bool {
	g.assertOnQueue("AutoLootAdd")
	p, opts, state, ok := g.autoLootPlayer(cid)
	if !ok || id == 0 {
		return false
	}
	if slices.Contains(state.ids, id) {
		return true
	}
	if !g.hasAutoLootItem(id) || len(state.ids) >= autoLootLimit(p, opts) {
		return false
	}
	state.ids = append(state.ids, id)
	return state.write(p, opts.StorageKey)
}

// AutoLootRemove removes an item type from an online player's autoloot list.
func (g *Game) AutoLootRemove(cid uint32, id uint16) bool {
	g.assertOnQueue("AutoLootRemove")
	p, opts, state, ok := g.autoLootPlayer(cid)
	if !ok || id == 0 {
		return false
	}
	i := slices.Index(state.ids, id)
	if i < 0 {
		return true
	}
	state.ids = slices.Delete(state.ids, i, i+1)
	return state.write(p, opts.StorageKey)
}

// AutoLootGet returns the player's autoloot toggle and item list.
func (p *Player) AutoLootGet() (bool, []uint16, bool) {
	return p.g.AutoLootGet(p.id)
}

// AutoLootSetEnabled sets whether autoloot is enabled and preserves the configured list.
func (p *Player) AutoLootSetEnabled(enabled bool) bool {
	return p.g.AutoLootSetEnabled(p.id, enabled)
}

// AutoLootAdd adds an item type to the player's autoloot list.
func (p *Player) AutoLootAdd(id uint16) bool {
	return p.g.AutoLootAdd(p.id, id)
}

// AutoLootRemove removes an item type from the player's autoloot list.
func (p *Player) AutoLootRemove(id uint16) bool {
	return p.g.AutoLootRemove(p.id, id)
}

func (g *Game) autoLootCommand(p *Player, args string) {
	usage := "Usage: " + AutoLootTalkAction + " on|off|list|add <id>|remove <id>"
	message := usage
	fields := strings.Fields(args)
	switch {
	case len(fields) == 1 && fields[0] == "list":
		enabled, ids, ok := g.AutoLootGet(p.id)
		message = "AutoLoot is unavailable."
		if ok {
			mode := "off"
			if enabled {
				mode = "on"
			}
			message = "AutoLoot is " + mode + "."
			if len(ids) != 0 {
				message += " Items: " + autoLootIDs(ids) + "."
			}
		}
	case len(fields) == 1 && (fields[0] == "on" || fields[0] == "off"):
		message = "AutoLoot is unavailable."
		if g.AutoLootSetEnabled(p.id, fields[0] == "on") {
			message = "AutoLoot is " + fields[0] + "."
		}
	case len(fields) == 2 && (fields[0] == "add" || fields[0] == "remove"):
		id, err := strconv.ParseUint(fields[1], 10, 16)
		message = "AutoLoot could not update the item list."
		if err == nil {
			update := g.AutoLootAdd
			if fields[0] == "remove" {
				update = g.AutoLootRemove
			}
			if update(p.id, uint16(id)) {
				message = "AutoLoot item list updated."
			}
		}
	}
	p.SendTextMessage(enums.MSG_STATUS_CONSOLE_BLUE, message)
}

func (g *Game) collectAutoLoot(owner *Player, corpse *Item) {
	if corpse.IsRemoved() {
		return
	}
	p, opts, state, ok := g.autoLootPlayer(owner.id)
	if !ok || !state.enabled {
		return
	}
	ids := state.ids[:min(len(state.ids), autoLootLimit(p, opts))]
	queue := []*Item{corpse}
	for len(queue) != 0 {
		parent := queue[0]
		queue = queue[1:]
		for _, item := range slices.Clone(parent.Contents()) {
			if item.parentContainer() != parent {
				continue
			}
			if item.IsContainer() && len(item.Contents()) != 0 {
				queue = append(queue, item)
				continue
			}
			if slices.Contains(ids, item.ID) || slices.Contains(opts.MoneyIDs, item.ID) {
				g.moveAutoLootItem(p, parent, item)
			}
		}
	}
}

func (g *Game) moveAutoLootItem(p *Player, parent, item *Item) {
	for item.parentContainer() == parent {
		before := uint32(item.ItemCount())
		count := before
		if !p.hasCapacity(item, count) {
			// Splitting an attributed stack could duplicate unique attributes or decay state.
			if !item.IsStackable() || item.attrs.Len() != 0 {
				return
			}
			for count > 0 && !p.hasCapacity(item, count) {
				count--
			}
			if count == 0 {
				return
			}
		}
		// Resolve one inventory slot at a time so no remainder is lost on a full stack.
		index, flags := int32(indexWhereever), flagMoveLoot
		var stack *Item
		destination := p.playerQueryDestinationCount(&index, item, &stack, &flags, count)
		if index == indexWhereever {
			return
		}
		if stack != nil {
			count = min(count, 100-uint32(stack.ItemCount()))
		}
		g.moveItemResolved(&p.Creature, cyl{c: parent}, destination, item, index, count, flags, stack, nil)
		if uint32(item.ItemCount()) >= before {
			return
		}
	}
}
