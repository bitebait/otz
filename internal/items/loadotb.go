// SPDX-License-Identifier: GPL-3.0-or-later

package items

import (
	"fmt"

	"github.com/bitebait/otz/internal/otb"
)

// FormatError identifies malformed item data by source path and node offset, when available.
type FormatError struct {
	Path   string
	Offset int
	Reason string
}

// Error formats the source location and the reason the item data is invalid.
func (e *FormatError) Error() string {
	if e.Offset >= 0 {
		return fmt.Sprintf("%s: invalid format at node offset 0x%X: %s", e.Path, e.Offset, e.Reason)
	}
	return fmt.Sprintf("%s: invalid format: %s", e.Path, e.Reason)
}

func (l *loader) loadFromOtb(path string) error {
	r, err := otb.Load(path, 0)
	if err != nil {
		return err
	}
	root := r.Root()
	bad := func(off int, why string) error { return &FormatError{Path: path, Offset: off, Reason: why} }

	props := root.PropStream()
	if _, ok := props.Long(); !ok {
		return bad(-1, "root node without flags")
	}
	attr, ok := props.Byte()
	if !ok {
		return bad(-1, "root node without attributes")
	}
	if attr == rootAttrVers {
		length, ok := props.Short()
		if !ok || length != versionInfoSz {
			return bad(-1, "bad version data length")
		}
		vi, ok := props.Bytes(versionInfoSz)
		if !ok {
			return bad(-1, "truncated version data")
		}
		l.c.version = Version{
			Major: le32(vi[0:]),
			Minor: le32(vi[4:]),
			Build: le32(vi[8:]),
		}
	}

	v := l.c.version
	switch {
	case v.Major == 0xFFFFFFFF:
		l.warn("[Warning - Items::loadFromOtb] items.otb using generic client version.")
	case v.Major < 3:
		return bad(-1, "[Error - Items::loadFromOtb] Old version detected, a newer version of items.otb is required.")
	case v.Major > 3:
		return bad(-1, "[Error - Items::loadFromOtb] New version detected, an older version of items.otb is required.")
	case !l.opt.SkipItemsVersion && v.Minor != ClientVersion860:
		return bad(-1, "[Error - Items::loadFromOtb] Another (client) version of items.otb is required.")
	}

	lastID := uint16(99)
	it := root.Children()
	for {
		node, ok, err := it.Next()
		if err != nil {
			return err
		}
		if !ok {
			return nil
		}
		off := node.Offset()
		typ := node.Type()
		props := node.PropStream()

		t := newItemType()
		t.Group = Group(typ)
		switch Group(typ) {
		case GroupContainer:
			t.Type = TypeContainer
		case GroupDoor:
			t.Type = TypeDoor
		case GroupMagicField:
			t.Type = TypeMagicField
		case GroupTeleport:
			t.Type = TypeTeleport
		case GroupNone, GroupGround, GroupSplash, GroupFluid, GroupCharges, GroupDeprecated:
		default:
			return bad(off, fmt.Sprintf("unknown item group %d", typ))
		}

		flags, ok := props.Long()
		if !ok {
			return bad(off, "missing flags")
		}
		t.BlockSolid = flags&flagBlockSolid == flagBlockSolid
		t.BlockProjectile = flags&flagBlockProjectile == flagBlockProjectile
		t.BlockPathFind = flags&flagBlockPathfind == flagBlockPathfind
		t.HasHeight = flags&flagHasHeight == flagHasHeight
		t.Useable = flags&flagUseable == flagUseable
		t.Pickupable = flags&flagPickupable == flagPickupable
		t.Moveable = flags&flagMoveable == flagMoveable
		t.Stackable = flags&flagStackable == flagStackable
		t.AlwaysOnTop = flags&flagAlwaysOnTop == flagAlwaysOnTop
		t.IsVertical = flags&flagVertical == flagVertical
		t.IsHorizontal = flags&flagHorizontal == flagHorizontal
		t.IsHangable = flags&flagHangable == flagHangable
		t.AllowDistRead = flags&flagAllowDistRead == flagAllowDistRead
		t.Rotable = flags&flagRotable == flagRotable
		t.CanReadText = flags&flagReadable == flagReadable
		t.LookThrough = flags&flagLookThrough == flagLookThrough

		for {
			a, ok := props.Byte()
			if !ok {
				break
			}
			length, ok := props.Short()
			if !ok {
				return bad(off, fmt.Sprintf("attribute 0x%02X without length", a))
			}
			switch a {
			case attrServerID:
				if length != 2 {
					return bad(off, "server id attribute with wrong size")
				}
				serverID, ok := props.Short()
				if !ok {
					return bad(off, "truncated server id")
				}
				if serverID > 20000 && serverID < 20100 {
					serverID -= 20000
				} else if lastID > 99 && lastID != serverID-1 {
					if serverID <= lastID {
						return bad(off, fmt.Sprintf("item id %d out of order (after %d)", serverID, lastID))
					}
					if l.st.gap == nil {
						l.st.gap = newItemType()
					}
					for lastID != serverID-1 {
						lastID++
						l.st.gap.ID = lastID
						l.st.set(l.st.gap, uint32(lastID))
					}
				}
				t.ID = serverID
				lastID = serverID
			case attrClientID:
				if length != 2 {
					return bad(off, "client id attribute with wrong size")
				}
				v, ok := props.Short()
				if !ok {
					return bad(off, "truncated client id")
				}
				t.ClientID = v
			case attrSpeed:
				if length != 2 {
					return bad(off, "speed attribute with wrong size")
				}
				v, ok := props.Short()
				if !ok {
					return bad(off, "truncated speed")
				}
				t.Speed = v
			case attrLight2:
				if length != 4 {
					return bad(off, "light attribute with wrong size")
				}
				lv, ok1 := props.Short()
				lc, ok2 := props.Short()
				if !ok1 || !ok2 {
					return bad(off, "truncated light")
				}
				t.LightLevel, t.LightColor = int32(lv), int32(lc)
			case attrTopOrder:
				if length != 1 {
					return bad(off, "top order attribute with wrong size")
				}
				v, ok := props.Byte()
				if !ok {
					return bad(off, "truncated top order")
				}
				t.AlwaysOnTopOrder = int32(v)
			default:
				if !props.Skip(int(length)) {
					return bad(off, fmt.Sprintf("attribute 0x%02X longer than the node", a))
				}
			}
		}

		l.st.set(t, uint32(t.ID))
	}
}

func le32(b []byte) uint32 {
	return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24
}
