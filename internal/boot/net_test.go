// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"database/sql"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/server/servertest"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

func TestBcryptPasswordAllowsLoginAndWorldEntry860(t *testing.T) {
	for _, tc := range []struct {
		name, options string
		bcrypt        bool
	}{
		{name: "stock"},
		{name: "bcrypt", options: "encryptionType='bcrypt'\nbcryptLegacyType='plain'\nbcryptUpgradeOnLogin=true\n", bcrypt: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := startObservedGame(t, observedGameConfig{
				config:          tc.options,
				noAmbientSpawns: true,
				place:           placeObservedGameCharacters(levelEightKnight, levelEightKnight, nil, nil),
				login:           []string{},
			})
			wait := servertest.FailureWait(t)
			addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(int(w.s.Config.Number(config.LoginPort))))
			reply, err := testclient.Login(addr, testclient.LoginParams{Account: "tester", Password: "pw", Timeout: wait})
			if err != nil || reply.Refusal != nil || len(reply.Chars) == 0 {
				t.Fatalf("8.60 character list: %+v, %v", reply, err)
			}
			var hash string
			if err := w.db.QueryRow("SELECT password FROM accounts WHERE id = 10").Scan(&hash); err != nil {
				t.Fatal(err)
			}
			matches := hash == "pw"
			if tc.bcrypt {
				matches = tools.CheckBcrypt("pw", hash)
			}
			if !matches {
				t.Fatal("unexpected stored credential after character list")
			}
			w.loginWithParams("Alice", testclient.GameParams{Timeout: wait})
		})
	}
}

func TestLoginCombatPoisonCureAndLogout860(t *testing.T) {
	const mana = 100
	pair := placeCombatTestPair(2, chatTestMage, gameTestCharacter{voc: 1, level: 20, mana: mana})
	w := startObservedGame(t, observedGameConfig{
		noAmbientSpawns: true,
		seed:            seedAdministratorRole,
		place: func(s *Server) []gameTestCharacter {
			players := pair(s)
			if players != nil {
				// Bob starts between Alice and the free tile to the east.
				players[1].pos.X--
			}
			return players
		},
	})
	t.Cleanup(func() {
		oldError := regexp.MustCompile(`(?im)^.*(?:not implemented|DEBUG:.*failed|\[Error - .*Interface\]).*$`)
		if line := oldError.FindString(w.s.opts.Stdout.(*syncBuf).String()); line != "" {
			t.Errorf("error in the console of the boot to the logout: %s", line)
		}
	})
	alice, bob := w.clients["Alice"], w.clients["Bob"]
	from := bob.V.Pos
	east := from
	east.X++
	w.sendAndObserveGameAction(bob, func() error { return bob.Turn(position.EAST) }, func(e testclient.Event) bool {
		return e.Op == 0x6B && e.ID == bob.V.Self && e.Dir == uint8(position.EAST)
	})
	w.sendAndObserveGameAction(bob, sendScriptTestSpeech(alice, "/a 1,Bo~"), func(testclient.Event) bool { return bob.V.Pos == east })
	t.Logf("/a 1,Bo~: Bob %v → %v", from, bob.V.Pos)

	w.sendAndObserveGameAction(bob, func() error {
		w.onQueue(func(g *world.Game) {
			g.ApplyCondition(bob.V.Self, world.ConditionSpec{
				Type: uint32(enums.ConditionPoison), ID: enums.CONDITIONID_COMBAT, Ticks: 60000, Delayed: true,
				Damage: &world.DamageSpec{Period: -1, TickInterval: 60000},
			})
		})
		return nil
	}, func(e testclient.Event) bool { return e.Op == 0xA2 && e.Value&uint32(enums.ICON_POISON) != 0 })
	if bob.V.Stats.Mana != mana {
		t.Fatalf("mana before exana pox: %d, wants %d", bob.V.Stats.Mana, mana)
	}
	hist := w.sendAndObserveGameAction(bob, sendScriptTestSpeech(bob, "exana pox"), matchesPlayerMana(mana-30))
	requireGameEventSequence(t, "exana pox removed the icon", hist["Bob"], func(e testclient.Event) bool {
		return e.Op == 0xA2 && e.Value&uint32(enums.ICON_POISON) == 0
	})
	t.Logf("exana pox: poison icon removed, mana %d → %d", mana, bob.V.Stats.Mana)

	for _, c := range []*testclient.Game{bob, alice} {
		if err := c.Logout(); err != nil {
			t.Fatal(err)
		}
		if err := c.ExpectClosed(5 * time.Second); err != nil {
			t.Fatalf("logout: %v", err)
		}
	}
}

func linkDatapackForReload(t *testing.T, root, dir string) string {
	t.Helper()
	data := filepath.Join(dir, "data")
	xml := filepath.Join(data, "XML")
	if err := os.MkdirAll(xml, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"data", "data/XML"} {
		entries, err := os.ReadDir(filepath.Join(root, part))
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if part == "data" && entry.Name() == "XML" {
				continue
			}
			name := filepath.Join(part, entry.Name())
			if err := os.Symlink(filepath.Join(root, name), filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	return xml
}

// sanctionKickPending reports whether the disconnect scheduled by the
// unknown-byte sanction is still waiting. The manual clock does not run it
// until advance, so the reconnect can finish first.
func sanctionKickPending(c *gameEventClock) bool {
	if c == nil {
		return false
	}
	for _, e := range c.events {
		if e.run == nil {
			continue
		}
		fn := runtime.FuncForPC(reflect.ValueOf(e.run).Pointer())
		if fn != nil && strings.Contains(fn.Name(), ".PlayerUnknownByte.") {
			return true
		}
	}
	return false
}

func TestUnknownGameOpcodeAppliesConfiguredPunishment860(t *testing.T) {
	const (
		account = 10
		guid    = 11
	)
	for _, tc := range []struct {
		name     string
		warnings int
		action   enums.ViolationAction
		duration int64
	}{
		{"ordinary", 0, enums.ACTION_BANISHMENT, 61},
		{"final-and-reconnect", 1, enums.ACTION_BANFINAL, 181},
		{"deletion", 2, enums.ACTION_DELETION, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := startObservedGame(t, observedGameConfig{
				config:          "autoBanishUnknownBytes = false\nwarningsToFinalBan = 2\nwarningsToDeletion = 3\nbanLength = 61\nfinalBanLength = 181\n",
				noAmbientSpawns: true,
				// The final-ban reconnect must land before the one-second sanction
				// timer. That timer follows the world clock, so a slow login cannot
				// trip a wall-clock ceiling while the callback is still waiting.
				manualTime: tc.action == enums.ACTION_BANFINAL,
				place:      placeObservedGameCharacters(levelEightKnight, levelEightKnight, nil, nil),
				login:      []string{"Alice", "Bob"},
				seed: func(t *testing.T, db *sql.DB) {
					if _, err := db.Exec("UPDATE accounts SET warnings = ? WHERE id = ?", tc.warnings, account); err != nil {
						t.Fatal(err)
					}
				},
			})
			alice, bob := w.clients["Alice"], w.clients["Bob"]
			pid, at := alice.V.Self, alice.V.Pos
			now := time.Now().Unix()
			w.onQueue(func(g *world.Game) { g.Now = func() int64 { return now*1000 + 123 } })
			wantExpires := tc.duration
			if wantExpires > 0 {
				wantExpires += now
			}
			message := matchesGameText(enums.MSG_INFO_DESCR, "You have been banished.")
			green := matchesCombatImpactAt(at, uint32(enums.MAGIC_EFFECT_WRAPS_GREEN))
			start := len(alice.Hist)
			barrier := func() {
				t.Helper()
				if err := alice.RequestChannels(); err != nil {
					t.Fatal(err)
				}
				if _, err := alice.WaitOp(0xAB, 3*time.Second); err != nil {
					t.Fatalf("8.60 channel reply: %v", err)
				}
			}
			warnings := func(want int) {
				t.Helper()
				var got int
				err := w.db.QueryRow("SELECT warnings FROM accounts WHERE id = ?", account).Scan(&got)
				if err != nil || got != want {
					t.Fatalf("warnings=%d, want %d: %v", got, want, err)
				}
			}
			quiet := func() {
				t.Helper()
				if err := alice.Raw(0xF9); err != nil {
					t.Fatal(err)
				}
				barrier()
				warnings(tc.warnings)
				var count int
				if err := w.db.QueryRow("SELECT COUNT(*) FROM bans WHERE type = ? AND value = ?", persist.BanAccount, account).Scan(&count); err != nil || count != 0 {
					t.Fatalf("violations after refused packet=%d: %v", count, err)
				}
				rejectMatchingGameEvents(t, "no message", alice.Hist[start:], message)
				rejectMatchingGameEvents(t, "no effect", alice.Hist[start:], green)
			}
			if tc.action == enums.ACTION_BANISHMENT {
				configured := w.s.ConfigHolder.Load().String(config.LogsDirectory)
				if err := os.MkdirAll(filepath.Join(configured, "bots"), 0o700); err != nil {
					t.Fatal(err)
				}
				quiet()
				log, err := os.ReadFile(filepath.Join(configured, "bots", "Alice.log"))
				if err != nil || !strings.Contains(string(log), "Received byte 0xf9") {
					t.Fatalf("log bots with option disabled: %q, %v", log, err)
				}
				admin, err := os.ReadFile(filepath.Join(configured, "admin.log"))
				if err != nil || !strings.Contains(string(admin), "PLAYER: Alice sent unknown byte: 0xf9") {
					t.Errorf("warning of missing opcode in admin.log with option disabled: %v", err)
				}
			}
			enabled, err := w.s.ConfigHolder.Load().WithBool(config.BanUnknownBytes, true)
			if err != nil {
				t.Fatal(err)
			}
			w.s.ConfigHolder.Store(enabled)
			if tc.action == enums.ACTION_BANISHMENT {
				execFixtureSQL(t, w.db, `CREATE TRIGGER reject_warning_update BEFORE UPDATE OF warnings ON accounts
					WHEN OLD.id = 10 BEGIN SELECT RAISE(ABORT, 'warning update rejected'); END`)
				quiet()
				execFixtureSQL(t, w.db, "DROP TRIGGER reject_warning_update")
			}

			start = len(alice.Hist)
			if err := alice.Raw(0xF9); err != nil {
				t.Fatal(err)
			}
			if _, err := alice.Wait(message, 3*time.Second); err != nil {
				t.Fatalf("violation 8.60 without a message: %v", err)
			}
			warnings(tc.warnings + 1)
			var added, expires int64
			var param, admin, reason, active int
			var action enums.ViolationAction
			var comment, statement string
			err = w.db.QueryRow(`SELECT added, expires, param, admin_id, reason, active, action, comment, statement
				FROM bans WHERE type = ? AND value = ?`, persist.BanAccount, account).
				Scan(&added, &expires, &param, &admin, &reason, &active, &action, &comment, &statement)
			if err != nil {
				t.Fatal(err)
			}
			if added != now || expires != wantExpires || param != guid || admin != 0 || reason != 13 || active != 1 ||
				action != tc.action || comment != "Sending unknown packets to the server." || statement != "" {
				t.Fatalf("violation on the first warning: added=%d expires=%d param=%d admin=%d reason=%d active=%d action=%v comment=%q statement=%q",
					added, expires, param, admin, reason, active, action, comment, statement)
			}
			if _, err := alice.Wait(green, 3*time.Second); err != nil {
				t.Fatalf("green effect on its own client: %v", err)
			}
			requireGameEventSequence(t, "message before the green effect", alice.Hist[start:], message, green)
			bobStart := len(bob.Hist)
			if _, err := bob.Wait(green, 3*time.Second); err != nil {
				t.Fatalf("green effect for the spectator: %v", err)
			}
			barrier()

			if tc.action == enums.ACTION_BANFINAL {
				// Clear only the fixture's sanction so relogin precedes the timer.
				execFixtureSQL(t, w.db, "UPDATE bans SET active = 0 WHERE value = 10")
				if err := alice.Close(); err != nil {
					t.Fatal(err)
				}
				if w.events == nil || !sanctionKickPending(w.events) {
					t.Fatal("sanction timer was not held")
				}
				// Release is posted on this queue. A successor posted after each miss
				// lets that release run; 5s only fails the test.
				seen := make(chan string, 1)
				var stop atomic.Bool
				var watch func()
				watch = func() {
					if stop.Load() {
						return
					}
					p := w.s.Game.PlayerByID(pid)
					switch {
					case p != nil && !p.HasClient():
						seen <- "detached"
					case p == nil:
						seen <- "gone"
					default:
						if !w.s.Queue.Post(watch) {
							seen <- "stopped"
						}
					}
				}
				if !w.s.Queue.Post(watch) {
					t.Fatal("queue refused the detach watch")
				}
				select {
				case got := <-seen:
					stop.Store(true)
					if got != "detached" {
						t.Fatalf("previous session did not detach (%s)", got)
					}
				case <-time.After(5 * time.Second):
					stop.Store(true)
					t.Fatal("previous session did not detach before the timer fired")
				}
				alice = w.login("Alice")
				if alice.V.Self != pid {
					t.Fatalf("relogin after the deadline or with a different player ID: %#x, want %#x", alice.V.Self, pid)
				}
				w.advance(time.Second.Milliseconds())
				if sanctionKickPending(w.events) {
					t.Fatal("sanction timer did not run")
				}
				w.onQueue(func(g *world.Game) {
					p := g.PlayerByID(pid)
					if p == nil || !p.HasClient() {
						t.Fatal("reconnected player was removed when the sanction timer ran")
					}
				})
				barrier()
			} else {
				w.advance(1000)
				if err := alice.ExpectClosed(3 * time.Second); err != nil {
					t.Fatalf("kick after violation: %v", err)
				}
				w.onQueue(func(g *world.Game) {
					if g.PlayerByID(pid) != nil {
						t.Error("player still present after the kick")
					}
				})
			}
			if err := bob.RequestChannels(); err != nil {
				t.Fatal(err)
			}
			if _, err := bob.WaitOp(0xAB, 3*time.Second); err != nil {
				t.Fatal(err)
			}
			rejectMatchingGameEvents(t, "no extra POFF for the spectator", bob.Hist[bobStart:], matchesCombatImpactAt(at, uint32(enums.MAGIC_EFFECT_POFF)))
		})
	}
}

func TestLogoutWhileInCombatRespectsGroupFlags(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		accountGroup, charGroup uint32
		wantLogout              bool
	}{
		{"flag only on the account", 6, 1, false},
		{"flag only on the character", 1, 6, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, env := removedStart(t)
			db, err := sql.Open("sqlite", env.dbFile)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = db.Close() })
			if _, err := db.Exec("UPDATE accounts SET group_id = ? WHERE id = 10", tc.accountGroup); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec("UPDATE players SET group_id = ? WHERE id = 11", tc.charGroup); err != nil {
				t.Fatal(err)
			}

			client := dialAlice(t, s, env.ports[1])
			if !removedOnQueue(t, s, func() bool {
				p := s.Game.PlayerByName("Alice")
				if p == nil || p.Group() == nil || p.Group().ID != tc.charGroup || p.Tile() == nil {
					return false
				}
				p.Tile().ResetFlag(world.TILESTATE_PROTECTIONZONE | world.TILESTATE_NOLOGOUT)
				kind := uint32(enums.ConditionInFight)
				s.Game.ApplyCondition(p.ID(), world.ConditionSpec{Type: kind, ID: enums.CONDITIONID_DEFAULT, Ticks: 60_000})
				return p.HasCondition(kind, 0)
			}) {
				t.Fatal("fixture without group or battle")
			}
			if err := client.Logout(); err != nil {
				t.Fatal(err)
			}
			if tc.wantLogout {
				if err := client.ExpectClosed(3 * time.Second); err != nil {
					t.Fatal(err)
				}
				return
			}
			if _, err := client.Wait(func(e testclient.Event) bool {
				return e.Op == 0xB4 && e.Text == "You may not logout during or immediately after a fight!"
			}, 3*time.Second); err != nil {
				t.Fatalf("logout in battle should be blocked: %v", err)
			}
			if !removedOnQueue(t, s, func() bool {
				p := s.Game.PlayerByName("Alice")
				return p != nil && p.HasClient()
			}) {
				t.Error("character should remain with session after the cancellation")
			}
		})
	}
}
