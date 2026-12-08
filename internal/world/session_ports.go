// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

// LoginMode selects between player and cast viewer login.
type LoginMode uint8

const (
	LoginNormal LoginMode = iota
	LoginManager
	LoginViewer
)

// CastTicket identifies the authenticated cast and the host session it belongs to.
type CastTicket struct {
	ownerID  uint32
	revision uint64
	client   SessionClient
}

// CastInfo describes a cast displayed in the viewer's login list.
type CastInfo struct {
	Name              string
	Viewers           uint8
	PasswordProtected bool
}

// RuleViolationRequest contains the details submitted for a rule violation report.
type RuleViolationRequest struct {
	Target, Comment, Statement string
	Reason, Action             uint8
	StatementID                uint16
	IPBan                      bool
}

// StatementEmission records the sender and context of a reportable statement.
type StatementEmission struct {
	AuthorGUID uint32
	Name, Text string
	Class      enums.SpeakClasses
	Reportable bool
}

// ManagerUser contains the player information used by the manager interface.
type ManagerUser struct {
	Name                                   string
	ID, Group, Vocation, Level, MagicLevel uint32
}

// ManagerChannel describes a channel exposed to the manager interface.
type ManagerChannel struct {
	ID, Flags, Users uint16
	Name             string
}

// PresenceObserver receives player presence and chat events for the manager interface.
type PresenceObserver interface {
	PlayerAdded(playerID uint32, name string)
	PlayerRemoved(playerID uint32)
}

// QuestEntry describes a quest in a player's quest log.
type QuestEntry struct {
	ID       uint16
	Name     string
	Complete bool
}

// QuestMission describes a mission shown in a quest's detail view.
type QuestMission struct {
	Name, Description string
}

// MonsterCreateResult describes the result of creating a monster for placement.
type MonsterCreateResult uint8

const (
	MonsterTypeMissing MonsterCreateResult = iota
	MonsterPlacementRefused
	MonsterPlaced
)

// SessionCommands handles login and session lifecycle commands.
type SessionCommands interface {
	Login(req LoginRequest, client GameClient)
	// CancelLogin drops the pending login of client, if any. Repeated calls have no effect.
	CancelLogin(client SessionClient)
	ClientDetached(playerID uint32, client SessionClient)
	IsCurrentPlayerClient(pid uint32, client SessionClient) bool
	PlayerLogout(playerID uint32)
	PlayerReceivePing(playerID uint32)
}

// MovementCommands handles player movement and orientation requests.
type MovementCommands interface {
	PlayerMove(playerID uint32, dir position.Direction)
	PlayerAutoWalk(playerID uint32, path []position.Direction)
	PlayerStopAutoWalk(playerID uint32)
	PlayerTurn(playerID uint32, dir position.Direction)
	PlayerFollow(pid, targetID uint32)
}

// CombatCommands handles client combat requests and settings.
type CombatCommands interface {
	PlayerSetFightModes(pid uint32, fight FightMode, chase ChaseMode, secure SecureMode)
	PlayerSetAttackedCreature(pid, targetID uint32)
	PlayerCancelAttackAndFollow(playerID uint32)
}

// ItemCommands handles client item and container interactions.
type ItemCommands interface {
	// PlayerMoveThing receives the wire sprite as uint16 and a signed stack index.
	PlayerMoveThing(pid uint32, from position.Position, spriteID uint16, stack int16, to position.Position, count uint8)
	PlayerLookAt(playerID uint32, pos position.Position, spriteID uint16, stackpos int16)
	PlayerUseItem(pid uint32, pos position.Position, stackpos int16, index uint8, spriteID uint16, isHotkey bool)
	PlayerUseItemEx(pid uint32, from position.Position, fromStack int16, fromSprite uint16,
		to position.Position, toStack int16, toSprite uint16, isHotkey bool)
	PlayerUseBattleWindow(pid uint32, from position.Position, fromStack int16, creatureID uint32,
		spriteID uint16, isHotkey bool)
	PlayerWriteItem(pid, windowTextID uint32, text string)
	PlayerCloseContainer(pid uint32, cid uint8)
	PlayerMoveUpContainer(pid uint32, cid uint8)
	PlayerUpdateContainer(pid uint32, cid uint8)
	PlayerRotateItem(pid uint32, pos position.Position, spriteID uint16, stack int16)
}

// NameCommands accepts client fields with the encoding in effect at decode time.
type NameCommands interface {
	AuthenticateCastFrom(name, password string, source tools.NameSource) (CastTicket, string)
	PlayerSayFrom(playerID uint32, channelID uint16, class enums.SpeakClasses, receiver, text string, source tools.NameSource)
	PlayerOpenPrivateChannelFrom(pid uint32, name string, source tools.NameSource)
	PlayerChannelInviteFrom(pid uint32, name string, source tools.NameSource)
	PlayerChannelExcludeFrom(pid uint32, name string, source tools.NameSource)
	PlayerProcessRuleViolationFrom(pid uint32, reporter string, source tools.NameSource)
	PlayerCloseRuleViolationFrom(pid uint32, reporter string, source tools.NameSource)
	PlayerViolationWindowFrom(pid uint32, client SessionClient, req RuleViolationRequest, source tools.NameSource)
	PlayerUpdateHouseWindowFrom(pid uint32, listID uint8, windowTextID uint32, text string, source tools.NameSource)
	PlayerAddVIPFrom(pid uint32, name string, source tools.NameSource)
}

var _ NameCommands = (*Game)(nil)

// ChatCommands handles client speech and chat channel requests.
type ChatCommands interface {
	PlayerSay(playerID uint32, channelID uint16, class enums.SpeakClasses, receiver, text string)
	PlayerRequestChannels(pid uint32)
	PlayerOpenChannel(pid uint32, ch uint16)
	PlayerCloseChannel(pid uint32, ch uint16)
	PlayerOpenPrivateChannel(pid uint32, name string)
	PlayerCreatePrivateChannel(pid uint32)
	PlayerChannelInvite(pid uint32, name string)
	PlayerChannelExclude(pid uint32, name string)
	ReserveStatementID() uint32
	RecordStatement(client SessionClient, id uint32, emission StatementEmission)
}

// ReportCommands handles reports sent by the client.
type ReportCommands interface {
	PlayerProcessRuleViolation(pid uint32, reporter string)
	PlayerCloseRuleViolation(pid uint32, reporter string)
	PlayerCancelRuleViolation(pid uint32)
	PlayerReportBug(pid uint32, comment string)
	PlayerViolationWindow(pid uint32, client SessionClient, req RuleViolationRequest)
}

// PlayerCustomCommands handles extension opcodes, outfits, house windows, quests, and VIP lists.
type PlayerCustomCommands interface {
	PlayerExtendedOpcode(pid uint32, op uint8, buffer string)
	PlayerUpdateHouseWindow(pid uint32, listID uint8, windowTextID uint32, text string)
	PlayerRequestOutfit(pid uint32)
	PlayerChangeOutfit(pid uint32, outfit enums.Outfit)
	PlayerQuestLog(pid uint32)
	PlayerQuestLine(pid uint32, questID uint16)
	PlayerAddVIP(pid uint32, name string)
	PlayerRemoveVIP(pid, guid uint32)
}

// CommerceCommands handles client requests for shops and player trades.
type CommerceCommands interface {
	PlayerLookInShop(pid uint32, spriteID uint16, count uint8)
	PlayerPurchaseItem(pid uint32, spriteID uint16, subType, amount uint8, ignoreCapacity, backpacks bool)
	PlayerSellItem(pid uint32, spriteID uint16, subType, amount uint8, ignoreEquipped bool)
	PlayerCloseShop(pid uint32)
	PlayerCloseNPCChannel(pid uint32)
	PlayerRequestTrade(pid uint32, pos position.Position, stack int16, partnerID uint32, spriteID uint16)
	PlayerLookInTrade(pid uint32, counter bool, index int32)
	PlayerAcceptTrade(pid uint32)
	PlayerCloseTrade(pid uint32)
}

// PartyCommands handles client requests to manage a player party.
type PartyCommands interface {
	PlayerInviteToParty(pid, targetID uint32)
	PlayerJoinParty(pid, leaderID uint32)
	PlayerRevokePartyInvitation(pid, targetID uint32)
	PlayerPassPartyLeadership(pid, targetID uint32)
	PlayerLeaveParty(pid uint32)
	PlayerSharePartyExperience(pid uint32, active bool)
}

// CastCommands handles client requests to interact with a cast.
type CastCommands interface {
	AuthenticateCast(name, password string) (CastTicket, string)
	ViewerLogout(client SessionClient)
	ViewerSay(client SessionClient, channelID uint16, class enums.SpeakClasses, text string)
	ViewerPing(client SessionClient)
	ViewerRequestChannels(client SessionClient)
	ViewerOpenChannel(client SessionClient)
}

// ManagerCommands handles administrative queries and actions from the manager interface.
type ManagerCommands interface {
	ManagerUsers() []ManagerUser
	ManagerUser(id uint32) (ManagerUser, bool)
	ManagerChannels() []ManagerChannel
	ManagerChannelUsers(channelID uint16) ([]uint32, bool)
	ManagerTalk(channelID uint16, name string, class enums.SpeakClasses, text string) bool
}
