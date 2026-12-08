// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/tools"
)

// SetPresenceObserver sets the recipient of player presence updates.
func (g *Game) SetPresenceObserver(observer PresenceObserver) {
	g.assertOnQueue("SetPresenceObserver")
	g.presenceObserver = observer
}

// ManagerUsers returns the player records used by the manager interface.
func (g *Game) ManagerUsers() []ManagerUser {
	g.assertOnQueue("ManagerUsers")
	users := make([]ManagerUser, 0, len(g.playerOrder))
	for _, p := range g.playerOrder {
		if !p.IsRemoved() {
			users = append(users, managerUser(p))
		}
	}
	slices.SortFunc(users, func(a, b ManagerUser) int {
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	return users
}

func managerUser(p *Player) ManagerUser {
	return ManagerUser{ID: p.id, Name: p.name, Group: p.GroupID(), Vocation: p.VocationID(), Level: p.level, MagicLevel: p.MagicLevel()}
}

// ManagerUser looks up one player record for the manager interface.
func (g *Game) ManagerUser(id uint32) (ManagerUser, bool) {
	g.assertOnQueue("ManagerUser")
	if p := g.livePlayer(id); p != nil {
		return managerUser(p), true
	}
	return ManagerUser{}, false
}

// ManagerChannels returns the channels exposed to the manager interface.
func (g *Game) ManagerChannels() []ManagerChannel {
	g.assertOnQueue("ManagerChannels")
	channels := g.cs().normal
	var result []ManagerChannel
	for _, id := range sortedChanIDs(channels) {
		if g.chatIsPublic(id) {
			c := channels[id]
			result = append(result, ManagerChannel{ID: id, Name: c.name, Flags: c.flags, Users: uint16(len(c.users))})
		}
	}
	return result
}

// ManagerChannelUsers lists the users in a manager-visible channel.
func (g *Game) ManagerChannelUsers(id uint16) ([]uint32, bool) {
	g.assertOnQueue("ManagerChannelUsers")
	c := g.cs().normal[id]
	if c == nil || !g.chatIsPublic(id) {
		return nil, false
	}
	users := c.userList()
	ids := make([]uint32, len(users))
	for i, p := range users {
		ids[i] = p.id
	}
	return ids, true
}

// ManagerTalk sends a manager message to a channel.
func (g *Game) ManagerTalk(id uint16, name string, class enums.SpeakClasses, text string) bool {
	g.assertOnQueue("ManagerTalk")
	c := g.cs().normal[id]
	return c != nil && g.chatIsPublic(id) && c.talkNick(name, class, text)
}

type sessionStatement struct {
	emission                   StatementEmission
	valid, consumed, ambiguous bool
}

// ReserveStatementID allocates an identifier for a reportable statement.
func (g *Game) ReserveStatementID() uint32 {
	g.assertOnQueue("ReserveStatementID")
	// The speech packet uses uint32, but a report identifies it with uint16.
	g.statementID = g.statementID%0xffff + 1
	return g.statementID
}

// RecordStatement stores the context needed to report a statement.
func (g *Game) RecordStatement(client SessionClient, id uint32, emission StatementEmission) {
	g.assertOnQueue("RecordStatement")
	p := g.playersByClient[client]
	if id == 0 || p == nil {
		return
	}
	if p.seenStatementIDs == nil {
		p.seenStatementIDs = new([1024]uint64)
	}
	key := uint16(id)
	word := &p.seenStatementIDs[key/64]
	mask := uint64(1) << (key % 64)
	seen := *word&mask != 0
	*word |= mask
	if !p.canReportStatements() {
		return
	}
	if g.statements == nil {
		g.statements = make(map[SessionClient]map[uint16]sessionStatement)
	}
	registry := g.statements[client]
	if registry == nil {
		registry = make(map[uint16]sessionStatement)
		g.statements[client] = registry
	}
	if seen {
		registry[key] = sessionStatement{ambiguous: true}
		return
	}
	if id == uint32(key) && emission.Reportable {
		registry[key] = sessionStatement{emission: emission, valid: true}
	} else {
		registry[key] = sessionStatement{}
	}
}

func (p *Player) canReportStatements() bool {
	return p != nil && !p.IsAccountManager() && p.group != nil &&
		(p.group.NameViolationFlags|p.group.StatementViolationFlags)&(1<<enums.ACTION_STATEMENT) != 0
}

func violationTimes(text string, action enums.ViolationAction, now int64) (string, enums.ViolationAction, [3]int64, bool) {
	var ends [3]int64
	start := strings.IndexByte(text, '{')
	if start < 0 {
		return text, action, ends, true
	}
	end := strings.IndexByte(text[start+1:], '}')
	if end < 0 {
		return text, action, ends, true
	}
	end += start + 1
	index := 0
	for _, field := range strings.Split(text[start+1:end], ",") {
		if field == "delete" {
			action = enums.ACTION_DELETION
			continue
		}
		if index >= len(ends) {
			return "", action, ends, false
		}
		expires := now
		for _, part := range strings.Split(field, "+") {
			if part == "" {
				continue
			}
			var unit uint32
			switch part[0] {
			case 's':
				unit = 1
			case 'm':
				unit = 60
			case 'h':
				unit = 3600
			case 'd':
				unit = 86400
			case 'w':
				unit = 604800
			case 'o':
				unit = 2592000
			case 'y':
				unit = 31536000
			default:
				continue
			}
			count := uint32(tools.Atoi(part[1:]))
			if count == 0 {
				count = 1
			}
			expires += int64(count * unit) // Preserve the unsigned 32-bit product before widening to Unix seconds.
			ends[index] = expires
		}
		index++
	}
	return text[end+1:], action, ends, true
}

// PlayerViolationWindow submits a rule violation from the client's report window.
func (g *Game) PlayerViolationWindow(pid uint32, client SessionClient, req RuleViolationRequest) {
	g.PlayerViolationWindowFrom(pid, client, req, tools.NameSourceInternal)
}

// PlayerViolationWindowFrom applies moderation to the selected character when authorized.
func (g *Game) PlayerViolationWindowFrom(pid uint32, client SessionClient, req RuleViolationRequest, source tools.NameSource) {
	g.assertOnQueue("PlayerViolationWindow")
	admin := g.livePlayer(pid)
	if admin == nil || client == nil || admin.client != client || admin.group == nil || g.Moderation == nil || g.Players == nil || g.Accounts == nil {
		return
	}
	action := enums.ViolationAction(req.Action)
	if action > enums.ACTION_DELETION {
		return
	}
	now := g.nowSeconds()
	comment, action, ends, ok := violationTimes(req.Comment, action, now)
	const ipBanFlag = 128
	ng, sg := uint16(admin.group.NameViolationFlags), uint16(admin.group.StatementViolationFlags)
	if !ok || req.Reason > admin.group.ViolationReasons ||
		(req.IPBan && (ng&ipBanFlag == 0 || sg&ipBanFlag == 0)) || (ng|sg)&(1<<action) == 0 {
		admin.SendCancel(violationNoAuth)
		return
	}
	if limit := uint32(g.cfgNum(config.MaxViolationcommentSize)); uint32(len(comment)) > limit {
		admin.SendCancel(fmt.Sprintf("The comment may not exceed limit of %d characters.", limit))
		return
	}
	v := violationWindowAction{admin: admin, store: g.Moderation, action: action, comment: comment, ends: ends, now: now}
	if msg := g.loadViolationTarget(&v, req.Target, source); msg != "" {
		admin.SendCancel(msg)
		return
	}
	if msg := g.recordViolation(&v, client, req); msg != "" {
		admin.SendCancel(msg)
		return
	}
	g.announceViolation(&v, req)
	g.kickViolationTarget(v.target, v.kickAction)
	g.Accounts.SaveAccount(v.account)
}

const violationNoAuth = "You do not have authorization for this action."

type violationWindowAction struct {
	admin, target *Player
	store         persist.Moderation
	name, comment string
	guid, ip      uint32
	account       persist.Account
	action        enums.ViolationAction
	ends          [3]int64
	now           int64
	notesLimit    uint32
	kickAction    persist.PlayerBan
}

func (g *Game) loadViolationTarget(v *violationWindowAction, name string, source tools.NameSource) string {
	const missing = "A player with this name does not exist."
	var accountID, expectedGUID uint32
	if _, typed := g.Directory.(persist.PlayerNameResolver); typed {
		hit, status, err := g.resolveDirectoryName(name, source, false)
		if err != nil || status != tools.NameFound {
			return missing
		}
		name, expectedGUID = hit.Canonical, hit.GUID
		v.target = g.playerByGUID(expectedGUID)
		if v.target != nil && v.target.name != name {
			return missing
		}
	} else {
		var status tools.NameStatus
		v.target, status = g.resolveOnlineName(name, source, nil)
		if status == tools.NameAmbiguous {
			return missing
		}
		if v.target != nil {
			name = v.target.name
		}
	}
	v.name = tools.AsLowerCaseString(name)
	if target := v.target; target != nil {
		v.guid, accountID, v.ip = target.guid, target.accountID, target.IP()
		if target.HasFlag(enums.PlayerFlag_CannotBeBanned) {
			return violationNoAuth
		}
	} else if rec, loaded, err := g.readPlayer(name); err == nil && loaded {
		if expectedGUID != 0 && (rec.GUID != expectedGUID || rec.Name != name) {
			return missing
		}
		v.guid, accountID, v.ip = rec.GUID, rec.AccountID, rec.LastIP
		if g.Groups != nil {
			if group := g.Groups.Get(uint32(rec.GroupID)); group != nil && group.HasFlag(uint64(enums.PlayerFlag_CannotBeBanned)) {
				return violationNoAuth
			}
		}
	}
	if v.guid == 0 || v.name == "account manager" {
		return missing
	}
	v.account = g.Accounts.LoadAccount(accountID, true)
	return ""
}

func (g *Game) recordViolation(v *violationWindowAction, client SessionClient, req RuleViolationRequest) string {
	store, admin, action := v.store, v.admin, v.action
	accountNo, reason := v.account.Number, uint32(req.Reason)
	guid, comment, ends := v.guid, v.comment, v.ends
	kickAction := persist.PlayerBanBanishment
	nameReportType := persist.PlayerBan(g.cfgNum(config.NameReportType))
	expiry := func(override int64, key config.NumberKey) int64 {
		if override != 0 {
			return override
		}
		return v.now + int64(g.cfgNum(key))
	}
	playerBan := func(until int64) bool {
		return store.AddPlayerBanishment(guid, until, reason, action, comment, admin.guid, nameReportType, "")
	}
	accountBan := func(until int64) bool {
		return store.AddAccountBanishment(accountNo, until, reason, action, comment, admin.guid, guid, "")
	}
	notesLimit := uint32(g.cfgNum(config.NotationsToBan))
	switch action {
	case enums.ACTION_STATEMENT:
		record := g.statements[client][req.StatementID]
		if !record.valid || record.consumed || record.ambiguous || record.emission.AuthorGUID != guid ||
			record.emission.Text != req.Statement || tools.AsLowerCaseString(record.emission.Name) != v.name {
			return "Statement has been already reported."
		}
		store.AddStatement(guid, reason, comment, admin.guid, -1, req.Statement)
		g.statements[client][req.StatementID] = sessionStatement{consumed: true}
		kickAction = persist.PlayerBanReport
	case enums.ACTION_NAMEREPORT:
		until := int64(-1)
		if nameReportType == persist.PlayerBanBanishment {
			until = expiry(ends[0], config.BanLength)
		}
		if !playerBan(until) {
			return "Player has been already reported."
		}
		if nameReportType == persist.PlayerBanBanishment {
			v.account.Warnings++
		}
		kickAction = nameReportType
	case enums.ACTION_NOTATION, enums.ACTION_BANISHMENT, enums.ACTION_BANREPORT, enums.ACTION_BANFINAL, enums.ACTION_BANREPORTFINAL:
		if action == enums.ACTION_NOTATION {
			if !store.AddNotation(accountNo, reason, comment, admin.guid, guid, "") {
				return "Unable to perform action."
			}
			if store.GetNotationsCount(accountNo, 0) < notesLimit {
				kickAction = persist.PlayerBanReport
				break
			}
			action = enums.ACTION_BANISHMENT
		}
		report := action
		final := action == enums.ACTION_BANFINAL || action == enums.ACTION_BANREPORTFINAL
		v.account.Warnings++
		until := int64(-1)
		if v.account.Warnings >= g.cfgNum(config.WarningsToDeletion) {
			action = enums.ACTION_DELETION
		} else if final || v.account.Warnings >= g.cfgNum(config.WarningsToFinalban) {
			until = expiry(ends[0], config.FinalbanLength)
		} else {
			until = expiry(ends[0], config.BanLength)
		}
		if !accountBan(until) {
			return "Account is already banned."
		}
		if final && action != enums.ACTION_DELETION {
			v.account.Warnings += g.cfgNum(config.WarningsToFinalban) - 1
		}
		if report == enums.ACTION_BANREPORT || report == enums.ACTION_BANREPORTFINAL {
			until = -1
			if report == enums.ACTION_BANREPORT && nameReportType == persist.PlayerBanBanishment {
				until = expiry(ends[1], config.FinalbanLength)
			}
			playerBan(until)
		}
	case enums.ACTION_DELETION:
		v.account.Warnings++
		if !accountBan(-1) {
			return "Account is currently banned or already deleted."
		}
	}
	if req.IPBan && v.ip != 0 {
		store.AddIPBanishment(v.ip, expiry(ends[2], config.IpbanishmentLength), reason, comment, admin.guid, 0xffffffff, "")
	}
	if kickAction == persist.PlayerBanBanishment {
		store.RemoveNotations(accountNo, 0)
	}
	v.action, v.kickAction, v.notesLimit = action, kickAction, notesLimit
	return ""
}

func (g *Game) announceViolation(v *violationWindowAction, req RuleViolationRequest) {
	admin, action := v.admin, v.action
	broadcast := g.cfgBool(config.BroadcastBanishments)
	text := "You have"
	if broadcast {
		text = admin.name + " has"
	}
	text += fmt.Sprintf(" taken the action %q", getAction(action, req.IPBan))
	if action == enums.ACTION_NOTATION {
		text += fmt.Sprintf(" (%d left to banishment)", v.notesLimit-v.store.GetNotationsCount(v.account.Number, 0))
	} else if action == enums.ACTION_STATEMENT {
		text += " for the statement: \"" + req.Statement + "\""
	}
	text += fmt.Sprintf(" against: %s (Warnings: %d), with reason: \"%s\", and comment: \"%s\".",
		v.name, v.account.Warnings, getReason(int32(req.Reason)), v.comment)
	if broadcast {
		g.broadcastMessage(text, enums.MSG_STATUS_WARNING)
	} else {
		admin.SendTextMessage(enums.MSG_STATUS_CONSOLE_RED, text)
	}
}

func (g *Game) kickViolationTarget(target *Player, kickAction persist.PlayerBan) {
	if target == nil || kickAction <= persist.PlayerBanReport {
		return
	}
	word := "banished"
	if kickAction == persist.PlayerBanLock {
		word = "namelocked"
	}
	target.SendTextMessage(enums.MSG_INFO_DESCR, "You have been "+word+".")
	g.addMagicEffect(target.Position(), uint8(enums.MAGIC_EFFECT_WRAPS_GREEN))
	g.addEvent(time.Second, func() {
		if g.livePlayer(target.id) == target {
			g.logoutPlayer(target, false, true)
		}
	})
}
