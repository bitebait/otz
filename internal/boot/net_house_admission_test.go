// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"database/sql"
	"fmt"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/world"
)

// Load saved access lists before testing admission to the house.
// north from the street on the real map; the contract fixture uses east.
func TestHouseAdmissionRespectsAccessListAndGuild860(t *testing.T) {
	const list256 = "# Convidados\nExcluido\n!excluido\nmember@clan\nVisitante"
	names := map[int]string{100: "Dono", 101: "Visitante", 102: "Excluido", 103: "Membro", 104: "Forasteiro", 105: "Chefe", 106: "Rival"}
	for _, c := range []struct {
		name               string
		owner              int
		list               string
		pass               map[string]bool
		checkExcludedThrow bool
	}{
		{name: "base", owner: 100, list: list256, pass: map[string]bool{"Dono": true, "Visitante": true, "Membro": true}, checkExcludedThrow: true},
		{name: "chefe@clan", owner: 100, list: strings.Replace(list256, "member@clan", "chefe@clan", 1), pass: map[string]bool{"Dono": true, "Visitante": true, "Membro": true, "Chefe": true}},
		{name: "?!*@clan", owner: 100, list: strings.Replace(list256, "member@clan", "?!*@clan", 1), pass: map[string]bool{"Dono": true, "Visitante": true}},
		{name: "owner 0", owner: 0, list: list256, pass: map[string]bool{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var place []gameTestCharacter
			w := startObservedGame(t, observedGameConfig{
				noAmbientSpawns: true,
				preBoot: func(t *testing.T, d *sql.DB) {
					seedHouseTradeCharacters(t, d, names)
					execFixtureSQL(t, d,
						`INSERT INTO guilds (id, world_id, name, ownerid, creationdata, checkdata) VALUES (1, 0, 'Clan', 100, 0, 0)`,
						`INSERT INTO guilds (id, world_id, name, ownerid, creationdata, checkdata) VALUES (2, 1, 'Clan', 100, 0, 0)`,
						`INSERT INTO guilds (id, world_id, name, ownerid, creationdata, checkdata) VALUES (3, 0, 'Rivals', 106, 0, 0)`,
						`UPDATE players SET rank_id=(SELECT id FROM guild_ranks WHERE guild_id=1 AND name='Member') WHERE id=103`,
						`UPDATE players SET rank_id=(SELECT id FROM guild_ranks WHERE guild_id=2 AND name='Member') WHERE id=104`,
						`UPDATE players SET rank_id=(SELECT id FROM guild_ranks WHERE guild_id=1 AND name='Leader') WHERE id=105`,
						`UPDATE players SET rank_id=(SELECT id FROM guild_ranks WHERE guild_id=3 AND name='Leader') WHERE id=106`,
						fmt.Sprintf(`INSERT INTO houses (id, world_id, owner, name) VALUES (1, 0, %d, 'Rhyves Flats 14')`, c.owner))
					if _, err := d.Exec(`INSERT INTO house_lists (house_id, world_id, listid, list) VALUES (1, 0, 256, ?)`, c.list); err != nil {
						t.Fatal(err)
					}
					execFixtureSQL(t, d, `INSERT INTO house_lists (house_id, world_id, listid, list) VALUES (1, 0, 257, 'Visitante')`)
				},
				place: func(s *Server) []gameTestCharacter {
					if !populateHouseTradeFixture(s, 2376) {
						return nil
					}
					// The observer waits in the street, three tiles from the door.
					place = []gameTestCharacter{{voc: 4, level: 8, mana: 50, pos: position.Position{X: 170, Y: 361, Z: 6}}}
					for id := 100; id <= 106; id++ {
						place = append(place, gameTestCharacter{id: id, name: names[id], voc: 4, level: 8, mana: 50, pos: tradeTestStreetTile})
					}
					return place
				},
				login: []string{"Alice"},
			})
			alice := w.clients["Alice"]
			sword := gameTestItemSprite(w.gameSessionFixture, 2376)
			addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(w.port))
			outsider, err := testclient.DialGame(addr, testclient.GameParams{
				Account: "acc104", Password: "pw", Character: names[104], Timeout: 3 * time.Second,
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = outsider.Close() })
			refusal, err := outsider.WaitOp(0x14, 3*time.Second)
			if err != nil || refusal.Text != "Your character could not be loaded." {
				t.Fatalf("login of Stranger: opcode 0x%02X, text %q, error %v", refusal.Op, refusal.Text, err)
			}
			for _, id := range []int{100, 101, 102, 103, 105, 106} {
				name := names[id]
				p := w.login(name)
				w.settle()
				startA := len(alice.Hist)
				self := p.V.Self
				moved := func(e testclient.Event) bool {
					return e.Op == 0x6D && e.Old == tradeTestStreetTile && e.Pos == tradeTestHouseTile
				}
				refused := matchesGameText(enums.MSG_STATUS_SMALL, "You are not invited.")
				h := w.sendAndObserveGameAction(p, func() error { return p.Move(position.NORTH) }, func(e testclient.Event) bool { return moved(e) || refused(e) })
				hp := h[name]
				if c.pass[name] {
					if firstMatchingGameEvent(alice.Hist[startA:], moved) < 0 || firstMatchingGameEvent(hp, refused) >= 0 {
						t.Errorf("%s: want a normal step (0x6D to observers)\n%s", name, formatGameEventHistory(hp))
					}
				} else {
					// A rejected step preserves the player's facing, and the cancel-walk packet reports that unchanged direction.
					var at position.Position
					w.onQueue(func(g *world.Game) { at = g.CreatureByID(self).Position() })
					// The original schema defaults these characters to direction=2 (south).
					requireGameEventSequence(t, name, hp, refused, func(e testclient.Event) bool { return e.Op == 0xB5 && e.Dir == byte(position.SOUTH) })
					requireOnlyGameOpcodes(t, name, hp, 0xB4, 0xB5)
					if firstMatchingGameEvent(alice.Hist[startA:], moved) >= 0 {
						t.Errorf("%s: refused, but the observer saw the step", name)
					}
					if at != tradeTestStreetTile {
						t.Errorf("%s: refused, but is in %v", name, at)
					}
				}
				// houseprotect.lua searches raw text with string.find, so Excluido can still throw into the house.
				if c.checkExcludedThrow && name == "Excluido" {
					w.advance(1000)
					h := w.sendAndObserveGameAction(p, func() error { return p.ThrowFromTile(tradeTestItemPile, sword, tradeTestHouseTile, 1) }, matchesTileItemEvent(0x6A, tradeTestHouseTile, 1, sword))
					rejectMatchingGameEvents(t, "throw by Excluido", h[name], matchesGameOpcode(0xB4))
				}
				if err := p.Logout(); err != nil {
					t.Fatal(err)
				}
				if err := p.ExpectClosed(5 * time.Second); err != nil {
					t.Fatalf("logout of %s: %v", name, err)
				}
				delete(w.clients, name)
				var raw string
				w.onQueue(func(g *world.Game) { raw, _ = g.HouseByID(1).AccessList(0x100) })
				want := c.list
				if c.owner == 0 {
					want = ""
				}
				if raw != want {
					t.Fatalf("getHouseAccessList(1, 0x100) = %q, want %q", raw, want)
				}
			}
		})
	}
}

func matchesSkillLevel(skill, level int) func(testclient.Event) bool {
	return func(e testclient.Event) bool {
		return e.Op == 0xA1 && e.Skills != nil && int(e.Skills[skill][0]) == level
	}
}

func matchesCombatImpactAt(pos position.Position, effect uint32) func(testclient.Event) bool {
	return func(e testclient.Event) bool { return e.Op == 0x83 && e.Pos == pos && e.Value == effect }
}

func matchesPlayerMana(mana uint16) func(testclient.Event) bool {
	return func(e testclient.Event) bool { return e.Op == 0xA0 && e.Stats != nil && e.Stats.Mana == mana }
}

func matchesMagicLevelProgress(pct uint8) func(testclient.Event) bool {
	return func(e testclient.Event) bool { return e.Op == 0xA0 && e.Stats != nil && e.Stats.MagicPercent == pct }
}

func matchesCreatureSpeech(text string) func(testclient.Event) bool {
	return func(e testclient.Event) bool { return e.Op == 0xAA && e.Text == text }
}

func seedCharacterSkills(vals map[int]int) func(t *testing.T, d *sql.DB) {
	return func(t *testing.T, d *sql.DB) {
		for id, v := range vals {
			if _, err := d.Exec(`UPDATE player_skills SET value=? WHERE player_id=11 AND skillid=?`, v, id); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// Collect the client histories through delivery of the spell speech.
func (w *observedGameFixture) castSpellAndObserve(words string) map[string][]testclient.Event {
	a := w.clients["Alice"]
	return w.sendAndObserveGameAction(a, func() error { return a.Say(enums.SPEAK_SAY, words) }, matchesCreatureSpeech(words))
}

func matchesCreatureOutfitVisibility(id uint32, invisible bool) func(testclient.Event) bool {
	return func(e testclient.Event) bool { return e.Op == 0x8E && e.ID == id && e.Flag == invisible }
}
