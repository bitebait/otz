// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"database/sql"
	"encoding/binary"
	"encoding/xml"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/protostatus"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

// House 95 has a registered door. House 1 lacks a door ID, so a purchase there fails.

// Place Alice on a walkable tile from which she faces the door on login.
func placeAliceAt(alice gameTestCharacter, at position.Position) func(s *Server) []gameTestCharacter {
	return func(s *Server) []gameTestCharacter {
		p := alice
		p.pos = at
		return []gameTestCharacter{p}
	}
}

func sendGameSpeech(t *testing.T, c *testclient.Game, text string) {
	t.Helper()
	if err := c.Say(enums.SPEAK_SAY, text); err != nil {
		t.Fatal(err)
	}
}

func requireObservedMagicEffect(t *testing.T, hist []testclient.Event, effect uint32) {
	t.Helper()
	for _, e := range hist {
		if e.Op == 0x83 && e.Value == effect {
			return
		}
	}
	t.Errorf("effect %d absent: %s", effect, formatGameEventHistory(hist))
}

// Chat channel scenarios over protocol 8.60 with the original datapack.

// Each channel entry carries a 16-bit ID and a string name.
type gameChannelSummary struct {
	id   uint16
	name string
}

func encodeGameString(s string) []byte { return append([]byte{byte(len(s)), byte(len(s) >> 8)}, s...) }

func encodeGameUint16(v uint16) []byte { return []byte{byte(v), byte(v >> 8)} }

func joinGamePacketParts(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func sendGamePacketParts(t *testing.T, c *testclient.Game, parts ...[]byte) {
	t.Helper()
	if err := c.Raw(joinGamePacketParts(parts...)...); err != nil {
		t.Fatal(err)
	}
}

func summarizeGameChannels(infos []testclient.ChannelInfo) []gameChannelSummary {
	out := make([]gameChannelSummary, 0, len(infos))
	for _, c := range infos {
		out = append(out, gameChannelSummary{c.ID, c.Name})
	}
	return out
}

// Line up the players from a free origin tile, with the first player at the origin.
func placeChatTestCharacters(ps ...gameTestCharacter) func(s *Server) []gameTestCharacter {
	return func(s *Server) []gameTestCharacter {
		clean := unoccupiedCombatTile(s)
		x, y, z, ok := findCombatFixtureTile(s, func(x, y, z int32) bool {
			for i := range ps {
				if !clean(x-int32(i), y, z) {
					return false
				}
			}
			return true
		})
		if !ok {
			return nil
		}
		names := []string{"Alice", "Bob", "Carl"}
		ids := []int{0, 21, 22}
		out := make([]gameTestCharacter, len(ps))
		for i, p := range ps {
			p.name, p.id = names[i], ids[i]
			p.pos = gameTestPosition(x-int32(i), y, z)
			out[i] = p
		}
		return out
	}
}

var chatTestMage = gameTestCharacter{voc: 1, level: 10, mana: 50}

var chatTestNovice = gameTestCharacter{voc: 0, level: 1}

// Compare channel lists for a level-ten player and a novice when free premium is enabled.
func TestPremiumPlayerSeesChatChannelList860(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{place: placeChatTestCharacters(chatTestMage, chatTestNovice)})
	a, b := w.clients["Alice"], w.clients["Bob"]

	sendGamePacketParts(t, a, []byte{0x97})
	ev, err := a.WaitOp(0xAB, 3*time.Second)
	if err != nil {
		t.Fatalf("Alice's 0xAB: %v", err)
	}
	wantA := []gameChannelSummary{{65535, "Private Chat Channel"}, {5, "Game-Chat"}, {6, "Trade"}, {8, "RL-Chat"}, {9, "Help"}}
	if got := summarizeGameChannels(ev.Channels); !reflect.DeepEqual(got, wantA) {
		t.Fatalf("List of Alice = %+v, want %+v", got, wantA)
	}

	sendGamePacketParts(t, b, []byte{0x97})
	ev, err = b.WaitOp(0xAB, 3*time.Second)
	if err != nil {
		t.Fatalf("Bob's 0xAB: %v", err)
	}
	wantB := []gameChannelSummary{{65535, "Private Chat Channel"}, {5, "Game-Chat"}, {7, "Trade-Rookgaard"}, {8, "RL-Chat"}, {9, "Help"}}
	if got := summarizeGameChannels(ev.Channels); !reflect.DeepEqual(got, wantB) {
		t.Fatalf("List of Bob = %+v, want %+v", got, wantB)
	}
}

// Without free premium, the novice receives four channel entries and no private-channel placeholder.
func TestNonPremiumPlayerSeesLimitedChatChannelList860(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{
		config: "freePremium = false\n",
		place:  placeChatTestCharacters(chatTestMage, chatTestNovice),
		seed: func(t *testing.T, d *sql.DB) {
			t.Helper()
			if _, err := d.Exec(`UPDATE accounts SET premdays=0 WHERE id=21`); err != nil {
				t.Fatal(err)
			}
		},
	})
	b := w.clients["Bob"]
	sendGamePacketParts(t, b, []byte{0x97})
	ev, err := b.WaitOp(0xAB, 3*time.Second)
	if err != nil {
		t.Fatalf("Bob's 0xAB: %v", err)
	}
	want := []gameChannelSummary{{5, "Game-Chat"}, {7, "Trade-Rookgaard"}, {8, "RL-Chat"}, {9, "Help"}}
	if got := summarizeGameChannels(ev.Channels); !reflect.DeepEqual(got, want) {
		t.Fatalf("list without premium = %+v, want %+v", got, want)
	}
}

// The trade channel rejects a second offer made within 120 seconds.
func TestTradeChatDeliversOffer860(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{place: placeChatTestCharacters(chatTestMage, chatTestNovice)})
	a := w.clients["Alice"]

	sendGamePacketParts(t, a, []byte{0x98}, encodeGameUint16(6))
	ev, err := a.WaitOp(0xAC, 3*time.Second)
	if err != nil {
		t.Fatalf("channel 6 0xAC: %v", err)
	}
	if ev.Channel != 6 || ev.Name != "Trade" {
		t.Fatalf("0xAC: channel %d %q", ev.Channel, ev.Name)
	}

	start := len(a.Hist)
	if err := a.SayChannel(6, "vendo"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Wait(func(e testclient.Event) bool {
		return e.Op == 0xAA && e.Class == 7 && e.Channel == 6 && e.Name == "Alice" && e.Level == 10 && e.Text == "vendo"
	}, 3*time.Second); err != nil {
		t.Fatalf("channel 6 0xAA: %v", err)
	}

	if err := a.SayChannel(6, "vendo de novo"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Wait(func(e testclient.Event) bool {
		return e.Op == 0xB4 && e.Class == 0x1A && e.Text == "You may only place one offer in two minutes."
	}, 3*time.Second); err != nil {
		t.Fatalf("refusal of the second offer: %v", err)
	}
	rejectMatchingGameEvents(t, "second offer without 0xAA", a.Hist[start:], func(e testclient.Event) bool {
		return e.Op == 0xAA && e.Text == "vendo de novo"
	})
}

// Logging out or replacing the channel owner's session closes the channel for its members.
func TestPrivateChannelInvitationAndJoin860(t *testing.T) {
	t.Run("logout", func(t *testing.T) { exercisePrivateChannelInvitations(t, false) })
	t.Run("relogin", func(t *testing.T) { exercisePrivateChannelInvitations(t, true) })
}

func exercisePrivateChannelInvitations(t *testing.T, relogin bool) {
	carl := gameTestCharacter{voc: 0, level: 1}
	w := startObservedGame(t, observedGameConfig{
		config: "replaceKickOnLogin = true\n",
		place:  placeChatTestCharacters(chatTestMage, chatTestNovice, carl),
	})
	a, b, c := w.clients["Alice"], w.clients["Bob"], w.clients["Carl"]

	sendGamePacketParts(t, a, []byte{0xAA})
	ev, err := a.WaitOp(0xB2, 3*time.Second)
	if err != nil {
		t.Fatalf("0xB2: %v", err)
	}
	if ev.Channel != 100 || ev.Name != "Alice's Channel" {
		t.Fatalf("0xB2: channel %d %q", ev.Channel, ev.Name)
	}

	sendGamePacketParts(t, a, []byte{0xAB}, encodeGameString("Bob"))
	if _, err := b.Wait(func(e testclient.Event) bool {
		return e.Op == 0xB4 && e.Text == "Alice invites you to his private chat channel."
	}, 3*time.Second); err != nil {
		t.Fatalf("invitation to Bob: %v", err)
	}
	if _, err := a.Wait(func(e testclient.Event) bool {
		return e.Op == 0xB4 && e.Text == "Bob has been invited."
	}, 3*time.Second); err != nil {
		t.Fatalf("confirmation when inviting Bob: %v", err)
	}
	sendGamePacketParts(t, b, []byte{0x98}, encodeGameUint16(100))
	if _, err := b.WaitOp(0xAC, 3*time.Second); err != nil {
		t.Fatalf("Bob opening channel 100: %v", err)
	}

	sendGamePacketParts(t, a, []byte{0xAB}, encodeGameString("Carl"))
	if _, err := c.Wait(func(e testclient.Event) bool {
		return e.Op == 0xB4 && e.Text == "Alice invites you to his private chat channel."
	}, 3*time.Second); err != nil {
		t.Fatalf("invitation to Carl: %v", err)
	}
	sendGamePacketParts(t, c, []byte{0x98}, encodeGameUint16(100))
	if ev := requireGameOpcode(t, c, 0xAC); ev.Channel != 100 {
		t.Fatalf("Carl opened channel %d, expected 100", ev.Channel)
	}

	if err := a.SayChannel(100, "oi"); err != nil {
		t.Fatal(err)
	}
	for _, cl := range []*testclient.Game{a, b} {
		if _, err := cl.Wait(func(e testclient.Event) bool {
			return e.Op == 0xAA && e.Class == 0x0F && e.Channel == 100 && e.Name == "Alice" && e.Text == "oi"
		}, 3*time.Second); err != nil {
			t.Fatalf("0xAA type 0x0F on channel 100: %v", err)
		}
	}

	sendGamePacketParts(t, a, []byte{0xAC}, encodeGameString("Bob"))
	if _, err := a.Wait(func(e testclient.Event) bool {
		return e.Op == 0xB4 && e.Text == "Bob has been excluded."
	}, 3*time.Second); err != nil {
		t.Fatalf("Alice did not receive the exclusion confirmation: %v", err)
	}
	if _, err := b.WaitOp(0xB3, 3*time.Second); err != nil {
		t.Fatalf("0xB3 from 100 to Bob excluded: %v", err)
	}

	if relogin {
		// Keep the first connection online so the second login exercises replacement of a live session.
		newAlice := w.login("Alice")
		if newAlice.V.Self != a.V.Self {
			t.Fatalf("relogin changed Alice's ID: %d → %d", a.V.Self, newAlice.V.Self)
		}
		if err := a.ExpectClosed(3 * time.Second); err != nil {
			t.Fatalf("Alice's previous session did not close: %v", err)
		}
	} else if err := a.Logout(); err != nil {
		t.Fatal(err)
	}
	ev, err = c.WaitOp(0xB3, 3*time.Second)
	if err != nil {
		t.Fatalf("Carl without 0xB3 on exit at Alice: %v", err)
	}
	if ev.Channel != 100 {
		t.Fatalf("0xB3 to Carl: channel %d", ev.Channel)
	}
}

// Private speech reaches an online recipient. The server rejects requests for offline recipients.
func TestPrivateMessageReachesRecipient860(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{place: placeChatTestCharacters(chatTestMage, chatTestNovice)})
	a, b := w.clients["Alice"], w.clients["Bob"]

	if err := a.SayPrivate("Bob", "oi"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Wait(func(e testclient.Event) bool {
		return e.Op == 0xAA && e.Class == byte(enums.SPEAK_PRIVATE) && e.Name == "Alice" && e.Level == 10 && e.Text == "oi"
	}, 3*time.Second); err != nil {
		t.Fatalf("Private to Bob: %v\nBob:\n%s\nAlice:\n%s", err, formatGameEventHistory(b.Hist), formatGameEventHistory(a.Hist))
	}
	if _, err := a.Wait(func(e testclient.Event) bool {
		return e.Op == 0xB4 && e.Text == "Message sent to Bob."
	}, 3*time.Second); err != nil {
		t.Fatalf("Confirmation to Alice: %v", err)
	}

	if err := a.SayPrivate("Ghost", "oi"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Wait(func(e testclient.Event) bool {
		return e.Op == 0xB4 && e.Text == "A player with this name is not online."
	}, 3*time.Second); err != nil {
		t.Fatalf("offline name: %v", err)
	}
}

// Speech sent to an unopened channel falls back to local speech and carries the speaker's position.
func TestFailedChannelMessageFallsBackToSay860(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{place: placeChatTestCharacters(chatTestMage, chatTestNovice)})
	a, b := w.clients["Alice"], w.clients["Bob"]

	if err := a.SayChannel(5, "oi"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Wait(func(e testclient.Event) bool {
		return e.Op == 0xAA && e.Class == byte(enums.SPEAK_SAY) && e.Name == "Alice" && e.Level == 10 &&
			e.Pos == a.V.Pos && e.Text == "oi"
	}, 3*time.Second); err != nil {
		t.Fatalf("say in place of closed channel: %v", err)
	}
}

func requireGameOpcode(t *testing.T, c *testclient.Game, op byte) testclient.Event {
	t.Helper()
	ev, err := c.WaitOp(op, 3*time.Second)
	if err != nil {
		t.Fatalf("0x%02X: %v\n%s", op, err, formatGameEventHistory(c.Hist))
	}
	return ev
}

// Keep the reporting player separate from the group allowed to handle reports.
func TestRuleViolationReportChannel860(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{
		place: placeChatTestCharacters(chatTestMage, chatTestNovice, chatTestMage),
		seed: func(t *testing.T, d *sql.DB) {
			if _, err := d.Exec(`UPDATE players SET group_id=6 WHERE id=22`); err != nil {
				t.Fatal(err)
			}
		},
	})
	a, b, god := w.clients["Alice"], w.clients["Bob"], w.clients["Carl"]

	sendGamePacketParts(t, god, []byte{0x98}, encodeGameUint16(3))
	if ev := requireGameOpcode(t, god, 0xAE); ev.Channel != 3 {
		t.Fatalf("0xAE: channel %d, expected 3", ev.Channel)
	}

	// The report uses the fixed World clock while the boot session uses real time.
	// Check u32 age in seconds between send and receipt for each report.
	at := time.Now().Unix()
	w.onQueue(func(g *world.Game) { g.Now = func() int64 { return at * 1000 } })
	for i, msg := range []string{"socorro", "socorro de novo"} {
		lo := uint32(time.Now().Unix() - at)
		sendGamePacketParts(t, b, []byte{0x96, 0x09}, encodeGameString(msg))
		if i != 0 {
			if ev := requireGameOpcode(t, god, 0xAF); ev.Name != "Bob" {
				t.Fatalf("removal of the previous report: name %q, expected Bob", ev.Name)
			}
		}
		ev := requireGameOpcode(t, god, 0xAA)
		if hi := uint32(time.Now().Unix() - at); ev.Class != 0x09 || ev.Name != "Bob" || ev.Level != 1 ||
			ev.Text != msg || ev.Value < lo || ev.Value > hi {
			t.Fatalf("report %q, expected age %d–%d s: %+v", msg, lo, hi, ev)
		}
	}

	sendGamePacketParts(t, god, []byte{0x9B}, encodeGameString("Bob"))
	if ev := requireGameOpcode(t, god, 0xAF); ev.Name != "Bob" {
		t.Fatalf("account answered: name %q, expected Bob", ev.Name)
	}
	sendGamePacketParts(t, god, []byte{0x96, 0x0A}, encodeGameString("Bob"), encodeGameString("vou ajudar"))
	if ev := requireGameOpcode(t, b, 0xAA); ev.Class != 0x0A || ev.Name != "Gamemaster" || ev.Level != 0 || ev.Text != "vou ajudar" {
		t.Fatalf("God's response: %+v", ev)
	}
	if ev := requireGameOpcode(t, god, 0xB4); ev.Class != 0x1A || ev.Text != "Message sent to Bob." {
		t.Fatalf("confirmation to God: %+v", ev)
	}

	fromBob, fromGod := len(b.Hist), len(god.Hist)
	sendGamePacketParts(t, a, []byte{0x9C}, encodeGameString("Bob"))
	sendGamePacketParts(t, a, []byte{0x96, 0x0A}, encodeGameString("Bob"), encodeGameString("oi"))
	if ev := requireGameOpcode(t, b, 0xAA); ev.Class != 0x06 || ev.Name != "Alice" || ev.Level != 10 || ev.Text != "oi" {
		t.Fatalf("0x0A without permission should arrive as a private message: %+v", ev)
	}

	sendGamePacketParts(t, b, []byte{0x96, 0x0B}, encodeGameString("obrigado"))
	if ev := requireGameOpcode(t, god, 0xAA); ev.Class != 0x0B || ev.Name != "Bob" || ev.Level != 1 || ev.Text != "obrigado" {
		t.Fatalf("continuation of Bob: %+v", ev)
	}
	if ev := requireGameOpcode(t, b, 0xB4); ev.Class != 0x1A || ev.Text != "Message sent to Gamemaster." {
		t.Fatalf("Confirmation to Bob: %+v", ev)
	}

	sendGamePacketParts(t, b, []byte{0x9D})
	if ev := requireGameOpcode(t, god, 0xB0); ev.Name != "Bob" {
		t.Fatalf("Report cancelled: name %q, expected Bob", ev.Name)
	}
	w.settle()
	rejectMatchingGameEvents(t, "0x9C without permission does not block the report", b.Hist[fromBob:], func(e testclient.Event) bool { return e.Op == 0xB1 })
	rejectMatchingGameEvents(t, "0x9C without permission does not remove the report", god.Hist[fromGod:], func(e testclient.Event) bool { return e.Op == 0xAF })
}

// The guild event sends the message of the day after the client opens the guild channel.
func TestGuildChannelDisplaysMOTD860(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{
		place: placeChatTestCharacters(chatTestMage, chatTestNovice),
		login: []string{"Bob"},
		seed: func(t *testing.T, d *sql.DB) {
			// The original schema's oncreate_guilds trigger creates the three ranks.
			for _, q := range []string{
				`INSERT INTO guilds (id, name, ownerid, creationdata, checkdata, motd) VALUES (1, 'Sentinelas', 11, 0, 0, 'Bem-vindos')`,
				`UPDATE players SET rank_id=(SELECT id FROM guild_ranks WHERE guild_id=1 AND level=3) WHERE id=11`,
				`UPDATE players SET rank_id=(SELECT id FROM guild_ranks WHERE guild_id=1 AND level=1) WHERE id=21`,
			} {
				if _, err := d.Exec(q); err != nil {
					t.Fatal(err)
				}
			}
		},
	})
	b := w.clients["Bob"]
	sendGamePacketParts(t, b, []byte{0x97})
	if ev := requireGameOpcode(t, b, 0xAB); !slices.Contains(ev.Channels, testclient.ChannelInfo{ID: 0, Name: "Sentinelas"}) {
		t.Fatalf("guild absent at 0xAB: %+v", ev.Channels)
	}
	start := time.Now()
	sendGamePacketParts(t, b, []byte{0x98}, encodeGameUint16(0))
	if ev := requireGameOpcode(t, b, 0xAC); ev.Channel != 0 || ev.Name != "Sentinelas" {
		t.Fatalf("guild 0xAC: channel %d %q", ev.Channel, ev.Name)
	}
	ev := requireGameOpcode(t, b, 0xAA)
	if ev.ID != 0 || ev.Name != "" || ev.Level != 0 || ev.Class != 0x08 || ev.Channel != 0 ||
		ev.Text != "Message of the Day: Bem-vindos" {
		t.Fatalf("MOTD 0xAA: %+v", ev)
	}
	if elapsed := time.Since(start); elapsed < 150*time.Millisecond {
		t.Fatalf("MOTD arrived in %v, before the 150 ms of guildmotd.lua", elapsed)
	}
}

// The help channel records speech with the local time.
func TestChatLogIncludesChannelMessages860(t *testing.T) {
	dir := t.TempDir()
	chat := filepath.Join(dir, "chat")
	if err := os.Mkdir(chat, 0o755); err != nil {
		t.Fatal(err)
	}
	w := startObservedGame(t, observedGameConfig{
		config: "logsDirectory = " + strconv.Quote(dir) + "\n",
		place:  placeChatTestCharacters(chatTestMage),
	})
	at := time.Date(2026, time.November, 23, 9, 5, 7, 0, time.Local)
	w.onQueue(func(g *world.Game) { g.Now = at.UnixMilli })
	a := w.clients["Alice"]
	sendGamePacketParts(t, a, []byte{0x98}, encodeGameUint16(9))
	if ev := requireGameOpcode(t, a, 0xAC); ev.Channel != 9 || ev.Name != "Help" {
		t.Fatalf("Help 0xAC: channel %d %q", ev.Channel, ev.Name)
	}
	if err := a.SayChannel(9, "text"); err != nil {
		t.Fatal(err)
	}
	if ev := requireGameOpcode(t, a, 0xAA); ev.Class != 0x07 || ev.Channel != 9 || ev.Name != "Alice" || ev.Level != 10 || ev.Text != "text" {
		t.Fatalf("Help channel speech: %+v", ev)
	}
	data, err := os.ReadFile(filepath.Join(chat, "Help.log"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "[23/11/2026 09:05:07] Alice: text\n"; string(data) != want {
		t.Fatalf("Help.log: %q expected %q", data, want)
	}
}

func queryGameStatus(t *testing.T, w *observedGameFixture, payload []byte) []byte {
	t.Helper()
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(int(w.s.Config.Number(config.StatusPort))))
	c, err := net.DialTimeout("tcp4", addr, scriptClientEventTimeout)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.SetDeadline(time.Now().Add(scriptClientEventTimeout)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Write(append(encodeGameUint16(uint16(len(payload))), payload...)); err != nil {
		t.Fatal(err)
	}
	reply, err := io.ReadAll(c)
	if err != nil {
		t.Fatal(err)
	}
	return reply
}

func TestStatusUptimeStartsOnFirstRequest860(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{config: "statusTimeout = 0\n", place: placeChatTestCharacters(chatTestMage)})
	if !w.s.Status.Start().Equal(time.Unix(0, 0)) {
		t.Fatal("boot or login initialized uptime")
	}
	// The first 0xFF selects the status service. The second requests its XML response.
	reply := queryGameStatus(t, w, []byte("\xff\xffinfo"))
	var info struct {
		ServerInfo struct {
			Uptime string `xml:"uptime,attr"`
		} `xml:"serverinfo"`
	}
	if err := xml.Unmarshal(reply, &info); err != nil || info.ServerInfo.Uptime != "0" {
		t.Fatalf("first info uptime: %q, %v", info.ServerInfo.Uptime, err)
	}
	start := w.s.Status.Start()
	// tests the +5999 ms boundary deterministically.
	bin := queryGameStatus(t, w, []byte{0xFF, 0x01, 0x04, 0})
	if len(bin) < 11 || bin[2] != 0x12 || binary.LittleEndian.Uint32(bin[len(bin)-8:]) != 0 ||
		binary.LittleEndian.Uint16(bin) != uint16(len(bin)-2) {
		t.Fatalf("binary table 0x12: %x", bin)
	}
	if start.Equal(time.Unix(0, 0)) || w.s.Status.Start() != start {
		t.Fatal("the start must come from the first info and remain fixed")
	}

	w.onQueue(func(g *world.Game) {
		g.Now = start.Add(6 * time.Second).UnixMilli
		g.PlayerReceivePing(w.clients["Alice"].V.Self)
	})
	registerScriptTestFixture(t, w, `<talkaction words="!worlduptime" event="buffer"><![CDATA[
		doPlayerSendTextMessage(cid, MESSAGE_INFO_DESCR, tostring(getWorldUpTime()))
	]]></talkaction>`, func(n *tools.XMLNode) bool {
		return w.s.Scripts.TalkActions.ParseEventNode(n, "", false)
	})
	a := w.clients["Alice"]
	w.sendAndObserveGameAction(a, sendScriptTestSpeech(a, "!worlduptime"), matchesGameText(enums.MSG_INFO_DESCR, "6"))
}

func startStatusUptimeListener(t *testing.T, deps protostatus.Deps) string {
	t.Helper()
	m := server.NewManager(server.Options{
		Listen: func(netip.AddrPort) (net.Listener, error) { return net.Listen("tcp4", "127.0.0.1:0") },
	})
	t.Cleanup(func() { m.Stop(); m.Wait() })
	// Add needs a nonzero key; the listener above chooses the effective port.
	if err := m.Add(protostatus.NewService(deps), 1, []netip.Addr{netip.MustParseAddr("127.0.0.1")}); err != nil {
		t.Fatal(err)
	}
	addrs := m.Addrs()
	if len(addrs) != 1 {
		t.Fatalf("status listener: %v", addrs)
	}
	return addrs[0].String()
}

func queryStatusUptime(t *testing.T, addr string, payload []byte) []byte {
	t.Helper()
	c, err := net.DialTimeout("tcp4", addr, scriptClientEventTimeout)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.SetDeadline(time.Now().Add(scriptClientEventTimeout)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Write(append(encodeGameUint16(uint16(len(payload))), payload...)); err != nil {
		t.Fatal(err)
	}
	reply, err := io.ReadAll(c)
	if err != nil {
		t.Fatal(err)
	}
	return reply
}

func TestGuildWarEmblemUpdatesSQLite860(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{place: placeChatTestCharacters(chatTestMage, chatTestNovice, chatTestNovice), seed: func(t *testing.T, d *sql.DB) { seedGuildWarFixture(t, d, false) }})
	checkGuildWarEmblemsAndZeroFragLimit(t, w)
}

func TestGuildWarEmblemUpdatesMariaDB860(t *testing.T) {
	w, _ := startGuildWarMySQLFixture(t, false)
	checkGuildWarEmblemsAndZeroFragLimit(t, w)
}
