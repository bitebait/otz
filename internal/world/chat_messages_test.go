// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
)

// Channel checks and effects precede delivery filtering; cast viewers reach chat through the owner’s private channel.
func TestViewerSpeechChannelBoundary(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "chat"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := fmt.Sprintf("enableCast = true\nfreePremium = true\nlogsDirectory = %q\n", dir+"/")
	s, clients := combatScenario(t, cfg,
		cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(111, 105, 7), 1})
	g := s.g
	defs := loadChannelsXML(t, g, `
<channel id="5" name="Public" logged="yes" muted="30" conditionId="42"/>
<channel id="6" name="Inactive" active="no"/>
<channel id="65535" name="Private Chat"/>`)
	s.must(func() {
		g.InitChat(defs)
		defer g.CloseChat()

		alice, bob := s.pl("Alice"), s.pl("Bob")
		a, b, viewer := clients["Alice"], clients["Bob"], &recClient{}
		alice.guildID, alice.guild.name, alice.guildLevel = 1, "Clan", enums.GUILDLEVEL_LEADER
		bob.guildID, bob.guild.name = 1, "Clan"
		g.PlayerRequestChannels(alice.id)
		for _, id := range []uint16{5, 6, channelGuildID} {
			g.PlayerOpenChannel(alice.id, id)
			g.PlayerOpenChannel(bob.id, id)
		}
		alice.SetCasting(true)
		g.PlayerCreatePrivateChannel(bob.id)
		own, other := g.chatGetPrivateChannel(alice), g.chatGetPrivateChannel(bob)
		if own == nil || other == nil {
			t.Error("the preparation must create a private channel per player")
			return
		}
		g.PlayerChannelInvite(alice.id, "Bob")
		g.PlayerOpenChannel(bob.id, own.id)
		g.PlayerChannelInvite(bob.id, "Alice")
		g.PlayerOpenChannel(alice.id, other.id)

		ticket, failure := g.AuthenticateCast(alice.name, "")
		if failure != "" {
			t.Error(failure)
			return
		}
		g.Login(LoginRequest{Mode: LoginViewer, Cast: ticket}, viewer)
		if g.castViewers[viewer] == nil {
			t.Error("the viewer should join the cast")
			return
		}

		for _, id := range []uint16{5, 6, channelGuildID, own.id, other.id} {
			ch := g.chatGetChannel(alice, id)
			if ch == nil || ch.users[alice.id] != alice || ch.users[bob.id] != bob {
				t.Errorf("channel %d must be open for Alice and Bob", id)
				return
			}
		}

		var observed []string
		g.SetChatObserver(chatObs{&observed})
		am, bm, vm := mark(a), mark(b), mark(viewer)
		for _, id := range []uint16{5, 6, channelGuildID, other.id, 65000} {
			alice.removeConditions(conditionExhaust)
			g.ViewerSay(viewer, id, enums.SPEAK_CHANNEL_Y, "outside the cast")
		}
		for _, client := range []struct {
			rec  *recClient
			mark int
		}{{a, am}, {b, bm}, {viewer, vm}} {
			wantEvents(t, "speech outside the broadcaster's private channel",
				chatEv(client.rec, client.mark, "viewer say ", "tochan:", "say:", "text:", "cancel:"), nil)
		}
		wantEvents(t, "observer did not receive the viewer's speech", observed, nil)
		if alice.HasCondition(conditionMuted, 42) {
			t.Error("the viewer's speech applied the public channel condition to the broadcaster")
		}

		alice.removeConditions(conditionExhaust)
		g.ViewerSay(viewer, own.id, enums.SPEAK_CHANNEL_Y, "dentro do cast")
		want := []string{fmt.Sprintf("viewer say Viewer 1 7 dentro do cast %d", own.id)}
		wantEvents(t, "broadcaster", chatEv(a, am, "viewer say "), want)
		wantEvents(t, "channel guest", chatEv(b, bm, "viewer say "), want)
		wantEvents(t, "viewer", chatEv(viewer, vm, "viewer say "), want)
		wantEvents(t, "observer did not receive private speech", observed, nil)

		g.PlayerSay(alice.id, 5, enums.SPEAK_CHANNEL_Y, "", "fala do transmissor")
		wantEvents(t, "public channel observer", observed, []string{"talk:5:fala do transmissor"})
		if !alice.HasCondition(conditionMuted, 42) {
			t.Error("the broadcaster's own speech should apply the public channel condition")
		}
	})
	data, err := os.ReadFile(filepath.Join(dir, "chat", "Public.log"))
	if err != nil || !strings.Contains(string(data), "Alice: fala do transmissor") ||
		strings.Contains(string(data), "outside the cast") {
		t.Errorf("public log = %q, error = %v", data, err)
	}
}

func TestChannelListFiltersByVocationPremiumAndStaffAccess(t *testing.T) {
	s, cl := chatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(112, 105, 7), 0})
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		alice.level, bob.level = 10, 1
		am, bm := mark(cl["Alice"]), mark(cl["Bob"])
		g.PlayerRequestChannels(alice.id)
		g.PlayerRequestChannels(bob.id)
		wantEvents(t, "Alice", chatEv(cl["Alice"], am, "chans:"), []string{"chans:65535=Private Chat Channel,5=Game-Chat,6=Trade,8=RL-Chat,9=Help"})
		wantEvents(t, "Bob", chatEv(cl["Bob"], bm, "chans:"), []string{"chans:65535=Private Chat Channel,5=Game-Chat,7=Trade-Rookgaard,8=RL-Chat,9=Help"})

		g.Config = testConfig(t, "freePremium = false\n")
		bob.premiumDays = 0
		bm = mark(cl["Bob"])
		g.PlayerRequestChannels(bob.id)
		wantEvents(t, "Bob without premium", chatEv(cl["Bob"], bm, "chans:"), []string{"chans:5=Game-Chat,7=Trade-Rookgaard,8=RL-Chat,9=Help"})

		bob.group = &datapack.Group{Access: 3, CustomFlags: uint64(1) << uint(enums.PlayerCustomFlag_GamemasterPrivileges),
			Flags: flagBits(enums.PlayerFlag_CanAnswerRuleViolations)}
		bm = mark(cl["Bob"])
		g.PlayerRequestChannels(bob.id)
		wantEvents(t, "Bob GM", chatEv(cl["Bob"], bm, "chans:"), []string{"chans:2=Staff,3=Rule Violations,4=Counselor,5=Game-Chat,6=Trade,7=Trade-Rookgaard,8=RL-Chat,9=Help"})
	})
}

func TestTradeConditionBeforePackets(t *testing.T) {
	s, cl := chatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Carol", pos(111, 105, 7), 2}, cfx{"Bob", pos(112, 105, 7), 0})
	s.must(func() {
		g, alice, carol, bob := s.g, s.pl("Alice"), s.pl("Carol"), s.pl("Bob")
		alice.level, carol.level, bob.level = 10, 10, 1
		g.PlayerOpenChannel(alice.id, 6)
		g.PlayerOpenChannel(carol.id, 6)
		g.PlayerOpenChannel(bob.id, 6)
		if !cl["Alice"].has("chan:6:Trade") || cl["Bob"].has("chan:6:") {
			t.Fatalf("opening: %v / %v", cl["Alice"].events(), cl["Bob"].events())
		}
		am, cm := mark(cl["Alice"]), mark(cl["Carol"])
		g.PlayerSay(alice.id, 6, enums.SPEAK_CHANNEL_Y, "", "vendo")
		got := chatEv(cl["Alice"], am, "icons:", "tochan:")
		if i, j := indexOfPrefix(got, "icons:"), indexOfPrefix(got, "tochan:"); i < 0 || j < 0 || i > j {
			t.Fatalf("the condition 0xA2 must come before 0xAA: %v", got)
		}
		wantEvents(t, "Alice 0xAA", only(got, "tochan:"), []string{"tochan:6:7:Alice:vendo:0"})
		wantEvents(t, "Carol 0xAA", chatEv(cl["Carol"], cm, "tochan:"), []string{"tochan:6:7:Alice:vendo:0"})
		var ticks int32 = -1
		for _, a := range alice.conditions {
			if a.Type == conditionMuted && a.SubID == 2 {
				ticks = a.Ticks
			}
		}
		if ticks != 120000 {
			t.Fatalf("MUTED subId 2 = %d ms, expected 120000", ticks)
		}
		am, cm = mark(cl["Alice"]), mark(cl["Carol"])
		g.PlayerSay(alice.id, 6, enums.SPEAK_CHANNEL_Y, "", "vendo de novo")
		wantEvents(t, "repeat", chatEv(cl["Alice"], am, "cancel:", "tochan:"), []string{"cancel:You may only place one offer in two minutes."})
		if len(chatEv(cl["Carol"], cm, "tochan:")) != 0 {
			t.Fatal("the repetition cannot reach anyone")
		}
	})
}

func TestChannelSpeechRefusalsAndChannelAdmission(t *testing.T) {
	s, cl := chatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(112, 105, 7), 0})
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		alice.level, bob.level = 10, 1
		g.PlayerOpenChannel(bob.id, 5)
		bm := mark(cl["Bob"])
		g.PlayerSay(bob.id, 5, enums.SPEAK_CHANNEL_Y, "", "oi")
		wantEvents(t, "level", chatEv(cl["Bob"], bm, "cancel:", "tochan:"), []string{"cancel:You may not speak into this channel as long as you are on level 2."})

		g.reloadChat(loadChannelsXML(t, g, `
<channel id="10" name="Silent" active="no" level="9" muted="30" conditionId="7" conditionMessage="calado"/>
<channel id="11" name="Huge" level="-1"/>
<channel id="12" name="Big" access="-1"/>
<channel id="13" name="Off" enabled="no"/>
<channel id="65535" name="Private Chat Channel"/>`), true)
		g.PlayerOpenChannel(alice.id, 10)
		am := mark(cl["Alice"])
		g.PlayerSay(alice.id, 10, enums.SPEAK_CHANNEL_Y, "", "x")
		wantEvents(t, "without ACTIVE", chatEv(cl["Alice"], am, "text:", "cancel:", "say:"), []string{"text:0x1a:You may not speak into this channel."})
		g.PlayerOpenChannel(alice.id, 11)
		am = mark(cl["Alice"])
		g.PlayerSay(alice.id, 11, enums.SPEAK_CHANNEL_Y, "", "x")
		wantEvents(t, "level -1", chatEv(cl["Alice"], am, "cancel:"), []string{"cancel:You may not speak into this channel as long as you are on level -1."})
		g.PlayerOpenChannel(alice.id, 12)
		if cl["Alice"].has("chan:12:") {
			t.Fatal("access u32 4294967295 does not admit the common player")
		}
		g.PlayerOpenChannel(alice.id, 13)
		if cl["Alice"].has("chan:13:") {
			t.Fatal("disabled channel does not open")
		}
	})
}

func TestNegativeChannelConditionIDNeverBlocksSpeech(t *testing.T) {
	s, cl := chatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1})
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		alice.level = 10
		g.reloadChat(loadChannelsXML(t, g, `<channel id="10" name="Free" muted="60" conditionId="-1"/>
<channel id="65535" name="Private Chat Channel"/>`), true)
		g.PlayerOpenChannel(alice.id, 10)
		for i := 0; i < 2; i++ {
			am := mark(cl["Alice"])
			g.PlayerSay(alice.id, 10, enums.SPEAK_CHANNEL_Y, "", fmt.Sprint("fala ", i))
			if got := chatEv(cl["Alice"], am, "cancel:", "tochan:"); len(got) != 1 || !strings.HasPrefix(got[0], "tochan:10:7:Alice:fala") {
				t.Fatalf("this is %d: %v", i, got)
			}
		}
	})
}

func TestPrivateChannelLifecycle(t *testing.T) {
	s, cl := chatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(112, 105, 7), 1}, cfx{"Carol", pos(111, 105, 7), 1})
	s.must(func() {
		g, alice, bob, carol := s.g, s.pl("Alice"), s.pl("Bob"), s.pl("Carol")
		am, bm := mark(cl["Alice"]), mark(cl["Bob"])
		g.PlayerCreatePrivateChannel(alice.id)
		wantEvents(t, "create", chatEv(cl["Alice"], am, "createpriv:"), []string{"createpriv:100:Alice's Channel"})
		g.PlayerCreatePrivateChannel(alice.id)
		if len(chatEv(cl["Alice"], am, "createpriv:")) != 1 {
			t.Fatal("a private channel per player")
		}
		am = mark(cl["Alice"])
		g.PlayerRequestChannels(alice.id)
		wantEvents(t, "owner's list", chatEv(cl["Alice"], am, "chans:"), []string{"chans:5=Game-Chat,6=Trade,8=RL-Chat,9=Help,100=Alice's Channel"})
		g.PlayerChannelInvite(alice.id, "bob")
		wantEvents(t, "guest", chatEv(cl["Bob"], bm, "text:"), []string{"text:0x19:Alice invites you to his private chat channel."})
		wantEvents(t, "inviter", chatEv(cl["Alice"], am, "text:"), []string{"text:0x19:Bob has been invited."})
		am, bm = mark(cl["Alice"]), mark(cl["Bob"])
		g.PlayerChannelInvite(alice.id, "Bob")
		g.PlayerChannelInvite(alice.id, "Alice")
		if len(chatEv(cl["Bob"], bm, "text:")) != 0 || len(chatEv(cl["Alice"], am, "text:")) != 0 {
			t.Fatal("duplicate invitations and self-invitations should send no messages")
		}
		bm = mark(cl["Bob"])
		g.PlayerRequestChannels(bob.id)
		wantEvents(t, "guest list", chatEv(cl["Bob"], bm, "chans:"), []string{"chans:65535=Private Chat Channel,5=Game-Chat,6=Trade,8=RL-Chat,9=Help,100=Alice's Channel"})
		bm = mark(cl["Bob"])
		g.PlayerOpenChannel(bob.id, 100)
		wantEvents(t, "open", chatEv(cl["Bob"], bm, "chan:"), []string{"chan:100:Alice's Channel"})
		am, bm = mark(cl["Alice"]), mark(cl["Bob"])
		g.PlayerSay(alice.id, 100, enums.SPEAK_CHANNEL_Y, "", "oi")
		g.PlayerSay(bob.id, 100, enums.SPEAK_CHANNEL_Y, "", "ola")
		wantEvents(t, "Alice", chatEv(cl["Alice"], am, "tochan:"), []string{"tochan:100:15:Alice:oi:0", "tochan:100:7:Bob:ola:0"})
		wantEvents(t, "Bob", chatEv(cl["Bob"], bm, "tochan:"), []string{"tochan:100:15:Alice:oi:0", "tochan:100:7:Bob:ola:0"})
		g.PlayerChannelInvite(alice.id, "Carol")
		g.PlayerOpenChannel(carol.id, 100)
		am, bm = mark(cl["Alice"]), mark(cl["Bob"])
		cm := mark(cl["Carol"])
		g.PlayerChannelExclude(alice.id, "Carol")
		wantEvents(t, "excluded", chatEv(cl["Carol"], cm, "closepriv:"), []string{"closepriv:100"})
		wantEvents(t, "player who removed the guest", chatEv(cl["Alice"], am, "text:"), []string{"text:0x19:Carol has been excluded."})
		if len(chatEv(cl["Bob"], bm, "closepriv:")) != 0 {
			t.Fatal("who stays on the channel does not get 0xB3")
		}
		am, bm = mark(cl["Alice"]), mark(cl["Bob"])
		g.PlayerCloseChannel(alice.id, 100)
		wantEvents(t, "Bob", chatEv(cl["Bob"], bm, "closepriv:"), []string{"closepriv:100"})
		if len(chatEv(cl["Alice"], am, "closepriv:")) != 0 {
			t.Fatal("owner removed before closeChannel does not receive 0xB3")
		}
		if g.chatIsPrivate(100) {
			t.Fatal("the private channel of the owner who left is deleted")
		}
		bm = mark(cl["Bob"])
		g.PlayerCreatePrivateChannel(bob.id)
		wantEvents(t, "reused ID", chatEv(cl["Bob"], bm, "createpriv:"), []string{"createpriv:100:Bob's Channel"})
	})
}

func TestPrivateRequiresPremium(t *testing.T) {
	s, cl := chatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1})
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		g.Config = testConfig(t, "freePremium = false\n")
		alice.premiumDays = 0
		am := mark(cl["Alice"])
		g.PlayerCreatePrivateChannel(alice.id)
		if len(chatEv(cl["Alice"], am, "createpriv:")) != 0 || len(g.cs().private) != 0 {
			t.Fatal("without premium doesn't create")
		}
		alice.premiumDays = 5
		g.PlayerCreatePrivateChannel(alice.id)
		wantEvents(t, "premium", chatEv(cl["Alice"], am, "createpriv:"), []string{"createpriv:100:Alice's Channel"})
	})
}

func TestPrivateChannelOnLogoutAndRelogin(t *testing.T) {
	s, cl := chatScenario(t, "replaceKickOnLogin = true\n", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Carol", pos(111, 105, 7), 1})
	s.must(func() {
		g, alice, carol := s.g, s.pl("Alice"), s.pl("Carol")
		g.PlayerCreatePrivateChannel(alice.id)
		g.PlayerChannelInvite(alice.id, "Carol")
		g.PlayerOpenChannel(carol.id, 100)
		g.PlayerOpenChannel(alice.id, 5)
		g.Scripts = &chatHooks{recScripts: s.scripts, leave: func(p *Player, ch uint16, users []*Player) {
			cl[p.name].rec("hook-leave:%s:%d", p.name, ch)
		}}
		cm := mark(cl["Carol"])
		am := mark(cl["Alice"])
		g.Login(LoginRequest{Name: "Alice", AccountID: 10, OS: enums.CLIENTOS_WINDOWS, Version: 860, IP: 0x0100007F}, &recClient{name: "Alice2"})
		wantEvents(t, "Carol", chatEv(cl["Carol"], cm, "closepriv:"), []string{"closepriv:100"})
		old := chatEv(cl["Alice"], am, "hook-leave:", "disconnect")
		if len(old) < 3 || old[len(old)-1] != "disconnect" || indexOfPrefix(old, "hook-leave:Alice:5") < 0 {
			t.Fatalf("channel removal comes before the disconnect: %v", old)
		}
		if g.chatIsPrivate(100) {
			t.Fatal("owner's private is deleted in relogin")
		}
	})
	s2, cl2 := chatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Carol", pos(111, 105, 7), 1})
	s2.must(func() {
		g, alice, carol := s2.g, s2.pl("Alice"), s2.pl("Carol")
		g.PlayerCreatePrivateChannel(alice.id)
		g.PlayerChannelInvite(alice.id, "Carol")
		g.PlayerOpenChannel(carol.id, 100)
		cm := mark(cl2["Carol"])
		g.PlayerLogout(alice.id)
		wantEvents(t, "logout", chatEv(cl2["Carol"], cm, "closepriv:"), []string{"closepriv:100"})
	})
}

func TestLogoutClosesOwnedChannelAndLeavesOtherChannelsInOrder(t *testing.T) {
	s, cl := chatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Carol", pos(111, 105, 7), 1}, cfx{"Dave", pos(112, 105, 7), 1})
	s.must(func() {
		g, alice, carol, dave := s.g, s.pl("Alice"), s.pl("Carol"), s.pl("Dave")
		g.PlayerCreatePrivateChannel(carol.id)
		g.PlayerCreatePrivateChannel(dave.id)
		g.PlayerChannelInvite(carol.id, "Alice")
		g.PlayerOpenChannel(alice.id, 100)
		g.PlayerChannelInvite(dave.id, "Carol")
		g.PlayerOpenChannel(carol.id, 101)
		g.Scripts = &chatHooks{recScripts: s.scripts, leave: func(p *Player, ch uint16, users []*Player) {
			cl["Alice"].rec("hook-leave:%s:%d", p.name, ch)
		}}
		am := mark(cl["Alice"])
		g.PlayerLogout(carol.id)
		got := chatEv(cl["Alice"], am, "hook-leave:", "closepriv:")
		want := []string{"hook-leave:Carol:100", "closepriv:100", "hook-leave:Carol:101"}
		wantEvents(t, "order", got, want)
		if g.chatIsPrivate(100) || !g.chatIsPrivate(101) || len(g.cs().private[101].users) != 1 {
			t.Fatal("the 100 ends, Dave's 101 continues with Dave")
		}
		_ = dave
	})
}

func TestJoinLeaveEventsAndGuildChannel(t *testing.T) {
	s, cl := chatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(112, 105, 7), 1})
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		var log []string
		g.Scripts = &chatHooks{recScripts: s.scripts,
			join: func(p *Player, ch uint16, users []*Player) {
				log = append(log, fmt.Sprintf("join:%s:%d:%s", p.name, ch, names(users)))
			},
			leave: func(p *Player, ch uint16, users []*Player) {
				log = append(log, fmt.Sprintf("leave:%s:%d:%s", p.name, ch, names(users)))
			},
		}
		alice.guildID = 7
		am0 := mark(cl["Alice"])
		g.PlayerRequestChannels(alice.id)
		if cl["Alice"].has("0=") || len(g.cs().guild) != 0 {
			t.Fatalf("unnamed guild does not list or create channel: %v", cl["Alice"].events()[am0:])
		}
		alice.guildID, alice.guild.name = 7, "Clan"
		bob.guildID, bob.guild.name = 7, "Outro"
		g.PlayerOpenChannel(bob.id, 8)
		g.PlayerOpenChannel(alice.id, 8)
		g.PlayerOpenChannel(alice.id, 8)
		g.PlayerCloseChannel(bob.id, 8)
		am := mark(cl["Alice"])
		g.PlayerRequestChannels(alice.id)
		g.PlayerRequestChannels(bob.id)
		if !cl["Alice"].has("0=Clan") || !cl["Bob"].has("0=Clan") {
			t.Fatalf("the guild channel takes the name of who first listed: %v / %v", cl["Alice"].events()[am:], cl["Bob"].events())
		}
		g.PlayerOpenChannel(alice.id, 0)
		wantEvents(t, "chan 0", chatEv(cl["Alice"], am, "chan:"), []string{"chan:0:Clan"})
		g.PlayerOpenChannel(bob.id, 0)
		want := []string{"join:Bob:8:Bob", "join:Alice:8:Alice,Bob", "leave:Bob:8:Alice", "join:Alice:0:Alice", "join:Bob:0:Alice,Bob"}
		wantEvents(t, "events", log, want)
		if users, ok := g.ChannelUsers(8); !ok || names(users) != "Alice" {
			t.Fatalf("ChannelUsers(8) = %s %v", names(users), ok)
		}
		for _, id := range []uint16{0, 1, 100, 77} {
			if _, ok := g.ChannelUsers(id); ok {
				t.Fatalf("ChannelUsers(%d) must be false", id)
			}
		}
	})
}

func TestGuildChannelSpeakTypes(t *testing.T) {
	s, cl := chatScenario(t, "ingameGuildManagement = false\n", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(112, 105, 7), 1})
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		for _, p := range []*Player{alice, bob} {
			p.guildID, p.guild.name = 7, "Clan"
		}
		g.PlayerOpenChannel(alice.id, 0)
		g.PlayerRequestChannels(alice.id)
		g.PlayerOpenChannel(alice.id, 0)
		g.PlayerOpenChannel(bob.id, 0)
		alice.guildLevel, bob.guildLevel = enums.GUILDLEVEL_VICE, enums.GUILDLEVEL_MEMBER
		am := mark(cl["Alice"])
		g.PlayerSay(alice.id, 0, enums.SPEAK_CHANNEL_Y, "", "vice")
		alice.guildLevel = enums.GUILDLEVEL_LEADER
		g.PlayerSay(alice.id, 0, enums.SPEAK_CHANNEL_Y, "", "lider")
		g.PlayerSay(bob.id, 0, enums.SPEAK_CHANNEL_Y, "", "!x")
		wantEvents(t, "Alice", chatEv(cl["Alice"], am, "tochan:"), []string{"tochan:0:15:Alice:vice:0", "tochan:0:13:Alice:lider:0", "tochan:0:7:Bob:!x:0"})
	})
}

func TestSendClosePrivateRemovesThenSends(t *testing.T) {
	s, cl := chatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1})
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		alice.guildID, alice.guild.name = 7, "Clan"
		g.PlayerRequestChannels(alice.id)
		g.PlayerOpenChannel(alice.id, 0)
		g.Scripts = &chatHooks{recScripts: s.scripts, leave: func(p *Player, ch uint16, users []*Player) {
			cl["Alice"].rec("hook-leave:%d", ch)
		}}
		am := mark(cl["Alice"])
		alice.sendClosePrivate(0)
		wantEvents(t, "remove and then 0xB3", chatEv(cl["Alice"], am, "hook-leave:", "closepriv:"), []string{"hook-leave:0", "closepriv:0"})
		g.PlayerOpenChannel(alice.id, 0)
		client := alice.client
		alice.client = nil
		alice.sendClosePrivate(0)
		alice.client = client
		if c := g.chatGetChannel(alice, 0); c == nil || len(c.users) != 1 {
			t.Fatal("without client channel 0 is not played")
		}
	})
}

func TestTalkToChannelSpeakTypes(t *testing.T) {
	s, cl := chatScenario(t, "maxMessageBuffer = 0\n", cfx{"Alice", pos(110, 105, 7), 1})
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		g.PlayerOpenChannel(alice.id, 9)
		g.PlayerOpenChannel(alice.id, 8)
		speak := func(ch uint16, t enums.SpeakClasses) string {
			am := mark(cl["Alice"])
			g.PlayerSay(alice.id, ch, t, "", "m")
			got := chatEv(cl["Alice"], am, "tochan:")
			if len(got) != 1 {
				return fmt.Sprint(got)
			}
			return got[0]
		}
		cases := []struct {
			ch   uint16
			in   enums.SpeakClasses
			want string
		}{
			{9, enums.SPEAK_CHANNEL_Y, "tochan:9:7:Alice:m:0"},
			{8, enums.SPEAK_CHANNEL_O, "tochan:8:7:Alice:m:0"},
			{8, enums.SPEAK_CHANNEL_RN, "tochan:8:7:Alice:m:0"},
			{8, enums.SPEAK_CHANNEL_RA, "tochan:8:7:Alice:m:0"},
		}
		for _, c := range cases {
			if got := speak(c.ch, c.in); got != c.want {
				t.Errorf("%d channel type %d: %s, expected %s", c.ch, c.in, got, c.want)
			}
		}
		alice.group = &datapack.Group{Flags: flagBits(enums.PlayerFlag_TalkOrangeHelpChannel, enums.PlayerFlag_CanTalkRedChannel, enums.PlayerFlag_CanTalkRedChannelAnonymous)}
		cases = []struct {
			ch   uint16
			in   enums.SpeakClasses
			want string
		}{
			{9, enums.SPEAK_CHANNEL_Y, "tochan:9:15:Alice:m:0"},
			{9, enums.SPEAK_CHANNEL_O, "tochan:9:15:Alice:m:0"},
			{8, enums.SPEAK_CHANNEL_O, "tochan:8:7:Alice:m:0"},
			{8, enums.SPEAK_CHANNEL_RN, "tochan:8:13:Alice:m:0"},
			{8, enums.SPEAK_CHANNEL_RA, "tochan:8:17:Alice:m:0"},
		}
		for _, c := range cases {
			if got := speak(c.ch, c.in); got != c.want {
				t.Errorf("with flags, %d type %d channel: %s, expected %s", c.ch, c.in, got, c.want)
			}
		}
	})
}

func TestOpenPrivateChannelCanonicalName(t *testing.T) {
	s, cl := chatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(112, 105, 7), 1})
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		am := mark(cl["Alice"])
		g.PlayerOpenPrivateChannel(alice.id, "bOB")
		g.PlayerOpenPrivateChannel(alice.id, "Fantasma")
		wantEvents(t, "0x9A", chatEv(cl["Alice"], am, "openpriv:", "cancel:"),
			[]string{"openpriv:Bob", "cancel:A player with this name does not exist."})
	})
}

func TestBroadcastAndFullChannelID(t *testing.T) {
	s, cl := chatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(112, 105, 7), 1})
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		am, bm := mark(cl["Alice"]), mark(cl["Bob"])
		g.PlayerSay(alice.id, 0, enums.SPEAK_BROADCAST, "", "without permission")
		if len(chatEv(cl["Bob"], bm, "say:")) != 0 {
			t.Fatal("without CanBroadcast does not leave")
		}
		alice.group = &datapack.Group{Flags: flagBits(enums.PlayerFlag_CanBroadcast)}
		g.PlayerSay(alice.id, 0, enums.SPEAK_BROADCAST, "", "aviso")
		wantEvents(t, "all", append(chatEv(cl["Alice"], am, "say:"), chatEv(cl["Bob"], bm, "say:")...),
			[]string{"say:Alice:12:aviso@nil", "say:Alice:12:aviso@nil"})
		bm = mark(cl["Bob"])
		bob.SendChannelMessage("Autor", "texto", enums.SPEAK_CHANNEL_W, 0x0105)
		wantEvents(t, "u16 channel", chatEv(cl["Bob"], bm, "chanmsg:"), []string{"chanmsg:261:8:Autor:texto"})
	})
}

func TestPrivateChannelOperationsWithoutConfiguredTemplate(t *testing.T) {
	s, cl := chatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1})
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		g.reloadChat(loadChannelsXML(t, g, `<channel id="5" name="Game-Chat"/>`), true)
		am := mark(cl["Alice"])
		g.PlayerRequestChannels(alice.id)
		wantEvents(t, "list", chatEv(cl["Alice"], am, "chans:"), []string{"chans:5=Game-Chat"})
		g.PlayerCreatePrivateChannel(alice.id)
		am = mark(cl["Alice"])
		g.PlayerSay(alice.id, 100, enums.SPEAK_CHANNEL_Y, "", "x")
		wantEvents(t, "without ACTIVE", chatEv(cl["Alice"], am, "text:", "tochan:"), []string{"text:0x1a:You may not speak into this channel."})
	})
}
