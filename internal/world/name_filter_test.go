// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"testing"
)

func TestShieldReservedNames(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		name := "default"
		lua := "guildNameMaxLength = 24\nlevelToFormGuild = 1\n"
		if enabled {
			name = "active"
			lua += "reservedNamePatterns = ' Ｓυρρｏrt...Team , - . '\n"
		}
		t.Run(name, func(t *testing.T) {
			s, clients, _ := guildScenario(t, lua, gfx{name: "Alice", at: pos(110, 105, 7)})
			s.must(func() {
				g, alice := s.g, s.pl("Alice")
				alice.manager.state[6] = true
				want := "Support Team, are you sure?"
				if enabled {
					want = reservedCharacterName
				}
				if got := alice.manageExistingAccount("Support Team", "support team"); got != want {
					t.Fatalf("character name response = %q, want %q", got, want)
				}
				if enabled {
					if got := alice.manageExistingAccount("Friendly Team", "friendly team"); got != "Friendly Team, are you sure?" {
						t.Fatalf("valid character name refused: %q", got)
					}
				}

				before := mark(clients["Alice"])
				if !g.TalkFunction("guildcreate", &alice.Creature, "!createguild", "Support Team") {
					t.Fatal("guild command was not handled")
				}
				if enabled {
					wantEvents(t, "reserved guild", chatEv(clients["Alice"], before, "cancel:"), []string{
						cancelText("That guild name is reserved, please choose another name."),
					})
					if alice.guildID != 0 {
						t.Fatal("reserved guild was created")
					}
					g.TalkFunction("guildcreate", &alice.Creature, "!createguild", "Friendly Team")
					if alice.GuildName() != "Friendly Team" {
						t.Fatalf("valid guild name refused: %q", alice.GuildName())
					}
				} else if alice.GuildName() != "Support Team" {
					t.Fatalf("default rejected guild name: %q", alice.GuildName())
				}
			})
		})
	}
}
