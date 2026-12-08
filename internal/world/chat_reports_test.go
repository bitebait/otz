// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
)

func TestRuleViolationReportLifecycle(t *testing.T) {
	s, cl := chatScenario(t, "", cfx{"God", pos(109, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 1}, cfx{"Alice", pos(112, 105, 7), 1})
	s.must(func() {
		g, god, bob, alice := s.g, s.pl("God"), s.pl("Bob"), s.pl("Alice")
		clockAt(g, 1_700_000_000_000)
		god.group = &datapack.Group{Access: 5, Flags: flagBits(enums.PlayerFlag_CanAnswerRuleViolations, enums.PlayerFlag_CannotBeMuted)}
		gm := mark(cl["God"])
		g.PlayerOpenChannel(god.id, 3)
		wantEvents(t, "0xAE empty", chatEv(cl["God"], gm, "rvrchan:", "chan:"), []string{"rvrchan:3:"})
		g.PlayerOpenChannel(bob.id, 3)
		if cl["Bob"].has("rvrchan:") {
			t.Fatal("without CanAnswerRuleViolations channel 3 does not open")
		}
		gm = mark(cl["God"])
		g.PlayerSay(bob.id, 0, enums.SPEAK_RVR_CHANNEL, "", "socorro")
		wantEvents(t, "report", chatEv(cl["God"], gm, "tochan:"), []string{"tochan:3:9:Bob:socorro:1700000000"})
		gm = mark(cl["God"])
		g.PlayerSay(bob.id, 0, enums.SPEAK_RVR_CHANNEL, "", "socorro 2")
		wantEvents(t, "2nd Report", chatEv(cl["God"], gm, "rvrremove:", "tochan:"), []string{"rvrremove:Bob", "tochan:3:9:Bob:socorro 2:1700000000"})
		if len(g.cs().reports) != 1 || g.cs().reports[bob.id].text != "socorro 2" {
			t.Fatal("the new account is recorded")
		}
		gm = mark(cl["God"])
		g.PlayerProcessRuleViolation(god.id, "Bob")
		wantEvents(t, "answer", chatEv(cl["God"], gm, "rvrremove:"), []string{"rvrremove:Bob"})
		g.PlayerProcessRuleViolation(god.id, "Bob")
		if len(chatEv(cl["God"], gm, "rvrremove:")) != 1 {
			t.Fatal("meet twice")
		}
		gm, bm := mark(cl["God"]), mark(cl["Bob"])
		g.PlayerSay(god.id, 0, enums.SPEAK_RVR_ANSWER, "Bob", "calma")
		wantEvents(t, "response", chatEv(cl["Bob"], bm, "say:"), []string{"say:God:10:calma@nil"})
		wantEvents(t, "God", chatEv(cl["God"], gm, "text:"), []string{"text:0x1a:Message sent to Bob."})
		gm, bm = mark(cl["God"]), mark(cl["Bob"])
		g.PlayerSay(bob.id, 0, enums.SPEAK_RVR_CONTINUE, "", "obrigado")
		wantEvents(t, "go on", chatEv(cl["God"], gm, "say:"), []string{"say:Bob:11:obrigado@nil"})
		wantEvents(t, "Bob", chatEv(cl["Bob"], bm, "text:"), []string{"text:0x1a:Message sent to Gamemaster."})
		gm = mark(cl["God"])
		g.PlayerCancelRuleViolation(bob.id)
		wantEvents(t, "cancel", chatEv(cl["God"], gm, "rvrcancel:", "rvrremove:"), []string{"rvrcancel:Bob"})
		if len(g.cs().reports) != 0 {
			t.Fatal("cancellation deletes the report")
		}
		bm = mark(cl["Bob"])
		g.PlayerSay(alice.id, 0, enums.SPEAK_RVR_ANSWER, "Bob", "sou gm")
		wantEvents(t, "RVR_ANSWER", chatEv(cl["Bob"], bm, "say:"), []string{"say:Alice:6:sou gm@nil"})
		g.PlayerSay(bob.id, 0, enums.SPEAK_RVR_CHANNEL, "", "de novo")
		bm = mark(cl["Bob"])
		g.PlayerCloseRuleViolation(alice.id, "Bob")
		if len(chatEv(cl["Bob"], bm, "rvrlock")) != 0 || len(g.cs().reports) != 1 {
			t.Fatal("0x9C without the flag does nothing")
		}
		gm = mark(cl["God"])
		g.PlayerCloseRuleViolation(god.id, "Bob")
		wantEvents(t, "Bob 0xB1", chatEv(cl["Bob"], bm, "rvrlock"), []string{"rvrlock"})
		wantEvents(t, "God 0xAF", chatEv(cl["God"], gm, "rvrremove:"), []string{"rvrremove:Bob"})
		g.PlayerSay(alice.id, 0, enums.SPEAK_RVR_CHANNEL, "", "a")
		g.PlayerSay(bob.id, 0, enums.SPEAK_RVR_CHANNEL, "", "b")
		g.PlayerCloseChannel(god.id, 3)
		gm = mark(cl["God"])
		g.PlayerOpenChannel(god.id, 3)
		wantEvents(t, "0xAE in order of id", chatEv(cl["God"], gm, "rvrchan:"), []string{"rvrchan:3:Bob:b:1700000000|Alice:a:1700000000"})
		g.PlayerProcessRuleViolation(god.id, "Alice")
		g.PlayerCloseChannel(god.id, 3)
		gm = mark(cl["God"])
		g.PlayerOpenChannel(god.id, 3)
		wantEvents(t, "0xAE only open", chatEv(cl["God"], gm, "rvrchan:"), []string{"rvrchan:3:Bob:b:1700000000"})
	})
}

func TestRuleViolationReportsWhenDisabledOrChannelMissing(t *testing.T) {
	s, cl := chatScenario(t, "allowClones = 1\n", cfx{"Bob", pos(111, 105, 7), 1})
	s.must(func() {
		g, bob := s.g, s.pl("Bob")
		bm := mark(cl["Bob"])
		g.PlayerSay(bob.id, 0, enums.SPEAK_RVR_CHANNEL, "", "x")
		wantEvents(t, "off", chatEv(cl["Bob"], bm, "text:"), []string{"text:0x19:Rule violation reports are disabled."})
		if len(g.cs().reports) != 0 {
			t.Fatal("nothing recorded with allowClones")
		}
		g.Config = testConfig(t, "allowClones = 0\n")
		g.reloadChat(loadChannelsXML(t, g, `<channel id="5" name="Game-Chat"/>`), true)
		if g.playerReportRuleViolation(bob, "x") {
			t.Fatal("without channel 3 returns false")
		}
		if len(g.cs().reports) != 1 {
			t.Fatal("the report is recorded without channel 3 (game.cpp:4041–4046)")
		}
	})
}

func TestLogoutClosesRuleViolationReports(t *testing.T) {
	for _, scenario := range []struct {
		name    string
		demoted bool
	}{
		{name: "staff"},
		{name: "demoted", demoted: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			s, cl := chatScenario(t, "", cfx{"God", pos(109, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 1}, cfx{"Alice", pos(112, 105, 7), 1})
			s.must(func() {
				g, god, bob, alice := s.g, s.pl("God"), s.pl("Bob"), s.pl("Alice")
				god.group = &datapack.Group{Access: 5, Flags: flagBits(enums.PlayerFlag_CanAnswerRuleViolations)}
				g.PlayerOpenChannel(god.id, 3)
				g.PlayerSay(bob.id, 0, enums.SPEAK_RVR_CHANNEL, "", "b")
				g.PlayerSay(alice.id, 0, enums.SPEAK_RVR_CHANNEL, "", "a")
				g.PlayerProcessRuleViolation(god.id, "Bob")
				gm := mark(cl["God"])
				g.PlayerLogout(alice.id)
				wantEvents(t, "cancel open report", chatEv(cl["God"], gm, "rvrremove:"), []string{"rvrremove:Alice"})
				if scenario.demoted {
					god.setGroup(&datapack.Group{ID: 1})
				}
				bm := mark(cl["Bob"])
				g.PlayerLogout(god.id)
				wantEvents(t, "close report being handled", chatEv(cl["Bob"], bm, "rvrlock"), []string{"rvrlock"})
				if len(g.cs().reports) != 0 {
					t.Errorf("remaining reports: %d", len(g.cs().reports))
				}
			})
		})
	}
}
