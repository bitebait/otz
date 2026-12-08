// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
)

func TestPrivateSpeechPermissionsAndRecipientDelivery(t *testing.T) {
	s, cl := chatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(112, 105, 7), 1})
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		am, bm := mark(cl["Alice"]), mark(cl["Bob"])
		g.PlayerSay(alice.id, 0, enums.SPEAK_PRIVATE, "bOB", "oi")
		wantEvents(t, "Bob", chatEv(cl["Bob"], bm, "say:"), []string{"say:Alice:6:oi@nil"})
		wantEvents(t, "Alice", chatEv(cl["Alice"], am, "text:"), []string{"text:0x1a:Message sent to Bob."})
		am = mark(cl["Alice"])
		g.PlayerSay(alice.id, 0, enums.SPEAK_PRIVATE, "Fantasma", "oi")
		wantEvents(t, "offline", chatEv(cl["Alice"], am, "text:"), []string{"text:0x1a:A player with this name is not online."})
		bm = mark(cl["Bob"])
		g.PlayerSay(alice.id, 0, enums.SPEAK_PRIVATE_RED, "Bob", "vermelho")
		wantEvents(t, "red", chatEv(cl["Bob"], bm, "say:"), []string{"say:Alice:6:vermelho@nil"})
		bob.addCondition(ConditionSpec{Type: conditionGamemaster, ID: enums.CONDITIONID_DEFAULT, Ticks: -1, SubID: 1})
		am, bm = mark(cl["Alice"]), mark(cl["Bob"])
		g.PlayerSay(alice.id, 0, enums.SPEAK_PRIVATE, "Bob", "ignorado")
		wantEvents(t, "ignore", chatEv(cl["Alice"], am, "text:"), []string{"text:0x1a:Sorry, Bob is currently ignoring private messages."})
		if len(chatEv(cl["Bob"], bm, "say:")) != 0 {
			t.Fatal("the target you ignore does not receive")
		}
		alice.group = &datapack.Group{Flags: flagBits(enums.PlayerFlag_CannotBeMuted)}
		g.PlayerSay(alice.id, 0, enums.SPEAK_PRIVATE, "Bob", "gm")
		if !cl["Bob"].has("say:Alice:6:gm@nil") {
			t.Fatal("CannotBeMuted pierces IGNORE")
		}
	})
}

func TestFailedChannelSpeechBecomesSay(t *testing.T) {
	s, cl := chatScenario(t, "maxMessageBuffer = 0\n", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(112, 105, 7), 1})
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		alice.level = 10
		s.scripts.talkEat = "\x00nunca"
		bm := mark(cl["Bob"])
		g.PlayerSay(alice.id, 5, enums.SPEAK_CHANNEL_Y, "", "without opening the channel")
		wantEvents(t, "say", chatEv(cl["Bob"], bm, "say:"), []string{"say:Alice:1:without opening the channel@110,105,7"})
		bm = mark(cl["Bob"])
		g.PlayerSay(alice.id, 77, enums.SPEAK_CHANNEL_Y, "", "canal 77")
		g.PlayerOpenChannel(alice.id, 5)
		g.PlayerSay(alice.id, 5, enums.SPEAK_CHANNEL_Y, "", "")
		if got := chatEv(cl["Bob"], bm, "say:"); len(got) != 2 || got[0] != "say:Alice:1:canal 77@110,105,7" || got[1] != "say:Alice:1:@110,105,7" {
			t.Fatalf("faults saw say: %v", got)
		}
	})
}

func TestShieldPlayerSayAdvertising(t *testing.T) {
	for _, normalized := range []bool{false, true} {
		name, lua := "default", "maxMessageBuffer = 0\n"
		if normalized {
			name = "normalized"
			lua += "antiAdvertisingNormalize = true\n"
		}
		t.Run(name, func(t *testing.T) {
			s, clients := chatScenario(t, lua,
				cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(111, 105, 7), 1})
			s.must(func() {
				a, b := clients["Alice"], clients["Bob"]
				for _, tc := range []struct {
					text                        string
					stockBlock, normalizedBlock bool
				}{
					{"Oi. Brincadeira", true, false},
					{"Valeu. Bruno vem", true, false},
					{"Ok. Come here", true, false},
					{"Done. Network lag", true, false},
					{"to no Ipiranga", false, false},
					{"x . c o m", true, true},
					{"site.com", true, true},
					{"n o - i p", true, true},
					{"x．c о m", false, true},
				} {
					am, bm := mark(a), mark(b)
					s.g.PlayerSay(s.pl("Alice").id, 0, enums.SPEAK_SAY, "", tc.text)
					blocked := tc.stockBlock
					if normalized {
						blocked = tc.normalizedBlock
					}
					var warning, delivery []string
					if blocked {
						warning = []string{"text:0x1a:You can't send this message, forbidden words."}
					} else {
						delivery = []string{"say:Alice:1:" + tc.text + "@110,105,7"}
					}
					wantEvents(t, tc.text+" sender", chatEv(a, am, "text:"), warning)
					wantEvents(t, tc.text+" recipient", chatEv(b, bm, "say:"), delivery)
				}
			})
		})
	}
}
