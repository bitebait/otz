// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"sort"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/tools"
)

// RuleViolationEntry describes an open player report.
type RuleViolationEntry struct {
	Reporter *Creature
	Text     string
	Time     uint32
}

type ruleViolation struct {
	reporter   *Player
	gamemaster *Player
	text       string
	time       uint32 // Unix seconds truncated to 32 bits.
	isOpen     bool
}

func (p *Player) sendRuleViolationsChannel(id uint16) {
	if p.client == nil {
		return
	}
	var open []RuleViolationEntry
	for _, rid := range p.g.ruleViolationIDs() {
		if r := p.g.cs().reports[rid]; r.isOpen && r.reporter != nil {
			open = append(open, RuleViolationEntry{Reporter: &r.reporter.Creature, Text: r.text, Time: r.time})
		}
	}
	p.client.SendRuleViolationsChannel(id, open)
}

func (p *Player) sendRemoveReport(name string) {
	if p.client != nil {
		p.client.SendRemoveReport(name)
	}
}

func (p *Player) sendRuleViolationCancel(name string) {
	if p.client != nil {
		p.client.SendRuleViolationCancel(name)
	}
}

func (p *Player) sendLockRuleViolation() {
	if p.client != nil {
		p.client.SendLockRuleViolation()
	}
}

func (g *Game) ruleViolationIDs() []uint32 {
	ids := make([]uint32, 0, len(g.cs().reports))
	for id := range g.cs().reports {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func (g *Game) rvrUsers() []*Player {
	if c := g.cs().normal[channelRVRID]; c != nil {
		return c.userList()
	}
	return nil
}

func (g *Game) cancelRuleViolation(p *Player) bool {
	s := g.cs()
	r, ok := s.reports[p.id]
	if !ok {
		return false
	}
	if !r.isOpen && r.gamemaster != nil {
		r.gamemaster.sendRuleViolationCancel(p.name)
	} else {
		for _, u := range g.rvrUsers() {
			u.sendRemoveReport(p.name)
		}
	}
	delete(s.reports, p.id)
	return true
}

func (g *Game) closeRuleViolation(p *Player) bool {
	s := g.cs()
	if _, ok := s.reports[p.id]; !ok {
		return false
	}
	delete(s.reports, p.id)
	p.sendLockRuleViolation()
	for _, u := range g.rvrUsers() {
		u.sendRemoveReport(p.name)
	}
	return true
}

// PlayerProcessRuleViolation lets a moderator pick up an open report.
func (g *Game) PlayerProcessRuleViolation(pid uint32, reporter string) {
	g.PlayerProcessRuleViolationFrom(pid, reporter, tools.NameSourceInternal)
}

// PlayerProcessRuleViolationFrom assigns an open report to the moderator who picked it up.
func (g *Game) PlayerProcessRuleViolationFrom(pid uint32, reporter string, source tools.NameSource) {
	g.assertOnQueue("PlayerProcessRuleViolation")
	p := g.livePlayer(pid)
	if p == nil || !p.HasFlag(enums.PlayerFlag_CanAnswerRuleViolations) {
		return
	}
	rep, _ := g.resolveOnlineName(reporter, source, nil)
	if rep == nil {
		return
	}
	r, ok := g.cs().reports[rep.id]
	if !ok || !r.isOpen {
		return
	}
	r.isOpen = false
	r.gamemaster = p
	for _, u := range g.rvrUsers() {
		u.sendRemoveReport(rep.name)
	}
}

// PlayerCloseRuleViolation closes a report handled by a moderator.
func (g *Game) PlayerCloseRuleViolation(pid uint32, reporter string) {
	g.PlayerCloseRuleViolationFrom(pid, reporter, tools.NameSourceInternal)
}

// PlayerCloseRuleViolationFrom closes the report belonging to the selected online reporter.
func (g *Game) PlayerCloseRuleViolationFrom(pid uint32, reporter string, source tools.NameSource) {
	g.assertOnQueue("PlayerCloseRuleViolation")
	p := g.livePlayer(pid)
	if p == nil || !p.HasFlag(enums.PlayerFlag_CanAnswerRuleViolations) {
		return
	}
	if rep, _ := g.resolveOnlineName(reporter, source, nil); rep != nil {
		g.closeRuleViolation(rep)
	}
}

// PlayerCancelRuleViolation withdraws the player's open report.
func (g *Game) PlayerCancelRuleViolation(pid uint32) {
	g.assertOnQueue("PlayerCancelRuleViolation")
	if p := g.livePlayer(pid); p != nil {
		g.cancelRuleViolation(p)
	}
}

func (g *Game) playerReportRuleViolation(p *Player, text string) bool {
	if g.cfgNum(config.AllowClones) != 0 { // Any nonzero AllowClones value disables reports.
		p.SendTextMessage(enums.MSG_INFO_DESCR, "Rule violation reports are disabled.")
		return false
	}
	g.cancelRuleViolation(p)
	r := &ruleViolation{reporter: p, text: text, time: uint32(g.nowSeconds()), isOpen: true}
	// Record the report even when channel 3 is absent.
	g.cs().reports[p.id] = r
	c := g.cs().normal[channelRVRID]
	if c == nil {
		return false
	}
	for _, u := range c.userList() {
		u.SendToChannel(&p.Creature, enums.SPEAK_RVR_CHANNEL, text, channelRVRID, r.time)
	}
	return true
}

func (g *Game) playerContinueReport(p *Player, text string) bool {
	r, ok := g.cs().reports[p.id]
	if !ok || r.gamemaster == nil {
		return false
	}
	r.gamemaster.sendCreatureSay(&p.Creature, enums.SPEAK_RVR_CONTINUE, text, nil)
	p.SendTextMessage(enums.MSG_STATUS_SMALL, "Message sent to Gamemaster.")
	return true
}
