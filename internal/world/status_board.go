// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"slices"
	"sync/atomic"
	"time"

	"github.com/bitebait/otz/internal/tools"
)

// GameState represents the world's lifecycle state.
type GameState uint8

const (
	GAMESTATE_STARTUP  GameState = 1
	GAMESTATE_INIT     GameState = 2
	GAMESTATE_NORMAL   GameState = 3
	GAMESTATE_MAINTAIN GameState = 4
	GAMESTATE_CLOSED   GameState = 5
	GAMESTATE_CLOSING  GameState = 6
	GAMESTATE_SHUTDOWN GameState = 7
)

// WorldType identifies the PvP rules in effect for a world.
type WorldType uint8

const (
	WORLDTYPE_OPTIONAL WorldType = 1
	WORLDTYPE_OPEN     WorldType = 2
	WORLDTYPE_HARDCORE WorldType = 3
)

// PlayerInfo contains the public status details of an online player.
type PlayerInfo struct {
	Name     string
	Level    uint32
	Vocation uint32
	// Ghost indicates permanent invisibility. GhostUntil is the latest finite expiry in game-clock milliseconds, or zero.
	Ghost      bool
	GhostUntil int64
}

// IsGhostAt evaluates finite expiry at response time without another queue publication.
func (p PlayerInfo) IsGhostAt(nowMS int64) bool {
	return p.Ghost || (p.GhostUntil != 0 && p.GhostUntil >= nowMS)
}

// Status is the published view for readers outside the game queue.
type Status interface {
	State() GameState
	PlayersOnline() uint32
	PlayersRecord() uint32
	Start() time.Time
	MotdID() uint32
	IsOnline(name string) bool
	// Players returns a copy of the snapshot in login order, including ghosts.
	Players() []PlayerInfo
	MonstersOnline() uint32
	NpcsOnline() uint32
	MapDimensions() (w, h uint32)
}

type playersView struct {
	list   []PlayerInfo
	byName map[string]struct{}
}

// StatusPlayersView is an immutable view of one published player list. Two views
// are equal when they come from the same publication. The zero value is empty.
type StatusPlayersView struct{ view *playersView }

// Len returns the number of listed players, ghosts included.
func (v StatusPlayersView) Len() int {
	if v.view == nil {
		return 0
	}
	return len(v.view.list)
}

// At returns the i-th player in login order by value and panics when i is out of range.
func (v StatusPlayersView) At(i int) PlayerInfo { return v.view.list[i] }

// StatusBoard publishes atomic values. Setters run on the queue and readers can run anywhere.
type StatusBoard struct {
	state    atomic.Uint32
	online   atomic.Uint32
	record   atomic.Uint32
	startMS  atomic.Pointer[int64] // Nil until first Touch. Zero represents the Unix epoch.
	motdID   atomic.Uint32
	monsters atomic.Uint32
	npcs     atomic.Uint32
	mapW     atomic.Uint32
	mapH     atomic.Uint32
	players  atomic.Pointer[playersView]
}

// NewStatusBoard records the first Touch as its start unless a start was supplied.
func NewStatusBoard(start ...time.Time) *StatusBoard {
	b := &StatusBoard{}
	b.state.Store(uint32(GAMESTATE_STARTUP))
	if len(start) > 0 {
		b.Touch(start[0])
	}
	return b
}

// StatusMillis truncates to milliseconds toward zero, matching duration_cast on Linux.
func StatusMillis(now time.Time) int64 {
	ms := now.UnixMilli()
	if now.Unix() < 0 && now.Nanosecond()%int(time.Millisecond) != 0 {
		ms++
	}
	return ms
}

// Touch records only the first clock value.
func (b *StatusBoard) Touch(now time.Time) {
	if b.startMS.Load() == nil {
		ms := StatusMillis(now)
		b.startMS.CompareAndSwap(nil, &ms)
	}
}

// Uptime returns elapsed whole seconds as uint32. It returns zero until Touch.
func (b *StatusBoard) Uptime(now time.Time) uint32 {
	start := b.startMS.Load()
	if start == nil {
		return 0
	}
	nowMS := StatusMillis(now)
	if nowMS <= *start {
		return 0
	}
	return uint32((uint64(nowMS) - uint64(*start)) / 1000)
}

// State returns the published lifecycle state.
func (b *StatusBoard) State() GameState {
	if s := GameState(b.state.Load()); s != 0 {
		return s
	}
	return GAMESTATE_STARTUP
}

// PlayersOnline returns the published online player count.
func (b *StatusBoard) PlayersOnline() uint32 { return b.online.Load() }

// PlayersRecord returns the published record online player count.
func (b *StatusBoard) PlayersRecord() uint32 { return b.record.Load() }

// Start returns the timestamp when the server started.
func (b *StatusBoard) Start() time.Time {
	if start := b.startMS.Load(); start != nil {
		return time.UnixMilli(*start)
	}
	return time.Unix(0, 0)
}

// MotdID returns the published message-of-the-day identifier.
func (b *StatusBoard) MotdID() uint32 { return b.motdID.Load() }

// MonstersOnline returns the published count of active monsters.
func (b *StatusBoard) MonstersOnline() uint32 { return b.monsters.Load() }

// NpcsOnline returns the published count of active NPCs.
func (b *StatusBoard) NpcsOnline() uint32 { return b.npcs.Load() }

// MapDimensions returns the published width and height of the world map.
func (b *StatusBoard) MapDimensions() (w, h uint32) { return b.mapW.Load(), b.mapH.Load() }

// IsOnline checks the published player list for the supplied name.
func (b *StatusBoard) IsOnline(name string) bool {
	v := b.players.Load()
	if v == nil {
		return false
	}
	_, ok := v.byName[tools.AsLowerCaseString(name)]
	return ok
}

// Players returns the published snapshot of the online player list.
func (b *StatusBoard) Players() []PlayerInfo {
	if v := b.players.Load(); v != nil {
		return slices.Clone(v.list)
	}
	return nil
}

// StatusPlayersView returns the current publication without copying the list.
func (b *StatusBoard) StatusPlayersView() StatusPlayersView {
	return StatusPlayersView{view: b.players.Load()}
}

// SetState publishes a new lifecycle state.
func (b *StatusBoard) SetState(s GameState) { b.state.Store(uint32(s)) }

// SetPlayersOnline publishes the current player count.
func (b *StatusBoard) SetPlayersOnline(n uint32) { b.online.Store(n) }

// SetPlayersRecord publishes the record player count.
func (b *StatusBoard) SetPlayersRecord(n uint32) { b.record.Store(n) }

// SetMotdID publishes the current message-of-the-day identifier.
func (b *StatusBoard) SetMotdID(n uint32) { b.motdID.Store(n) }

// SetMonstersOnline publishes the active monster count.
func (b *StatusBoard) SetMonstersOnline(n uint32) { b.monsters.Store(n) }

// SetNpcsOnline publishes the active NPC count.
func (b *StatusBoard) SetNpcsOnline(n uint32) { b.npcs.Store(n) }

// SetMapDimensions publishes the world map's width and height.
func (b *StatusBoard) SetMapDimensions(w, h uint32) {
	b.mapW.Store(w)
	b.mapH.Store(h)
}

// SetPlayers takes a copy and includes all names in the online lookup.
func (b *StatusBoard) SetPlayers(list []PlayerInfo) {
	b.setPlayers(list, len(list), func(i int) string { return list[i].Name })
}

// SetPlayersAndNames publishes the listed players and a separate lookup that also includes ghosts.
func (b *StatusBoard) SetPlayersAndNames(visible []PlayerInfo, names []string) {
	b.setPlayers(visible, len(names), func(i int) string { return names[i] })
}

func (b *StatusBoard) setPlayers(list []PlayerInfo, nameCount int, nameAt func(int) string) {
	byName := make(map[string]struct{}, nameCount)
	for i := range nameCount {
		byName[tools.AsLowerCaseString(nameAt(i))] = struct{}{}
	}
	b.publishPlayers(append([]PlayerInfo(nil), list...), byName)
}

func (b *StatusBoard) publishPlayers(list []PlayerInfo, byName map[string]struct{}) {
	b.players.Store(&playersView{list: list, byName: byName})
}

var _ Status = (*StatusBoard)(nil)
