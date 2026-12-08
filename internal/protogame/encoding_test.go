// SPDX-License-Identifier: GPL-3.0-or-later

package protogame

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
)

const (
	utf8Action  = "A\u00e7\u00e3o"
	latinAction = "A\xe7\xe3o"
)

func TestGameProtocolClientEncoding(t *testing.T) {
	cat := shopCatalog(t)
	for _, latin1 := range []bool{false, true} {
		m := netmsg.GetOutputMessage()
		t.Cleanup(m.Release)
		m.SetClientLatin1(latin1)

		putTextMessage(m, enums.MSG_STATUS_SMALL, utf8Action)
		putContainer(m, 1, containerView{ClientID: 100, Name: utf8Action, Capacity: 4})
		putShop(m, cat, []world.ShopOffer{{ItemID: 100, SubType: 1, BuyPrice: 2, SellPrice: 3, Name: utf8Action}})
		putAnimatedText(m, position.Position{X: 1, Y: 2, Z: 7}, 3, utf8Action)
		putChannelMessage(m, utf8Action, "—", enums.SPEAK_SAY, 9)
		putChannelsDialog(m, []world.ChannelEntry{{ID: 4, Name: utf8Action}})
		putIDName(m, 0xAC, 8, utf8Action)
		putOutfitWindow(m, outfitView{}, enums.Outfit{LookType: 128}, []OutfitEntry{{LookType: 128, Name: utf8Action, Addons: 1}}, false, true)
		putOutfitWindow(m, outfitView{}, enums.Outfit{LookType: 128}, nil, false, true)

		putExtendedOpcode(m, 1, utf8Action)
		putCreature(m, creatureView{ID: 3, Name: utf8Action}, false, 0)
		putTradeItem(m, utf8Action, nil, true)
		putVIP(m, 9, utf8Action, true)
		putName(m, 0xAD, utf8Action)
		putHouseWindow(m, 11, utf8Action)

		body := m.OutputBuffer()
		display, identity := 12, 2
		if latin1 {
			if got := bytes.Count(body, []byte(latinAction)); got != display {
				t.Fatalf("converted fields = %d, want %d in %x", got, display, body)
			}
			if got := bytes.Count(body, []byte(utf8Action)); got != identity {
				t.Fatalf("raw identity fields = %d, want %d in %x", got, identity, body)
			}
			if bytes.Contains(body, []byte("—")) {
				t.Fatal("channel punctuation stayed UTF-8")
			}
		} else {
			if got := bytes.Count(body, []byte(utf8Action)); got != display+identity {
				t.Fatalf("raw fields = %d, want %d in %x", got, display+identity, body)
			}
			if bytes.Contains(body, []byte(latinAction)) {
				t.Fatal("raw frame contains Latin-1 display text")
			}
			if !bytes.Contains(body, []byte("—")) {
				t.Fatal("raw frame lost the channel punctuation")
			}
		}
		if !bytes.Contains(body, []byte("Your outfit")) {
			t.Fatal("fixed outfit label changed")
		}
	}
}

func TestGameProtocolEncodingBoundaries(t *testing.T) {
	m := netmsg.GetOutputMessage()
	t.Cleanup(m.Release)
	m.SetClientLatin1(true)
	speaker := speakView{Present: true, IsPlayer: true, Name: "Her\u00f3i", GUID: 9, Level: 8}
	pos := position.Position{X: 1, Y: 2, Z: 7}
	id, emission, ok := putSpeak(m, speaker, enums.SPEAK_SAY, utf8Action+"\x00—fim", 0, &pos, func() uint32 { return 4 }, 10, 1)
	if !ok || id != 4 || emission.Text != utf8Action || emission.Name != "Her\u00f3i" {
		t.Fatalf("speech = id %d ok %v emission %+v", id, ok, emission)
	}
	if bytes.Contains(m.OutputBuffer(), []byte("Her\u00f3i")) || !bytes.Contains(m.OutputBuffer(), []byte("Her\xf3i")) || !bytes.Contains(m.OutputBuffer(), []byte(latinAction)) {
		t.Fatalf("speech wire = %x", m.OutputBuffer())
	}

	window := netmsg.GetOutputMessage()
	t.Cleanup(window.Release)
	window.SetClientLatin1(true)
	putTextWindow(window, textWindowView{WindowTextID: 5, ClientID: 100, Text: utf8Action, Writer: "Jos\u00e9"})
	body := window.OutputBuffer()
	if len(body) < 11 || body[0] != 0x96 {
		t.Fatalf("text window = %x", body)
	}
	if got := binary.LittleEndian.Uint16(body[7:9]); got != uint16(len(latinAction)) {
		t.Fatalf("read-only length = %d, want %d", got, len(latinAction))
	}
	textLen := int(binary.LittleEndian.Uint16(body[9:11]))
	if textLen != len(latinAction) || string(body[11:11+textLen]) != latinAction {
		t.Fatalf("window text = %q", body[11:11+textLen])
	}
	writerAt := 11 + textLen
	writerLen := int(binary.LittleEndian.Uint16(body[writerAt : writerAt+2]))
	if got := string(body[writerAt+2 : writerAt+2+writerLen]); got != "Jos\xe9" {
		t.Fatalf("writer = %q, want the projected name", got)
	}

	huge := strings.Repeat("\u00e7", 5000)
	quests := netmsg.GetOutputMessage()
	t.Cleanup(quests.Release)
	quests.SetClientLatin1(true)
	entries := netmsg.FittingPrefix(quests, []world.QuestEntry{{ID: 1, Name: huge}}, 10, 3, func(q world.QuestEntry) (int, bool) {
		return netmsg.StringFieldsSize(3, quests.EncodeText(q.Name))
	})
	if len(entries) != 1 {
		t.Fatal("Latin-1 quest name that shrinks under the string limit was dropped")
	}
	rawQuests := netmsg.GetOutputMessage()
	t.Cleanup(rawQuests.Release)
	rawEntries := netmsg.FittingPrefix(rawQuests, []world.QuestEntry{{ID: 1, Name: huge}}, 10, 3, func(q world.QuestEntry) (int, bool) {
		return netmsg.StringFieldsSize(3, rawQuests.EncodeText(q.Name))
	})
	if len(rawEntries) != 0 {
		t.Fatal("raw quest name over the string limit was kept")
	}

	e, c, sess := encodingLogin(t, "clientEncoding = \"latin1\"\n")
	const fyiChars = 600
	shrunk := strings.Repeat("\u00e7", fyiChars)
	e.q.Post(func() {
		sess.SendFYIBox("")
		sess.SendFYIBox(strings.Repeat("a", 1019))
		sess.SendFYIBox(shrunk)
		sess.SendQuestLog([]world.QuestEntry{{ID: 1, Name: utf8Action}})
		sess.SendQuestLine(2, []world.QuestMission{{Name: utf8Action, Description: "—"}})
		sess.SendMapMarker(position.Position{X: 3, Y: 4, Z: 7}, 1, utf8Action)
		sess.SendTextMessage(enums.MSG_STATUS_SMALL, "ok")
	})
	payload := c.readPayload()
	wantFYI := append([]byte{0x15, fyiChars & 0xFF, fyiChars >> 8}, strings.Repeat("\xe7", fyiChars)...)
	if !bytes.Contains(payload, wantFYI) {
		t.Fatalf("FYI that shrinks under 1018 bytes was dropped: %x", payload)
	}
	if bytes.Contains(payload, bytes.Repeat([]byte{'a'}, 1019)) {
		t.Fatal("FYI over 1018 bytes was sent")
	}
	if bytes.Count(payload, []byte(latinAction)) < 3 || bytes.Contains(payload, []byte(utf8Action)) || bytes.Contains(payload, []byte("—")) {
		t.Fatalf("session frame did not convert quest, mission and map text: %x", payload)
	}
}

func TestGameProtocolEncodingHotReload(t *testing.T) {
	e, c, sess := encodingLogin(t, "clientEncoding = \"raw\"\n")
	raw := e.srv.d.Config.Load()
	latin := encodingSnapshot(t, "latin1")
	var sameFrame []byte
	e.q.Post(func() {
		sess.SendTextMessage(enums.MSG_STATUS_SMALL, utf8Action)
		e.srv.d.Config.Store(latin)
		sess.SendTextMessage(enums.MSG_STATUS_SMALL, utf8Action)
	})
	sameFrame = c.readPayload()
	if bytes.Count(sameFrame, []byte(utf8Action)) != 2 || bytes.Contains(sameFrame, []byte(latinAction)) {
		t.Fatalf("same frame after reload = %x", sameFrame)
	}

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				e.srv.d.Config.Store(latin)
				e.srv.d.Config.Store(raw)
			}
		}
	}()
	e.q.Post(func() { sess.SendTextMessage(enums.MSG_STATUS_SMALL, utf8Action) })
	_ = c.readPayload()
	close(stop)
	wg.Wait()

	e.srv.d.Config.Store(latin)
	e.q.Post(func() { sess.SendTextMessage(enums.MSG_STATUS_SMALL, utf8Action) })
	got := c.readPayload()
	if !bytes.Contains(got, []byte(latinAction)) || bytes.Contains(got, []byte(utf8Action)) {
		t.Fatalf("frame after reload = %x", got)
	}

	e.srv.d.Config.Store(raw)
	e.q.Post(func() { sess.disconnectClient(0x14, utf8Action) })
	disc := c.readPayload()
	if !bytes.Contains(disc, []byte(utf8Action)) {
		t.Fatalf("raw disconnect = %x", disc)
	}
	_, c2, sess2 := encodingLogin(t, "clientEncoding = \"latin1\"\n")
	if sess2.d.Config.Load().ClientEncoding() != config.ClientEncodingLatin1 {
		t.Fatal("new session did not load latin1")
	}
	c2.e.q.Post(func() { sess2.disconnectClient(0x14, utf8Action) })
	disc = c2.readPayload()
	if !bytes.Contains(disc, []byte(latinAction)) || bytes.Contains(disc, []byte(utf8Action)) {
		t.Fatalf("latin1 disconnect = %x", disc)
	}
}

func TestIdentityNameFields(t *testing.T) {
	jose := "Jos\u00e9"
	text := "A\u00e7\u00e3o"
	cjk := "\u65e5"
	legacy := "\xe9loi"
	house := jose + "\n# note"
	for _, tc := range []struct {
		name     string
		latin1   bool
		nameWire string
		textWire string
	}{
		{name: "raw", nameWire: jose, textWire: text},
		{name: "latin1", latin1: true, nameWire: "Jos\xe9", textWire: "A\xe7\xe3o"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			set := func(m *netmsg.OutputMessage) { m.SetClientLatin1(tc.latin1) }
			zeros := bytes.Repeat([]byte{0}, 14)
			eq(t, "unknown creature", payload(func(m *netmsg.OutputMessage) {
				set(m)
				putCreature(m, creatureView{ID: 3, Name: jose}, false, 0)
			}), join([]byte{0x61, 0x00}, le32(0), le32(3), lstr(tc.nameWire), zeros)...)
			eq(t, "legacy creature", payload(func(m *netmsg.OutputMessage) {
				set(m)
				putCreature(m, creatureView{ID: 3, Name: legacy}, false, 0)
			}), join([]byte{0x61, 0x00}, le32(0), le32(3), lstr(legacy), zeros)...)
			eq(t, "unrepresentable creature", payload(func(m *netmsg.OutputMessage) {
				set(m)
				putCreature(m, creatureView{ID: 3, Name: cjk}, false, 0)
			}), join([]byte{0x61, 0x00}, le32(0), le32(3), lstr(cjk), zeros)...)
			eq(t, "hidden creature", payload(func(m *netmsg.OutputMessage) {
				set(m)
				putCreature(m, creatureView{ID: 3, Name: jose, HideName: true}, false, 0)
			}), join([]byte{0x61, 0x00}, le32(0), le32(3), lstr(""), zeros)...)
			known := payload(func(m *netmsg.OutputMessage) {
				set(m)
				putCreature(m, creatureView{ID: 3, Name: jose}, true, 0)
			})
			if len(known) < 2 || known[0] != 0x62 || known[1] != 0x00 || bytes.Contains(known, []byte(jose)) || bytes.Contains(known, []byte(tc.nameWire)) {
				t.Fatalf("known creature = %x", known)
			}
			eq(t, "trade", payload(func(m *netmsg.OutputMessage) {
				set(m)
				putTradeItem(m, jose, nil, true)
			}), join([]byte{0x7D}, lstr(tc.nameWire), []byte{0})...)
			eq(t, "trade counter", payload(func(m *netmsg.OutputMessage) {
				set(m)
				putTradeItem(m, jose, nil, false)
			}), join([]byte{0x7E}, lstr(tc.nameWire), []byte{0})...)
			eq(t, "vip", payload(func(m *netmsg.OutputMessage) {
				set(m)
				putVIP(m, 9, jose, true)
			}), join([]byte{0xD2}, le32(9), lstr(tc.nameWire), []byte{1})...)
			for _, op := range []byte{0xAD, 0xAF, 0xB0} {
				eq(t, "name", payload(func(m *netmsg.OutputMessage) {
					set(m)
					putName(m, op, jose)
				}), join([]byte{op}, lstr(tc.nameWire))...)
			}
			eq(t, "channel", payload(func(m *netmsg.OutputMessage) {
				set(m)
				putChannelMessage(m, jose, text, enums.SPEAK_SAY, 9)
			}), join([]byte{0xAA}, le32(0), lstr(tc.nameWire), le16(0), []byte{byte(enums.SPEAK_SAY)}, le16(9), lstr(tc.textWire))...)
			eq(t, "house", payload(func(m *netmsg.OutputMessage) {
				set(m)
				putHouseWindow(m, 7, house)
			}), join([]byte{0x97, 0}, le32(7), lstr(house))...)
			eq(t, "text window", payload(func(m *netmsg.OutputMessage) {
				set(m)
				putTextWindow(m, textWindowView{WindowTextID: 5, ClientID: 100, Text: text, Writer: jose})
			}), join([]byte{0x96}, le32(5), le16(100), le16(len(tc.textWire)), lstr(tc.textWire), lstr(tc.nameWire), lstr(""))...)

			m := netmsg.GetOutputMessage()
			t.Cleanup(m.Release)
			set(m)
			pos := position.Position{X: 1, Y: 2, Z: 7}
			id, emission, ok := putSpeak(m, speakView{Present: true, IsPlayer: true, Name: jose, GUID: 9, Level: 8},
				enums.SPEAK_SAY, text, 0, &pos, func() uint32 { return 4 }, 0, 0)
			if !ok || id != 4 || emission.Name != jose || emission.Text != text {
				t.Fatalf("speech = id %d ok %v emission %+v", id, ok, emission)
			}
			eq(t, "say", m.Payload(), join([]byte{0xAA}, le32(4), lstr(tc.nameWire), le16(8), []byte{byte(enums.SPEAK_SAY)}, le16(1), le16(2), []byte{7}, lstr(tc.textWire))...)
			cjkMsg := netmsg.GetOutputMessage()
			t.Cleanup(cjkMsg.Release)
			set(cjkMsg)
			_, emission, ok = putSpeak(cjkMsg, speakView{Present: true, IsPlayer: true, Name: cjk, GUID: 9, Level: 1},
				enums.SPEAK_SAY, "hi", 0, &pos, func() uint32 { return 1 }, 0, 0)
			if !ok || emission.Name != cjk || !bytes.Contains(cjkMsg.Payload(), []byte(cjk)) {
				t.Fatalf("unrepresentable speech = ok %v name %q wire %x", ok, emission.Name, cjkMsg.Payload())
			}
		})
	}
	nul := payload(func(m *netmsg.OutputMessage) {
		m.SetClientLatin1(true)
		putName(m, 0xAD, "A\x00B")
	})
	eq(t, "nul", nul, join([]byte{0xAD}, lstr("A"))...)
}

func encodingLogin(t *testing.T, lua string) (*env, *tclient, *Session) {
	t.Helper()
	e := newEnv(t, envOpts{lua: lua})
	done := make(chan struct{})
	var sess *Session
	e.cmds.onLogin = func(_ world.LoginRequest, cl world.GameClient) {
		sess = cl.(*Session)
		cl.Accept(5, false)
		close(done)
	}
	c := e.dial()
	e.login(c)
	<-done
	return e, c, sess
}

func encodingSnapshot(t *testing.T, mode string) *config.Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.lua")
	if err := os.WriteFile(path, []byte("clientEncoding = \""+mode+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func shopCatalog(t *testing.T) *items.Catalog {
	t.Helper()
	dir := t.TempDir()
	otbPath := filepath.Join(dir, "items.otb")
	xmlPath := filepath.Join(dir, "items.xml")
	randPath := filepath.Join(dir, "randomization.xml")
	if err := os.WriteFile(otbPath, shopOTB(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(xmlPath, []byte(`<?xml version="1.0"?><items><item id="100" name="thing"/></items>`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(randPath, []byte(`<randomization><config defaultChance="50"/></randomization>`), 0o600); err != nil {
		t.Fatal(err)
	}
	cat, _, err := items.Load(otbPath, xmlPath, items.Options{RandomizationPath: randPath})
	if err != nil {
		t.Fatal(err)
	}
	return cat
}

func shopOTB() []byte {
	esc := func(b []byte) []byte {
		var o []byte
		for _, c := range b {
			if c == 0xFD || c == 0xFE || c == 0xFF {
				o = append(o, 0xFD)
			}
			o = append(o, c)
		}
		return o
	}
	le32 := func(v uint32) []byte { return []byte{byte(v), byte(v >> 8), byte(v >> 16), byte(v >> 24)} }
	le16 := func(v uint16) []byte { return []byte{byte(v), byte(v >> 8)} }
	b := []byte{0, 0, 0, 0, 0xFE, 0}
	root := append(le32(0), 0x01, 140, 0)
	root = append(root, le32(3)...)
	root = append(root, le32(items.ClientVersion860)...)
	root = append(root, le32(1)...)
	root = append(root, make([]byte, 128)...)
	b = append(b, esc(root)...)
	b = append(b, 0xFE, 0)
	p := le32(1 << 6)
	p = append(p, 0x10, 2, 0)
	p = append(p, le16(100)...)
	p = append(p, 0x11, 2, 0)
	p = append(p, le16(100)...)
	b = append(b, esc(p)...)
	return append(b, 0xFF, 0xFF)
}
