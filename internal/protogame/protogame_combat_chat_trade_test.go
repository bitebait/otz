// SPDX-License-Identifier: GPL-3.0-or-later

package protogame

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/world"
)

func TestSayTooLong(t *testing.T) {
	e, c := acceptedEnv(t, false)
	long := strings.Repeat("a", 256)
	c.sendOp(append([]byte{0x96, 1}, append(le16(256), long...)...)...)
	c.sendOp(0x1E)
	if got := e.next(); got != "Ping(5)" {
		t.Fatalf("the long text should not become task; got %s", got)
	}
	bot, _ := os.ReadFile(filepath.Join(e.logs, "bots", "Hero.log"))
	if !strings.Contains(string(bot), "Attempt to send message with size 256 - client is limited to 255 characters.\n") {
		t.Fatalf("log = %q", bot)
	}
	c.sendOp(append([]byte{0x96, 1}, append(le16(255), long[:255]...)...)...)
	if got := e.next(); !strings.HasPrefix(got, "Say(5,0,1,") {
		t.Fatalf("got %s", got)
	}
}

type distanceShooter interface {
	SendDistanceShoot(from, to position.Position, effect uint8)
}

func TestPutDistanceShoot(t *testing.T) {
	from := position.Position{X: 0x1234, Y: 0x5678, Z: 7}
	to := position.Position{X: 0x0102, Y: 0x0304, Z: 6}
	eq(t, "missile (2) becomes byte 3", payload(func(m *netmsg.OutputMessage) { putDistanceShoot(m, from, to, 2) }),
		0x85, 0x34, 0x12, 0x78, 0x56, 7, 0x02, 0x01, 0x04, 0x03, 6, 3)
	eq(t, "effect 0 becomes byte 1", payload(func(m *netmsg.OutputMessage) { putDistanceShoot(m, to, from, 0) }),
		0x85, 0x02, 0x01, 0x04, 0x03, 6, 0x34, 0x12, 0x78, 0x56, 7, 1)
	eq(t, "last shoot effect (41) becomes byte 42", payload(func(m *netmsg.OutputMessage) {
		putDistanceShoot(m, from, to, uint8(enums.SHOOT_EFFECT_LAST))
	}), 0x85, 0x34, 0x12, 0x78, 0x56, 7, 0x02, 0x01, 0x04, 0x03, 6, 42)
}

func TestSendDistanceShootWithoutPlayer(t *testing.T) {
	(&Session{}).SendDistanceShoot(position.Position{X: 1, Y: 1, Z: 7}, position.Position{X: 2, Y: 2, Z: 7}, 2)
}

func TestSendDistanceShootFiltersAndLimit(t *testing.T) {
	e := newEnv(t, envOpts{})
	_, game, ground, _, _ := newMapSession(t)
	pos := position.Position{X: 100, Y: 200, Z: 7}
	loadFlat(t, game, ground, pos.X, pos.X, pos.Y, pos.Y, pos.Z)
	game.SetPersistence(combatStore{fakeStore: e.store, heroPos: pos})
	e.srv.d.Game = game

	var client world.GameClient
	e.cmds.onLogin = func(req world.LoginRequest, cl world.GameClient) {
		client = cl
		game.Login(req, cl)
	}
	c := e.dial()
	e.login(c)
	if login := c.readPayload(); len(login) < 5 || login[0] != 0x0A {
		t.Fatalf("login: % x", login)
	}
	sh, ok := client.(distanceShooter)
	if !ok {
		t.Fatal("client without SendDistanceShoot")
	}

	at := func(x, y uint16, z uint8) position.Position { return position.Position{X: x, Y: y, Z: uint16(z)} }
	in := at(100, 200, 7)
	type shot struct {
		name     string
		from, to position.Position
		effect   uint8
		sent     bool
		wantByte byte
	}
	shots := []shot{
		{"both ends visible", in, at(105, 204, 7), 2, true, 3},
		{"only the origin visible", in, at(150, 204, 7), 4, true, 5},
		{"only the destination visible", at(50, 50, 7), in, 0, true, 1},
		{"neither end visible", at(50, 50, 7), at(150, 204, 7), 2, false, 0},
		{"east/south edge on the same floor", at(109, 207, 7), at(109, 207, 7), 2, true, 3},
		{"one step past the east edge", at(110, 200, 7), at(110, 200, 7), 2, false, 0},
		{"one step past the south edge", at(100, 208, 7), at(100, 208, 7), 2, false, 0},
		{"one step past the west edge", at(91, 200, 7), at(91, 200, 7), 2, false, 0},
		{"one step past the north edge", at(100, 193, 7), at(100, 193, 7), 2, false, 0},
		{"floor up shifts the window (110,208,6)", at(110, 208, 6), at(110, 208, 6), 2, true, 3},
		{"floor above: (111,200,6) outside", at(111, 200, 6), at(111, 200, 6), 2, false, 0},
		{"floor above: (92,200,6) outside", at(92, 200, 6), at(92, 200, 6), 2, false, 0},
		{"a player on the surface does not see z > 7", at(100, 200, 8), at(100, 200, 8), 2, false, 0},
		{"effect at the limit (41)", in, at(101, 200, 7), uint8(enums.SHOOT_EFFECT_LAST), true, 42},
		{"effect above the limit (42)", in, at(101, 200, 7), uint8(enums.SHOOT_EFFECT_LAST) + 1, false, 0},
		{"effect 0xFE (WEAPONTYPE)", in, at(101, 200, 7), 0xFE, false, 0},
		{"effect 0xFF (NONE)", in, at(101, 200, 7), 0xFF, false, 0},
	}
	var want []byte
	for _, s := range shots {
		if !s.sent {
			continue
		}
		want = append(want, 0x85, byte(s.from.X), byte(s.from.X>>8), byte(s.from.Y), byte(s.from.Y>>8), byte(s.from.Z),
			byte(s.to.X), byte(s.to.X>>8), byte(s.to.Y), byte(s.to.Y>>8), byte(s.to.Z), s.wantByte)
	}
	e.q.Post(func() {
		for _, s := range shots {
			sh.SendDistanceShoot(s.from, s.to, s.effect)
		}
	})
	eq(t, "missile frame", c.readPayload(), want...)

	e.q.Post(func() {
		sh.SendDistanceShoot(at(50, 50, 7), at(150, 204, 7), 2)
		sh.SendDistanceShoot(in, in, uint8(enums.SHOOT_EFFECT_LAST)+1)
	})
	c.expectNothing()
}

type combatStore struct {
	*fakeStore
	heroPos position.Position
}

func (s combatStore) LoadPlayer(string, bool) (persist.PlayerRecord, bool) {
	return persist.PlayerRecord{GUID: 1, AccountID: 7, LoginPos: s.heroPos, Health: 1, HealthMax: 3}, true
}

func TestCombatVisibilityAndRejectedAttack(t *testing.T) {
	e := newEnv(t, envOpts{})
	_, game, ground, _, _ := newMapSession(t)
	pos := position.Position{X: 100, Y: 200, Z: 7}
	loadFlat(t, game, ground, pos.X, pos.X, pos.Y, pos.Y, pos.Z)
	game.SetPersistence(combatStore{fakeStore: e.store, heroPos: pos})
	e.srv.d.Game = game
	e.cmds.onAttack = game.PlayerSetAttackedCreature

	var client world.GameClient
	e.cmds.onLogin = func(req world.LoginRequest, cl world.GameClient) {
		client = cl
		game.Login(req, cl)
	}
	c := e.dial()
	e.login(c)
	login := c.readPayload()
	if len(login) < 5 || login[0] != 0x0A {
		t.Fatalf("login: % x", login)
	}
	pid := binary.LittleEndian.Uint32(login[1:5])
	id := login[1:5]
	e.q.Post(func() {
		hero := game.CreatureByID(pid)
		outside := &world.Creature{}
		client.SendAnimatedText(outside.Position(), 7, "hidden")
		client.SendCreatureHealth(outside)
		client.SendCreatureSkull(outside)
		sq, ok := client.(interface {
			SendCreatureSquare(*world.Creature, uint8)
		})
		if !ok {
			t.Error("client without SendCreatureSquare")
			return
		}
		sq.SendCreatureSquare(outside, 0xD4)
		sq.SendCreatureSquare(hero, 0x7F)
		sq.SendCreatureSquare(hero, 0)
		client.SendAnimatedText(pos, 7, "5")
		client.SendCreatureHealth(hero)
		game.SetWorldType(world.WORLDTYPE_OPEN)
		hero.Player().SetSkullEnd(time.Now().Add(time.Hour).Unix(), true, enums.SKULL_WHITE)
		client.SendCreatureSkull(hero)
		game.SetWorldType(world.WORLDTYPE_OPTIONAL)
		client.SendCreatureSkull(hero)
	})
	eq(t, "combat frame", c.readPayload(), join(
		[]byte{0x86}, id, []byte{0x7F},
		[]byte{0x86}, id, []byte{0},
		[]byte{0x84, 100, 0, 200, 0, 7, 7, 1, 0, '5'},
		[]byte{0x8C}, id, []byte{34},
		[]byte{0x90}, id, []byte{3},
		[]byte{0x90}, id, []byte{0},
	)...)

	c.sendOp(join([]byte{0xA1}, id)...)
	const reason = "You may not attack this player."
	eq(t, "refusal", c.readPayload(), join(
		[]byte{0xB4, 0x1A, byte(len(reason)), 0}, []byte(reason),
		[]byte{0xA3, 0, 0, 0, 0},
	)...)
	if got, want := e.next(), fmt.Sprintf("Attack(%d,%d)", pid, pid); got != want {
		t.Fatalf("attack: %s, expected %s", got, want)
	}
	c.sendOp(0x1E)
	if got, want := e.next(), fmt.Sprintf("Ping(%d)", pid); got != want {
		t.Fatalf("ping after refusal: %s, expected %s", got, want)
	}
}

func lstr(s string) []byte { return append(le16(len(s)), s...) }

func le32(v uint32) []byte { return []byte{byte(v), byte(v >> 8), byte(v >> 16), byte(v >> 24)} }

func cat0(op byte, parts ...[]byte) []byte { return append([]byte{op}, join(parts...)...) }

func TestPutChannelMessage(t *testing.T) {
	eq(t, "channel type", payload(func(m *netmsg.OutputMessage) {
		putChannelMessage(m, "Guild", "Message of the Day: oi", enums.SPEAK_CHANNEL_W, 0)
	}), join([]byte{0xAA}, le32(0), lstr("Guild"), le16(0), []byte{0x08}, le16(0), lstr("Message of the Day: oi"))...)
	eq(t, "u16 even with SPEAK_SAY", payload(func(m *netmsg.OutputMessage) {
		putChannelMessage(m, "", "x", enums.SPEAK_SAY, 200)
	}), join([]byte{0xAA}, le32(0), lstr(""), le16(0), []byte{0x01}, le16(200), lstr("x"))...)
}

func TestPutChannelsDialog(t *testing.T) {
	eq(t, "three channels", payload(func(m *netmsg.OutputMessage) {
		putChannelsDialog(m, []world.ChannelEntry{{ID: 0xFFFF, Name: "Private Chat Channel"}, {ID: 5, Name: "Game-Chat"}, {ID: 9, Name: "Help"}})
	}), join([]byte{0xAB, 3}, le16(0xFFFF), lstr("Private Chat Channel"), le16(5), lstr("Game-Chat"), le16(9), lstr("Help"))...)
	eq(t, "empty", payload(func(m *netmsg.OutputMessage) { putChannelsDialog(m, nil) }), 0xAB, 0)
	// The u8 count must match the 255 encoded entries.
	big := make([]world.ChannelEntry, 257)
	for i := range big {
		big[i] = world.ChannelEntry{ID: uint16(i), Name: ""}
	}
	got := payload(func(m *netmsg.OutputMessage) { putChannelsDialog(m, big) })
	if got[0] != 0xAB || got[1] != 255 || len(got) != 2+255*4 {
		t.Fatalf("257 channels: opcode %02x, n %d, size %d", got[0], got[1], len(got))
	}
	eq(t, "last channel emitted", got[len(got)-4:], 254, 0, 0, 0)
}

func TestPutSmallChannelPackets(t *testing.T) {
	eq(t, "0xAC", payload(func(m *netmsg.OutputMessage) { putIDName(m, 0xAC, 6, "Trade") }), join([]byte{0xAC}, le16(6), lstr("Trade"))...)
	eq(t, "0xB2", payload(func(m *netmsg.OutputMessage) { putIDName(m, 0xB2, 100, "A's Channel") }), join([]byte{0xB2}, le16(100), lstr("A's Channel"))...)
	eq(t, "0xAD", payload(func(m *netmsg.OutputMessage) { putName(m, 0xAD, "Bob") }), join([]byte{0xAD}, lstr("Bob"))...)
	eq(t, "0xAF", payload(func(m *netmsg.OutputMessage) { putName(m, 0xAF, "B") }), join([]byte{0xAF}, lstr("B"))...)
	eq(t, "0xB0", payload(func(m *netmsg.OutputMessage) { putName(m, 0xB0, "B") }), join([]byte{0xB0}, lstr("B"))...)
	eq(t, "0xB3", payload(func(m *netmsg.OutputMessage) { putClosePrivate(m, 0xFFFF) }), 0xB3, 0xFF, 0xFF)
}

func hero4b(t *testing.T, now time.Time) (*hero, *world.Player) {
	t.Helper()
	h := loginHero(t, position.Position{X: 100, Y: 200, Z: 7}, 100, 100, 200, 200)
	h.e.srv.d.Now = func() time.Time { return now }
	return h, h.game.PlayerByID(h.pid)
}

// Channel output shares one EndFrame buffer. Statement IDs follow send order.
func TestSendChannelPacketsThroughSession(t *testing.T) {
	now := time.Unix(1_700_000_100, 0)
	h, pl := hero4b(t, now)
	cr := &pl.Creature
	lvl := le16(int(pl.Level()))
	h.onQueue(func() {
		h.client.SendChannelsDialog([]world.ChannelEntry{{ID: 9, Name: "Help"}})
		h.client.SendChannel(9, "Help")
		h.client.SendToChannel(cr, enums.SPEAK_CHANNEL_Y, "oi", 9, 0)
		h.client.SendToChannel(nil, enums.SPEAK_CHANNEL_W, "motd", 0, 0)
		h.client.SendToChannel(cr, enums.SPEAK_CHANNEL_RA, "anonimo", 9, 0)
		h.client.SendToChannel(cr, enums.SPEAK_RVR_ANSWER, "resposta", 0, 0)
		h.client.SendChannelMessage("Guild", "Bem-vindos", enums.SPEAK_CHANNEL_W, 0)
		h.client.SendOpenPrivateChannel("Bob")
		h.client.SendRemoveReport("Bob")
		h.client.SendRuleViolationCancel("Bob")
		h.client.SendLockRuleViolation()
		h.client.SendCreatePrivateChannel(100, "Hero's Channel")
		h.client.SendClosePrivate(100)
	})
	want := join(
		[]byte{0xAB, 1}, le16(9), lstr("Help"),
		[]byte{0xAC}, le16(9), lstr("Help"),
		[]byte{0xAA}, le32(1), lstr("Hero"), lvl, []byte{0x07}, le16(9), lstr("oi"),
		[]byte{0xAA}, le32(0), lstr(""), le16(0), []byte{0x08}, le16(0), lstr("motd"),
		[]byte{0xAA}, le32(2), lstr(""), lvl, []byte{0x11}, le16(9), lstr("anonimo"),
		[]byte{0xAA}, le32(3), lstr("Gamemaster"), le16(0), []byte{0x0A}, lstr("resposta"),
		[]byte{0xAA}, le32(0), lstr("Guild"), le16(0), []byte{0x08}, le16(0), lstr("Bem-vindos"),
		[]byte{0xAD}, lstr("Bob"),
		[]byte{0xAF}, lstr("Bob"),
		[]byte{0xB0}, lstr("Bob"),
		[]byte{0xB1},
		[]byte{0xB2}, le16(100), lstr("Hero's Channel"),
		[]byte{0xB3}, le16(100),
	)
	eq(t, "frame", h.c.readPayload(), want...)
}

func TestMRSendChannelMessagePreservesChannelID(t *testing.T) {
	h, player := hero4b(t, time.Unix(1_700_000_100, 0))
	for _, channelID := range []uint16{0x00FF, 0x0105, 0xFFFF} {
		h.onQueue(func() {
			player.SendChannelMessage("Guild", "oi", enums.SPEAK_CHANNEL_W, channelID)
		})
		want := join([]byte{0xAA}, le32(0), lstr("Guild"), le16(0), []byte{0x08}, le16(int(channelID)), lstr("oi"))
		eq(t, fmt.Sprintf("channel %#04x", channelID), h.c.readPayload(), want...)
	}
}

func TestMRLongTextWindowsPreserveFraming(t *testing.T) {
	const limit = 8192
	text := strings.Repeat("x", limit) + strings.Repeat("y", 70000-limit)
	check := func(t *testing.T, got, header []byte, body string, tail []byte) {
		t.Helper()
		if len(got) != len(header)+len(body)+len(tail) {
			t.Fatalf("frame with %d bytes, expected %d", len(got), len(header)+len(body)+len(tail))
		}
		if !slices.Equal(got[:len(header)], header) ||
			string(got[len(header):len(header)+len(body)]) != body ||
			!slices.Equal(got[len(header)+len(body):], tail) {
			t.Fatal("header, text or undecodable footer")
		}
	}
	for _, editable := range []bool{false, true} {
		length := limit
		if editable {
			length = 120
		}
		got := payload(func(m *netmsg.OutputMessage) {
			putTextWindow(m, textWindowView{WindowTextID: 7, ClientID: 8, MaxLen: 120, CanWrite: editable, Text: text, Writer: "Ana"})
			m.PutU8(0x1E)
		})
		header := join([]byte{0x96}, le32(7), le16(8), le16(length), le16(limit))
		check(t, got, header, text[:limit], join(lstr("Ana"), lstr(""), []byte{0x1E}))
	}
	t.Run("remaining space", func(t *testing.T) {
		got := payload(func(m *netmsg.OutputMessage) {
			for m.HasSpace(20) {
				m.PutU8(0x1E)
			}
			putTextWindowRaw(m, 7, 8, text)
		})
		const packetSize = 19
		header := join([]byte{0x96}, le32(7), le16(8), le16(4), le16(4))
		check(t, got[len(got)-packetSize:], header, "xxxx", join(lstr(""), lstr("")))
	})
	t.Run("two windows on the socket", func(t *testing.T) {
		h, _ := hero4b(t, time.Unix(1_700_000_100, 0))
		h.onQueue(func() {
			h.client.SendTextWindowRaw(7, h.ground.ID, text)
			h.client.SendHouseWindow(8, text)
			h.client.SendPing()
		})
		book := join([]byte{0x96}, le32(7), le16(int(h.ground.ClientID)), le16(limit), le16(limit))
		check(t, h.c.readPayload(), book, text[:limit], join(lstr(""), lstr("")))
		house := join([]byte{0x97, 0}, le32(8), le16(limit))
		check(t, h.c.readPayload(), house, text[:limit], []byte{0x1E})
	})
}

func TestSendRuleViolationsChannel(t *testing.T) {
	now := time.Unix(1_700_000_100, 0)
	h, pl := hero4b(t, now)
	cr := &pl.Creature
	lvl := le16(int(pl.Level()))
	h.onQueue(func() {
		h.client.SendRuleViolationsChannel(3, []world.RuleViolationEntry{
			{Reporter: cr, Text: "socorro", Time: 1_700_000_040},
			{Reporter: nil, Text: "no reporter"}, // Skip an open report with no reporter.
			{Reporter: cr, Text: "futuro", Time: 1_700_000_200},
		})
		h.client.SendRuleViolationsChannel(3, nil)
	})
	want := join(
		[]byte{0xAE}, le16(3),
		[]byte{0xAA}, le32(1), lstr("Hero"), lvl, []byte{0x09}, le32(60), lstr("socorro"),
		[]byte{0xAA}, le32(2), lstr("Hero"), lvl, []byte{0x09}, le32(0xFFFFFF9C), lstr("futuro"), // 100 − 200 modulo 2^32.
		[]byte{0xAE}, le16(3),
	)
	eq(t, "frame", h.c.readPayload(), want...)

	// The report clock wraps after 2^32 seconds.
	h.e.srv.d.Now = func() time.Time { return time.Unix(1<<32+10, 0) }
	h.onQueue(func() {
		h.client.SendRuleViolationsChannel(3, []world.RuleViolationEntry{{Reporter: cr, Text: "t", Time: 4}})
	})
	eq(t, "clock wrap", h.c.readPayload(), join(
		[]byte{0xAE}, le16(3),
		[]byte{0xAA}, le32(3), lstr("Hero"), lvl, []byte{0x09}, le32(6), lstr("t"),
	)...)
}

func TestTestclientChatHelpersReachCommands(t *testing.T) {
	e, g := acceptedTestclient(t)

	for _, c := range []struct {
		name string
		send func() error
		want string
		kind string
	}{
		{"0x97", g.RequestChannels, "RequestChannels(5)", "post"},
		{"0x98", func() error { return g.OpenChannel(258) }, "OpenChannel(5,258)", "post"},
		{"0x99", func() error { return g.CloseChannel(65535) }, "CloseChannel(5,65535)", "post"},
		{"0x9A", func() error { return g.OpenPrivate("Bob") }, `OpenPrivate(5,"Bob")`, "post"},
		{"0x9B", func() error { return g.ProcessReport("B") }, `ProcessRVR(5,"B")`, "post"},
		{"0x9C", func() error { return g.CloseReport("B") }, `CloseRVR(5,"B")`, "post"},
		{"0x9D", g.CancelReport, "CancelRVR(5)", "post"},
		{"0xAA", g.CreatePrivateChannel, "CreatePrivate(5)", "post"},
		{"0xAB", func() error { return g.Invite("B") }, `Invite(5,"B")`, "post"},
		{"0xAC", func() error { return g.Exclude("B") }, `Exclude(5,"B")`, "post"},
		{"0x89", func() error { return g.WriteText(305419896, "Fulano\nThais") }, `WriteItem(5,305419896,"Fulano\nThais")`, "post"},
		{"0x8A", func() error { return g.HouseList(0, 77, "Visitante") }, `HouseWindow(5,0,77,"Visitante")`, "post"},
		{"0xE6", func() error { return g.ReportBug("falha") }, `ReportBug(5,"falha")`, "post"},
		{"0x32", func() error { return g.ExtendedOpcode(9, "x") }, `ExtendedOpcode(5,9,"x")`, "post"},
		{"0x96 report (type 9)", func() error { return g.SayAs(enums.SPEAK_RVR_CHANNEL, "", 0, "socorro") },
			`Say(5,0,9,"","socorro")`, "post"},
		{"0x96 GM answer", func() error { return g.SayAs(enums.SPEAK_RVR_ANSWER, "B", 0, "ok") },
			`Say(5,0,10,"B","ok")`, "post"},
		{"0x96 RN channel", func() error { return g.SayAs(enums.SPEAK_CHANNEL_RN, "", 3, "x") }, `Say(5,3,13,"","x")`, "post"},
		{"0x96 existing: SayChannel", func() error { return g.SayChannel(6, "vendo") }, `Say(5,6,7,"","vendo")`, "post"},
	} {
		if err := c.send(); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := e.next(); got != c.want {
			t.Errorf("%s: %s, expected %s", c.name, got, c.want)
		}
		if got := e.post.take(); len(got) != 1 || got[0] != c.kind {
			t.Errorf("%s: posted task %v, expected [%s]", c.name, got, c.kind)
		}
	}
	e.none()
}

type commerceCommandCase struct {
	packet []byte
	want   string
	kind   string
	send   func(*testclient.Game) error
}

func commerceCommands() []commerceCommandCase {
	return []commerceCommandCase{
		{[]byte{0x79, 0x34, 0x12, 0xFF}, "LookInShop(5,4660,255)", "post", func(g *testclient.Game) error { return g.LookInShop(0x1234, 255) }},
		{[]byte{0x7A, 0x78, 0x56, 0xFE, 0x80, 0xFF, 0}, "PurchaseItem(5,22136,254,128,true,false)", "post",
			func(g *testclient.Game) error { return g.PurchaseItem(0x5678, 254, 128, true, false) }},
		{[]byte{0x7A, 0x78, 0x56, 3, 0, 0, 2}, "PurchaseItem(5,22136,3,0,false,true)", "post",
			func(g *testclient.Game) error { return g.PurchaseItem(0x5678, 3, 0, false, true) }},
		{[]byte{0x7B, 0x34, 0x12, 10, 0, 0x80}, "SellItem(5,4660,10,0,true)", "post",
			func(g *testclient.Game) error { return g.SellItem(0x1234, 10, 0, true) }},
		{[]byte{0x7C}, "CloseShop(5)", "post", (*testclient.Game).CloseShop},
		{[]byte{0x7D, 0xFF, 0xFF, 0x44, 0, 0x80, 0x34, 0x12, 0xFF, 0x78, 0x56, 0x34, 0x12},
			"RequestTrade(5,65535/68/65408,-1,305419896,4660)", "post", func(g *testclient.Game) error {
				return g.RequestTrade(testclient.ContainerPos(4, 128), 0x1234, -1, 0x12345678)
			}},
		{[]byte{0x7E, 2, 0x80}, "LookInTrade(5,true,-128)", "post", func(g *testclient.Game) error { return g.LookInTrade(true, -128) }},
		{[]byte{0x7E, 0, 0}, "LookInTrade(5,false,0)", "post", func(g *testclient.Game) error { return g.LookInTrade(false, 0) }},
		{[]byte{0x7F}, "AcceptTrade(5)", "post", (*testclient.Game).AcceptTrade},
		{[]byte{0x80}, "CloseTrade(5)", "post", (*testclient.Game).CloseTrade},
		{[]byte{0x87, 0xFE}, "CloseContainer(5,254)", "post", func(g *testclient.Game) error { return g.CloseContainer(254) }},
		{[]byte{0x88, 8}, "MoveUpContainer(5,8)", "post", func(g *testclient.Game) error { return g.MoveUpContainer(8) }},
		{[]byte{0x96, 4, 2, 0, 'h', 'i'}, `Say(5,0,4,"","hi")`, "post", func(g *testclient.Game) error { return g.SayToNPC("hi") }},
		{append([]byte{0x96, 1, 14, 0}, "alana grav Bob"...), `Say(5,0,1,"","alana grav Bob")`, "post",
			func(g *testclient.Game) error { return g.Say(enums.SPEAK_SAY, "alana grav Bob") }},
		{[]byte{0x9E}, "CloseNPCChannel(5)", "post", (*testclient.Game).CloseNPCChannel},
		{[]byte{0xCA, 15}, "UpdateContainer(5,15)", "post", func(g *testclient.Game) error { return g.UpdateContainer(15) }},
	}
}

func TestCommerceCommands(t *testing.T) {
	e, c := acceptedEnv(t, false)
	for _, tc := range commerceCommands() {
		c.sendOp(tc.packet...)
		checkCommerceCommand(t, e, tc)
	}
}

func checkCommerceCommand(t *testing.T, e *env, tc commerceCommandCase) {
	t.Helper()
	if got := e.next(); got != tc.want {
		t.Errorf("% x: %s, expected %s", tc.packet, got, tc.want)
	}
	if got := e.post.take(); !slices.Equal(got, []string{tc.kind}) {
		t.Errorf("% x: posted task %v, expected [%s]", tc.packet, got, tc.kind)
	}
}

func TestCommerceOverrun(t *testing.T) {
	for _, tc := range commerceCommands() {
		for cut := 1; cut < len(tc.packet); cut++ {
			t.Run(fmt.Sprintf("%02X/%d", tc.packet[0], cut), func(t *testing.T) {
				e, c := acceptedEnv(t, false)
				c.sendOp(tc.packet[:cut]...)
				c.expectClosed()
				if got := e.next(); got != "Detached(5)" {
					t.Fatalf("incomplete packet arrived at the queue: %s", got)
				}
				if got := e.post.take(); !slices.Equal(got, []string{"post"}) {
					t.Fatalf("tasks %v, expected only ClientDetached", got)
				}
			})
		}
	}
}

func TestCommerceTasksRecheckSession(t *testing.T) {
	e, c := acceptedEnv(t, false)
	start := make(chan struct{})
	replacement := make(chan world.GameClient, 1)
	defer close(replacement)
	e.q.Post(func() {
		close(start)
		e.cmds.currentClient = <-replacement
	})
	<-start
	c.sendOp(0x7A, 0x34, 0x12, 1, 2, 0, 0)
	c.sendOp(0x7C)
	c.sendOp(0x96, 4, 2, 0, 'h', 'i')
	c.sendOp(append([]byte{0x96, 1, 14, 0}, "alana grav Bob"...)...)
	c.sendOp(0x1E) // Drain queued work for the old session.
	want := []string{"post", "post", "post", "post", "post"}
	posted := e.post.wait(t, len(want))
	if !slices.Equal(posted, want) {
		t.Fatalf("tasks queued before the switch: %v", posted)
	}
	replacement <- &Session{}
	if got := e.next(); got != "Ping(5)" {
		t.Fatalf("command of the session executed previous after the switch: %s", got)
	}
}

func TestCommerceThroughSocket(t *testing.T) {
	e := newEnv(t, envOpts{})
	cat := realCatalog(t)
	game := world.NewGame(cat, nil)
	e.srv.d.Game = game
	accepted := make(chan world.GameClient, 1)
	e.cmds.onLogin = func(_ world.LoginRequest, c world.GameClient) {
		c.Accept(5, false)
		accepted <- c
	}
	coin, bag, crossbow := cat.Get(2148).ClientID, cat.Get(1988).ClientID, cat.Get(2455).ClientID
	g := dialTestclientHero(t, e, func(id uint16) testclient.ItemKind {
		return testclient.ItemKind{HasCount: id == coin}
	})
	var client world.GameClient
	select {
	case client = <-accepted:
	case <-time.After(3 * time.Second):
		t.Fatal("client not accepted")
	}
	e.post.take()
	for _, tc := range commerceCommands() {
		if err := tc.send(g); err != nil {
			t.Fatal(err)
		}
		checkCommerceCommand(t, e, tc)
	}
	e.q.Post(func() {
		client.SendShop([]world.ShopOffer{{ItemID: 2455, Name: "crossbow", BuyPrice: 360, SellPrice: 150}})
		client.SendGoods(360, []world.ShopGoods{{ItemID: 2455, Count: 1}})
		client.SendCloseShop()
		client.SendTradeItem("Alice", []*world.Item{game.CreateItem(2148, 3)}, true)
		client.SendTradeItem("Beto", []*world.Item{game.CreateItem(1988, 1), game.CreateItem(2148, 9), game.CreateItem(2455, 1)}, false)
		client.SendCloseTrade()
	})
	want := []testclient.Event{
		{Op: 0x7A, ShopOffers: []testclient.ShopOffer{{ClientID: crossbow, SubType: 1, Name: "crossbow", Weight: 4000, BuyPrice: 360, SellPrice: 150}}},
		{Op: 0x7B, Value: 360, ShopGoods: []testclient.ShopGood{{ClientID: crossbow, Count: 1}}},
		{Op: 0x7C},
		{Op: 0x7D, Name: "Alice", TradeItems: []testclient.Item{{ClientID: coin, Count: 3, HasCount: true}}},
		{Op: 0x7E, Name: "Beto", TradeItems: []testclient.Item{{ClientID: bag}, {ClientID: coin, Count: 9, HasCount: true}, {ClientID: crossbow}}},
		{Op: 0x7F},
	}
	got, err := g.Recv()
	if err != nil || !slices.EqualFunc(got, want, func(a, b testclient.Event) bool {
		return a.Op == b.Op && a.Name == b.Name && a.Value == b.Value && slices.Equal(a.ShopOffers, b.ShopOffers) &&
			slices.Equal(a.ShopGoods, b.ShopGoods) && slices.Equal(a.TradeItems, b.TradeItems)
	}) {
		t.Fatalf("packet: %+v, error %v; expected %+v", got, err, want)
	}
}

func TestStatementUsesCompleteVisibleBytes(t *testing.T) {
	player := speakView{Present: true, IsPlayer: true, Name: "Hero\x00discard", GUID: 39, Level: 45}
	seq := func() uint32 { return 65537 }
	for _, tc := range []struct {
		view       speakView
		class      enums.SpeakClasses
		name       string
		reportable bool
	}{
		{player, enums.SPEAK_PRIVATE, "Hero", true},
		{player, enums.SPEAK_CHANNEL_RA, "", false},
		{player, enums.SPEAK_RVR_ANSWER, "Gamemaster", false},
		{speakView{Present: true, IsPlayer: true, Name: "Hero", GUID: 39, HideName: true}, enums.SPEAK_PRIVATE, "", false},
		{speakView{Present: true, IsPlayer: true, Name: "Hero", GUID: 39, Viewer: true}, enums.SPEAK_PRIVATE, "Hero", false},
	} {
		got := payload(func(m *netmsg.OutputMessage) {
			id, em, complete := putSpeak(m, tc.view, tc.class, "ol\xe1\x00discard", 100, nil, seq, 0, 0)
			want := world.StatementEmission{AuthorGUID: 39, Name: tc.name, Text: "ol\xe1", Class: tc.class, Reportable: tc.reportable}
			if !complete || id != 65537 || em != want {
				t.Fatalf("emit: id %d, %+v, complete %t, expected %+v", id, em, complete, want)
			}
		})
		if !slices.Equal(got[:5], []byte{0xAA, 1, 0, 1, 0}) || !slices.Equal(got[len(got)-5:], []byte{3, 0, 'o', 'l', 0xE1}) {
			t.Fatalf("emit on the wire: %x", got)
		}
	}
	m := netmsg.GetOutputMessage()
	defer m.Release()
	m.SetPosition(netmsg.MaxSize - 30)
	m.SetSize(222)
	start := m.Position()
	if _, _, complete := putSpeak(m, player, enums.SPEAK_PRIVATE, "não cabe", 0, nil, seq, 0, 0); complete ||
		m.Size() != 222 || m.Position() != start {
		t.Fatal("partial 0xAA was registered or left in the frame")
	}
}

func TestStatementsCommitOnlyAfterFrameAccepted(t *testing.T) {
	h := loginHero(t, position.Position{X: 100, Y: 200, Z: 7}, 100, 100, 200, 200)
	var recorded []string
	var beforeFlush int
	h.onQueue(func() {
		h.e.cmds.onRecordStatement = func(client world.SessionClient, id uint32, emission world.StatementEmission) {
			if client != h.client || id == 0 {
				t.Errorf("record with destination %v or ID %d incorrect", client == h.client, id)
			}
			recorded = append(recorded, emission.Text)
		}
		cl := h.client.(*Session)
		owner := h.game.CreatureByID(h.pid)
		cl.SendCreatureSay(owner, enums.SPEAK_PRIVATE, "primeira", nil)
		cl.SendCreatureSay(owner, enums.SPEAK_PRIVATE, "segunda", nil)
		beforeFlush = len(recorded)
	})
	if beforeFlush != 0 {
		t.Fatalf("recorded %d speech before the flush", beforeFlush)
	}
	if content := h.c.readPayload(); !strings.Contains(string(content), "primeira") || !strings.Contains(string(content), "segunda") {
		t.Fatalf("speech of the accepted frame: % x", content)
	}
	h.onQueue(func() {
		cl := h.client.(*Session)
		cl.SendCreatureSay(h.game.CreatureByID(h.pid), enums.SPEAK_PRIVATE, "refused", nil)
		cl.Disconnect()
	})
	h.c.expectClosed()
	h.onQueue(func() {
		if !slices.Equal(recorded, []string{"primeira", "segunda"}) {
			t.Errorf("recorded speech: %q", recorded)
		}
	})
}

func TestHealthPercent(t *testing.T) {
	for _, c := range []struct {
		h, max int32
		want   uint8
	}{{50, 100, 50}, {1, 3, 34}, {100, 100, 100}, {0, 0, 0}, {1, 1000, 1}, {50, 200, 25}, {5, 0, 255 & 500}} {
		if got := healthPercent(c.h, c.max, false); got != c.want {
			t.Errorf("healthPercent(%d,%d) = %d, expected %d", c.h, c.max, got, c.want)
		}
	}
}

func TestPutCombatPackets(t *testing.T) {
	const id = 0x12345678
	eq(t, "animated text", payload(func(m *netmsg.OutputMessage) {
		putAnimatedText(m, position.Position{X: 0x1234, Y: 0x5678, Z: 7}, 0xB4, "10")
	}), 0x84, 0x34, 0x12, 0x78, 0x56, 7, 0xB4, 2, 0, '1', '0')
	eq(t, "health", payload(func(m *netmsg.OutputMessage) {
		putCreatureHealth(m, id, 1, 3, false)
	}), 0x8C, 0x78, 0x56, 0x34, 0x12, 34)
	eq(t, "hidden health", payload(func(m *netmsg.OutputMessage) {
		putCreatureHealth(m, id, 1, 3, true)
	}), 0x8C, 0x78, 0x56, 0x34, 0x12, 0)
	eq(t, "skull", payload(func(m *netmsg.OutputMessage) {
		putCreatureSkull(m, id, enums.SKULL_YELLOW)
	}), 0x90, 0x78, 0x56, 0x34, 0x12, 1)
	eq(t, "square", payload(func(m *netmsg.OutputMessage) {
		putCreatureSquare(m, id, 0xD4)
	}), 0x86, 0x78, 0x56, 0x34, 0x12, 0xD4)
}

func TestPutSpeak(t *testing.T) {
	counter := uint32(40)
	stmt := func() uint32 { counter++; return counter }
	pos := position.Position{X: 100, Y: 200, Z: 7}
	player := speakView{Present: true, IsPlayer: true, Name: "Ann", Level: 30, Pos: pos}

	eq(t, "say", payload(func(m *netmsg.OutputMessage) { putSpeak(m, player, enums.SPEAK_SAY, "hi", 0, nil, stmt, 0, 0) }),
		0xAA, 41, 0, 0, 0, 0x03, 0x00, 'A', 'n', 'n', 0x1E, 0x00, 0x01, 100, 0, 200, 0, 7, 0x02, 0x00, 'h', 'i')
	p2 := position.Position{X: 1, Y: 2, Z: 3}
	eq(t, "yell with position", payload(func(m *netmsg.OutputMessage) { putSpeak(m, player, enums.SPEAK_YELL, "A", 0, &p2, stmt, 0, 0) }),
		0xAA, 42, 0, 0, 0, 0x03, 0x00, 'A', 'n', 'n', 0x1E, 0x00, 0x03, 1, 0, 2, 0, 3, 0x01, 0x00, 'A')
	eq(t, "channel", payload(func(m *netmsg.OutputMessage) { putSpeak(m, player, enums.SPEAK_CHANNEL_Y, "x", 9, nil, stmt, 0, 0) }),
		0xAA, 43, 0, 0, 0, 0x03, 0x00, 'A', 'n', 'n', 0x1E, 0x00, 0x07, 9, 0, 0x01, 0x00, 'x')
	eq(t, "RVR answer", payload(func(m *netmsg.OutputMessage) { putSpeak(m, player, enums.SPEAK_RVR_ANSWER, "x", 0, nil, stmt, 0, 0) }),
		0xAA, 44, 0, 0, 0, 0x0A, 0x00, 'G', 'a', 'm', 'e', 'm', 'a', 's', 't', 'e', 'r', 0x00, 0x00, 0x0A, 0x01, 0x00, 'x')
	eq(t, "RA channel", payload(func(m *netmsg.OutputMessage) { putSpeak(m, player, enums.SPEAK_CHANNEL_RA, "x", 4, nil, stmt, 0, 0) }),
		0xAA, 45, 0, 0, 0, 0x00, 0x00, 0x1E, 0x00, 0x11, 4, 0, 0x01, 0x00, 'x')
	hid := player
	hid.HideName, hid.NoLevel = true, true
	eq(t, "without name or level", payload(func(m *netmsg.OutputMessage) { putSpeak(m, hid, enums.SPEAK_WHISPER, "p", 0, nil, stmt, 0, 0) }),
		0xAA, 46, 0, 0, 0, 0x00, 0x00, 0x00, 0x00, 0x02, 100, 0, 200, 0, 7, 0x01, 0x00, 'p')
	mon := speakView{Present: true, Name: "Rat", SpeakType: enums.SPEAK_MONSTER_YELL, Pos: pos}
	eq(t, "monster", payload(func(m *netmsg.OutputMessage) { putSpeak(m, mon, enums.SPEAK_SAY, "squeak", 0, nil, stmt, 0, 0) }),
		0xAA, 0, 0, 0, 0, 0x03, 0x00, 'R', 'a', 't', 0x00, 0x00, 0x14, 100, 0, 200, 0, 7, 0x06, 0x00, 's', 'q', 'u', 'e', 'a', 'k')
	if counter != 46 {
		t.Fatalf("the counter of statements advanced %d times, expected 6 (only for players)", counter-40)
	}
	eq(t, "without creature", payload(func(m *netmsg.OutputMessage) { putSpeak(m, speakView{}, enums.SPEAK_SAY, "z", 0, nil, stmt, 0, 0) }),
		0xAA, 0, 0, 0, 0, 0x00, 0x00, 0x00, 0x00, 0x01, 0, 0, 0, 0, 7, 0x01, 0x00, 'z')
	eq(t, "RVR channel", payload(func(m *netmsg.OutputMessage) {
		putSpeak(m, speakView{}, enums.SPEAK_RVR_CHANNEL, "z", 0, nil, stmt, 1000, 990)
	}),
		0xAA, 0, 0, 0, 0, 0x00, 0x00, 0x00, 0x00, 0x09, 10, 0, 0, 0, 0x01, 0x00, 'z')
	npc := speakView{Present: true, Name: "NPC", Pos: position.Position{X: 0x1234, Y: 0x5678, Z: 7}}
	eq(t, "0xAA type 5 with the NPC position and braces in the text", payload(func(m *netmsg.OutputMessage) {
		putSpeak(m, npc, enums.SPEAK_PRIVATE_NP, "{oi}", 0, nil, nil, 0, 0)
	}), 0xAA, 0, 0, 0, 0, 3, 0, 'N', 'P', 'C', 0, 0, 5, 0x34, 0x12, 0x78, 0x56, 7, 4, 0, '{', 'o', 'i', '}')
}

// The shared experience request has a second byte that r3777 reads and discards.
func TestSharePartyExperienceSecondByteIsOptional(t *testing.T) {
	e, g := acceptedTestclient(t)

	for _, c := range []struct {
		name    string
		payload []byte
		want    string
	}{
		{"two bytes, enable (8.60 testclient shape)", []byte{0xA8, 1, 0}, "ShareExperience(5,true)"},
		{"two bytes, disable", []byte{0xA8, 0, 0}, "ShareExperience(5,false)"},
		{"one byte, enable", []byte{0xA8, 1}, "ShareExperience(5,true)"},
		{"one byte, disable", []byte{0xA8, 0}, "ShareExperience(5,false)"},
		{"any non-zero byte enables it (char to bool)", []byte{0xA8, 2}, "ShareExperience(5,true)"},
		{"negative byte enables (char to bool)", []byte{0xA8, 0xFF}, "ShareExperience(5,true)"},
		{"extra bytes after the second are ignored", []byte{0xA8, 1, 0, 0x77}, "ShareExperience(5,true)"},
		{"the second byte does not decide", []byte{0xA8, 0, 1}, "ShareExperience(5,false)"},
	} {
		if err := g.Raw(c.payload...); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := e.next(); got != c.want {
			t.Errorf("%s: %s, expected %s", c.name, got, c.want)
		}
	}
	e.none()

	if err := g.SharePartyExperience(true); err != nil {
		t.Fatal(err)
	}
	if got := e.next(); got != "ShareExperience(5,true)" {
		t.Errorf("helper: %s", got)
	}

	// Missing the activation byte closes the session before dispatching a command.
	if err := g.Raw(0xA8); err != nil {
		t.Fatal(err)
	}
	if err := g.ExpectClosed(3 * time.Second); err != nil {
		t.Fatalf("0xA8 without a payload should close the session: %v", err)
	}
	if got := e.next(); got != "Detached(5)" {
		t.Errorf("after the close: %s", got)
	}
	e.none()
}
