// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"slices"
	"strings"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
)

type admissionProfile struct {
	name    string
	manager uint8
	premium bool
	bypass  bool
	refusal string
}

func (g *Game) checkAdmission(a *admissionAttempt, rec *persist.PlayerRecord, live *Player, result admissionResult) admissionProfile {
	req, policy := a.req, result.policy
	p := admissionProfile{name: req.Identity.Name}
	if !g.admissionIdentityAllowed(req) {
		p.refusal = loginNotLoaded
		return p
	}
	var group *datapack.Group
	var premium bool
	if live != nil {
		group, premium, p.manager = g.Group(uint32(live.groupID)), live.premiumDays != 0, live.acctManager
		if p.manager == managerNamelock && live.manager.renamedTo != "" {
			p.manager = managerNone
		}
	} else {
		group, premium = g.Group(uint32(rec.GroupID)), rec.PremiumDays != 0
	}
	flag := func(f enums.PlayerFlags) bool { return group != nil && group.HasFlag(uint64(f)) }
	custom := func(f enums.PlayerCustomFlags) bool { return group != nil && group.HasCustomFlag(uint64(f)) }
	if policy.IPBanned {
		p.refusal = loginIPBan
		return p
	}
	if policy.AccountBanned && !policy.CannotBeBanned {
		p.refusal = loginBanishText(policy.AccountBan, "account", result.accountBanAdmin)
		return p
	}
	if policy.PlayerBanFound && !flag(enums.PlayerFlag_CannotBeBanned) {
		p.refusal = loginBanishText(policy.PlayerBan, "character", result.playerBanAdmin)
		return p
	}
	if policy.NameLocked && req.AccountID != 1 {
		if !g.cfgBool(config.NamelockManager) || live != nil && live.acctManager != managerNamelock {
			p.refusal = "Your character has been namelocked."
			return p
		}
		p.manager, p.name = managerNamelock, "Account Manager"
	} else if g.literalManager(req) {
		p.manager = managerNew
		if req.AccountID != 1 {
			p.manager = managerAccount
		}
	}
	if req.GameMaster && !custom(enums.PlayerCustomFlag_GamemasterPrivileges) {
		p.refusal = "You are not a gamemaster! Turn off the gamemaster mode in your IP changer."
	} else if !flag(enums.PlayerFlag_CanAlwaysLogin) {
		p.refusal = loginClosedMessage(g.curState())
	}
	if p.refusal == "" && p.manager == managerNone && g.cfgBool(config.OnePlayerOnAccount) &&
		!policy.CanLoginMulti && g.admissionAccountOccupied(a) {
		p.refusal = loginSameAccount
	}
	p.premium = premium || flag(enums.PlayerFlag_IsAlwaysPremium) || g.cfgBool(config.FreePremium)
	p.bypass = p.manager != managerNone || flag(enums.PlayerFlag_CanAlwaysLogin) ||
		p.premium && g.cfgBool(config.PremiumSkipWait)
	return p
}

func (g *Game) publishAdmission(a *admissionAttempt) {
	result := a.result.result
	if a.phase == admissionReconnect {
		g.reconnectAdmission(a, result)
		return
	}
	req, client := a.req, a.client
	if g.playerByGUID(req.Identity.GUID) != nil {
		if !g.literalManager(req) {
			a.result = nil
			if !g.routeAdmission(a) {
				g.endAdmission(a)
			}
			return
		}
		if !managerWithoutAssets(&result.record) || g.managerTemplateHasAssets(req.Identity.GUID) {
			g.refuseAdmission(a, loginDuplicate)
			return
		}
	}
	p := g.checkAdmission(a, &result.record, nil, result)
	if g.retryStaleAdmission(a) {
		return
	}
	if g.loginPersistenceFailed() {
		g.rejectAdmissions("")
		return
	}
	if !g.admitLogin(a, p) {
		return
	}
	if admissionEnded(req, client) {
		g.endAdmission(a)
		return
	}
	if g.barrierOn() && !g.clientMayAttempt(client) {
		g.refuseAdmission(a, loginAdmissionClosed)
		return
	}
	player := g.newPlayer(req.Identity.Name, client)
	player.name = p.name
	player.setID()
	player.acctManager = p.manager
	if p.manager == managerNamelock {
		player.manager.oldName = req.Identity.Name
	}
	req.Ctx = a.parent
	a.placing = true
	setLoginVIPNames(client, result.vipNames)
	g.placeLogin(player, req, &result.record, client, func() {
		a.published = !player.provisionalLogin && g.livePlayer(player.id) == player && player.client == client
		if g.admissions.pending[a.client] == a {
			g.endAdmission(a)
		}
		g.wakeAdmissions()
	})
}

func setLoginVIPNames(client GameClient, names map[uint32]string) {
	if target, ok := client.(interface{ SetLoginVIPNames(map[uint32]string) }); ok && names != nil {
		target.SetLoginVIPNames(names)
	}
}

func managerWithoutAssets(rec *persist.PlayerRecord) bool {
	return rec.SaveDisabled && len(rec.Inventory) == 0 && len(rec.Depots) == 0 &&
		rec.Balance == 0 && rec.GuildID == 0 && len(rec.Storage) == 0
}

func (g *Game) managerTemplateHasAssets(guid uint32) bool {
	return slices.ContainsFunc(g.playerOrder, func(p *Player) bool {
		return p.guid == guid && !p.IsRemoved() && !liveManagerWithoutAssets(p)
	})
}

func liveManagerWithoutAssets(p *Player) bool {
	return p.IsAccountManager() && p.rec != nil && managerWithoutAssets(p.rec) &&
		p.guildID == 0 && len(p.depots) == 0 && len(p.storage) == 0 && len(p.textStorage) == 0 &&
		!slices.ContainsFunc(p.inventory[:], func(item *Item) bool { return item != nil })
}

func (g *Game) reconnectAdmission(a *admissionAttempt, result admissionResult) {
	p := g.livePlayer(a.liveID)
	if !admissionMatches(p, a.req) {
		g.refuseAdmission(a, loginDuplicate)
		return
	}
	profile := g.checkAdmission(a, nil, p, result)
	if g.retryStaleAdmission(a) {
		return
	}
	if result.vipNames != nil && !slices.Equal(a.result.vip, p.vipList) {
		a.result = nil
		return
	}
	if g.loginPersistenceFailed() {
		g.rejectAdmissions("")
		return
	}
	if profile.refusal != "" {
		g.refuseAdmission(a, profile.refusal)
		return
	}
	if admissionEnded(a.req, a.client) {
		g.endAdmission(a)
		return
	}
	if p.client != nil {
		g.scheduleAdmissionReconnect(a, p)
		return
	}
	setLoginVIPNames(a.client, result.vipNames)
	g.attachAdmissionReconnect(a, p, profile)
}

func (g *Game) scheduleAdmissionReconnect(a *admissionAttempt, p *Player) {
	if g.barrierOn() {
		g.scheduleBarrierReconnect(a, p)
		return
	}
	if a.replacing || !g.cfgBool(config.ReplaceKickOnLogin) {
		g.refuseAdmission(a, loginDuplicate)
		return
	}
	var event dispatch.EventID
	event = g.addEvent(time.Second, func() {
		if a.reconnect != event || g.admissions.pending[a.client] != a {
			return
		}
		a.reconnect = 0
		g.pumpAdmissions()
	})
	if event == 0 {
		g.refuseAdmission(a, loginNotLoaded)
		return
	}
	a.reconnect = event
	a.replacing = true
	p.pendingReconnects++
	p.isConnecting = true
	g.chatRemoveUserFromAllChannels(p)
	p.client.Disconnect()
	a.result = nil
}

func (g *Game) attachAdmissionReconnect(a *admissionAttempt, p *Player, profile admissionProfile) {
	req, client := a.req, a.client
	req.Ctx = a.parent
	g.endAdmission(a)
	if !admissionEnded(req, client) {
		if p.acctManager == managerNamelock && p.manager.renamedTo != "" {
			previousName := p.name
			p.nameDesc = req.Identity.Name + strings.TrimPrefix(p.nameDesc, p.manager.oldName)
			p.name, p.acctManager = profile.name, profile.manager
			p.manager = accountDialogue{accountID: req.AccountID, townID: p.manager.townID, oldName: req.Identity.Name}
			g.publishPlayers()
			if g.presenceObserver != nil && p.name != previousName {
				g.presenceObserver.PlayerRemoved(p.id)
				g.presenceObserver.PlayerAdded(p.id, p.name)
			}
			if profile.manager == managerNone {
				p.setClient(client)
				p.provisionalLogin = true
				p.os, p.version, p.ip = req.OS, req.Version, req.IP
				p.sendCreatureAppear(&p.Creature)
				g.finishLogin(p, req, client)
				a.published = g.livePlayer(p.id) == p && p.client == client
				return
			}
		}
		g.attachLogin(p, req, client)
		a.published = true
	}
}
