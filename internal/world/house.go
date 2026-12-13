// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

// AccessHouseLevel represents a creature's privilege level in a house.
type AccessHouseLevel uint8

const (
	HouseNoInvited AccessHouseLevel = iota
	HouseGuest
	HouseSubowner
	HouseOwner
)

const (
	GuestList       uint32 = 0x100
	SubOwnerList    uint32 = 0x101
	HouseSyncUpdate        = 1 << 6
)

const (
	accessListMaxEntries     = 100
	accessListMaxGuilds      = 16
	accessListMaxExpressions = 32
)

// HouseLookup resolves names and ranks used in house access lists.
type HouseLookup interface {
	GetGUIDByName(name string, multiworld bool) (guid uint32, realName string, ok bool)
	GetGuildIDByName(name string) (id uint32, ok bool)
	GetRankIDByName(guildID uint32, name string) uint32
}

// House holds the ownership, access lists, and map fixtures of a house.
type House struct {
	g     *Game
	id    uint32
	tiles []*Tile

	name           string
	entry          position.Position
	rent, price    uint32
	townID, size   uint32
	guild          bool
	owner          uint32
	paidUntil      int64
	lastWarning    int64
	warnings       uint32
	doors          []houseDoor
	beds           []houseBed
	guestList      accessList
	subOwnerList   accessList
	pending        bool
	quarantined    bool
	legacyTiles    map[uint32]position.Position
	lastSaved      houseSaveDigest
	saveGeneration uint64
	syncFlags      int

	nextListUpdate    int64
	windowProjections map[uint32]houseWindowProjection
}

type houseDoor struct {
	pos        position.Position
	staticID   uint32
	item       *Item
	staticList string
}

func (d *houseDoor) number() uint32 {
	if d.item != nil {
		return d.item.DoorID()
	}
	return d.staticID
}

func (d *houseDoor) getAccessList() (string, bool) {
	if d.item != nil {
		return d.item.getDoorAccessList()
	}
	return d.staticList, true
}

func (d *houseDoor) setAccessList(raw string, q HouseLookup) {
	if d.item != nil {
		d.item.setDoorAccessList(raw, q)
		return
	}
	d.staticList = raw
}

func (d houseDoor) position() position.Position {
	if d.item != nil {
		return d.item.Position()
	}
	return d.pos
}

type houseBed struct {
	pos  position.Position
	item *Item
}

// HouseStatic holds the house attributes loaded from the datapack.
type HouseStatic struct {
	Name        string
	Entry       position.Position
	Rent, Price uint32
	TownID      uint32
	Size        uint32
	Guild       bool
	SyncFlags   int
}

// SetStatic applies the house's static attributes.
func (h *House) SetStatic(s HouseStatic) {
	h.name, h.entry, h.rent, h.price, h.townID, h.size, h.guild = s.Name, s.Entry, s.Rent, s.Price, s.TownID, s.Size, s.Guild
	h.syncFlags = s.SyncFlags
	h.updateDoorDescription()
}

// ApplyState restores the persisted ownership and rent state.
func (h *House) ApplyState(row persist.HouseState) {
	h.invalidateSave()
	h.warnings = row.Warnings
	h.lastWarning = row.LastWarning
	h.paidUntil = row.PaidUntil
	if row.Clear {
		h.pending = true
	}
	h.owner = row.Owner
	h.updateDoorDescription()
	if h.owner != 0 && h.syncFlags&HouseSyncUpdate != 0 {
		h.syncFlags &^= HouseSyncUpdate
	}
}

// PendingTransfer reports whether the house still needs its persisted items transferred.
func (h *House) PendingTransfer() bool { return h.pending }

func (h *House) registerHouseItem(t *Tile, item *Item, runtime bool) {
	if item.tile != t {
		return
	}
	if item.IsDoor() && item.DoorID() != 0 {
		h.doors = append(h.doors, houseDoor{item: item})
		ext := item.ensureExt()
		if ext.doorHouse == nil {
			ext.doorHouse = h
			if ext.doorAccess == nil {
				ext.doorAccess = &accessList{}
			}
		}
		if runtime {
			h.updateDoorDescription()
		} else {
			h.describeDoors(h.doors[len(h.doors)-1:], "")
		}
	} else if item.IsBed() {
		if previous := item.bedHouse(); previous != nil {
			previous.removeBed(item)
		}
		h.beds = append(h.beds, houseBed{pos: t.pos, item: item})
		item.ensureExt().bedHouse = h
	}
}

// AddDoor registers a door as part of the house.
func (h *House) AddDoor(pos position.Position, doorID uint32) {
	h.doors = append(h.doors, houseDoor{pos: pos, staticID: doorID})
}

// AddBed registers a bed as part of the house.
func (h *House) AddBed(pos position.Position) { h.beds = append(h.beds, houseBed{pos: pos}) }

// Name returns the house's display name.
func (h *House) Name() string { return h.name }

// Entry returns the house's entry position.
func (h *House) Entry() position.Position { return h.entry }

// Rent returns the amount charged for a rent period.
func (h *House) Rent() uint32 { return h.rent }

// Price returns the purchase price of the house.
func (h *House) Price() uint32 { return h.price }

// TownID returns the identifier of the town containing the house.
func (h *House) TownID() uint32 { return h.townID }

// Size returns the configured size of the house.
func (h *House) Size() uint32 { return h.size }

// Owner returns the persistent owner identifier.
func (h *House) Owner() uint32 { return h.owner }

// PaidUntil returns the timestamp through which rent is paid.
func (h *House) PaidUntil() int64 { return h.paidUntil }

// Warnings returns the number of outstanding rent warnings.
func (h *House) Warnings() uint32 { return h.warnings }

// LastWarning returns the timestamp of the last rent warning.
func (h *House) LastWarning() int64 { return h.lastWarning }

// BedPositions returns the map positions of the house's registered beds.
func (h *House) BedPositions() []position.Position {
	out := make([]position.Position, len(h.beds))
	for i, bed := range h.beds {
		out[i] = bed.pos
	}
	return out
}

// IsGuild reports whether the house is a guild hall under the current world configuration.
func (h *House) IsGuild() bool { return h.g != nil && h.isGuildHall(h.g) }

// GuildFlag reports whether the house's static guild-hall flag is set.
func (h *House) GuildFlag() bool { return h.guild }

func (h *House) setOwner(guid uint32) {
	h.owner = guid
	h.updateDoorDescription()
}

// DoorPositions preserves map registration order.
func (h *House) DoorPositions() []position.Position {
	out := make([]position.Position, len(h.doors))
	for i, d := range h.doors {
		out[i] = d.position()
	}
	return out
}

// AccessList returns the raw text of the selected access list.
func (h *House) AccessList(listID uint32) (string, bool) {
	switch listID {
	case GuestList:
		return h.guestList.raw, true
	case SubOwnerList:
		return h.subOwnerList.raw, true
	}
	if d := h.doorByNumber(listID); d != nil {
		return d.getAccessList()
	}
	return "", false
}

func (h *House) removeDoor(item *Item) {
	for i, d := range h.doors {
		if d.item == item {
			h.doors = slices.Delete(h.doors, i, i+1)
			return
		}
	}
}

func (h *House) removeBed(item *Item) {
	h.beds = slices.DeleteFunc(h.beds, func(bed houseBed) bool { return bed.item == item })
}

func (h *House) updateDoorDescription() {
	h.updateDoorDescriptionWithOwner("")
}

func (h *House) updateDoorDescriptionWithOwner(ownerName string) {
	h.describeDoors(h.doors, ownerName)
}

func (h *House) describeDoors(doors []houseDoor, ownerName string) {
	first := slices.IndexFunc(doors, func(d houseDoor) bool { return d.item != nil })
	if first < 0 {
		return
	}
	g := doors[first].item.g
	kind := "house"
	if h.isGuildHall(g) {
		kind = "hall"
	}
	description := fmt.Sprintf("It belongs to %s '%s'. ", kind, h.name)
	if h.owner == 0 {
		description += fmt.Sprintf("Nobody owns this %s. It costs %d gold coins.", kind, int32(h.price))
	} else {
		name := ownerName
		if name == "" && kind == "hall" {
			if g.GuildRecords != nil {
				name, _ = g.GuildRecords.GetGuildByID(h.owner)
			}
		} else if name == "" && g.Directory != nil {
			name, _ = g.Directory.GetNameByGUID(h.owner, false)
		} else if name == "" && g.PlayerNameByGUID != nil {
			name, _ = g.PlayerNameByGUID(h.owner)
		}
		description += fmt.Sprintf("%s owns this %s.", name, kind)
	}
	for _, d := range doors[first:] {
		if d.item != nil {
			d.item.attrs.SetString("description", description)
		}
	}
}

// SetAccessList replaces an access list and applies the updated invitation rules.
func (h *House) SetAccessList(listID uint32, raw string, q HouseLookup) {
	h.SetAccessListEx(listID, raw, q, true)
}

// SetAccessListEx replaces an access list with optional removal of uninvited occupants.
func (h *House) SetAccessListEx(listID uint32, raw string, q HouseLookup, teleport bool) {
	if h.g != nil && !h.g.waitRentHouse(h.id) {
		return
	}
	var list *accessList
	switch listID {
	case GuestList:
		list = &h.guestList
	case SubOwnerList:
		list = &h.subOwnerList
	default:
		if d := h.doorByNumber(listID); d != nil {
			d.setAccessList(raw, q)
		}
		return
	}
	h.warnAccessListTruncated(list.parse(raw, q))
	if teleport {
		h.removePlayers(false)
	}
}

func (h *House) warnAccessListTruncated(ignored int) {
	if ignored > 0 && h != nil && h.g != nil {
		h.g.warn(fmt.Sprintf("[Warning - AccessList::parseList] list of house %d truncated (%d entries ignored)", h.id, ignored))
	}
}

func (h *House) doorByNumber(id uint32) *houseDoor {
	for i := range h.doors {
		if h.doors[i].number() == id {
			return &h.doors[i]
		}
	}
	return nil
}

type houseDoorLocation struct {
	id uint32
}

func (h *House) doorByPosition(pos position.Position) *houseDoorLocation {
	for i := range h.doors {
		door := &h.doors[i]
		if door.position() == pos {
			return &houseDoorLocation{id: door.number()}
		}
	}
	return nil
}

func (h *House) canEditAccessList(listID uint32, p *Player) bool {
	switch h.AccessLevel(p) {
	case HouseOwner:
		return true
	case HouseSubowner:
		return listID == GuestList
	}
	return false
}

func (h *House) canUseDoor(it *Item, p *Player) bool {
	if h.AccessLevel(p) >= HouseSubowner {
		return true
	}
	access := it.doorAccess()
	return access != nil && access.isInList(p)
}

// AccessLevel evaluates the creature's access privileges for the house.
func (h *House) AccessLevel(p *Player) AccessHouseLevel {
	if p == nil {
		return HouseNoInvited
	}
	if p.HasFlag(enums.PlayerFlag_CanEditHouses) {
		return HouseOwner
	}
	if h.owner == 0 {
		return HouseNoInvited
	}
	if h.isGuildHall(p.g) {
		if p.guildID == h.owner {
			switch p.guildLevel {
			case enums.GUILDLEVEL_LEADER:
				return HouseOwner
			case enums.GUILDLEVEL_VICE:
				return HouseSubowner
			default:
				return HouseGuest
			}
		}
	} else if p.guid == h.owner {
		return HouseOwner
	}
	if h.subOwnerList.isInList(p) {
		return HouseSubowner
	}
	if h.guestList.isInList(p) {
		return HouseGuest
	}
	return HouseNoInvited
}

// IsInvited reports whether house access rules allow the creature to enter.
func (h *House) IsInvited(p *Player) bool { return h.AccessLevel(p) != HouseNoInvited }

func (h *House) isGuildHall(g *Game) bool { return g.cfgBool(config.GuildHalls) && h.guild }

type guildRank struct {
	guild uint32
	rank  int32
}

type accessRegex struct {
	re    *regexp.Regexp
	allow bool
}

type accessList struct {
	raw         string
	players     map[uint32]struct{}
	guilds      []guildRank
	expressions map[string]struct{}
	regexes     []accessRegex
}

func latin1(s string) string {
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		sb.WriteRune(rune(s[i]))
	}
	return sb.String()
}

func houseListToken(line string) string {
	line = tools.TrimString(line)
	line = tools.TrimLeft(line, "\t")
	line = tools.TrimRight(line, "\t")
	line = tools.TrimString(line)
	if len(line) > 100 || strings.HasPrefix(line, "#") {
		return ""
	}
	return line
}

func (l *accessList) parse(raw string, q HouseLookup) int {
	l.players, l.guilds, l.expressions, l.regexes = nil, nil, nil, nil
	l.raw = raw
	if raw == "" {
		return 0
	}
	if q == nil {
		q = nullLookup{}
	}
	_, resolvesNames := q.(housePlayerLookup)
	players := make(map[string]struct{})
	guildIDs := make(map[string]uint32)
	entries, ignored := 0, 0
	for line := range strings.SplitSeq(raw, "\n") {
		line = houseListToken(line)
		if line == "" {
			continue
		}
		if entries == accessListMaxEntries {
			ignored++
			continue
		}
		entries++
		switch rank, guild, guildLine := strings.Cut(line, "@"); {
		case guildLine:
			rank, guild = tools.ToLower(rank), tools.ToLower(guild)
			id, seen := guildIDs[guild]
			if !seen {
				if len(guildIDs) == accessListMaxGuilds {
					ignored++
					continue
				}
				if found, ok := q.GetGuildIDByName(guild); ok {
					id = found
				}
				guildIDs[guild] = id
			}
			if id != 0 {
				l.addGuild(id, rank, q)
			}
		case strings.ContainsAny(line, "!*?"):
			if !l.addExpression(tools.ToLower(line)) {
				ignored++
			}
		default:
			if !resolvesNames {
				line = tools.ToLower(line)
			}
			if _, seen := players[line]; !seen {
				players[line] = struct{}{}
				l.addPlayer(line, q)
			}
		}
	}
	return ignored
}

func (l *accessList) addPlayer(name string, q HouseLookup) {
	guid, _, ok := q.GetGUIDByName(name, false)
	if !ok {
		return
	}
	if l.players == nil {
		l.players = map[uint32]struct{}{}
	}
	l.players[guid] = struct{}{}
}

func (l *accessList) addGuild(guildID uint32, rankName string, q HouseLookup) {
	rank := int32(q.GetRankIDByName(guildID, rankName))
	if rank == 0 && (!strings.Contains(rankName, "?") || !strings.Contains(rankName, "!") || !strings.Contains(rankName, "*")) {
		rank = -1
	}
	if rank == 0 {
		return
	}
	for _, g := range l.guilds {
		if g.guild == guildID && g.rank == rank {
			return
		}
	}
	l.guilds = append(l.guilds, guildRank{guildID, rank})
}

func (l *accessList) addExpression(expression string) bool {
	var out strings.Builder
	for i := 0; i < len(expression); i++ {
		if strings.IndexByte(`.[{}()\+|^$`, expression[i]) >= 0 {
			out.WriteByte('\\')
		}
		out.WriteByte(expression[i])
	}
	pat := strings.ReplaceAll(out.String(), "**", "")
	pat = strings.ReplaceAll(pat, "*", ".*")
	pat = strings.ReplaceAll(pat, "?", ".?")
	if len(pat) == 0 {
		return true
	}
	if _, exists := l.expressions[pat]; exists {
		return true
	}
	if len(l.regexes) == accessListMaxExpressions {
		return false
	}
	if l.expressions == nil {
		l.expressions = make(map[string]struct{})
	}
	l.expressions[pat] = struct{}{}
	allow, body := true, pat
	if strings.HasPrefix(pat, "!") {
		if len(pat) == 1 {
			return true
		}
		allow, body = false, pat[1:]
	}
	re, err := regexp.Compile(`\A(?:` + latin1(body) + `)\z`)
	if err != nil {
		return true
	}
	if allow {
		l.regexes = append(l.regexes, accessRegex{re, true})
	} else {
		l.regexes = append([]accessRegex{{re, false}}, l.regexes...)
	}
	return true
}

func (l *accessList) isInList(p *Player) bool {
	name := latin1(tools.ToLower(p.name))
	for _, r := range l.regexes {
		if r.re.MatchString(name) {
			return r.allow
		}
	}
	if _, ok := l.players[p.guid]; ok {
		return true
	}
	for _, g := range l.guilds {
		if g.guild == p.guildID && (g.rank == int32(p.rankID) || g.rank == -1) {
			return true
		}
	}
	return false
}

var nullTile = &Tile{pos: position.New(0xFFFF, 0xFFFF, 0xFF)}

// HouseByID looks up a house by identifier.
func (g *Game) HouseByID(id uint32) *House { return g.Houses.Get(id, false) }

// Temple returns the temple position for the requested town.
func (g *Game) Temple(townID uint32) (position.Position, bool) {
	t := g.Towns.ByID(townID)
	if t == nil {
		return position.Position{}, false
	}
	return t.Position(), true
}

// ID returns the house's identifier.
func (h *House) ID() uint32 { return h.id }

// Tiles returns the map tiles that belong to the house.
func (h *House) Tiles() []*Tile { return h.tiles }

// AddTile registers a map tile with the house.
func (h *House) AddTile(t *Tile) {
	t.SetFlag(TILESTATE_PROTECTIONZONE)
	h.tiles = append(h.tiles, t)
}

// Houses indexes the world map's houses by identifier.
type Houses struct {
	g         *Game
	m         map[uint32]*House
	period    RentPeriod
	periodSet bool
}

func newHouses(g *Game) *Houses { return &Houses{g: g, m: make(map[uint32]*House)} }

// Get looks up a house and optionally creates a missing entry.
func (hs *Houses) Get(id uint32, add bool) *House {
	if h, ok := hs.m[id]; ok {
		return h
	}
	if !add {
		return nil
	}
	h := &House{g: hs.g, id: id, name: "Forgotten headquarter (Flat 1, Area 42)", syncFlags: HouseSyncUpdate - 1}
	hs.m[id] = h
	return h
}

// IDs returns IDs in ascending order.
func (hs *Houses) IDs() []uint32 {
	ids := make([]uint32, 0, len(hs.m))
	for id := range hs.m {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// Len returns the number of registered houses.
func (hs *Houses) Len() int { return len(hs.m) }
