// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

// Slot keeps the signed Lua index, including -1 for INDEX_WHEREEVER.
type Slot = enums.Slot

const (
	SLOT_WHEREEVER = enums.SLOT_WHEREEVER
	SLOT_FIRST     = enums.SLOT_FIRST
	SLOT_HEAD      = enums.SLOT_HEAD
	SLOT_NECKLACE  = enums.SLOT_NECKLACE
	SLOT_BACKPACK  = enums.SLOT_BACKPACK
	SLOT_ARMOR     = enums.SLOT_ARMOR
	SLOT_RIGHT     = enums.SLOT_RIGHT
	SLOT_LEFT      = enums.SLOT_LEFT
	SLOT_LEGS      = enums.SLOT_LEGS
	SLOT_FEET      = enums.SLOT_FEET
	SLOT_RING      = enums.SLOT_RING
	SLOT_AMMO      = enums.SLOT_AMMO
	SLOT_DEPOT     = enums.SLOT_DEPOT
	SLOT_LAST      = enums.SLOT_LAST
	SLOT_HAND      = enums.SLOT_HAND
	SLOT_TWO_HAND  = enums.SLOT_TWO_HAND
)

// SkillsID identifies a player skill.
type SkillsID uint8

const (
	SKILL_LEVEL   SkillsID = 0
	SKILL_TRIES   SkillsID = 1
	SKILL_PERCENT SkillsID = 2
)

// Stamina is stored in milliseconds.
const (
	SPEED_MAX          = 1500
	SPEED_MIN          = 10
	STAMINA_MAX        = 42 * 60 * 60 * 1000
	STAMINA_MULTIPLIER = 60 * 1000
)

// Player state is owned by the game queue. External status readers use the published snapshot.
type Player struct {
	Creature

	specialDescription string
	statusNameSource   string
	statusNameLower    string

	guid              uint32
	listed            bool // in Game.playerOrder; lets the durable owner test avoid a scan
	accountID         uint32
	authAccountID     uint32 // Fixed at login for the lifetime of this player.
	account           string
	group             *datapack.Group
	groupID           int32
	vocation          *datapack.Vocation
	vocationID        uint32
	sex               uint16
	level             uint32
	experience        uint64
	levelPct          int32
	magLevel          uint32
	manaSpent         uint64
	magLevelPct       int32
	skills            [enums.SKILL_LAST + 1][3]uint32
	soul              int32
	blessings         uint16
	guildID           uint32
	rankID            uint32
	guildLevel        enums.GuildLevel
	guild             guildState
	capacity          float64
	stamina           uint64
	premiumDays       int32
	lastLogin         int64 // Unix seconds.
	lastLogout        int64
	loginPos          position.Position
	town              uint32
	ip                uint32
	idleTime          uint32
	lossPercent       [5]uint32
	acctManager       uint8
	provisionalLogin  bool
	appearancePending bool
	loggingOut        bool
	appearanceDone    func()
	manager           accountDialogue
	os                enums.OperatingSystem
	version           uint16
	inventory         [SLOT_LAST + 1]*Item // Slot zero is reserved and stays empty.
	party             *party
	cast              castState
	partyInvitations  []*party
	vipList           []uint32 // Sorted by GUID.
	nameLookups       nameLookupBucket
	itemsLight        enums.LightInfo
	inventoryWt       float64
	client            GameClient
	seenStatementIDs  *[1024]uint64 // Scoped to the currently indexed client.
	shop              *shopWindow
	shopClosing       bool
	trade             playerTrade
	antiPushUntilMS   int64
	transferContainer *Item

	rec                             *persist.PlayerRecord // The loaded record is the base for saves so untouched fields survive a round trip.
	promotion                       uint32
	skullEnd                        int64 // Unix seconds.
	pzLocked                        bool
	fight                           FightMode
	chase                           ChaseMode
	secure                          SecureMode
	attacked, followed              *Creature
	attackedSet                     map[uint32]struct{}
	lastAttack                      uint64 // Game-clock milliseconds. Zero means no attack has been attempted.
	forceFollowUpdate               bool
	hasFollowPath                   bool   // An empty path can be valid when already in range.
	updatingFollowPath              bool   // Causes the next think to refresh the route.
	followTicks                     uint32 // Milliseconds.
	bloodHitCount, shieldBlockCount uint8
	addAttackSkillPoint             bool
	storedConditions                []storedCondition
	conditionsRestored              bool
	saving                          bool
	isConnecting                    bool
	pendingReconnects               int
	lastLoad                        int64 // Milliseconds.
	lastPing                        int64
	lastPong                        int64
	messageTicks                    uint32
	messageBuffer                   int32
	outfits                         map[uint32]datapack.Outfit
	requestedOutfit                 bool

	weapon              *Item
	varSkills           [enums.SKILL_LAST + 1]int32
	varStats            [enums.STAT_LAST + 1]int32
	containerOrder      []uint8
	depots              map[uint32]playerDepot
	openContainers      map[uint8]*Item
	outfitAttributes    bool // Tracks whether the outfit and addons actually applied attributes.
	skillRates          [enums.SKILL__LAST + 1]float64
	shootRange          uint32
	abilityEnabled      [SLOT_LAST + 1]bool
	lastAttackBlockType enums.BlockType
	nextAction          int64
	actionTask          dispatch.EventID
	walkTask            *walkTask
	walkTaskEvent       dispatch.EventID

	windowState

	inviteCooldownUntil int64
}

// SpecialDescription returns the player's optional custom look text.
func (p *Player) SpecialDescription() string { return p.specialDescription }

// SetSpecialDescription replaces the player's custom look text.
func (p *Player) SetSpecialDescription(desc string) { p.specialDescription = desc }

// GUID returns the player's persistent character identifier.
func (p *Player) GUID() uint32 { return p.guid }

// AccountID returns the player's persistent account identifier.
func (p *Player) AccountID() uint32 { return p.accountID }

// AccountName returns the player's account name.
func (p *Player) AccountName() string { return p.account }

// Group returns the player's permission group.
func (p *Player) Group() *datapack.Group { return p.group }

// Vocation returns the player's loaded vocation.
func (p *Player) Vocation() *datapack.Vocation { return p.vocation }

// VocationID returns the identifier of the player's vocation.
func (p *Player) VocationID() uint32 { return p.vocationID }

// Sex returns the character sex used by outfit and game rules.
func (p *Player) Sex(full bool) uint16 {
	if full {
		return p.sex
	}
	return p.sex % 2
}

// HasFlag reports whether the player's group grants the given flag.
func (p *Player) HasFlag(f enums.PlayerFlags) bool {
	return p.group != nil && p.group.HasFlag(uint64(f))
}

// HasCustomFlag reports whether the player's group grants the given custom flag.
func (p *Player) HasCustomFlag(f enums.PlayerCustomFlags) bool {
	return p.group != nil && p.group.HasCustomFlag(uint64(f))
}

// Access returns the player's group access level.
func (p *Player) Access() uint16 {
	if p.group == nil {
		return 0
	}
	return p.group.Access
}

// GhostAccess returns the player's access level for ghost visibility.
func (p *Player) GhostAccess() uint16 {
	if p.group == nil {
		return 0
	}
	return p.group.GhostAccess
}

// Level returns the player's current level.
func (p *Player) Level() uint32 { return p.level }

// Experience returns the player's accumulated experience.
func (p *Player) Experience() uint64 { return p.experience }

// LevelPercent returns the percentage of progress to the next level.
func (p *Player) LevelPercent() int32 { return p.levelPct }

// MagicLevel returns the player's magic level with active modifiers.
func (p *Player) MagicLevel() uint32 {
	return uint32(max(0, int32(p.magLevel)+p.varStats[enums.STAT_MAGICLEVEL]))
}

// MagicLevelPercent returns the progress percentage toward the next magic level.
func (p *Player) MagicLevelPercent() int32 { return p.magLevelPct }

// Soul returns the player's current soul points.
func (p *Player) Soul() int32 { return max(0, p.soul+p.varStats[enums.STAT_SOUL]) }

// BaseSoul returns the soul points before active modifiers.
func (p *Player) BaseSoul() int32 { return p.soul }

// Capacity returns the player's carrying capacity.
func (p *Player) Capacity() float64 { return p.capacity }

// FreeCapacity returns the unused carrying capacity.
func (p *Player) FreeCapacity() float64 {
	if p.HasFlag(enums.PlayerFlag_CannotPickupItem) {
		return 0
	}
	if p.HasFlag(enums.PlayerFlag_HasInfiniteCapacity) {
		return 10000
	}
	return max(0, p.capacity-p.inventoryWt)
}

// Stamina returns the player's remaining stamina.
func (p *Player) Stamina() uint64 {
	if p.HasFlag(enums.PlayerFlag_HasInfiniteStamina) {
		return STAMINA_MAX
	}
	return p.stamina
}

// StaminaMinutes returns the player's remaining stamina in whole minutes.
func (p *Player) StaminaMinutes() uint32 { return uint32(p.Stamina() / STAMINA_MULTIPLIER) }

// Skill returns the requested skill value for the player.
func (p *Player) Skill(s enums.Skills, info SkillsID) int32 {
	if s < enums.SKILL_FIRST || s > enums.SKILL_LAST || info > SKILL_PERCENT {
		return 0
	}
	if info == SKILL_LEVEL {
		return p.skillLevel(s)
	}
	return int32(p.skills[s][info])
}

// SlotItem returns the item in the supplied equipment slot.
func (p *Player) SlotItem(slot uint32) *Item {
	if slot >= uint32(SLOT_FIRST) && slot < uint32(SLOT_LAST) {
		return p.inventory[slot]
	}
	return nil
}

// InventoryItem looks up an item in the player's inventory.
func (p *Player) InventoryItem(s Slot) *Item {
	if s > SLOT_WHEREEVER && s < SLOT_LAST {
		return p.inventory[s]
	}
	if s == SLOT_HAND { // Prefer the left hand when both hands hold items.
		if p.inventory[SLOT_LEFT] != nil {
			return p.inventory[SLOT_LEFT]
		}
		return p.inventory[SLOT_RIGHT]
	}
	return nil
}

// VIPList returns the characters on the player's VIP list.
func (p *Player) VIPList() []uint32 { return append([]uint32(nil), p.vipList...) }

// IP holds the live connection address, or the saved last IP before login.
func (p *Player) IP() uint32 { return p.ip }

// PremiumDays returns the player's remaining premium days.
func (p *Player) PremiumDays() int32 { return p.premiumDays }

// IsPremium reports whether premium benefits apply to the player.
func (p *Player) IsPremium() bool {
	if p.g.cfgBool(config.FreePremium) || p.HasFlag(enums.PlayerFlag_IsAlwaysPremium) {
		return true
	}
	return p.premiumDays != 0
}

// LastLogin and LastLogout are Unix seconds.
func (p *Player) LastLogin() int64 { return p.lastLogin }

// LastLogout returns the timestamp of the player's previous logout.
func (p *Player) LastLogout() int64 { return p.lastLogout }

// LoginPosition returns the position saved for the player's next login.
func (p *Player) LoginPosition() position.Position { return p.loginPos }

// Town returns the identifier of the player's home town.
func (p *Player) Town() uint32 { return p.town }

// LossPercent returns the player's death loss percentage for the selected loss type.
func (p *Player) LossPercent(kind int) uint32 {
	if kind < 0 || kind >= len(p.lossPercent) {
		return 0
	}
	return p.lossPercent[kind]
}

// IdleTime returns the time the player has been idle.
func (p *Player) IdleTime() uint32 { return p.idleTime }

// AccountManager returns the player's account manager mode.
func (p *Player) AccountManager() uint8 { return p.acctManager }

// IsAccountManager reports whether the player is in an account manager mode.
func (p *Player) IsAccountManager() bool { return p.acctManager != 0 }

// OperatingSystem returns the operating system value sent by the client at login.
func (p *Player) OperatingSystem() enums.OperatingSystem { return p.os }

// ClientVersion returns the protocol version supplied by the client.
func (p *Player) ClientVersion() uint32 { return uint32(p.version) }

// HasClient reports whether the player has an attached client.
func (p *Player) HasClient() bool { return p.client != nil }

// CanSee reports whether the player has a client and the position is within its viewport.
func (p *Player) CanSee(pos position.Position) bool {
	if p.client == nil {
		return false
	}
	return viewCanSee(p.Position(), pos)
}

// Cross-floor visibility offsets both planar coordinates by the floor difference.
func viewCanSee(my, pos position.Position) bool {
	if my.Z <= 7 {
		if pos.Z > 7 {
			return false
		}
	} else if abs32(int32(my.Z)-int32(pos.Z)) > 2 {
		return false
	}
	off := int32(my.Z) - int32(pos.Z)
	x, y := int32(pos.X), int32(pos.Y)
	return x >= int32(my.X)-8+off && x <= int32(my.X)+9+off && y >= int32(my.Y)-6+off && y <= int32(my.Y)+7+off
}

func abs32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

// SendTextMessage sends a text message of the given class to the client.
func (p *Player) SendTextMessage(class enums.MessageClasses, text string) {
	p.sendStatusToCast(func(c PlayerStatusClient) { c.SendTextMessage(class, text) })
}

// SendCancel sends a cancellation message to the client.
func (p *Player) SendCancel(text string) {
	p.sendStatusToCast(func(c PlayerStatusClient) { c.SendCancel(text) })
}

// SendCancelMessage sends the standard cancellation text for the return value.
func (p *Player) SendCancelMessage(rv enums.ReturnValue) {
	if text, ok := CancelMessage(rv); ok {
		p.SendCancel(text)
	}
}

// The next outfit selection requires the window to have been requested.
func (p *Player) SendOutfitWindow() {
	if p.client != nil {
		p.client.SendOutfitWindow()
		p.requestedOutfit = true
	}
}

func (p *Player) maxHealth() int32 { return max(1, p.healthMax+p.varStats[enums.STAT_MAXHEALTH]) }
func (p *Player) maxMana() int32   { return max(0, p.manaMax+p.varStats[enums.STAT_MAXMANA]) }
