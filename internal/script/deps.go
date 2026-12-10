// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"strings"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

// Scripts update the item catalog before the world queue starts.
type ItemTypes interface {
	Get(id int32) *items.ItemType
	Element(id uint32) *items.ItemType
	Size() int
}

// VocationParser resolves vocations declared by XML event definitions.
type VocationParser interface {
	ParseVocationNode(n *tools.XMLNode, vocMap map[int32]bool, names *[]string, warn func(string)) (errStr string, ok bool)
}

type accountLookup interface {
	GetAccountIDByName(name string) uint32
	LoadAccount(id uint32, preLoad bool) persist.Account
}

type adminModeration interface {
	AddAccountBanishment(account uint32, expires int64, reason uint32, action enums.ViolationAction, comment string, admin, playerGUID uint32, statement string) bool
	AddIPBanishment(ip uint32, banTime int64, reason uint32, comment string, gamemaster, mask uint32, statement string) bool
	AddNotation(account, reason uint32, comment string, gamemaster, playerID uint32, statement string) bool
	AddPlayerBanishment(playerID uint32, banTime int64, reason uint32, action enums.ViolationAction, comment string, gamemaster uint32, typ persist.PlayerBan, statement string) bool
	AddPlayerBanishmentByName(name string, banTime int64, reason uint32, action enums.ViolationAction, comment string, gamemaster uint32, typ persist.PlayerBan, statement string) bool
	AddStatement(playerID, reason uint32, comment string, gamemaster uint32, channelID int16, statement string) bool
	AddStatementByName(name string, reason uint32, comment string, gamemaster uint32, channelID int16, statement string) bool
}

type globalStorage interface {
	LoadGlobalStorage() (map[persist.StorageKey]string, bool)
	SaveGlobalStorage(map[persist.StorageKey]string) bool
}

// Deps groups the services, loaders and Lua state shared by the script systems.
type Deps struct {
	DataDir string
	ModsDir string
	ReadXML datapack.XMLLoader

	Stack     *luavm.EnvStack
	Binder    *Binder
	Items     ItemTypes
	Vocations VocationParser
	// CurrentVocations reads the world catalog after reload. Vocations is the fallback.
	CurrentVocations func() *datapack.Vocations
	Config           ConfigReader
	// Read ConfigHolder on each call so scripts see the latest reload.
	ConfigHolder *config.Holder

	Monster            MonsterHost
	WorldAdmin         WorldAdminHost
	EntityLookup       EntityLookupHost
	Map                MapHost
	WorldItems         WorldItemsHost
	CreatureAppearance CreatureAppearanceHost
	Effects            EffectsHost
	Spell              SpellHost
	Combat             CombatHost
	Housing            HousingHost
	PlayerDirectory    PlayerDirectoryHost
	PlayerEconomy      PlayerEconomyHost
	MailDepot          MailDepotHost
	Channel            ChannelHost
	Guild              GuildHost
	NPCControl         NPCControlHost
	NPCCommerce        NPCCommerceHost
	NPCPlayerServices  NPCPlayerServicesHost
	CurrentModeration  func() ModerationStore

	Cast                CastHost
	CreatureIcons       CreatureIconsHost
	PlayerParty         PlayerPartyHost
	CastingPlayers      CastingPlayersHost
	PlayerState         PlayerStateHost
	ExperienceStageList ExperienceStageListHost
	CreaturePath        CreaturePathHost
	PlayerFollow        PlayerFollowHost
	WorldQuery          WorldQueryHost
	TeleportItem        TeleportItemHost
	ItemRelations       ItemRelationsHost
	SearchString        SearchStringHost
	PlayerPartner       PlayerPartnerHost
	WorldTime           WorldTimeHost

	OpenChannel           func(uint32, uint16) bool
	SteerCreature         func(uint32, position.Position, uint16) bool
	ChannelList           func() []MultiRevChannel
	GroupIDs              func() []uint32
	ChangePlayerName      func(uint32, string, string) bool
	CreatureStorageList   func(uint32) []persist.StorageEntry
	CreatureChannelSay    func(uint32, uint32, string, uint8, uint16) bool
	PlayerClientVersion   func(uint32) uint16
	PlayerOperatingSystem func(uint32) uint16

	Host Host

	// StoreOnlineRecord delivers the write result back on the Lua owner queue.
	StoreOnlineRecord func(persist.RecordWrite, func()) bool
	LogOnlineRecord   func(string)

	// DB can be unavailable while boot is loading Lua libraries.
	DB                  DBQuerier
	PersistenceReleased func()
	Accounts            accountLookup
	Moderation          adminModeration
	GlobalStorage       globalStorage
	// PlayerTextStorageDisabled blocks Lua text-key writes to player storage
	// when the database layout cannot persist them.
	PlayerTextStorageDisabled bool
	// GlobalTextStorageDisabled blocks Lua text-key writes to global storage
	// when the database layout cannot persist them.
	GlobalTextStorageDisabled bool
	Scheduler                 Scheduler
	// Now supplies the world clock. Global event timestamps start at load time.
	Now   func() time.Time
	EFile func(file, text string, newLine bool)

	rt              *runtimeState
	hookInstalled   bool
	auditObserver   func(AuditCall)
	auditSequence   uint64
	auditCurrent    *auditCall
	profiler        *luaProfiler
	onBufferCompile func()

	storageLoadFailed     bool
	storagePendingDeletes map[persist.StorageKey]struct{}

	luaTransaction luaDBTransaction
	inlineLuaDepth int
}

func (d *Deps) log(s string) { d.Stack.Logf(s) }

func (d *Deps) captureLoadWarnings(load func() bool) (bool, []datapack.Warning) {
	var messages strings.Builder
	log := d.Stack.Log
	d.Stack.Log = &messages
	defer func() { d.Stack.Log = log }()

	ok := load()
	var warnings []datapack.Warning
	if messages.Len() != 0 {
		for _, line := range strings.Split(strings.TrimSuffix(messages.String(), "\n"), "\n") {
			warnings = append(warnings, datapack.Warning{Msg: line})
		}
	}
	return ok, warnings
}

func (d *Deps) cfg() ConfigReader {
	if d.ConfigHolder != nil {
		return d.ConfigHolder.Load()
	}
	return d.Config
}

// nowMS is Unix time in milliseconds, matching OTSYS_TIME.
func (d *Deps) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

func (d *Deps) nowMS() int64 { return d.now().UnixMilli() }

func (d *Deps) newInterface(name string, extra ...string) *luavm.Interface {
	return luavm.New(luavm.Options{
		Name:   name,
		Stack:  d.Stack,
		LibDir: d.DataDir + "lib/",
		StopTimer: func(id uint64) {
			if d.Scheduler != nil {
				d.Scheduler.StopEvent(id)
			}
		},
		OnClose: d.releaseLuaObjects,
		PrepareRuntimeBuffer: func(env *luavm.Env) {
			d.envOf(env).runtimeBuffer = true
		},
		Register: func(in *luavm.Interface) {
			d.Binder.Register(in)
			d.Binder.RegisterExtra(in, extra...)
		},
	})
}

// DBQuerier provides SQL execution and escaping for Lua database calls.
type DBQuerier interface {
	Query(sql string) error
	StoreQuery(sql string, args ...any) (db.Result, error)
	EscapeString(s string) string
	EscapeBlob(b []byte) string
	// Engine determines how db.escapeBlob handles an initial NUL.
	Engine() db.Engine
	StringComparer() string
	UpdateLimiter() string
	LastInsertID() uint64
}

// Scheduler runs callbacks on the world queue. Delays are in milliseconds, with a 50 ms minimum.
type Scheduler interface {
	AddEvent(delayMS int64, fn func()) uint64
	StopEvent(id uint64) bool
}
