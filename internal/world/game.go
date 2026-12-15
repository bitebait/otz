// SPDX-License-Identifier: GPL-3.0-or-later

// Boot owns the state until Attach hands ownership to the game queue.

package world

import (
	"log/slog"
	"math/rand/v2"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

// RefreshBlock stores the original tile items used to refresh a map tile.
type RefreshBlock struct {
	List        []*Item
	LastRefresh int64 // OTSYS_TIME in milliseconds.
}

// Game owns the mutable world state used by the game queue.
type Game struct {
	Items  *items.Catalog
	Map    *Map
	Towns  *Towns
	Houses *Houses

	// Nil disables script callbacks.
	Scripts GameScripts
	// Resolves a sleeper's player name. Nil falls back to Store.
	PlayerNameByGUID func(guid uint32) (string, bool)
	// Now returns game-clock milliseconds. Nil uses time.Now.
	Now func() int64
	// StatusNow supplies the raw time for WorldUpTime.
	StatusNow func() time.Time
	// CombatRandom overrides combat and condition rolls for deterministic fixtures.
	CombatRandom  func(lo, hi int32, distribution tools.Distribution) int32
	MonsterRandom func(lo, hi int32) int32
	npcRandom     func(lo, hi int32) int32
	// ShuffleRandom permutes 0..n-1 for a missed distance attack. Nil uses rand.Perm.
	ShuffleRandom    func(n int) []int
	containerUpdated func(p *Player, window uint8, c, oldItem, newItem *Item)

	log *slog.Logger

	queue *dispatch.Queue

	trashTiles   []position.Position
	toDecayItems []*Item
	decayItems   [decayBuckets][]*Item
	lastBucket   int
	decayPending bool

	removedContainers []*Item
	mailOrigins       map[*Item]mailOrigin

	refreshOrder []*Tile
	refreshTiles map[*Tile]*RefreshBlock
	lightHour    int32
	lightStep    int32
	lightLevel   uint32
	bedSleepers  map[uint32]*Item

	worldType WorldType

	creatures       map[uint32]*Creature
	playerOrder     []*Player
	npcs            []*NPC
	pendingNPCs     []*NPC
	closingNPCShops bool

	creatureStackBuffers sync.Pool

	// NPCLoader resolves an NPC definition by key. liveName is empty for a new NPC.
	NPCLoader       func(key, liveName string) (*datapack.NpcType, error)
	AfterNPCStartup func()
	NPCSpellLevel   func(string) (int32, bool)

	// AfterRaidStartup runs after raid startup and before LoadGameState.
	AfterRaidStartup func()

	leaves        map[uint64][]*Creature // Creatures are grouped by 8×8 map leaf in arrival order.
	nextAutoID    uint32
	usedAutoIDs   map[uint32]struct{}
	muteCount     map[uint32]uint32
	checkVecs     [eventCreatureCount][]*Creature
	checkAdd      []*Creature
	checkIndex    int
	motdID        int32
	motd          string
	playersRecord uint32
	rnd           *rand.Rand

	accountCreations accountCreationLimit

	Config *config.Config
	// A shared ConfigHolder supplies the live configuration after reload. Otherwise Config stays fixed.
	ConfigHolder *config.Holder
	Reloader     CatalogReloader
	// monsterXML reuses parsed monster documents for one full reload on the game queue.
	monsterXML   *monsterXMLHold
	Accounts     persist.AccountAuth
	Directory    persist.PlayerDirectory
	Players      persist.PlayerRecords
	Metadata     persist.WorldMetadata
	Moderation   persist.Moderation
	HouseRecords persist.HouseRecords
	GuildRecords persist.GuildRecords
	chat         chatState
	Vocations    *datapack.Vocations
	Quests       *datapack.Quests
	Groups       *datapack.Groups
	Outfits      *datapack.Outfits
	Status       *StatusBoard

	Monsters        *datapack.Monsters
	monsterCount    uint32
	Spawns          *datapack.Spawns
	spawnGroups     []*spawnGroup
	spawnsStarted   bool
	raidState       raidState
	Stages          *datapack.Stages
	MonsterSummoner func(c *Creature, name string) enums.ReturnValue
	stageZeros      map[uint32]struct{}

	// ShutdownHook runs as a queue task after the shutdown save.
	ShutdownHook func()

	castList         atomic.Pointer[[]CastInfo]
	castViewers      map[SessionClient]*castViewer
	nextCastViewerID uint32
	waitingList      []waitEntry
	presenceObserver PresenceObserver
	playersByClient  map[SessionClient]*Player
	statementID      uint32
	statements       map[SessionClient]map[uint16]sessionStatement
	highscoreTime    int64
	highscores       [9][]persist.HighscoreEntry

	// Nested teleport counts stay here so creatures, items and tiles do not grow.
	teleportDepth      [maxTeleportDepth]teleportDepthFrame
	teleportDepthN     int
	teleportLoopLogged bool
	teleportLoopAt     int64

	stateData
	saves worldSaveState
}

// SetNPCRandom overrides NPC rolls for deterministic fixtures on the game queue.
func (g *Game) SetNPCRandom(roll func(lo, hi int32) int32) {
	g.assertOnQueue("SetNPCRandom")
	g.npcRandom = roll
}

// NewGame constructs a world with the supplied item catalog and logger.
func NewGame(cat *items.Catalog, log *slog.Logger) *Game {
	if log == nil {
		log = slog.Default()
	}
	g := &Game{
		Items:        cat,
		Map:          newMap(),
		Towns:        newTowns(),
		log:          log,
		refreshTiles: make(map[*Tile]*RefreshBlock),
		bedSleepers:  make(map[uint32]*Item),

		creatures:   make(map[uint32]*Creature),
		lightHour:   sunrise + (sunset-sunrise)/2,
		lightLevel:  lightLevelDay,
		leaves:      make(map[uint64][]*Creature),
		nextAutoID:  1000,
		usedAutoIDs: make(map[uint32]struct{}),
		muteCount:   make(map[uint32]uint32),
		rnd:         rand.New(rand.NewPCG(uint64(time.Now().UnixNano()), 0x3777)),
	}
	g.Houses = newHouses(g)
	return g
}

// SetWorldType changes the world's PvP rules.
func (g *Game) SetWorldType(t WorldType) { g.worldType = t }

// WorldType returns the world's PvP rules.
func (g *Game) WorldType() WorldType { return g.worldType }

// Attach hands ownership to the queue. Entry points check ownership in tfsassert builds.
func (g *Game) Attach(q *dispatch.Queue) { g.queue = q }

func (g *Game) now() int64 {
	if g.Now != nil {
		return g.Now()
	}
	return time.Now().UnixMilli()
}

func (g *Game) warn(msg string) { g.log.Warn(msg) }
func (g *Game) fail(msg string) { g.log.Error(msg) }

// ToDecayItems returns the items waiting to enter the decay buckets.
func (g *Game) ToDecayItems() []*Item { return g.toDecayItems }

// DeferredDecay returns an empty list because expired items decay immediately.
func (g *Game) DeferredDecay() []*Item { return nil }

// RefreshTiles returns the tiles registered for map refresh.
func (g *Game) RefreshTiles() map[*Tile]*RefreshBlock { return g.refreshTiles }

func (g *Game) addRefreshTile(tile *Tile, rb *RefreshBlock) {
	if _, registered := g.refreshTiles[tile]; !registered {
		g.refreshOrder = append(g.refreshOrder, tile)
	}
	g.refreshTiles[tile] = rb
}

// CreatureByID hides removed creatures while their summons are still being removed.
func (g *Game) CreatureByID(id uint32) *Creature {
	if id == 0 {
		return nil
	}
	if c := g.creatures[id]; c != nil && !c.removed {
		return c
	}
	return nil
}

// PlayerByID looks up an online player by runtime identifier.
func (g *Game) PlayerByID(id uint32) *Player {
	if c := g.CreatureByID(id); c != nil {
		return c.player
	}
	return nil
}

// protocolPlayer mirrors the retained session pointer during logout and detach, including marked players.
func (g *Game) protocolPlayer(id uint32) *Player {
	if c := g.creatures[id]; c != nil && !g.sessionPlayerReserved(c.player) {
		return c.player
	}
	return nil
}

func (g *Game) playerByGUID(guid uint32) *Player {
	if guid == 0 {
		return nil
	}
	for _, p := range g.playerOrder {
		if p.guid == guid && !p.IsRemoved() {
			return p
		}
	}
	return nil
}

// PlayerByName looks up an online player by character name.
func (g *Game) PlayerByName(name string) *Player {
	p, _ := g.resolveOnlineName(name, tools.NameSourceInternal, nil)
	return p
}

// OnlinePlayers returns a copy in creature ID order.
func (g *Game) OnlinePlayers() []*Player {
	out := append([]*Player(nil), g.playerOrder...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].id < out[j].id })
	return out
}
