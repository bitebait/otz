// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/otb"
	"github.com/bitebait/otz/internal/position"
)

// AttrType identifies a serialized item attribute.
type AttrType uint8

const (
	ATTR_END             AttrType = 0
	ATTR_TILE_FLAGS      AttrType = 3
	ATTR_ACTION_ID       AttrType = 4
	ATTR_UNIQUE_ID       AttrType = 5
	ATTR_TEXT            AttrType = 6
	ATTR_DESC            AttrType = 7
	ATTR_TELE_DEST       AttrType = 8
	ATTR_ITEM            AttrType = 9
	ATTR_DEPOT_ID        AttrType = 10
	ATTR_RUNE_CHARGES    AttrType = 12
	ATTR_HOUSEDOORID     AttrType = 14
	ATTR_COUNT           AttrType = 15
	ATTR_DURATION        AttrType = 16
	ATTR_DECAYING_STATE  AttrType = 17
	ATTR_WRITTENDATE     AttrType = 18
	ATTR_WRITTENBY       AttrType = 19
	ATTR_SLEEPERGUID     AttrType = 20
	ATTR_SLEEPSTART      AttrType = 21
	ATTR_CHARGES         AttrType = 22
	ATTR_CONTAINER_ITEMS AttrType = 23
	ATTR_NAME            AttrType = 30
	ATTR_PLURALNAME      AttrType = 31
	ATTR_ATTACK          AttrType = 33
	ATTR_EXTRAATTACK     AttrType = 34
	ATTR_DEFENSE         AttrType = 35
	ATTR_EXTRADEFENSE    AttrType = 36
	ATTR_ARMOR           AttrType = 37
	ATTR_ATTACKSPEED     AttrType = 38
	ATTR_HITCHANCE       AttrType = 39
	ATTR_SHOOTRANGE      AttrType = 40
	ATTR_ARTICLE         AttrType = 41
	ATTR_SCRIPTPROTECTED AttrType = 42
	ATTR_DUALWIELD       AttrType = 43
	ATTR_ATTRIBUTE_MAP   AttrType = 128
)

// AttrReadValue describes whether attribute decoding can continue.
type AttrReadValue uint8

const (
	ATTR_READ_CONTINUE AttrReadValue = iota
	ATTR_READ_ERROR
	ATTR_READ_END
)

// ItemDecayState tracks whether the item is scheduled to expire.
type ItemDecayState int32

const (
	DECAYING_FALSE ItemDecayState = iota
	DECAYING_TRUE
	DECAYING_PENDING
)

// ItemProperty identifies a property used by item and tile queries.
type ItemProperty uint8

const (
	BLOCKSOLID ItemProperty = iota
	HASHEIGHT
	BLOCKPROJECTILE
	BLOCKPATH
	ISVERTICAL
	ISHORIZONTAL
	MOVEABLE
	IMMOVABLEBLOCKSOLID
	IMMOVABLEBLOCKPATH
	IMMOVABLENOFIELDBLOCKPATH
	NOFIELDBLOCKPATH
	SUPPORTHANGABLE
)

type itemKind uint8

const (
	kindItem itemKind = iota
	kindDepot
	kindContainer
	kindTeleport
	kindMagicField
	kindDoor
	kindTrashHolder
	kindMailbox
	kindBed
)

// Item is an instance of an item type with runtime state and optional attributes.
type Item struct {
	attrs ItemAttributes
	ext   *itemExt
	g     *Game
	tile  *Tile

	ID    uint16
	count uint8
	kind  itemKind
	flags itemFlags
}

// CreateItem creates an item of the requested type and subtype.
func (g *Game) CreateItem(typ uint16, amount uint16) *Item {
	return g.createItem(typ, amount, nil)
}

func (g *Game) createItem(typ uint16, amount uint16, storage *mapLoadStorage) *Item {
	it := g.Items.Get(int32(typ))
	if it.Group == items.GroupDeprecated || it.ID == 0 {
		return nil
	}
	switch {
	case it.IsDepot():
		return g.newItem(typ, 0, kindDepot)
	case it.IsContainer():
		return g.newItem(typ, 0, kindContainer)
	case it.IsTeleport():
		return g.newItem(typ, amount, kindTeleport)
	case it.IsMagicField():
		return g.newItem(typ, amount, kindMagicField)
	case it.IsDoor():
		return g.newItem(typ, amount, kindDoor)
	case it.IsTrashHolder():
		return g.newItem(typ, amount, kindTrashHolder)
	case it.IsMailbox():
		return g.newItem(typ, amount, kindMailbox)
	case it.IsBed():
		return g.newItem(typ, amount, kindBed)
	case it.ID >= 2210 && it.ID <= 2212:
		typ -= 3
	case it.ID == 2215 || it.ID == 2216:
		typ -= 2
	case it.ID >= 2202 && it.ID <= 2206:
		typ -= 37
	case it.ID == 2640:
		typ = 6132
	case it.ID == 6301:
		typ = 6300
	}
	return g.newMapItem(typ, amount, storage)
}

// CreateItemRandomized creates an item using the catalog's randomization rules.
func (g *Game) CreateItemRandomized(typ uint16) *Item {
	return g.CreateItem(g.Items.Randomized(typ), 0)
}

func (g *Game) newItem(typ uint16, amount uint16, kind itemKind) *Item {
	return g.initItem(new(Item), typ, amount, kind)
}

func (g *Game) initItem(it *Item, typ uint16, amount uint16, kind itemKind) *Item {
	it.ID, it.kind, it.g = typ, kind, g
	switch kind {
	case kindContainer, kindDepot, kindTeleport, kindBed:
		it.ext = &itemExt{}
	}
	if kind == kindDepot {
		it.ext.depotLimit = 1000
	}
	if kind == kindBed {
		removeSleeper(it)
	}
	it.SetItemCount(1)
	it.setDefaultDuration()
	if kind == kindMagicField {
		it.ensureExt().createTime = g.now()
	}

	t := it.Type()
	switch kind {
	case kindContainer:
		it.ext.containerLimit = uint32(t.MaxItems)
	case kindDepot:
		it.ext.containerLimit = 30
	}
	if kind == kindTrashHolder {
		it.ensureExt().trashEffect = t.MagicEffect
	}
	switch {
	case t.IsFluidContainer() || t.IsSplash():
		it.SetFluidType(amount)
	case t.Stackable:
		if amount != 0 {
			it.SetItemCount(amount)
		} else if t.Charges != 0 {
			it.SetItemCount(uint16(t.Charges))
		}
	case t.Charges != 0:
		if amount != 0 {
			it.SetCharges(amount)
		} else {
			it.SetCharges(uint16(t.Charges))
		}
	}
	return it
}

// Clone copies an item and its contents into a separate item.
func (it *Item) Clone() *Item {
	tmp := it.g.CreateItem(it.ID, uint16(it.count))
	if tmp == nil {
		return nil
	}
	if it.attrs.Len() != 0 {
		tmp.attrs = it.attrs.clone()
	}
	if (it.kind == kindContainer || it.kind == kindDepot) && tmp.ext != nil {
		for _, child := range it.ext.contents {
			if c := child.Clone(); c != nil {
				tmp.AddItem(c)
				tmp.updateItemWeight(c.Weight())
			}
		}
	}
	if it.kind == kindTeleport && tmp.kind == kindTeleport && it.ext != nil {
		tmp.ext.dest = it.ext.dest
	}
	return tmp
}

// Type returns the catalog definition used by this item.
func (it *Item) Type() *items.ItemType { return it.g.Items.Get(int32(it.ID)) }

// IsRemoved reports whether the item is detached from the world. A virtual parent keeps it live.
func (it *Item) IsRemoved() bool {
	if it.tile != nil {
		return false
	}
	if parent := it.parentContainer(); parent != nil {
		return parent.IsRemoved()
	}
	if owner := it.parentPlayer(); owner != nil {
		return owner.IsRemoved()
	}
	return !it.isVirtual()
}

// SetVirtualParent assigns the temporary parent used for unattached items.
func (it *Item) SetVirtualParent() {
	if !hasParent(it) {
		it.setFlag(itemVirtual, true)
	}
}

// HasParent reports whether the item has an assigned parent.
func (it *Item) HasParent() bool { return hasParent(it) }

// Tile returns the tile containing the item, including through nested containers.
func (it *Item) Tile() *Tile {
	for p := it; p != nil; {
		if p.tile != nil {
			return p.tile
		}
		if parent := p.parentContainer(); parent != nil {
			p = parent
			continue
		}
		if owner := p.parentPlayer(); owner != nil {
			return owner.tile
		}
		break
	}
	return nil
}

// HoldingPlayer returns the player holding the item through inventory or a container.
func (it *Item) HoldingPlayer() *Player { return rootItem(it).parentPlayer() }

// Position returns the map position of the item's containing tile.
func (it *Item) Position() position.Position {
	if t := it.Tile(); t != nil {
		return t.pos
	}
	return position.New(0xFFFF, 0xFFFF, 0xFFFF)
}

// ItemCount returns the number of units in the item stack.
func (it *Item) ItemCount() uint16 { return uint16(it.count) }

// SetItemCount replaces the item's stack count.
func (it *Item) SetItemCount(n uint16) { it.count = uint8(n) }

// SubType returns the count, charges, or fluid type according to the item definition.
func (it *Item) SubType() uint16 {
	t := it.Type()
	if t.IsFluidContainer() || t.IsSplash() {
		return it.FluidType()
	}
	if t.Charges != 0 {
		return it.Charges()
	}
	return uint16(it.count)
}

// SetSubType sets the count, charges, or fluid type according to the item definition.
func (it *Item) SetSubType(n uint16) {
	t := it.Type()
	switch {
	case t.IsFluidContainer() || t.IsSplash():
		it.SetFluidType(n)
	case t.Charges != 0:
		it.SetCharges(n)
	default:
		it.count = uint8(n)
	}
}

// Attributes returns the item's attribute storage.
func (it *Item) Attributes() *ItemAttributes { return &it.attrs }

// SetActionID sets the identifier used to select item actions.
func (it *Item) SetActionID(aid int32) { it.attrs.SetInt("aid", aid) }

// ResetActionID clears the item's action identifier.
func (it *Item) ResetActionID() {
	if it.ActionID() != 0 {
		it.attrs.Erase("aid")
	}
}

// ActionID returns the item's action identifier.
func (it *Item) ActionID() int32 { v, _ := it.attrs.Int("aid"); return v }

// UniqueID returns the item's persistent unique identifier.
func (it *Item) UniqueID() int32 { v, _ := it.attrs.Int("uid"); return v }

// SetUniqueID associates a unique identifier with the item.
func (it *Item) SetUniqueID(uid int32) {
	it.setUniqueID(uid, true)
}

func (it *Item) setUniqueID(uid int32, publishUID bool) {
	if it.UniqueID() != 0 {
		return
	}
	it.attrs.SetInt("uid", uid)
	if publishUID {
		it.addUniqueThing()
	}
}

func (it *Item) addUniqueThing() {
	if s := it.g.Scripts; s != nil {
		s.AddUniqueThing(it)
	}
}

// Charges returns the number of remaining charges.
func (it *Item) Charges() uint16 {
	if v, ok := it.attrs.Int("charges"); ok && v >= 0 {
		return uint16(v)
	}
	return 0
}

// SetCharges replaces the item's remaining charges.
func (it *Item) SetCharges(n uint16) { it.attrs.SetInt("charges", int32(n)) }

// FluidType returns the fluid subtype stored on the item.
func (it *Item) FluidType() uint16 {
	if v, ok := it.attrs.Int("fluidtype"); ok && v >= 0 {
		return uint16(v)
	}
	return 0
}

// SetFluidType sets the item's fluid subtype.
func (it *Item) SetFluidType(n uint16) { it.attrs.SetInt("fluidtype", int32(n)) }

// Duration returns the remaining decay time in milliseconds.
func (it *Item) Duration() int32 { v, _ := it.attrs.Int("duration"); return v }

// SetDuration sets the remaining decay time in milliseconds.
func (it *Item) SetDuration(ms int32) { it.attrs.SetInt("duration", ms) }

// Decaying returns the item's decay scheduling state.
func (it *Item) Decaying() ItemDecayState {
	v, _ := it.attrs.Int("decaying")
	return ItemDecayState(v)
}

// SetDecaying changes the item's decay scheduling state.
func (it *Item) SetDecaying(s ItemDecayState) { it.attrs.SetInt("decaying", int32(s)) }

// DefaultDuration converts the catalog's decay time in seconds to milliseconds.
func (it *Item) DefaultDuration() uint32 { return it.Type().DecayTime * 1000 }

func (it *Item) setDefaultDuration() {
	if d := it.DefaultDuration(); d != 0 {
		it.SetDuration(int32(d))
	}
}

// IsLoadedFromMap reports whether the item originated in the map.
func (it *Item) IsLoadedFromMap() bool { return it.flags&itemLoadedFromMap != 0 }

// SetLoadedFromMap marks or unmarks the item as map-loaded.
func (it *Item) SetLoadedFromMap(v bool) { it.setFlag(itemLoadedFromMap, v) }

// IsMoveable reports whether the item type permits moving it.
func (it *Item) IsMoveable() bool { return it.Type().Moveable }

// IsGroundTile reports whether the item's type is ground.
func (it *Item) IsGroundTile() bool { return it.Type().IsGroundTile() }

// IsAlwaysOnTop reports whether the item belongs in the upper tile stack.
func (it *Item) IsAlwaysOnTop() bool { return it.Type().AlwaysOnTop }

// IsStackable reports whether multiple units can share an item stack.
func (it *Item) IsStackable() bool { return it.Type().Stackable }

// IsBlocking reports whether the item type is solid or the item is an impassable magic field.
func (it *Item) IsBlocking() bool {
	if it.kind == kindMagicField && it.isUnstepable() {
		return true
	}
	return it.Type().BlockSolid
}

func (it *Item) isUnstepable() bool {
	return it.ID == uint16(enums.ITEM_MAGICWALL_SAFE) || it.ID == uint16(enums.ITEM_WILDGROWTH_SAFE)
}

// FloorChange reports whether the item supports the specified floor transition.
func (it *Item) FloorChange(change int) bool {
	if change < 0 || change >= items.ChangeLast {
		return false
	}
	return it.Type().FloorChange[change]
}

// IsTeleport reports whether the item is a teleport.
func (it *Item) IsTeleport() bool { return it.kind == kindTeleport }

// IsMagicField reports whether the item is a magic field.
func (it *Item) IsMagicField() bool { return it.kind == kindMagicField }

// IsMailbox reports whether the item is a mailbox.
func (it *Item) IsMailbox() bool { return it.kind == kindMailbox }

// IsTrashHolder reports whether the item consumes discarded items.
func (it *Item) IsTrashHolder() bool { return it.kind == kindTrashHolder }

// IsBed reports whether the item is a bed.
func (it *Item) IsBed() bool { return it.kind == kindBed }

// IsDepot reports whether the item is a depot locker.
func (it *Item) IsDepot() bool { return it.kind == kindDepot }

// IsDoor reports whether the item is a door.
func (it *Item) IsDoor() bool { return it.kind == kindDoor }

func (it *Item) canRemove() bool {
	switch it.kind {
	case kindDepot:
		return false
	case kindBed:
		return it.bedHouse() != nil
	}
	return true
}

// IsContainer reports whether the item is a container or depot.
func (it *Item) IsContainer() bool { return it.kind == kindContainer || it.kind == kindDepot }

// ItemHasProperty uses the tile's properties when the item is the tile's ground.
func (g *Game) ItemHasProperty(it *Item, prop ItemProperty) bool {
	g.assertOnQueue("ItemHasProperty")
	if it == nil {
		return false
	}
	if tile := it.Tile(); tile != nil && tile.ground == it {
		return tile.hasProperty(prop)
	}
	return it.HasProperty(prop)
}

// HasProperty reports whether the item satisfies the requested property.
func (it *Item) HasProperty(prop ItemProperty) bool {
	t := it.Type()
	pinned := it.IsLoadedFromMap() && (it.UniqueID() != 0 || (it.ActionID() != 0 && it.IsContainer()))
	switch prop {
	case BLOCKSOLID:
		return t.BlockSolid
	case MOVEABLE:
		return t.Moveable && (!it.IsLoadedFromMap() || (it.UniqueID() == 0 &&
			(it.ActionID() == 0 || !it.IsContainer())))
	case HASHEIGHT:
		return t.HasHeight
	case BLOCKPROJECTILE:
		return t.BlockProjectile
	case BLOCKPATH:
		return t.BlockPathFind
	case ISVERTICAL:
		return t.IsVertical
	case ISHORIZONTAL:
		return t.IsHorizontal
	case IMMOVABLEBLOCKSOLID:
		return t.BlockSolid && (!t.Moveable || pinned)
	case IMMOVABLEBLOCKPATH:
		return t.BlockPathFind && (!t.Moveable || pinned)
	case SUPPORTHANGABLE:
		return t.IsHorizontal || t.IsVertical
	case IMMOVABLENOFIELDBLOCKPATH:
		return !t.IsMagicField() && t.BlockPathFind && (!t.Moveable || pinned)
	case NOFIELDBLOCKPATH:
		return !t.IsMagicField() && t.BlockPathFind
	}
	return false
}

// CanDecay reports whether this item is eligible for decay.
func (it *Item) CanDecay() bool {
	if it.IsRemoved() {
		return false
	}
	if it.IsLoadedFromMap() && (it.UniqueID() != 0 || (it.ActionID() != 0 && it.IsContainer())) {
		return false
	}
	t := it.Type()
	return t.DecayTo >= 0 && t.DecayTime != 0
}

// Weight returns the weight of the item and any contents.
func (it *Item) Weight() float64 {
	t := it.Type()
	w := float64(t.Weight)
	if t.Stackable {
		n := int32(it.count)
		if n < 1 {
			n = 1
		}
		w = float64(t.Weight * float32(n))
	}
	if it.ext != nil {
		w += it.ext.totalWeight
	}
	return w
}

// Contents returns the items held by this container.
func (it *Item) Contents() []*Item {
	if it.ext == nil {
		return nil
	}
	return it.ext.contents
}

func (it *Item) canReleaseContents() bool {
	return len(it.Contents()) != 0 && !it.HasParent() && !it.isVirtual() && it.ext.decayRefs == 0
}

func (it *Item) releaseContents() {
	if !it.HasParent() && !it.isVirtual() {
		it.g.releaseItemRaidRef(it)
	}
	if !it.canReleaseContents() {
		return
	}
	for _, child := range it.ext.contents {
		child.setWorldParent(nil, nil, nil)
		child.releaseContents()
	}
	it.ext.contents = nil
	it.ext.contentsPrefix = nil
	it.ext.totalWeight = 0
}

// SerializationCount returns the count used when writing container contents.
func (it *Item) SerializationCount() uint32 {
	if it.ext == nil {
		return 0
	}
	return it.ext.serializationCount
}

// AddItem inserts an item directly into this container.
func (it *Item) AddItem(child *Item) {
	it.ext.contentsPrefix = nil
	it.ext.contents = append(it.ext.contents, child)
	child.setWorldParent(nil, it, nil)
}

func (it *Item) internalAddThing(child *Item) {
	it.ext.prependContent(child)
	child.setWorldParent(nil, it, nil)
	it.updateItemWeight(child.Weight())
}

func (it *Item) updateItemWeight(diff float64) {
	for p := it; p != nil; p = p.parentContainer() {
		if p.ext != nil {
			p.ext.totalWeight += diff
		}
	}
}

const teleportDestSize = 5

func (it *Item) readAttr(attr AttrType, ps *otb.PropStream, publishUID bool) AttrReadValue {
	switch it.kind {
	case kindContainer, kindDepot:
		if attr == ATTR_CONTAINER_ITEMS {
			n, ok := ps.Long()
			if !ok {
				return ATTR_READ_ERROR
			}
			it.ext.serializationCount = n
			return ATTR_READ_END
		}
		if it.kind == kindDepot && attr == ATTR_DEPOT_ID {
			id, ok := ps.Short()
			if !ok {
				return ATTR_READ_ERROR
			}
			it.attrs.SetInt("depotid", int32(id))
			return ATTR_READ_CONTINUE
		}
	case kindTeleport:
		if attr == ATTR_TELE_DEST {
			b, ok := ps.Bytes(teleportDestSize)
			if !ok {
				return ATTR_READ_ERROR
			}
			it.ext.dest = position.New(uint16(b[0])|uint16(b[1])<<8, uint16(b[2])|uint16(b[3])<<8, uint16(b[4]))
			return ATTR_READ_CONTINUE
		}
	case kindDoor:
		if attr == ATTR_HOUSEDOORID {
			id, ok := ps.Byte()
			if !ok {
				return ATTR_READ_ERROR
			}
			it.SetDoorID(uint32(id))
			return ATTR_READ_CONTINUE
		}
	case kindBed:
		if attr == ATTR_SLEEPERGUID || attr == ATTR_SLEEPSTART {
			return it.readBedAttr(attr, ps)
		}
	}
	return it.readItemAttr(attr, ps, publishUID)
}

func (it *Item) readBedAttr(attr AttrType, ps *otb.PropStream) AttrReadValue {
	v, ok := ps.Long()
	if !ok {
		return ATTR_READ_ERROR
	}
	if attr == ATTR_SLEEPSTART {
		it.attrs.SetInt("sleepstart", int32(v))
	} else {
		if v != 0 {
			if name, found := it.g.bedSleeperName(v); found {
				it.attrs.SetString("description", name+" is sleeping there.")
				it.g.bedSleepers[v] = it
			}
		}
		it.ext.sleeper = v
	}
	return ATTR_READ_CONTINUE
}

func (it *Item) readItemAttr(attr AttrType, ps *otb.PropStream, publishUID bool) AttrReadValue {
	switch attr {
	case ATTR_ATTRIBUTE_MAP:
		return it.readAttributeMap(ps, publishUID)
	case ATTR_DEPOT_ID, ATTR_HOUSEDOORID, ATTR_TELE_DEST, ATTR_SLEEPERGUID, ATTR_SLEEPSTART, ATTR_CONTAINER_ITEMS:
		return skipDerivedItemAttr(attr, ps)
	default:
		return it.readLegacyItemAttr(attr, ps, publishUID)
	}
}

func skipDerivedItemAttr(attr AttrType, ps *otb.PropStream) AttrReadValue {
	var ok bool
	switch attr {
	case ATTR_DEPOT_ID:
		_, ok = ps.Short()
	case ATTR_HOUSEDOORID:
		_, ok = ps.Byte()
	case ATTR_TELE_DEST:
		_, ok = ps.Bytes(teleportDestSize)
	case ATTR_SLEEPERGUID, ATTR_SLEEPSTART:
		_, ok = ps.Long()
	case ATTR_CONTAINER_ITEMS:
		ps.Long()
		return ATTR_READ_ERROR
	}
	if !ok {
		return ATTR_READ_ERROR
	}
	return ATTR_READ_CONTINUE
}

func (it *Item) readAttributeMap(ps *otb.PropStream, publishUID bool) AttrReadValue {
	hadUID := it.attrs.HasInt("uid")
	ok := it.attrs.UnserializeMap(ps)
	if publishUID && !hadUID && it.attrs.HasInt("uid") {
		it.addUniqueThing()
	}
	if it.Decaying() != DECAYING_FALSE {
		it.SetDecaying(DECAYING_PENDING)
	}
	if ok {
		return ATTR_READ_CONTINUE
	}
	return ATTR_READ_ERROR
}

func (it *Item) readLegacyItemAttr(attr AttrType, ps *otb.PropStream, publishUID bool) AttrReadValue {
	u8 := func(f func(uint8)) AttrReadValue {
		v, ok := ps.Byte()
		if !ok {
			return ATTR_READ_ERROR
		}
		f(v)
		return ATTR_READ_CONTINUE
	}
	u16 := func(f func(uint16)) AttrReadValue {
		v, ok := ps.Short()
		if !ok {
			return ATTR_READ_ERROR
		}
		f(v)
		return ATTR_READ_CONTINUE
	}
	i32 := func(key string) AttrReadValue {
		v, ok := ps.Long()
		if !ok {
			return ATTR_READ_ERROR
		}
		it.attrs.SetInt(key, int32(v))
		return ATTR_READ_CONTINUE
	}
	str := func(key string) AttrReadValue {
		v, ok := ps.String()
		if !ok {
			return ATTR_READ_ERROR
		}
		it.attrs.SetString(key, v)
		return ATTR_READ_CONTINUE
	}

	switch attr {
	case ATTR_COUNT:
		return u8(func(v uint8) { it.SetSubType(uint16(v)) })
	case ATTR_ACTION_ID:
		return u16(func(v uint16) { it.attrs.SetInt("aid", int32(v)) })
	case ATTR_UNIQUE_ID:
		return u16(func(v uint16) { it.setUniqueID(int32(v), publishUID) })
	case ATTR_NAME:
		return str("name")
	case ATTR_PLURALNAME:
		return str("pluralname")
	case ATTR_ARTICLE:
		return str("article")
	case ATTR_ATTACK:
		return i32("attack")
	case ATTR_EXTRAATTACK:
		return i32("extraattack")
	case ATTR_DEFENSE:
		return i32("defense")
	case ATTR_EXTRADEFENSE:
		return i32("extradefense")
	case ATTR_ARMOR:
		return i32("armor")
	case ATTR_ATTACKSPEED:
		return i32("attackspeed")
	case ATTR_HITCHANCE:
		return i32("hitchance")
	case ATTR_SHOOTRANGE:
		return i32("shootrange")
	case ATTR_SCRIPTPROTECTED:
		return u8(func(v uint8) { it.attrs.SetBool("scriptprotected", v != 0) })
	case ATTR_DUALWIELD:
		return u8(func(v uint8) { it.attrs.SetBool("dualwield", v != 0) })
	case ATTR_TEXT:
		return str("text")
	case ATTR_WRITTENDATE:
		return i32("date")
	case ATTR_WRITTENBY:
		return str("writer")
	case ATTR_DESC:
		return str("description")
	case ATTR_RUNE_CHARGES:
		return u8(func(v uint8) { it.SetSubType(uint16(v)) })
	case ATTR_CHARGES:
		return u16(func(v uint16) { it.SetSubType(v) })
	case ATTR_DURATION:
		return i32("duration")
	case ATTR_DECAYING_STATE:
		return u8(func(v uint8) {
			if ItemDecayState(v) != DECAYING_FALSE {
				it.attrs.SetInt("decaying", int32(DECAYING_PENDING))
			}
		})
	}
	return ATTR_READ_ERROR
}

// UnserializeAttr reads serialized attributes until the attribute stream ends.
func (it *Item) UnserializeAttr(ps *otb.PropStream) bool {
	return it.unserializeAttr(ps, false, true)
}

func (it *Item) unserializeAttr(ps *otb.PropStream, requireEnd, publishUID bool) bool {
	for {
		a, ok := ps.Byte()
		if !ok {
			return !requireEnd
		}
		if AttrType(a) == ATTR_END {
			return true
		}
		switch it.readAttr(AttrType(a), ps, publishUID) {
		case ATTR_READ_ERROR:
			return false
		case ATTR_READ_END:
			return true
		}
	}
}

// SerializeAttr writes this item's persistent attributes.
func (it *Item) SerializeAttr(w *otb.PropWriteStream) bool {
	t := it.Type()
	if t.Stackable || t.IsFluidContainer() || t.IsSplash() {
		w.AddByte(uint8(ATTR_COUNT))
		w.AddByte(uint8(it.SubType()))
	}
	if it.attrs.Len() != 0 {
		w.AddByte(uint8(ATTR_ATTRIBUTE_MAP))
		it.attrs.SerializeMap(w)
	}
	if it.kind == kindTeleport {
		w.AddByte(uint8(ATTR_TELE_DEST))
		d := it.ext.dest
		w.AddShort(d.X)
		w.AddShort(d.Y)
		w.AddByte(uint8(d.Z))
	}
	if it.kind == kindBed && it.ext.sleeper != 0 {
		w.AddByte(uint8(ATTR_SLEEPERGUID))
		w.AddLong(it.ext.sleeper)
	}
	return true
}

// Destination returns the destination stored on a teleport.
func (it *Item) Destination() position.Position {
	if it.ext == nil {
		return position.Position{}
	}
	return it.ext.dest
}

// DoorID returns the house door's identifier.
func (it *Item) DoorID() uint32 {
	if v, ok := it.attrs.Int("doorid"); ok {
		return uint32(v)
	}
	return 0
}

// SetDoorID sets the house door's identifier.
func (it *Item) SetDoorID(id uint32) { it.attrs.SetInt("doorid", int32(id)) }

func (it *Item) getDoorAccessList() (string, bool) {
	if it.doorHouse() == nil {
		return "", false
	}
	if it.ext.doorAccess == nil {
		return "", true
	}
	return it.ext.doorAccess.raw, true
}

func (it *Item) setDoorAccessList(raw string, q HouseLookup) {
	ext := it.ensureExt()
	if ext.doorAccess == nil {
		ext.doorAccess = &accessList{}
	}
	it.doorHouse().warnAccessListTruncated(ext.doorAccess.parse(raw, q))
}

// Sleeper returns the persistent identifier of the character using the bed.
func (it *Item) Sleeper() uint32 {
	if it.ext == nil {
		return 0
	}
	return it.ext.sleeper
}

func (it *Item) setOwner(id uint32) { it.attrs.SetInt("owner", int32(id)) }
func (it *Item) getOwner() uint32   { return uint32(it.intAttr("owner", 0)) }
