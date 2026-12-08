// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

type guildChatFx struct {
	s  *scenario
	cl map[string]*recClient
	gf *guildFake
}

// guildChatFixture builds online and offline guild roles and a rival guild.
func guildChatFixture(t *testing.T) *guildChatFx {
	t.Helper()
	s, cl, gf := guildScenario(t, "levelToFormGuild = 8\n",
		gfx{"Alice", pos(110, 105, 7), 4, func(r *persist.PlayerRecord) {
			inGuild(1, 13, enums.GUILDLEVEL_LEADER, "Clan", "Leader")(r)
			r.Sex = 0
		}},
		gfx{"Bob", pos(111, 105, 7), 4, inGuild(1, 12, enums.GUILDLEVEL_VICE, "Clan", "Vice-Leader")},
		gfx{"Cid", pos(112, 105, 7), 4, inGuild(1, 11, enums.GUILDLEVEL_MEMBER, "Clan", "Member")},
		gfx{"Dan", pos(113, 105, 7), 4, nil},
	)
	for guid, name := range map[uint32]string{9: "Fulano", 10: "Gina", 11: "Hank"} {
		rec := s.record(guid, pos(100, 100, 7))
		if name == "Gina" {
			rec.PremiumDays = 0
		}
		s.store.add(name, rec)
	}
	s.must(func() {
		gf.addGuild(1, "Clan", 1)
		gf.addGuild(2, "Other", 11)
		gf.rankOf[1], gf.rankOf[2], gf.rankOf[3], gf.rankOf[10], gf.rankOf[11] = 13, 12, 11, 11, 21
		gf.premium[10], gf.levels[10] = true, 5
		for _, n := range []string{"Alice", "Bob", "Cid"} {
			s.g.PlayerRequestChannels(s.pl(n).id)
			s.g.PlayerOpenChannel(s.pl(n).id, 0)
		}
	})
	return &guildChatFx{s: s, cl: cl, gf: gf}
}

var guildChatNames = []string{"Alice", "Bob", "Cid", "Dan"}

// say sends speech to channel 0 and captures each client’s ordered output.
func (f *guildChatFx) say(who, text string) (bool, map[string][]string) {
	var ret bool
	marks := map[string]int{}
	for _, n := range guildChatNames {
		marks[n] = len(f.cl[n].events())
	}
	f.s.must(func() {
		ret = f.s.g.chatTalkToChannel(f.s.pl(who), enums.SPEAK_CHANNEL_Y, text, 0)
	})
	got := map[string][]string{}
	for _, n := range guildChatNames {
		if ev := only(since(f.cl[n], marks[n]), "tochan:", "cancel:", "text:", "closepriv:"); len(ev) != 0 {
			got[n] = ev
		}
	}
	return ret, got
}

func tochanW(speaker, msg string) string {
	return fmt.Sprintf("tochan:0:%d:%s:%s:0", int(enums.SPEAK_CHANNEL_W), speaker, msg)
}

// all returns the output expected by all three channel members.
func all(speaker, msg string, extra map[string][]string) map[string][]string {
	m := map[string][]string{}
	for _, n := range []string{"Alice", "Bob", "Cid"} {
		m[n] = []string{tochanW(speaker, msg)}
	}
	for k, v := range extra {
		m[k] = append(m[k], v...)
	}
	return m
}

func only1(who, ev string) map[string][]string { return map[string][]string{who: {ev}} }

func (f *guildChatFx) check(t *testing.T, who, text string, wantRet bool, want map[string][]string) {
	t.Helper()
	ret, got := f.say(who, text)
	if ret != wantRet {
		t.Errorf("%s %q: return %t, expected %t", who, text, ret, wantRet)
	}
	for _, n := range guildChatNames {
		if !slices.Equal(got[n], want[n]) {
			t.Errorf("%s %q → %s received %q, expected %q", who, text, n, got[n], want[n])
		}
	}
}

func TestGuildChannelInviteRevokeRanks(t *testing.T) {
	f := guildChatFixture(t)
	gf := f.gf
	invite := "Alice has invited you to join the guild, Clan. You may join this guild by writing: !joinguild Clan"
	f.check(t, "Alice", "!invite Dan", true, all("Alice", "Alice has invited Dan to the guild.", only1("Dan", infoText(invite))))
	f.s.must(func() {
		if d := f.s.pl("Dan"); fmt.Sprint(d.guild.invites) != "[1]" {
			t.Errorf("online guest invitation: %v", d.guild.invites)
		}
	})
	f.check(t, "Alice", "!invite dan", true, only1("Alice", cancelText("A player with that name has already been invited to your guild.")))
	f.check(t, "Alice", "!invite Cid", true, only1("Alice", cancelText("A player with that name is already in a guild.")))
	f.check(t, "Alice", "!invite", true, only1("Alice", cancelText("Invalid guildcommand parameters.")))
	f.check(t, "Cid", "!invite Dan", true, only1("Cid", cancelText("You don't have rights to invite players to your guild.")))
	f.check(t, "Alice", "!invite fulano", true, all("Alice", "Alice has invited Fulano to the guild.", nil))
	if !gf.invited[[2]uint32{1, 9}] {
		t.Error("InvitePlayer(1, 9)")
	}
	f.check(t, "Alice", "!invite FULANO", true, only1("Alice", cancelText("A player with that name has already been invited to your guild.")))
	f.check(t, "Alice", "!invite gina", true, only1("Alice", cancelText("A player with that name is already in a guild.")))
	f.check(t, "Alice", "!invite Nobody", true, only1("Alice", cancelText("A player with that name does not exist.")))
	f.check(t, "Alice", "!revoke Dan", true, all("Alice", "Alice has revoked the guildinvite of Dan.",
		only1("Dan", infoText("Alice has revoked your invite to her guild."))))
	f.check(t, "Alice", "!revoke Dan", true, only1("Alice", cancelText("A player with that name is not invited to your guild.")))
	f.check(t, "Alice", "!revoke Cid", true, only1("Alice", cancelText("A player with that name is already in a guild.")))
	f.check(t, "Alice", "!revoke fulano", true, all("Alice", "Alice has revoked the guildinvite of Fulano.", nil))
	if gf.invited[[2]uint32{1, 9}] {
		t.Error("RevokeInvite(1, 9)")
	}
	f.check(t, "Alice", "!revoke fulano", true, only1("Alice", cancelText("A player with that name is not invited to your guild.")))
	f.check(t, "Alice", "!revoke Nobody", true, only1("Alice", cancelText("A player with that name does not exist.")))
	f.check(t, "Cid", "!revoke Dan", true, only1("Cid", cancelText("You don't have rights to revoke an invite of someone in your guild.")))
	f.check(t, "Alice", "!revoke", true, only1("Alice", cancelText("Invalid guildcommand parameters.")))
	f.check(t, "Alice", "!promote Cid", true, all("Alice", "Alice has promoted Cid to Vice-Leader.", nil))
	f.check(t, "Alice", "!promote Cid", true, only1("Alice", cancelText("You can only promote Members to Vice-Leaders.")))
	f.check(t, "Alice", "!demote Cid", true, all("Alice", "Alice has demoted Cid to Member.", nil))
	f.check(t, "Alice", "!demote Cid", true, only1("Alice", cancelText("You can only demote Vice-Leaders to Members.")))
	f.s.must(func() {
		g, cid := f.s.g, f.s.pl("Cid")
		g.Config = testConfig(t, "ingameGuildManagement = true\nfreePremium = false\n")
		cid.premiumDays = 0
	})
	f.check(t, "Alice", "!promote Cid", true, only1("Alice", cancelText("A player with that name does not have a premium account.")))
	f.check(t, "Alice", "!promote Dan", true, only1("Alice", cancelText("A player with that name is not in a guild.")))
	f.check(t, "Alice", "!promote Nobody", true, only1("Alice", cancelText("A player with that name does not exist.")))
	f.check(t, "Alice", "!promote", true, only1("Alice", cancelText("Invalid guildcommand parameters.")))
	f.check(t, "Bob", "!promote Cid", true, only1("Bob", cancelText("You are not the leader of your guild.")))
	f.check(t, "Alice", "!promote gina", true, all("Alice", "Alice has promoted Gina to Vice-Leader.", nil))
	f.check(t, "Alice", "!promote gina", true, only1("Alice", cancelText("You can only promote Members to Vice-Leaders.")))
	f.check(t, "Alice", "!promote hank", true, nil)
	f.check(t, "Alice", "!demote gina", true, all("Alice", "Alice has demoted Gina to Member.", nil))
	f.check(t, "Alice", "!demote gina", true, only1("Alice", cancelText("You can only demote Vice-Leaders to Members.")))
	gf.premium[10] = false
	f.check(t, "Alice", "!promote gina", true, only1("Alice", cancelText("A player with that name does not have a premium account.")))
	gf.premium[10] = true
	f.check(t, "Alice", "!promote gina", true, all("Alice", "Alice has promoted Gina to Vice-Leader.", nil))
	f.check(t, "Alice", "!passleadership gina", true, only1("Alice", cancelText("The new guild leader has to be at least Level 8.")))
	f.check(t, "Alice", "!passleadership Dan", true, only1("Alice", cancelText("A player with that name is not in a guild.")))
	f.check(t, "Alice", "!passleadership Cid", true, only1("Alice", cancelText("A player with that name is not a Vice-Leader.")))
	f.check(t, "Alice", "!passleadership", true, only1("Alice", cancelText("Invalid guildcommand parameters.")))
}

func TestGuildChannelNickRankMotd(t *testing.T) {
	f := guildChatFixture(t)
	gf := f.gf
	nickShort, nickLong := "That guildnick is too short, please select a longer one.", "That guildnick is too long, please select a shorter one."
	f.check(t, "Alice", "!nick Cid, Tank", true, all("Alice", `Alice has set the guildnick of Cid to "Tank".`, nil))
	f.check(t, "Alice", "!nick Alice, Boss", true, all("Alice", `Alice has set her guildnick to "Boss".`, nil))
	f.s.must(func() {
		if f.s.pl("Cid").GuildNick() != "Tank" || f.s.pl("Alice").GuildNick() != "Boss" {
			t.Errorf("nicknames: %q %q", f.s.pl("Cid").GuildNick(), f.s.pl("Alice").GuildNick())
		}
	})
	f.check(t, "Cid", "!nick Cid, Tanker", true, only1("Cid", cancelText("You may only change the guild nick of players that have a lower rank than you.")))
	f.check(t, "Alice", "!nick Cid,ab", true, only1("Alice", cancelText(nickShort)))
	f.check(t, "Alice", "!nick Cid, abcdefghijklmnopqrstu", true, only1("Alice", cancelText(nickLong)))
	f.check(t, "Alice", "!nick Cid, 1abc", true, only1("Alice", cancelText("That guildnick is not valid.")))
	f.check(t, "Alice", "!nick Dan, Tank", true, only1("Alice", cancelText("A player with that name is not in a guild.")))
	f.check(t, "Alice", "!nick Cid", true, only1("Alice", cancelText("Invalid guildcommand parameters.")))
	f.check(t, "Alice", "!nick gina, Tank", true, all("Alice", `Alice has set the guildnick of Gina to "Tank".`, nil))
	if gf.nicks[10] != "Tank" {
		t.Errorf("SetGuildNick(10): %q", gf.nicks[10])
	}
	f.check(t, "Alice", "!nick Nobody, Tank", true, only1("Alice", cancelText("A player with that name does not exist.")))
	f.check(t, "Alice", "!nick fulano, Tank", true, only1("Alice", cancelText("A player with that name is not in any guild.")))
	f.check(t, "Alice", "!nick fulano, ab", true, only1("Alice", cancelText("A player with that name is not in any guild.")))
	f.check(t, "Alice", "!nick gina, ab", true, only1("Alice", cancelText(nickShort)))
	f.check(t, "Alice", "!nick hank, Tank", true, only1("Alice", cancelText("A player with that name is not in your guild.")))
	f.check(t, "Alice", "!setrankname Member, Soldier", true, all("Alice", `Alice has renamed the guildrank: "Member", to: "Soldier".`, nil))
	f.s.must(func() {
		if got := f.s.pl("Cid").RankName(); got != "Soldier" {
			t.Errorf("online with this rank_id change name: %q", got)
		}
		if got := f.s.pl("Bob").RankName(); got != "Vice-Leader" {
			t.Errorf("other posts are: %q", got)
		}
	})
	f.check(t, "Alice", "!setrankname Nope, Abc", true, only1("Alice", cancelText("There is no such rankname in your guild.")))
	f.check(t, "Alice", "!setrankname Soldier, Leader", true, only1("Alice", cancelText("There is already a rank in your guild with that name.")))
	f.check(t, "Alice", "!setrankname Soldier, ab", true, only1("Alice", cancelText("The new rankname is too short.")))
	f.check(t, "Alice", "!setrankname Soldier, abcdefghijklmnopqrstu", true, only1("Alice", cancelText("The new rankname is too long.")))
	f.check(t, "Alice", "!setrankname Soldier, 1abc", true, only1("Alice", cancelText("The new guildrank contains invalid characters.")))
	f.check(t, "Alice", "!setrankname Soldier", true, only1("Alice", cancelText("Invalid guildcommand parameters")))
	f.check(t, "Cid", "!setrankname A, Bcd", true, only1("Cid", cancelText("You are not the leader of your guild.")))
	f.check(t, "Alice", "!setmotd Hello guild", true, all("Alice", "Alice has set the Message of the Day to: Hello guild", nil))
	if gf.guilds[1].motd != "Hello guild" {
		t.Errorf("SetMotd: %q", gf.guilds[1].motd)
	}
	f.check(t, "Alice", "!setmotd", true, only1("Alice", cancelText("Invalid guildcommand parameters.")))
	f.check(t, "Alice", "!setmotd x", true, only1("Alice", cancelText("That motd is too short.")))
	f.check(t, "Alice", "!setmotd "+strings.Repeat("a", 225), true, only1("Alice", cancelText("That motd is too long.")))
	f.check(t, "Alice", "!setmotd "+strings.Repeat("a", 224), true, all("Alice", "Alice has set the Message of the Day to: "+strings.Repeat("a", 224), nil))
	f.check(t, "Cid", "!setmotd Hello", true, only1("Cid", cancelText("Only the leader of your guild can set the guild motd.")))
	f.check(t, "Alice", "!setmotd Hello\x00World", true, all("Alice", "Alice has set the Message of the Day to: Hello", nil))
	if gf.guilds[1].motd != "Hello\x00World" {
		t.Errorf("the saved motd is the entire text: %q", gf.guilds[1].motd)
	}
	f.check(t, "Alice", "!cleanmotd", true, all("Alice", "Alice has cleaned the Message of the Day.", nil))
	if gf.guilds[1].motd != "" {
		t.Error("cleanmotd")
	}
	f.check(t, "Cid", "!cleanmotd", true, only1("Cid", cancelText("Only the leader of your guild can clean the guild motd.")))
	list := fmt.Sprintf("tochan:0:%d:Alice:Guild commands with parameters: disband, invite[name], leave, kick[name], revoke[name], demote[name], promote[name], passleadership[name], nick[name, nick], setrankname[oldName, newName], setmotd[text] and cleanmotd.:0", int(enums.SPEAK_CHANNEL_W))
	f.check(t, "Alice", "!commands", true, only1("Alice", list))
	f.check(t, "Alice", "/commands", true, only1("Alice", list))
	f.check(t, "Alice", "!foo", false, nil)
}

func TestGuildChannelKickLeaveDisbandPass(t *testing.T) {
	f := guildChatFixture(t)
	gf := f.gf
	f.s.must(func() { f.s.pl("Cid").addEnemy(2, enums.War{War: 7}) })
	f.check(t, "Cid", "!leave", true, only1("Cid", cancelText("Your guild is currently at war, you cannot leave it right now.")))
	f.s.must(func() { f.s.pl("Cid").removeEnemy(2) })
	f.check(t, "Alice", "!leave", true, only1("Alice", cancelText("You cannot leave your guild because you are the leader of it, you have to pass the leadership to another member of your guild or disband the guild.")))
	f.check(t, "Bob", "!kick Cid", true, only1("Bob", cancelText("You are not the leader of your guild.")))
	f.check(t, "Alice", "!kick Alice", true, only1("Alice", cancelText("You may only kick players with a guild rank below your.")))
	f.check(t, "Alice", "!kick Dan", true, only1("Alice", cancelText("A player with that name is not in a guild.")))
	f.check(t, "Alice", "!kick Nobody", true, only1("Alice", cancelText("A player with that name does not exist.")))
	f.check(t, "Alice", "!kick", true, only1("Alice", cancelText("Invalid guildcommand parameters.")))
	f.s.must(func() { f.s.pl("Alice").addEnemy(2, enums.War{War: 7}) })
	f.check(t, "Alice", "!kick Cid", true, only1("Alice", cancelText("Your guild is currently at war, you cannot kick right now.")))
	f.s.must(func() { f.s.pl("Alice").removeEnemy(2) })
	f.check(t, "Alice", "!kick gina", true, all("Alice", "Gina has been kicked from the guild by Alice.", nil))
	if !slices.Contains(gf.calls, "ResetGuildInformation:10") || gf.rankOf[10] != 0 {
		t.Errorf("ResetGuildInformation(10): %v", gf.calls)
	}
	f.check(t, "Alice", "!kick hank", true, nil)
	_, got := f.say("Alice", "!kick Cid")
	wantCid := []string{tochanW("Alice", "Cid has been kicked from the guild by Alice."), "closepriv:0"}
	if !slices.Equal(got["Cid"], wantCid) || len(got["Alice"]) != 1 || len(got["Bob"]) != 1 {
		t.Errorf("kick Cid: %v", got)
	}
	f.s.must(func() {
		if cid := f.s.pl("Cid"); cid.guildID != 0 || cid.GuildName() != "" || cid.rankID != 0 {
			t.Errorf("Cid after kick: %d %q", cid.guildID, cid.GuildName())
		}
		if _, still := f.s.g.chatGetChannel(f.s.pl("Alice"), 0).users[f.s.pl("Cid").id]; still {
			t.Error("the expelled exits the guild channel")
		}
	})
	_, got = f.say("Bob", "!leave")
	if !slices.Equal(got["Bob"], []string{tochanW("Bob", "Bob has left the guild."), "closepriv:0"}) || len(got["Alice"]) != 1 {
		t.Errorf("Bob leaves: %v", got)
	}
}

func TestGuildChannelPassLeadership(t *testing.T) {
	f := guildChatFixture(t)
	gf := f.gf
	f.check(t, "Alice", "!passleadership Bob", true, all("Alice", "Alice has passed the guild leadership to Bob.", nil))
	f.s.must(func() {
		a, b := f.s.pl("Alice"), f.s.pl("Bob")
		if a.guildLevel != enums.GUILDLEVEL_VICE || b.guildLevel != enums.GUILDLEVEL_LEADER || a.RankName() != "Vice-Leader" || b.RankName() != "Leader" {
			t.Errorf("positions: %d/%q %d/%q", a.guildLevel, a.RankName(), b.guildLevel, b.RankName())
		}
	})
	if gf.guilds[1].owner != 2 || !slices.Contains(gf.calls, "UpdateOwnerID:1:2") {
		t.Errorf("UpdateOwnerID(1, 2): owner=%d", gf.guilds[1].owner)
	}
	f.check(t, "Alice", "!kick Cid", true, only1("Alice", cancelText("You are not the leader of your guild.")))
	f.s.must(func() { f.s.pl("Alice").level = 7 })
	f.check(t, "Bob", "!passleadership Alice", true, only1("Bob", cancelText("The new guild leader has to be at least Level 8.")))
	gf.rankOf[10] = 12
	gf.levels[10] = 7
	f.check(t, "Bob", "!passleadership gina", true, only1("Bob", cancelText("The new guild leader has to be at least Level 8.")))
	gf.levels[10] = 8
	before := len(gf.calls)
	f.check(t, "Bob", "!passleadership gina", true, all("Bob", "Bob has passed the guild leadership to Gina.", nil))
	if gf.guilds[1].owner != 10 || !slices.Contains(gf.calls[before:], "UpdateOwnerID:1:10") {
		t.Errorf("UpdateOwnerID(1, 10): owner=%d", gf.guilds[1].owner)
	}
	if gf.rankOf[10] != 13 {
		t.Errorf("Gina should be leader: rank %d", gf.rankOf[10])
	}
}

func TestGuildChannelDisband(t *testing.T) {
	f := guildChatFixture(t)
	gf := f.gf
	f.check(t, "Cid", "!disband", true, only1("Cid", cancelText("You are not the leader of your guild.")))
	var left int
	var guildID uint32
	f.s.must(func() {
		g := f.s.g
		guildID = f.s.pl("Alice").guildID
		channel := g.cs().guild[guildID]
		if channel == nil {
			t.Error("channel absent before dissolution")
		}
		f.s.pl("Dan").guild.invites = []uint32{1, 5}
		g.Scripts = &chatHooks{recScripts: f.s.scripts, leave: func(p *Player, ch uint16, _ []*Player) {
			left++
			if ch != channelGuildID || gf.HasGuild(p.guid) || gf.GuildExists(guildID) {
				t.Errorf("%s's onLeaveChannel callback should see the guild dissolution in the database", p.name)
			}
			if g.cs().guild[guildID] != channel {
				t.Errorf("channel removed before onLeaveChannel %s", p.name)
			}
		}}
	})
	ret, got := f.say("Alice", "!disband")
	if !ret {
		t.Error("disband returned true")
	}
	for _, n := range []string{"Alice", "Bob", "Cid"} {
		if !slices.Equal(got[n], []string{"closepriv:0"}) {
			t.Errorf("%s: %v, expected only channel closing (without warning)", n, got[n])
		}
	}
	if left != 3 || len(got["Dan"]) != 0 || !slices.Contains(gf.calls, "DisbandGuild:1") || gf.guilds[1] != nil {
		t.Errorf("channel outputs: %d, Dan: %v, calls: %v", left, got["Dan"], gf.calls)
	}
	f.s.must(func() {
		if _, exists := f.s.g.cs().guild[guildID]; exists {
			t.Errorf("guild channel %d still registered after dissolution", guildID)
		}
		for _, n := range []string{"Alice", "Bob", "Cid"} {
			if p := f.s.pl(n); p.guildID != 0 || p.GuildName() != "" {
				t.Errorf("%s continues in the guild", n)
			}
		}
		if d := f.s.pl("Dan"); fmt.Sprint(d.guild.invites) != "[5]" {
			t.Errorf("invitation to undone guild exits: %v", d.guild.invites)
		}
	})
}

func TestGuildChannelDisbandSQLFailure(t *testing.T) {
	f := guildChatFixture(t)
	gf := f.gf
	cancel, _ := CancelMessage(enums.RET_NOTPOSSIBLE)
	for _, phase := range []string{"UPDATE", "DELETE"} {
		t.Run(phase, func(t *testing.T) {
			var guildID uint32
			var channel *chatChannel
			f.s.must(func() {
				guildID = f.s.pl("Alice").guildID
				channel = f.s.g.cs().guild[guildID]
				gf.failClearGuildMembers = phase == "UPDATE"
				gf.failDisbandGuild = phase == "DELETE"
			})
			f.check(t, "Alice", "!disband", true, only1("Alice", cancelText(cancel)))
			f.s.must(func() {
				ch := f.s.g.cs().guild[guildID]
				if ch == nil || ch != channel {
					t.Error("channel changed after SQL failure")
					return
				}
				for _, name := range []string{"Alice", "Bob", "Cid"} {
					p := f.s.pl(name)
					if _, inChannel := ch.users[p.id]; p.guildID != 1 || !inChannel {
						t.Errorf("%s left the guild or the channel after the SQL failure", name)
					}
				}
			})
		})
	}
}

func TestGuildChannelNoGuild(t *testing.T) {
	f := guildChatFixture(t)
	f.s.must(func() {
		g, dan := f.s.g, f.s.pl("Dan")
		ch := g.chatGetChannel(f.s.pl("Alice"), 0)
		mark := len(f.cl["Dan"].events())
		if !g.guildChannelCommand(dan, ch, "!commands") || !f.cl["Dan"].has(cancelText("You are not in a guild.")) {
			t.Errorf("without guild: %v", since(f.cl["Dan"], mark))
		}
		dan.guildID = 77
		mark = len(f.cl["Dan"].events())
		if !g.guildChannelCommand(dan, ch, "!commands") || !f.cl["Dan"].has(cancelText("It seems like your guild does not exist anymore.")) {
			t.Errorf("missing guild: %v", since(f.cl["Dan"], mark))
		}
		dan.guildID = 0
	})
	for name, want := range map[string]bool{
		"Clan": true, "Dark Knights": true, "Mc'Donald": false, "Ab-cd": true, "clan": false, "": false, "Cl  an": false,
		"Claaaan": false, "Clan'": false, "Cl'": false, "Ab- cd": false, "Ab1": false, "Clan ": false, "A": true,
	} {
		if got := isValidName(name, true); got != want {
			t.Errorf("isValidName(%q, true) = %t, expected %t", name, got, want)
		}
	}
	if !isValidName("tank", false) || isValidName("1tank", false) || isValidName("Ta nK", false) {
		t.Error("isValidName(false): the 1st letter can be lowercase; a capital case only after space")
	}
}

// guildFake models guild persistence in memory.
type guildFake struct {
	*fakeStore
	gmu     sync.Mutex
	guilds  map[uint32]*gfGuild
	ranks   map[uint32]*gfRank
	rankOf  map[uint32]uint32
	invited map[[2]uint32]bool
	nicks   map[uint32]string
	premium map[uint32]bool
	levels  map[uint32]uint32
	nextID  uint32

	failCreate            bool
	failClearGuildMembers bool
	failDisbandGuild      bool
	warScript             map[uint32][]gfWar
	warCalls              []string
	calls                 []string
}

type gfGuild struct {
	id, owner  uint32
	name, motd string
}
type gfRank struct {
	id, guild uint32
	name      string
	level     enums.GuildLevel
}
type gfWar struct {
	res persist.WarResult
	ok  bool
}

func newGuildFake(base *fakeStore) *guildFake {
	return &guildFake{
		fakeStore: base, guilds: map[uint32]*gfGuild{}, ranks: map[uint32]*gfRank{}, rankOf: map[uint32]uint32{},
		invited: map[[2]uint32]bool{}, nicks: map[uint32]string{}, premium: map[uint32]bool{}, levels: map[uint32]uint32{},
		warScript: map[uint32][]gfWar{}, nextID: 100,
	}
}

func (f *guildFake) addGuild(id uint32, name string, owner uint32) {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	f.guilds[id] = &gfGuild{id: id, name: name, owner: owner}
	for lvl, rn := range map[enums.GuildLevel]string{3: "Leader", 2: "Vice-Leader", 1: "Member"} {
		f.ranks[id*10+uint32(lvl)] = &gfRank{id: id*10 + uint32(lvl), guild: id, name: rn, level: lvl}
	}
}

func (f *guildFake) rankByLevel(guild uint32, level enums.GuildLevel) *gfRank {
	for _, r := range f.ranks {
		if r.guild == guild && r.level == level {
			return r
		}
	}
	return nil
}

func (f *guildFake) GuildExists(id uint32) bool {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	return f.guilds[id] != nil
}
func (f *guildFake) GetGuildIDByName(name string) (uint32, bool) {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	for id, g := range f.guilds {
		if strings.EqualFold(g.name, name) {
			return id, true
		}
	}
	return 0, false
}
func (f *guildFake) GetGuildByID(id uint32) (string, bool) {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	if g := f.guilds[id]; g != nil {
		return g.name, true
	}
	return "", false
}
func (f *guildFake) GetRankEx(rankID, guild uint32, level enums.GuildLevel) (uint32, string, bool) {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf("GetRankEx:%d:%d:%d", rankID, guild, level))
	for _, r := range f.ranks {
		if r.guild == guild && r.level == level && (rankID == 0 || r.id == rankID) {
			return r.id, r.name, true
		}
	}
	return 0, "", false
}
func (f *guildFake) JoinGuild(guid, guild uint32) (uint32, string, bool) {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf("JoinGuild:%d:%d", guid, guild))
	r, g := f.rankByLevel(guild, enums.GUILDLEVEL_MEMBER), f.guilds[guild]
	if r == nil || g == nil {
		return 0, "", false
	}
	f.rankOf[guid] = r.id
	return r.id, g.name, true
}
func (f *guildFake) CreateGuild(name string, owner uint32) (uint32, uint32, bool) {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf("CreateGuild:%s:%d", name, owner))
	if f.failCreate {
		return 0, 0, false
	}
	f.nextID++
	id := f.nextID
	f.guilds[id] = &gfGuild{id: id, name: name, owner: owner}
	for lvl, rn := range map[enums.GuildLevel]string{3: "Leader", 2: "Vice-Leader", 1: "Member"} {
		f.ranks[id*10+uint32(lvl)] = &gfRank{id: id*10 + uint32(lvl), guild: id, name: rn, level: lvl}
	}
	f.rankOf[owner] = id*10 + 3
	return id, id*10 + 3, true
}
func (f *guildFake) DisbandGuild(id uint32) bool {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf("DisbandGuild:%d", id))
	if f.failClearGuildMembers || f.failDisbandGuild {
		return false
	}
	for guid, rankID := range f.rankOf {
		if rank := f.ranks[rankID]; rank != nil && rank.guild == id {
			delete(f.rankOf, guid)
			delete(f.nicks, guid)
		}
	}
	delete(f.guilds, id)
	return true
}
func (f *guildFake) GetRankIDByName(guild uint32, name string) uint32 {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	for _, r := range f.ranks {
		if r.guild == guild && strings.EqualFold(r.name, name) {
			return r.id
		}
	}
	return 0
}
func (f *guildFake) ChangeRank(guild uint32, oldName, newName string) (uint32, bool) {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf("ChangeRank:%d:%s:%s", guild, oldName, newName))
	for _, r := range f.ranks {
		if r.guild == guild && strings.EqualFold(r.name, oldName) {
			r.name = newName
			return r.id, true
		}
	}
	return 0, false
}
func (f *guildFake) HasGuild(guid uint32) bool {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	return f.rankOf[guid] != 0
}
func (f *guildFake) IsInvited(guild, guid uint32) bool {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	return f.invited[[2]uint32{guild, guid}]
}
func (f *guildFake) InvitePlayer(guild, guid uint32) bool {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf("InvitePlayer:%d:%d", guild, guid))
	f.invited[[2]uint32{guild, guid}] = true
	return true
}
func (f *guildFake) RevokeInvite(guild, guid uint32) bool {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf("RevokeInvite:%d:%d", guild, guid))
	delete(f.invited, [2]uint32{guild, guid})
	return true
}
func (f *guildFake) GetGuildIDByGUID(guid uint32) uint32 {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	if r := f.ranks[f.rankOf[guid]]; r != nil {
		return r.guild
	}
	return 0
}
func (f *guildFake) GetGuildLevel(guid uint32) enums.GuildLevel {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	if r := f.ranks[f.rankOf[guid]]; r != nil {
		return r.level
	}
	return enums.GUILDLEVEL_NONE
}
func (f *guildFake) SetGuildLevel(guid uint32, level enums.GuildLevel) bool {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf("SetGuildLevel:%d:%d", guid, level))
	r := f.ranks[f.rankOf[guid]]
	if r == nil {
		return false
	}
	n := f.rankByLevel(r.guild, level)
	if n == nil {
		return false
	}
	f.rankOf[guid] = n.id
	return true
}
func (f *guildFake) GetRank(guid uint32) string {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	if r := f.ranks[f.rankOf[guid]]; r != nil {
		return r.name
	}
	return ""
}
func (f *guildFake) UpdateOwnerID(guild, guid uint32) bool {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf("UpdateOwnerID:%d:%d", guild, guid))
	if g := f.guilds[guild]; g != nil {
		g.owner = guid
	}
	return true
}
func (f *guildFake) SetGuildNick(guid uint32, nick string) bool {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf("SetGuildNick:%d:%s", guid, nick))
	f.nicks[guid] = nick
	return true
}
func (f *guildFake) SetMotd(guild uint32, m string) bool {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf("SetMotd:%d:%s", guild, m))
	if g := f.guilds[guild]; g != nil {
		g.motd = m
	}
	return true
}
func (f *guildFake) GetMotd(guild uint32) string {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	if g := f.guilds[guild]; g != nil {
		return g.motd
	}
	return ""
}
func (f *guildFake) ResetGuildInformation(guid uint32) bool {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf("ResetGuildInformation:%d", guid))
	f.rankOf[guid] = 0
	delete(f.nicks, guid)
	return true
}

func (f *guildFake) IsPremium(guid uint32) bool  { return f.premium[guid] }
func (f *guildFake) GetLevel(guid uint32) uint32 { return f.levels[guid] }

func (f *guildFake) GuildWar(warID uint32, t enums.WarType) (persist.WarResult, bool) {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	f.warCalls = append(f.warCalls, fmt.Sprintf("GuildWar:%d:%d", warID, t))
	q := f.warScript[warID]
	if len(q) == 0 {
		return persist.WarResult{}, false
	}
	f.warScript[warID] = q[1:]
	return q[0].res, q[0].ok
}

type gfx struct {
	name string
	at   position.Position
	voc  int32
	mod  func(*persist.PlayerRecord)
}

func guildScenario(t *testing.T, cfg string, fx ...gfx) (*scenario, map[string]*recClient, *guildFake) {
	t.Helper()
	s := newScenario(t, combatCfg+"ingameGuildManagement = true\nfreePremium = true\n"+cfg)
	clients := map[string]*recClient{}
	for i, f := range fx {
		rec := s.record(uint32(i+1), f.at)
		rec.LookFeet = uint8(70 + i)
		rec.Vocation = f.voc
		if rec.Vocation == 0 {
			rec.Vocation = 4
		}
		rec.Mana, rec.ManaMax = 100, 100
		rec.Health, rec.HealthMax = 300, 400
		rec.MagLevel = 10
		if f.mod != nil {
			f.mod(&rec)
		}
		s.store.add(f.name, rec)
		clients[f.name] = s.login(f.name, uint32(10*(i+1)))
		if clients[f.name].accepted == 0 {
			t.Fatalf("%s login: %v", f.name, clients[f.name].events())
		}
	}
	gf := newGuildFake(s.store)
	s.do(func() {
		s.g.SetWorldType(WORLDTYPE_OPEN)
		for _, f := range fx {
			s.pl(f.name).lastLoad = -1
		}
		s.g.SetPersistence(gf)
	})
	return s, clients, gf
}

func inGuild(guild, rank uint32, level enums.GuildLevel, guildName, rankName string, wars ...persist.WarRecord) func(*persist.PlayerRecord) {
	return func(r *persist.PlayerRecord) {
		r.GuildID, r.RankID, r.GuildLevel = guild, rank, level
		r.GuildName, r.RankName, r.GuildNick = guildName, rankName, ""
		r.Wars = wars
	}
}

func warRec(typ enums.WarType, enemy uint32) persist.WarRecord {
	return persist.WarRecord{War: 7, Type: typ, Guild: enemy}
}

func infoText(text string) string {
	return fmt.Sprintf("text:%#x:%s", int32(enums.MSG_INFO_DESCR), text)
}
func cancelText(text string) string { return "cancel:" + text }

func TestGuildLoadAndPredicates(t *testing.T) {
	s, _, _ := guildScenario(t, "",
		gfx{"Alice", pos(110, 105, 7), 4, inGuild(1, 13, enums.GUILDLEVEL_LEADER, "Alpha", "Leader", warRec(enums.WAR_ENEMY, 2))},
		gfx{"Bob", pos(111, 105, 7), 4, inGuild(2, 21, enums.GUILDLEVEL_MEMBER, "Beta", "Member", warRec(enums.WAR_GUILD, 1))},
		gfx{"Cid", pos(112, 105, 7), 4, inGuild(1, 11, enums.GUILDLEVEL_MEMBER, "Alpha", "Member", warRec(enums.WAR_ENEMY, 2))},
		gfx{"Dan", pos(113, 105, 7), 4, func(r *persist.PlayerRecord) { r.GuildInvites = []uint32{1, 5} }},
	)
	s.must(func() {
		g := s.g
		a, b, c, d := s.pl("Alice"), s.pl("Bob"), s.pl("Cid"), s.pl("Dan")
		if a.guildID != 1 || a.rankID != 13 || a.guildLevel != enums.GUILDLEVEL_LEADER || a.GuildName() != "Alpha" || a.RankName() != "Leader" {
			t.Fatalf("cargo: %d %d %d %q %q", a.guildID, a.rankID, a.guildLevel, a.GuildName(), a.RankName())
		}
		if !a.hasEnemy() || d.hasEnemy() || !d.isGuildInvited(1) || !d.isGuildInvited(5) || d.isGuildInvited(2) || a.isGuildInvited(1) {
			t.Fatal("warMap and login invitations")
		}
		if w, ok := b.getEnemy(a); !ok || w.War != 7 || w.Type != enums.WAR_GUILD || w.Frags != [2]uint16{} {
			t.Errorf("Bob.getEnemy(Alice) = %+v %t", w, ok)
		}
		if w, ok := a.getEnemy(b); !ok || w.War != 7 || w.Type != enums.WAR_ENEMY {
			t.Errorf("Alice.getEnemy(Bob) = %+v %t", w, ok)
		}
		if _, ok := a.getEnemy(d); ok {
			t.Error("getEnemy without guild on target")
		}
		if _, ok := d.getEnemy(a); ok {
			t.Error("getEnemy without guild in whom you consult")
		}
		type row struct {
			who, other *Player
			allies     bool
			want       bool
		}
		for i, r := range []row{{a, b, false, true}, {b, a, false, true}, {a, c, false, false}, {a, c, true, true}, {a, d, true, false},
			{d, a, true, false}, {a, nil, true, false}} {
			if got := r.who.isEnemy(r.other, r.allies); got != r.want {
				t.Errorf("isEnemy[%d] = %t, expected %t", i, got, r.want)
			}
		}
		if !a.isAlly(c) || a.isAlly(b) || d.isAlly(d) || a.isAlly(d) || a.isAlly(nil) {
			t.Error("isAlly: only with wars in the warMap and the same guild")
		}
		g.SetWorldType(WORLDTYPE_OPTIONAL)
		if a.isEnemy(c, true) || !a.isEnemy(b, true) {
			t.Error("OPTIONAL without optionalWarAttackableAlly: the ally is not enemy, the one of war yes")
		}
		g.Config = testConfig(t, "optionalWarAttackableAlly = true\n")
		if !a.isEnemy(c, true) {
			t.Error("OPTIONAL with optionalWarAttackableAlly: the ally is enemy")
		}
		g.Config = testConfig(t, "optionalWarAttackableAlly = false\n")
		if a.isEnemy(c, true) {
			t.Error("the key is reread for each use")
		}
		g.SetWorldType(WORLDTYPE_OPEN)
		b.removed = true
		if a.isEnemy(b, false) {
			t.Error("isEnemy with player removed")
		}
		if _, ok := a.getEnemy(b); ok {
			t.Error("getEnemy with player removed")
		}
		b.removed = false
		d.guild.invites = append(d.guild.invites, 9)
		d.guild.nick = "Tank"
		rec := d.toRecord()
		if len(rec.GuildInvites) != 3 || rec.GuildInvites[2] != 9 || rec.GuildNick != "Tank" || rec.GuildID != 0 {
			t.Errorf("toRecord: %+v %q %d", rec.GuildInvites, rec.GuildNick, rec.GuildID)
		}
		rec = a.toRecord()
		if rec.GuildID != 1 || rec.GuildLevel != enums.GUILDLEVEL_LEADER {
			t.Errorf("toRecord guild: %d %d", rec.GuildID, rec.GuildLevel)
		}
	})
}

func TestGuildEmblems(t *testing.T) {
	s, cl, _ := guildScenario(t, "",
		gfx{"Alice", pos(110, 105, 7), 4, inGuild(1, 13, enums.GUILDLEVEL_LEADER, "Alpha", "Leader")},
		gfx{"Bob", pos(111, 105, 7), 4, inGuild(2, 23, enums.GUILDLEVEL_LEADER, "Beta", "Leader")},
		gfx{"Cid", pos(112, 105, 7), 4, nil},
	)
	s.must(func() {
		g := s.g
		a, b, c := s.pl("Alice"), s.pl("Bob"), s.pl("Cid")
		emblems := func(viewer *Player) (string, string, string) {
			return fmt.Sprint(viewer.GuildEmblemFor(&a.Creature)), fmt.Sprint(viewer.GuildEmblemFor(&b.Creature)), fmt.Sprint(viewer.GuildEmblemFor(&c.Creature))
		}
		if x, y, z := emblems(c); x != "0" || y != "0" || z != "0" {
			t.Fatalf("warless emblems: %s %s %s", x, y, z)
		}
		marks := map[string]int{}
		for n, cli := range cl {
			marks[n] = len(cli.events())
		}
		for _, side := range []enums.WarType{-1, 2} {
			if n := g.GuildAddEnemy(1, 2, enums.War{War: 7, Type: side}); n != 0 || a.hasEnemy() {
				t.Fatalf("invalid side %d changed the war: %d", side, n)
			}
		}
		for n, cli := range cl {
			if got := only(since(cli, marks[n]), "emblem:"); len(got) != 0 {
				t.Errorf("%s received an emblem for an invalid side: %v", n, got)
			}
		}
		if n := g.GuildAddEnemy(1, 2, enums.War{War: 7, Type: enums.WAR_GUILD}); n != 1 {
			t.Fatalf("GuildAddEnemy = %d", n)
		}
		for _, who := range []string{"Alice", "Bob", "Cid"} {
			got := only(since(cl[who], marks[who]), "emblem:")
			if len(got) != 1 || !strings.HasPrefix(got[0], "emblem:Alice:110,105,7#") {
				t.Errorf("%s: %v emblems (only Alice has changed)", who, got)
			}
		}
		if got := fmt.Sprint(b.GuildEmblemFor(&a.Creature)); got != fmt.Sprint(enums.EMBLEM_RED) {
			t.Errorf("B see A = %s, expected RED", got)
		}
		if got := c.GuildEmblemFor(&a.Creature); got != enums.EMBLEM_BLUE {
			t.Errorf("C see A = %v, expected BLUE", got)
		}
		if got := a.GuildEmblemFor(&a.Creature); got != enums.EMBLEM_GREEN {
			t.Errorf("View A = %v, expected GREEN", got)
		}
		if got := c.GuildEmblemFor(&b.Creature); got != enums.EMBLEM_NONE {
			t.Errorf("C sees B = %v: B has no enemies, so the stored emblem applies", got)
		}
		for n, cli := range cl {
			marks[n] = len(cli.events())
		}
		if n := g.GuildAddEnemy(2, 1, enums.War{War: 7, Type: enums.WAR_ENEMY}); n != 1 {
			t.Fatalf("GuildAddEnemy(2,1) = %d", n)
		}
		for _, who := range []string{"Alice", "Bob", "Cid"} {
			if got := only(since(cl[who], marks[who]), "emblem:"); len(got) != 1 || !strings.HasPrefix(got[0], "emblem:Bob:") {
				t.Errorf("%s: emblems of B %v", who, got)
			}
		}
		if got := a.GuildEmblemFor(&b.Creature); got != enums.EMBLEM_RED {
			t.Errorf("View B = %v, expected RED", got)
		}
		for n, cli := range cl {
			marks[n] = len(cli.events())
		}
		if n := g.GuildRemoveEnemy(1, 2); n != 1 {
			t.Fatalf("GuildRemoveEnemy = %d", n)
		}
		if got := c.GuildEmblemFor(&a.Creature); got != enums.EMBLEM_NONE {
			t.Errorf("C sees A without enemies = %v", got)
		}
		if got := only(since(cl["Cid"], marks["Cid"]), "emblem:"); len(got) != 1 {
			t.Errorf("RemoveEnemy: %v", got)
		}
		if n := g.GuildAddEnemy(9, 2, enums.War{}); n != 0 {
			t.Errorf("guild without online players: %d", n)
		}
		for n, cli := range cl {
			marks[n] = len(cli.events())
		}
		g.SetGuildEmblem(&c.Creature, enums.EMBLEM_GREEN)
		if got := a.GuildEmblemFor(&c.Creature); got != enums.EMBLEM_GREEN || c.Emblem() != enums.EMBLEM_GREEN {
			t.Errorf("SetGuildEmblem: %v", got)
		}
		if got := only(since(cl["Alice"], marks["Alice"]), "emblem:"); len(got) != 1 || !strings.HasPrefix(got[0], "emblem:Cid:") {
			t.Errorf("SetGuildEmblem did not warn anyone who saw: %v", got)
		}
		if g.GuildEmblemFor(&a.Creature, &b.Creature) != a.GuildEmblemFor(&b.Creature) {
			t.Error("Host GuildEmblemFor differs from player GuildEmblemFor")
		}
	})
}

func TestGuildJoinLeaveDisband(t *testing.T) {
	s, cl, gf := guildScenario(t, "",
		gfx{"Alice", pos(110, 105, 7), 4, inGuild(1, 13, enums.GUILDLEVEL_LEADER, "Clan", "Leader")},
		gfx{"Bob", pos(111, 105, 7), 4, inGuild(1, 11, enums.GUILDLEVEL_MEMBER, "Clan", "Member")},
		gfx{"Cid", pos(112, 105, 7), 4, func(r *persist.PlayerRecord) { r.GuildInvites = []uint32{7, 1, 1} }},
		gfx{"Dan", pos(113, 105, 7), 4, func(r *persist.PlayerRecord) { r.GuildInvites = []uint32{1} }},
	)
	s.must(func() {
		g := s.g
		a, b, c, d := s.pl("Alice"), s.pl("Bob"), s.pl("Cid"), s.pl("Dan")
		gf.addGuild(1, "Clan", 1)
		gf.rankOf[1], gf.rankOf[2] = 13, 11
		for _, p := range []*Player{a, b} {
			g.PlayerRequestChannels(p.id)
			g.PlayerOpenChannel(p.id, 0)
		}
		mark := len(cl["Alice"].events())
		if !g.TalkFunction("guildJoin", &d.Creature, "!joinguild", "  clan ") {
			t.Fatal("guildJoin consumes speech")
		}
		if d.guildID != 1 || d.guildLevel != enums.GUILDLEVEL_MEMBER || d.RankName() != "Member" || d.rankID != 11 || d.GuildName() != "Clan" || len(d.guild.invites) != 0 {
			t.Errorf("Dan after admission: %d %d %q %d %q %v", d.guildID, d.guildLevel, d.RankName(), d.rankID, d.GuildName(), d.guild.invites)
		}
		if !cl["Dan"].has(infoText("You have joined the guild.")) {
			t.Errorf("ticket message: %v", cl["Dan"].events())
		}
		if got := only(since(cl["Alice"], mark), "tochan:"); len(got) != 0 {
			t.Errorf("the join notice is sent only if the player is in the channel: %v", got)
		}
		d.guild.invites = nil
		mark = len(cl["Cid"].events())
		g.TalkFunction("guildJoin", &c.Creature, "!joinguild", "Nada")
		g.TalkFunction("guildJoin", &c.Creature, "!joinguild", "Clan")
		if c.guildID != 1 || c.isGuildInvited(1) {
			t.Errorf("Cid should have entered and lost all invitations: %d %v", c.guildID, c.guild.invites)
		}
		if got := only(since(cl["Cid"], mark), "cancel:"); len(got) != 1 || got[0] != cancelText("There's no guild with that name.") {
			t.Errorf("missing guild: %v", got)
		}
		g.TalkFunction("guildJoin", &c.Creature, "!joinguild", "Clan")
		if !cl["Cid"].has(cancelText("You are already in a guild.")) {
			t.Error("it's already in a guild")
		}
		b.addEnemy(2, enums.War{War: 7})
		mark = len(cl["Bob"].events())
		b.leaveGuild()
		if b.guildID != 0 || b.rankID != 0 || b.guildLevel != enums.GUILDLEVEL_NONE || b.GuildName() != "" || b.RankName() != "" || b.hasEnemy() {
			t.Errorf("leaveGuild: %d %d %d %q %q", b.guildID, b.rankID, b.guildLevel, b.GuildName(), b.RankName())
		}
		if got := only(since(cl["Bob"], mark), "closepriv:", "emblem:"); len(got) != 2 || got[0] != "closepriv:0" || !strings.HasPrefix(got[1], "emblem:Bob:") {
			t.Errorf("leaveGuild: events %v", got)
		}
		if _, still := g.chatGetChannel(a, 0).users[b.id]; still {
			t.Error("Bob's out of the guild and still on the channel")
		}
		a.guild.rankName = "?"
		if !a.setGuildLevel(enums.GUILDLEVEL_VICE, 0) || a.guildLevel != enums.GUILDLEVEL_VICE || a.rankID != 12 || a.RankName() != "Vice-Leader" {
			t.Errorf("setGuildLevel: %d %d %q", a.guildLevel, a.rankID, a.RankName())
		}
		if a.setGuildLevel(enums.GUILDLEVEL_LEADER, 99) || a.guildLevel != enums.GUILDLEVEL_VICE {
			t.Error("rank that is not of the post: nothing changes")
		}
		a.setGuildLevel(enums.GUILDLEVEL_LEADER, 13)
		b.guild.invites = []uint32{1, 5, 1}
		mark = len(cl["Alice"].events())
		gf.failDisbandGuild = true
		if g.disbandGuild(1) {
			t.Error("dissolution must fail when the DELETE fails")
		}
		for _, p := range []*Player{a, c, d} {
			if p.guildID != 1 || p.GuildName() != "Clan" {
				t.Errorf("%s lost guild membership after DELETE failed: %d %q", p.name, p.guildID, p.GuildName())
			}
		}
		if got := only(since(cl["Alice"], mark), "closepriv:"); len(got) != 0 {
			t.Errorf("channel closed with DELETE failed: %v", got)
		}
		if !slices.Equal(b.guild.invites, []uint32{1, 5, 1}) {
			t.Errorf("invitations changed with DELETE failed: %v", b.guild.invites)
		}

		gf.failDisbandGuild = false
		if !g.disbandGuild(1) {
			t.Fatal("the dissolution shall pass when repeated with valid DELETE")
		}
		for _, p := range []*Player{a, c, d} {
			if p.guildID != 0 || p.GuildName() != "" {
				t.Errorf("%s continues in the guild after dissolution", p.name)
			}
		}
		if got := only(since(cl["Alice"], mark), "closepriv:"); len(got) != 1 {
			t.Errorf("Alice closes the guild channel: %v", got)
		}
		if !slices.Equal(b.guild.invites, []uint32{5}) {
			t.Errorf("invitations after dissolution: %v, expected [5]", b.guild.invites)
		}
		gf.addGuild(2, "Beta", 1)
		g.joinGuild(a, 2)
		gf.failClearGuildMembers = true
		before := len(gf.calls)
		if g.disbandGuild(2) || a.guildID != 2 || !slices.Equal(gf.calls[before:], []string{"DisbandGuild:2"}) {
			t.Errorf("UPDATE failed: guild %d, calls %v", a.guildID, gf.calls[before:])
		}
	})
}

func TestGuildCreateNative(t *testing.T) {
	s, cl, gf := guildScenario(t, "levelToFormGuild = 20\nguildNameMinLength = 4\nguildNameMaxLength = 8\npremiumDaysToFormGuild = 0\n",
		gfx{"Alice", pos(110, 105, 7), 4, nil},
		gfx{"Bob", pos(111, 105, 7), 4, func(r *persist.PlayerRecord) { r.Level, r.Experience = 8, expForLevel(8) }},
		gfx{"Cid", pos(112, 105, 7), 4, inGuild(1, 11, enums.GUILDLEVEL_MEMBER, "Clan", "Member")},
	)
	s.must(func() {
		g := s.g
		a, b, c := s.pl("Alice"), s.pl("Bob"), s.pl("Cid")
		gf.addGuild(1, "Clan", 9)
		say := func(p *Player, param string) []string {
			mark := len(cl[p.name].events())
			if !g.TalkFunction("guildcreate", &p.Creature, "!createguild", param) {
				t.Fatalf("guildCreate(%q) should consume speech", param)
			}
			return only(since(cl[p.name], mark), "cancel:", "text:")
		}
		want := func(what string, got []string, w string) {
			t.Helper()
			if len(got) != 1 || got[0] != w {
				t.Errorf("%s: %v, expected %q", what, got, w)
			}
		}
		want("already in a guild", say(c, "Novo"), cancelText("You are already in a guild."))
		want("lowercase", say(a, "novo"), cancelText("That guild name contains illegal characters, please choose another name."))
		want("empty", say(a, "   "), cancelText("That guild name contains illegal characters, please choose another name."))
		want("short", say(a, "Abc"), cancelText("That guild name is too short, please select a longer name."))
		want("long", say(a, "Abcdefghi"), cancelText("That guild name is too long, please select a shorter name."))
		want("existing", say(a, "Clan"), cancelText("There is already a guild with that name."))
		want("level", say(b, "Novo"), cancelText("You have to be at least Level 20 to form a guild."))
		g.Config = testConfig(t, "ingameGuildManagement = true\nfreePremium = false\npremiumDaysToFormGuild = 30\nlevelToFormGuild = 1\n")
		a.premiumDays = 29
		want("premium", say(a, "Novo"), cancelText("You need to have at least 30 premium days to form a guild."))
		g.Config = testConfig(t, "ingameGuildManagement = true\nfreePremium = true\npremiumDaysToFormGuild = 30\nlevelToFormGuild = 1\n")
		gf.failCreate = true
		a.guild.invites = []uint32{73}
		cancel, _ := CancelMessage(enums.RET_NOTPOSSIBLE)
		want("failed INSERT", say(a, "Novo"), cancelText(cancel))
		if a.guildID != 0 || a.GuildName() != "" || a.guildLevel != enums.GUILDLEVEL_NONE ||
			a.RankName() != "" || !slices.Equal(a.guild.invites, []uint32{73}) {
			t.Errorf("INSERT failure left guild %d, name %q, post %q and invitations %v", a.guildID, a.GuildName(), a.RankName(), a.guild.invites)
		}
		gf.failCreate = false
		want("success", say(a, "Novo"), infoText(`You have formed guild "Novo"!`))
		if a.guildID == 0 || a.guildLevel != enums.GUILDLEVEL_LEADER || a.RankName() != "Leader" || a.GuildName() != "Novo" || a.rankID != a.guildID*10+3 || len(a.guild.invites) != 0 {
			t.Errorf("guild created: %d %d %q %q %d", a.guildID, a.guildLevel, a.RankName(), a.GuildName(), a.rankID)
		}
		if !slices.Contains(gf.calls, "CreateGuild:Novo:1") {
			t.Errorf("calls: %v", gf.calls)
		}
		g.Config = testConfig(t, "ingameGuildManagement = false\n")
		if g.TalkFunction("guildCreate", &b.Creature, "", "Zed") || g.TalkFunction("guildJoin", &b.Creature, "", "Clan") {
			t.Error("without ingameGuildManagement the native does not consume speech")
		}
	})
}

func TestGuildCreateConversions(t *testing.T) {
	s, cl, _ := guildScenario(t, "guildNameMinLength = -1\nlevelToFormGuild = 1\n", gfx{"Alice", pos(110, 105, 7), 4, nil})
	s.must(func() {
		g, a := s.g, s.pl("Alice")
		mark := len(cl["Alice"].events())
		g.TalkFunction("guildCreate", &a.Creature, "", "Novo")
		if got := only(since(cl["Alice"], mark), "cancel:"); len(got) != 1 || got[0] != cancelText("That guild name is too short, please select a longer name.") {
			t.Errorf("minLength -1 (upper uint32): %v", got)
		}
		g.Config = testConfig(t, "ingameGuildManagement = true\nguildNameMinLength = 1\nlevelToFormGuild = -1\n")
		mark = len(cl["Alice"].events())
		g.TalkFunction("guildCreate", &a.Creature, "", "Novo")
		if got := only(since(cl["Alice"], mark), "cancel:"); len(got) != 1 || got[0] != cancelText("You have to be at least Level 4294967295 to form a guild.") {
			t.Errorf("levelToFormGuild -1 printed as uint32: %v", got)
		}
		if g.cfgNum(config.LevelToFormGuild) != -1 {
			t.Error("the config value is int32")
		}
	})
}

func warFixture(t *testing.T, cfg string) (*scenario, map[string]*recClient, *guildFake) {
	t.Helper()
	s, cl, gf := guildScenario(t, cfg,
		gfx{"Alice", pos(110, 105, 7), 4, inGuild(1, 13, enums.GUILDLEVEL_LEADER, "Alpha", "Leader", warRec(enums.WAR_ENEMY, 2))},
		gfx{"Bob", pos(111, 105, 7), 4, inGuild(2, 23, enums.GUILDLEVEL_LEADER, "Beta", "Leader", warRec(enums.WAR_GUILD, 1))},
		gfx{"Cid", pos(112, 105, 7), 4, nil},
	)
	s.must(func() {
		for _, n := range []string{"Alice", "Bob"} {
			s.g.PlayerRequestChannels(s.pl(n).id)
			s.g.PlayerOpenChannel(s.pl(n).id, 0)
		}
	})
	return s, cl, gf
}

func warResult(typ enums.WarType, fragsAlpha, fragsBeta, limit uint16, ended bool) persist.WarResult {
	return persist.WarResult{
		War:   enums.War{War: 7, Type: typ, IDs: [2]uint32{1, 2}, Names: [2]string{"Alpha", "Beta"}, Frags: [2]uint16{fragsAlpha, fragsBeta}, Limit: limit, Status: 1},
		Ended: ended,
	}
}

func kill(s *scenario, cl map[string]*recClient) (aliceEvents []string) {
	g := s.g
	a, b := s.pl("Alice"), s.pl("Bob")
	prepareVictim(b)
	a.addInFightTicksFor(true, 60000)
	b.addInFightTicksFor(false, 60000)
	b.addDamagePoints(&a.Creature, 10)
	mark := len(cl["Alice"].events())
	g.creatureOnDeath(&b.Creature)
	return since(cl["Alice"], mark)
}

func TestGuildWarKillFrag(t *testing.T) {
	s, cl, gf := warFixture(t, "useFragHandler = true\n")
	s.must(func() {
		g := s.g
		clockAt(g, 10_000_000)
		a, b := s.pl("Alice"), s.pl("Bob")
		gf.warScript[7] = []gfWar{{res: warResult(enums.WAR_GUILD, 4, 1, 10, false), ok: true}}
		s.store.fragSaved = true
		bobMark := len(cl["Bob"].events())
		got := kill(s, cl)
		if fmt.Sprint(gf.warCalls) != "[GuildWar:7:0]" {
			t.Errorf("GuildWar: %v", gf.warCalls)
		}
		for _, e := range got {
			if strings.Contains(e, "Warning! The murder of Bob was not justified.") {
				t.Errorf("in war the unwarranted murder notice does not come out: %v", e)
			}
		}
		if len(s.store.deaths) != 1 {
			t.Fatalf("deaths: %d", len(s.store.deaths))
		}
		k := s.store.deaths[0].killers
		if len(k) != 1 || k[0].WarID != 7 || !k[0].Last || !k[0].Unjustified {
			t.Errorf("killers: %+v (war=7, last hit, unjustified)", k)
		}
		if len(s.store.fragCalls) != 1 || s.store.fragCalls[0] == nil || *s.store.fragCalls[0] != (persist.GuildKill{GuildID: 1, WarID: 7}) {
			t.Fatalf("frag: %+v", s.store.fragCalls)
		}
		if !a.hasEnemy() || !b.hasEnemy() || cl["Cid"].has("has just won the war") {
			t.Error("without Ended the war follows")
		}
		ra := int(enums.SPEAK_CHANNEL_RA)
		wantBob := fmt.Sprintf("chanmsg:0:%d::Guild member Bob was killed by Alice. The new score is 1:4 frags (limit 10).", ra)
		wantAlice := fmt.Sprintf("chanmsg:0:%d::Opponent Bob was killed by Alice. The new score is 4:1 frags (limit 10).", ra)
		wantEvents(t, "victim's guild", only(since(cl["Bob"], bobMark), "chanmsg:"), []string{wantBob})
		wantEvents(t, "killer's guild", only(got, "chanmsg:"), []string{wantAlice})
	})
}

func TestGuildWarKillFragCommitFails(t *testing.T) {
	for _, tc := range []struct {
		name      string
		deathFail bool
		wantLog   string
	}{
		{"commit", true, "[Error - IOLoginData::playerDeath] Cannot save death of Bob."},
		{"insert", false, "[Error - IOGuild::frag] Cannot save guild kill of Bob (war 7)."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, cl, gf := warFixture(t, "useFragHandler = true\n")
			s.must(func() {
				var logs logBuf
				s.g.log = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelError}))
				clockAt(s.g, 10_000_000)
				gf.warScript[7] = []gfWar{{res: warResult(enums.WAR_GUILD, 4, 1, 10, false), ok: true}}
				s.store.deathFail = tc.deathFail
				bobMark := len(cl["Bob"].events())
				got := kill(s, cl)
				wantEvents(t, "victim's guild", only(since(cl["Bob"], bobMark), "chanmsg:"), nil)
				wantEvents(t, "killer's guild", only(got, "chanmsg:"), nil)
				wantEvents(t, "death log", logs.lines(), []string{tc.wantLog})
			})
		})
	}
}

func TestGuildWarFailedQuery(t *testing.T) {
	s, cl, gf := warFixture(t, "useFragHandler = true\n")
	s.must(func() {
		clockAt(s.g, 10_000_000)
		gf.warScript[7] = []gfWar{{ok: false}}
		s.store.fragSaved = true
		got := kill(s, cl)
		for _, e := range got {
			if strings.Contains(e, "Warning! The murder of Bob was not justified.") {
				t.Errorf("warMap's enemy.war (7) goes on: without warning, %v", e)
			}
		}
		k := s.store.deaths[0].killers
		if len(k) != 1 || k[0].WarID != 0 {
			t.Errorf("killers.war = %+v, expected 0 (war() failed)", k)
		}
		if len(s.store.fragCalls) != 1 || s.store.fragCalls[0] == nil || *s.store.fragCalls[0] != (persist.GuildKill{}) {
			t.Errorf("guild_kills (0, 0, deathId): %+v", s.store.fragCalls)
		}
		ra := int(enums.SPEAK_CHANNEL_RA)
		if !cl["Bob"].has(fmt.Sprintf("chanmsg:0:%d::Guild member Bob was killed by Alice. The new score is 0:0 frags (limit 0).", ra)) {
			t.Errorf("0:0 score: %v", only(cl["Bob"].events(), "chanmsg:"))
		}
	})
}

func TestGuildWarEnd(t *testing.T) {
	for _, typ := range []enums.WarType{enums.WAR_GUILD, enums.WAR_ENEMY} {
		s, cl, gf := warFixture(t, "")
		s.must(func() {
			g := s.g
			a, b, c := s.pl("Alice"), s.pl("Bob"), s.pl("Cid")
			gf.warScript[7] = []gfWar{{res: warResult(typ, 10, 3, 10, true), ok: true}}
			marks := map[string]int{}
			for n, cc := range cl {
				marks[n] = len(cc.events())
			}
			enemy := enums.War{War: 7, Type: typ}
			if !g.war(&enemy) {
				t.Fatal("war() returns the output of the broadcast")
			}
			if enemy.Frags != [2]uint16{10, 3} || enemy.Limit != 10 || enemy.Names[0] != "Alpha" {
				t.Errorf("the caller enemy takes the database War_t: %+v", enemy)
			}
			if a.hasEnemy() || b.hasEnemy() {
				t.Error("the end of the war takes away the enemy from the two guilds")
			}
			winner, loser := "Alpha", "Beta"
			if typ == enums.WAR_ENEMY {
				winner, loser = "Beta", "Alpha"
			}
			msg := fmt.Sprintf("text:%#x:%s has just won the war against %s.", int32(enums.MSG_EVENT_ADVANCE), winner, loser)
			for _, n := range []string{"Alice", "Bob", "Cid"} {
				if got := only(since(cl[n], marks[n]), "text:"); len(got) != 1 || got[0] != msg {
					t.Errorf("%s: broadcast %v, expected %q", n, got, msg)
				}
			}
			for _, n := range []string{"Alice", "Bob", "Cid"} {
				if got := only(since(cl[n], marks[n]), "emblem:"); len(got) != 2 {
					t.Errorf("%s: %v emblems, expected Alice and Bob", n, got)
				}
			}
			if c.hasEnemy() || a.GuildEmblemFor(&b.Creature) != enums.EMBLEM_NONE {
				t.Error("emblem engraved after the war")
			}
		})
	}
	s, _, gf := warFixture(t, "")
	s.must(func() {
		gf.warScript[7] = []gfWar{{ok: false}}
		enemy := enums.War{War: 7}
		if s.g.war(&enemy) || !s.pl("Alice").hasEnemy() || enemy.Names[0] != "" {
			t.Error("store failure: no memory or broadcast")
		}
	})
}

func TestGuildFragListMantidos(t *testing.T) {
	s, _, _ := warFixture(t, "")
	s.must(func() {
		g := s.g
		a, b := s.pl("Alice"), s.pl("Bob")
		monster := &Creature{name: "Rat"}
		summon := &Creature{name: "Dog", master: &a.Creature}
		list := []deathEntry{{killer: monster, last: true}, {killer: summon}, {killer: &a.Creature}}
		g.Config = testConfig(t, "deathAssistCount = 2\n")
		frag, wl, war := g.fragList(b, list)
		if frag == nil || *frag != (persist.GuildKill{}) || war.War != 0 || len(wl) != 2 {
			t.Fatalf("frag %+v wl %d war %+v", frag, len(wl), war)
		}
		g.Config = testConfig(t, "deathAssistCount = 0\n")
		if f, w, _ := g.fragList(b, list); f != nil || len(w) != 0 {
			t.Errorf("deathAssists=0: %+v %d", f, len(w))
		}
		g.Config = testConfig(t, "deathAssistCount = -1\n")
		if f, w, _ := g.fragList(b, list); f != nil || len(w) != 0 {
			t.Errorf("deathAssists=-1 (uint32): %+v %d", f, len(w))
		}
		g.Config = testConfig(t, "")
		g.PlayerRequestChannels(b.id)
		g.PlayerOpenChannel(b.id, 0)
		g.guildFragMessages(b, wl, war)
		out := fmt.Sprintf("chanmsg:0:%d::Guild member Bob was killed by Dog and Alice. The new score is 0:0 frags (limit 0).", int(enums.SPEAK_CHANNEL_RA))
		if !b.client.(*recClient).has(out) {
			t.Errorf("speech with two aggressors: %v", only(b.client.(*recClient).events(), "chanmsg:"))
		}
		if b.client.(*recClient).has("Opponent Bob") || s.pl("Alice").client.(*recClient).has("Opponent Bob") {
			t.Error("the invocation has no guild channel: without the speech of the aggressor")
		}
		c := &Creature{name: "Cat", player: s.pl("Cid")}
		wl3 := []deathEntry{{killer: &a.Creature}, {killer: summon}, {killer: c}}
		g.guildFragMessages(b, wl3, enums.War{})
		if !b.client.(*recClient).has("killed by Alice, Dog and Cat. The new score") {
			t.Errorf("three names: %v", only(b.client.(*recClient).events(), "chanmsg:"))
		}
	})
}

func TestGuildAttackInWar(t *testing.T) {
	s, cl, _ := warFixture(t, "allowFightback = true\n")
	s.must(func() {
		a, b, c := s.pl("Alice"), s.pl("Bob"), s.pl("Cid")
		mark := len(cl["Cid"].events())
		a.onAttackedCreature(&b.Creature)
		if !a.pzLocked || a.skull != enums.SKULL_NONE || len(only(since(cl["Cid"], mark), "skull:")) != 0 {
			t.Errorf("war: pzLocked=%t skull=%v events=%v", a.pzLocked, a.skull, only(since(cl["Cid"], mark), "skull:"))
		}
		a.pzLocked = false
		b.attackedSet = map[uint32]struct{}{a.id: {}}
		a.onAttackedCreature(&b.Creature)
		if !a.pzLocked {
			t.Error("fight against enemy of war: pzLocked")
		}
		a.pzLocked = false
		c.attackedSet = map[uint32]struct{}{a.id: {}}
		a.onAttackedCreature(&c.Creature)
		if a.pzLocked {
			t.Error("common return does not pzLock")
		}
		c.attackedSet = nil
		mark = len(cl["Bob"].events())
		a.onAttackedCreature(&c.Creature)
		if !a.pzLocked || a.skull != enums.SKULL_WHITE || len(only(since(cl["Bob"], mark), "skull:Alice")) != 1 {
			t.Errorf("innocent attack: pzLocked=%t skull=%v", a.pzLocked, a.skull)
		}
		a.skull, a.pzLocked = enums.SKULL_NONE, false
		ally := s.pl("Cid")
		ally.guildID = 1
		a.onAttackedCreature(&ally.Creature)
		if a.pzLocked || a.skull != enums.SKULL_NONE {
			t.Error("isAlly returns before pzLock")
		}
		ally.guildID = 0
	})
}

func TestGuildCombatWalkthroughSkull(t *testing.T) {
	s, _, _ := warFixture(t, "protectionLevel = 1\n")
	s.must(func() {
		g := s.g
		a, b, c := s.pl("Alice"), s.pl("Bob"), s.pl("Cid")
		g.SetWorldType(WORLDTYPE_OPTIONAL)
		if rv := g.canCombat(&a.Creature, &b.Creature); rv != enums.RET_NOERROR {
			t.Errorf("canDoCombat against a war enemy in OPTIONAL: %v", rv)
		}
		if rv := g.canCombat(&a.Creature, &c.Creature); rv != enums.RET_YOUMAYNOTATTACKTHISPLAYER {
			t.Errorf("canDoCombat against a non-enemy in OPTIONAL: %v", rv)
		}
		if !a.CanWalkthrough(&c.Creature) || a.CanWalkthrough(&b.Creature) {
			t.Errorf("canWalkthrough in OPTIONAL: Cid=%t Bob=%t", a.CanWalkthrough(&c.Creature), a.CanWalkthrough(&b.Creature))
		}
		pet := &Creature{name: "Pet", master: &c.Creature}
		if !a.CanWalkthrough(pet) {
			t.Error("a summon is passable when its owner is passable")
		}
		g.SetWorldType(WORLDTYPE_OPEN)
		if a.CanWalkthrough(&c.Creature) || a.CanWalkthrough(pet) {
			t.Error("walkthrough should be blocked above the protection level outside protection zones in an open world")
		}
		g.SetWorldType(WORLDTYPE_OPTIONAL)
		pvp := g.Map.TileAt(pos(120, 105, 7))
		pvp.SetFlag(TILESTATE_OPTIONALZONE)
		for _, target := range []*Player{c, b} {
			a.attacked = &target.Creature
			a.Creature.onCreatureMoveEvent(&target.Creature, target.tile, target.Position(), pvp, pos(120, 105, 7), false)
			lost := a.attacked == nil
			if lost != (target == c) {
				t.Errorf("zone: target %s dropped=%t (only targets outside the guild war should be dropped)", target.name, lost)
			}
		}
		a.attacked = nil
		g.SetWorldType(WORLDTYPE_OPEN)
		a.skull, b.skull = enums.SKULL_WHITE, enums.SKULL_NONE
		b.attackedSet = map[uint32]struct{}{a.id: {}}
		if got := a.SkullType(&b.Creature); got != enums.SKULL_NONE {
			t.Errorf("Bob (Alice's war enemy) fought back: without YELLOW, %v", got)
		}
		c.guildID = 3
		a.skull = enums.SKULL_WHITE
		c.attackedSet = map[uint32]struct{}{a.id: {}}
		if got := a.SkullType(&c.Creature); got != enums.SKULL_YELLOW {
			t.Errorf("return of a non-enemy: %v, expected YELLOW", got)
		}
		c.guildID, c.attackedSet, a.skull = 1, nil, enums.SKULL_NONE
		if got := a.SkullType(&c.Creature); got != enums.SKULL_GREEN {
			t.Errorf("skullless war ally: %v, expected GREEN", got)
		}
		c.guildID = 0
	})
}

func TestGuildHostFunctions(t *testing.T) {
	s, _, gf := guildScenario(t, "",
		gfx{"Alice", pos(110, 105, 7), 4, inGuild(1, 13, enums.GUILDLEVEL_LEADER, "Alpha", "Leader")},
		gfx{"Bob", pos(111, 105, 7), 4, nil},
	)
	s.must(func() {
		g, a, b := s.g, s.pl("Alice"), s.pl("Bob")
		gf.addGuild(1, "Alpha", 1)
		gf.addGuild(2, "Beta", 2)
		gf.guilds[2].motd = "Olá"
		gf.rankOf[1] = 13
		if id, ok := g.GuildIDByName("beta"); !ok || id != 2 {
			t.Errorf("GuildIDByName = %d %t", id, ok)
		}
		if _, ok := g.GuildIDByName("Nada"); ok {
			t.Error("guild not found")
		}
		if m, ok := g.GuildMotd(2); !ok || m != "Olá" {
			t.Errorf("GuildMotd = %q %t", m, ok)
		}
		if _, ok := g.GuildMotd(9); ok {
			t.Error("message only exists with guild")
		}
		if g.SetPlayerGuildID(b, 0) || g.SetPlayerGuildID(b, 99) || b.guildID != 0 {
			t.Error("Bob without guild: id 0 or missing returns false")
		}
		if !g.SetPlayerGuildID(b, 1) || b.guildID != 1 || b.guildLevel != enums.GUILDLEVEL_MEMBER || b.RankName() != "Member" {
			t.Errorf("Bob enters guild 1: %d %d", b.guildID, b.guildLevel)
		}
		if !g.SetPlayerGuildID(a, 2) || a.guildID != 2 || a.GuildName() != "Beta" || a.guildLevel != enums.GUILDLEVEL_MEMBER {
			t.Errorf("guild exchange: %d %q", a.guildID, a.GuildName())
		}
		if g.SetPlayerGuildID(a, 77) || a.guildID != 0 {
			t.Error("nonexistent guild: leaveGuild has already happened and returns false")
		}
		a.guildID = 2
		if !g.SetPlayerGuildID(a, 0) || a.guildID != 0 {
			t.Error("id 0 only leaves")
		}
		g.SetPlayerGuildID(a, 1)
		if !g.SetPlayerGuildLevel(a, enums.GUILDLEVEL_VICE, 0) || a.guildLevel != enums.GUILDLEVEL_VICE || a.rankID != 12 {
			t.Errorf("SetPlayerGuildLevel: %d %d", a.guildLevel, a.rankID)
		}
		if g.SetPlayerGuildLevel(a, enums.GUILDLEVEL_LEADER, 12) || a.guildLevel != enums.GUILDLEVEL_VICE {
			t.Error("the informed rank filters the post")
		}
		g.SetPlayerGuildNick(a, "Chefe")
		if a.GuildNick() != "Chefe" {
			t.Error("SetPlayerGuildNick")
		}
	})
}

func TestGuildWarIdZeroFromLua(t *testing.T) {
	s, cl, gf := guildScenario(t, "useFragHandler = true\n",
		gfx{"Alice", pos(110, 105, 7), 4, inGuild(1, 13, enums.GUILDLEVEL_LEADER, "Alpha", "Leader")},
		gfx{"Bob", pos(111, 105, 7), 4, inGuild(2, 23, enums.GUILDLEVEL_LEADER, "Beta", "Leader")},
	)
	s.must(func() {
		g := s.g
		clockAt(g, 10_000_000)
		for _, n := range []string{"Alice", "Bob"} {
			g.PlayerRequestChannels(s.pl(n).id)
			g.PlayerOpenChannel(s.pl(n).id, 0)
		}
		if g.GuildAddEnemy(1, 2, enums.War{}) != 1 || g.GuildAddEnemy(2, 1, enums.War{}) != 1 {
			t.Fatal("GuildAddEnemy with the War Zero")
		}
		a, b := s.pl("Alice"), s.pl("Bob")
		if w, ok := b.getEnemy(a); !ok || w.War != 0 || w.Type != enums.WAR_GUILD {
			t.Errorf("%+v %t", w, ok)
		}
		s.store.fragSaved = true
		got := kill(s, cl)
		if !slices.ContainsFunc(got, func(e string) bool { return strings.Contains(e, "Warning! The murder of Bob was not justified.") }) {
			t.Errorf("the frag counts immediately when enemy.war == 0: %v", got)
		}
		if fmt.Sprint(gf.warCalls) != "[GuildWar:0:0]" || s.store.deaths[0].killers[0].WarID != 0 {
			t.Errorf("war(0): %v %+v", gf.warCalls, s.store.deaths[0].killers)
		}
		if len(s.store.fragCalls) != 1 || *s.store.fragCalls[0] != (persist.GuildKill{}) {
			t.Errorf("guild_kills (0, 0, deathId): %+v", s.store.fragCalls)
		}
	})
}
