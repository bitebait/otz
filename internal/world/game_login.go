// SPDX-License-Identifier: GPL-3.0-or-later

// Login rejects with opcode 0x14 and uses 0x16 for the waiting list.
// Look up character bans by player GUID, which is the persistent bans.value key.

package world

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
)

const (
	managerNone     uint8 = 0
	managerNew      uint8 = 1
	managerAccount  uint8 = 2
	managerNamelock uint8 = 3
)

const (
	magicEffectPoff = 2
)

// Login handles a player or cast viewer login request.
func (g *Game) Login(req LoginRequest, client GameClient) {
	if g.barrierOn() && !g.clientMayAttempt(client) {
		refuseLogin(req, client, loginAdmissionClosed)
		return
	}
	if g.admissions != nil && req.Mode != LoginViewer {
		g.requestAdmission(req, client)
		return
	}
	g.waitRentPlayer(0, req.Name)
	if !g.loginStateAllows(client) {
		return
	}
	if req.Mode == LoginManager && !g.cfgBool(config.AccountManager) {
		refuseLogin(req, client, loginNotLoaded)
		return
	}
	if req.Mode == LoginViewer {
		g.loginViewer(req, client)
		return
	}
	players := g.playersNamed(req.Name)
	var existing *Player
	if len(players) > 0 {
		existing = players[g.rnd.IntN(len(players))]
	}
	if existing == nil || req.Name == "Account Manager" || g.cfgNum(config.AllowClones) > int32(len(players)) {
		g.loginNew(req, client)
		return
	}
	if !g.waitRentPlayer(existing.guid, req.Name) {
		client.DisconnectClient(0x14, "Server is shutting down.")
		return
	}
	if existing.accountID != req.AccountID {
		client.DisconnectClient(0x14, "You are already logged in.")
		return
	}
	if existing.client != nil {
		if g.barrierOn() {
			g.scheduleDirectBarrierReconnect(existing, req, client)
			return
		}
		if !g.cfgBool(config.ReplaceKickOnLogin) {
			client.DisconnectClient(0x14, "You are already logged in.")
			return
		}
		// Leave channels before disconnecting so the old session gets the channel-close packets.
		g.chatRemoveUserFromAllChannels(existing)
		existing.client.Disconnect()
		id := existing.id
		if g.addEvent(1000*time.Millisecond, func() {
			existing.pendingReconnects--
			existing.isConnecting = existing.pendingReconnects != 0
			if transport, ok := client.(interface{ Closing() bool }); ok && transport.Closing() {
				return
			}
			g.connect(id, req, client)
		}) != 0 {
			existing.pendingReconnects++
			existing.isConnecting = true
		}
		return
	}
	g.connect(existing.id, req, client)
}

func (g *Game) loginPersistenceFailed() bool {
	if g.saves.failure != nil {
		return true
	}
	if job := g.saves.active.Load(); job != nil {
		select {
		case <-job.done:
			return job.result.Outcome == persist.WorldSaveIndeterminate
		default:
		}
	}
	return false
}

func (g *Game) loginStateAllows(client GameClient) bool {
	if g.loginPersistenceFailed() {
		client.Disconnect()
		return false
	}
	switch g.curState() {
	case GAMESTATE_SHUTDOWN:
		client.Disconnect()
		return false
	case GAMESTATE_MAINTAIN:
		client.DisconnectClient(0x14, loginMaintenance)
		return false
	default:
		return true
	}
}

func (g *Game) loginClosedMessage(p *Player) string {
	if p.HasFlag(enums.PlayerFlag_CanAlwaysLogin) {
		return ""
	}
	return loginClosedMessage(g.curState())
}

func loginClosedMessage(state GameState) string {
	switch state {
	case GAMESTATE_CLOSING:
		return "Gameworld is just going down, please come back later."
	case GAMESTATE_CLOSED:
		return "Gameworld is currently closed, please come back later."
	default:
		return ""
	}
}

func (g *Game) loginNew(req LoginRequest, client GameClient) {
	if g.Players == nil || g.Moderation == nil || g.Accounts == nil || g.Directory == nil {
		client.DisconnectClient(0x14, loginNotLoaded)
		return
	}
	p := g.newPlayer(req.Name, client)
	p.setID()
	fail := func(text string) {
		g.releaseAutoID(&p.Creature)
		client.DisconnectClient(0x14, text)
	}

	pre, ok := g.Players.LoadPlayer(req.Name, true)
	if !ok {
		fail(loginNotLoaded)
		return
	}
	if !g.waitRentPlayer(pre.GUID, req.Name) {
		fail(loginNotLoaded)
		return
	}
	p.applyPreload(&pre)

	ban := persist.BanRecord{Value: p.guid, Param: uint32(persist.PlayerBanBanishment), Type: persist.BanPlayer}
	if b, found := g.Moderation.GetBanData(ban); found && !p.HasFlag(enums.PlayerFlag_CannotBeBanned) {
		fail(g.banishText(b))
		return
	}

	if g.Moderation.IsPlayerBanished(p.guid, persist.PlayerBanLock) && req.AccountID != 1 {
		if g.cfgBool(config.NamelockManager) {
			p.name = "Account Manager"
			p.acctManager = managerNamelock
			p.manager.oldName = req.Name
		} else {
			fail("Your character has been namelocked.")
			return
		}
	} else if p.name == "Account Manager" && g.cfgBool(config.AccountManager) {
		if req.AccountID != 1 {
			p.acctManager = managerAccount
		} else {
			p.acctManager = managerNew
		}
	}

	if req.GameMaster && !p.HasCustomFlag(enums.PlayerCustomFlag_GamemasterPrivileges) {
		fail("You are not a gamemaster! Turn off the gamemaster mode in your IP changer.")
		return
	}

	if message := g.loginClosedMessage(p); message != "" {
		fail(message)
		return
	}

	if g.cfgBool(config.OnePlayerOnAccount) && !p.IsAccountManager() &&
		!g.Accounts.HasCustomFlag(req.AccountID, enums.PlayerCustomFlag_CanLoginMultipleCharacters) {
		found := false
		tmp := g.playersByAccount(req.AccountID)
		for _, o := range tmp {
			if o.name == req.Name {
				found = true
				break
			}
		}
		if len(tmp) > 0 && !found {
			fail(loginSameAccount)
			return
		}
	}

	if slot, retry := g.waitForLogin(p, req.IP); slot != 0 {
		g.releaseAutoID(&p.Creature)
		client.SendWaitingList(slot, retry)
		return
	}

	full, ok := g.Players.LoadPlayer(req.Name, false)
	if !ok {
		fail(loginNotLoaded)
		return
	}
	g.placeLogin(p, req, &full, client, func() {})
}

func (g *Game) placeLogin(p *Player, req LoginRequest, full *persist.PlayerRecord, client GameClient, done func()) {
	p.authAccountID = req.AccountID
	p.manager.accountID = req.AccountID
	p.manager.townID = uint32(g.cfgNum(config.DefaultTownId))
	p.provisionalLogin = true
	if frame, ok := client.(interface{ HoldLoginOutput() }); ok && g.saves.ordered != nil {
		frame.HoldLoginOutput()
	}
	var loadedUIDs []*Item
	p.applyFullWithUIDs(full, &loadedUIDs)
	p.version, p.os = req.Version, req.OS
	p.ip = req.IP
	if !g.placeCreature(&p.Creature, p.loginPos, false) && !g.placeCreature(&p.Creature, p.masterPos, true) {
		if registry, ok := g.Scripts.(interface{ RemoveUniqueThingIfCurrent(*Item) }); ok {
			for _, item := range loadedUIDs {
				registry.RemoveUniqueThingIfCurrent(item)
			}
		}
		g.releaseAutoID(&p.Creature)
		if !admissionTransportClosing(client) && (req.Ctx == nil || !errors.Is(req.Ctx.Err(), context.Canceled)) {
			client.DisconnectClient(0x14, "Temple position is wrong. Contact with the administration.")
		}
		done()
		return
	}
	finish := func() {
		if g.saves.failure == nil && g.curState() != GAMESTATE_SHUTDOWN {
			g.finishLogin(p, req, client)
		} else {
			client.Disconnect()
		}
		done()
	}
	if p.appearancePending {
		p.appearanceDone = finish
	} else {
		finish()
	}
}

func (g *Game) finishLogin(p *Player, req LoginRequest, client GameClient) {
	// Run the login event before enabling incoming packets.
	if !p.IsRemoved() && g.Scripts != nil && !g.Scripts.OnLogin(p) {
		g.rejectLogin(p)
		return
	}
	if p.IsRemoved() {
		return
	}
	p.provisionalLogin = false
	if p.os >= enums.CLIENTOS_OTCLIENT_LINUX && g.Scripts != nil && g.Scripts.HasCreatureEvent("ExtendedOpcode") {
		p.RegisterEvent("ExtendedOpcode")
	}
	p.lastLoad = g.now()
	p.lastLogin = max(g.nowSeconds(), p.lastLogin+1)
	if admissionTransportClosing(client) || req.Ctx != nil && errors.Is(req.Ctx.Err(), context.Canceled) {
		g.ClientDetached(p.id, client)
		return
	}
	if !g.publicationAllowed(client, p) {
		g.rejectLogin(p)
		return
	}
	g.markPublished(client, p)
	client.Accept(p.id, p.IsAccountManager())
}

// Roll back provisional placement even when the save fails.
func (g *Game) rejectLogin(p *Player) {
	if p.IsRemoved() {
		return
	}
	if client := p.client; client != nil {
		p.setClient(nil)
		client.Disconnect()
	}
	displayEffect := g.Scripts.OnLogout(p, true)
	if p.IsRemoved() {
		return
	}
	if g.saves.ordered != nil {
		g.queueDeparture(p, departureRejected, displayEffect, func(bool) {})
		return
	}
	tp, saved := p.saveForLogoutRecord()
	if p.IsRemoved() || p.tile == nil {
		return
	}
	if !saved {
		g.keepOrphan(p, tp)
	}
	p.closeLogoutTradeAndParty()
	p.finishLogout()
	if displayEffect && !p.IsGhost() {
		g.addMagicEffect(p.Position(), magicEffectPoff)
	}
	g.removePlacedCreature(&p.Creature)
}

func (g *Game) banishText(b persist.BanRecord) string {
	var admin string
	if b.AdminID != 0 && g.Directory != nil {
		admin, _ = g.Directory.GetNameByGUID(b.AdminID, true)
	}
	return loginBanishText(b, "character", admin)
}

func loginBanishText(b persist.BanRecord, subject, admin string) string {
	deletion := b.Expires < 0
	name := "Automatic "
	if b.AdminID == 0 {
		if deletion {
			name += "deletion"
		} else {
			name += "banishment"
		}
	} else if admin != "" {
		name = admin
	}
	s := "Your " + subject + " has been "
	if deletion {
		s += "deleted"
	} else {
		s += "banished"
	}
	s += " at:\n" + formatDateEx(int64(b.Added)) + " by: " + name + ",\nfor the following reason:\n" + getReason(int32(b.Reason)) +
		".\nThe action taken was:\n" + getAction(b.Action, false) + ".\nThe comment given was:\n" + b.Comment + ".\nYour "
	if deletion {
		s += subject + " won't be undeleted."
	} else {
		s += "banishment will be lifted at:\n" + formatDateEx(int64(b.Expires))
	}
	return s + "."
}

func (g *Game) connect(playerID uint32, req LoginRequest, client GameClient) {
	p := g.livePlayer(playerID)
	if p != nil && !g.waitRentPlayer(p.guid, req.Name) {
		client.Disconnect()
		return
	}
	if !g.loginStateAllows(client) {
		return
	}
	if transport, ok := client.(interface{ Closing() bool }); ok && transport.Closing() {
		return
	}
	if p == nil || g.livePlayer(playerID) != p || p.client != nil || !strings.EqualFold(p.name, req.Name) || p.accountID != req.AccountID {
		client.DisconnectClient(0x14, "You are already logged in.")
		return
	}
	if message := g.loginClosedMessage(p); message != "" {
		client.DisconnectClient(0x14, message)
		return
	}
	g.attachLogin(p, req, client)
}

func (g *Game) attachLogin(p *Player, req LoginRequest, client GameClient) {
	if !g.publicationAllowed(client, p) {
		client.DisconnectClient(0x14, loginAdmissionClosed)
		return
	}
	g.publishLoginFrame(p, req, client)
}

// publishLoginFrame binds the client and sends its login view before this queue pass returns.
func (g *Game) publishLoginFrame(p *Player, req LoginRequest, client GameClient) {
	p.setClient(client)
	g.markPublished(client, p)
	client.Accept(p.id, p.IsAccountManager())
	p.sendCreatureAppear(&p.Creature)
	p.os, p.version, p.ip = req.OS, req.Version, req.IP
	p.lastLoad = g.now()
	p.lastLogin = max(g.nowSeconds(), p.lastLogin+1)
}

// Detaching an old connection must not clear its replacement or remove the player.
func (g *Game) ClientDetached(playerID uint32, client SessionClient) {
	delete(g.statements, client)
	if v := g.castViewers[client]; v != nil {
		g.detachViewer(v, true)
		return
	}
	if c := g.creatures[playerID]; c != nil && c.player != nil && c.player.client == client {
		c.player.setClient(nil)
	}
}

// IsCurrentPlayerClient validates the session when a queued command runs.
func (g *Game) IsCurrentPlayerClient(pid uint32, client SessionClient) bool {
	g.assertOnQueue("IsCurrentPlayerClient")
	p := g.PlayerByID(pid)
	return client != nil && p != nil && !p.IsRemoved() && p.client == client
}

// PlayerLogout handles a voluntary or forced player logout.
func (g *Game) PlayerLogout(playerID uint32) {
	if p := g.protocolPlayer(playerID); p != nil { // Logout uses the session's player pointer even when the creature is marked removed.
		g.logoutPlayerWithMode(p, true, false, departureVoluntary)
	}
}

func (g *Game) logoutPlayer(p *Player, displayEffect, forceLogout bool) bool {
	return g.logoutPlayerWithMode(p, displayEffect, forceLogout, departureLogout)
}

func (g *Game) logoutPlayerWithMode(p *Player, displayEffect, forceLogout bool, mode departureMode) bool {
	if g.saves.session.departureBlocked(p) {
		return false
	}
	if g.saves.ordered == nil && (!g.waitRentPlayer(p.guid, "") || g.WaitForWorldPersistence() != nil) {
		return false
	}
	if p.shopClosing {
		return false
	}
	if !p.IsRemoved() {
		if !forceLogout {
			if !p.HasCustomFlag(enums.PlayerCustomFlag_CanLogoutAnytime) {
				if p.tile.HasFlag(TILESTATE_NOLOGOUT) {
					p.SendCancelMessage(enums.RET_YOUCANNOTLOGOUTHERE)
					return false
				}
				if !p.tile.HasFlag(TILESTATE_PROTECTIONZONE) && p.HasCondition(conditionInFight, anyConditionSubID) {
					p.SendCancelMessage(enums.RET_YOUMAYNOTLOGOUTDURINGAFIGHT)
					return false
				}
				if g.Scripts != nil && !g.Scripts.OnLogout(p, false) {
					return false
				}
			} else if g.Scripts != nil {
				g.Scripts.OnLogout(p, true)
			}
		} else if g.Scripts != nil && !g.Scripts.OnLogout(p, true) {
			return false
		}
	}
	if p.IsRemoved() {
		if p.client != nil {
			p.client.Disconnect()
		}
		return true
	}
	if g.saves.ordered != nil {
		if !g.queueDeparture(p, mode, displayEffect, func(bool) {}) {
			p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
		}
		return false
	}
	return g.removeCreature(&p.Creature, displayEffect)
}

// KickPlayer disconnects a player by runtime identifier.
func (g *Game) KickPlayer(playerID uint32, displayEffect bool) {
	if p := g.livePlayer(playerID); p != nil {
		p.kickPlayer(displayEffect, true)
	}
}

// RemoveCreature removes a creature from the map and its world indexes.
func (g *Game) RemoveCreature(c *Creature) bool { return g.removeCreature(c, false) }

// A Lua veto during shutdown must not prevent saving or stop shutdown from completing.
func (g *Game) ShutdownPlayers() error {
	var failed []string
	for _, p := range g.OnlinePlayers() {
		if p.IsRemoved() {
			continue
		}
		displayEffect := p.client != nil
		if g.Scripts != nil && !g.Scripts.OnLogout(p, true) {
			displayEffect = false
		}
		if !p.IsRemoved() && !g.removeCreature(&p.Creature, displayEffect) {
			failed = append(failed, p.Name())
		}
		if client := p.client; p.IsRemoved() && client != nil {
			// The stopped queue already rejects the release posted by the protocol during SIGTERM.
			g.ClientDetached(p.id, client)
			p.ReleaseClient(client)
		}
	}
	return failedPlayersError(failed)
}

func failedPlayersError(names []string) error {
	if len(names) == 0 {
		return nil
	}
	return fmt.Errorf("failed to save players during shutdown: %s", strings.Join(names, ", "))
}

// LoadGameState restores script globals, the message of the day, and the online record.
func (g *Game) LoadGameState() {
	if g.Scripts != nil {
		g.Scripts.LoadGlobalStorage()
	}
	if g.Metadata == nil {
		return
	}
	if id, text, ok := g.Metadata.LoadMotd(); ok {
		g.motdID, g.motd = id, text
	} else {
		g.fail("> ERROR: Failed to load motd!")
		g.motdID = int32(5 + g.rnd.IntN(496))
	}
	if rec, ok := g.Metadata.LoadRecord(); ok {
		g.playersRecord = rec
	} else {
		g.fail("> ERROR: Failed to load players record!")
	}
	if g.Status != nil {
		g.Status.SetPlayersRecord(g.playersRecord)
		g.Status.SetMotdID(uint32(g.motdID))
	}
}

// LoginMOTD resolves the text and signed ID together. A failed save rolls back only the ID.
func (g *Game) LoginMOTD() (int32, string) {
	g.assertOnQueue("LoginMOTD")
	cfg := g.cfg()
	if cfg == nil {
		return g.motdID, g.motd
	}
	text := cfg.String(config.Motd)
	if g.motd == text {
		return g.motdID, g.motd
	}
	g.motd = text
	g.motdID++
	if g.Metadata == nil || !g.Metadata.SaveMotd(g.motdID, text) {
		g.motdID--
	}
	if g.Status != nil {
		g.Status.SetMotdID(uint32(g.motdID))
	}
	return g.motdID, g.motd
}
