// SPDX-License-Identifier: GPL-3.0-or-later

package protostatus

import (
	"bytes"
	"encoding/xml"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/world"
)

func TestStatusStringWithoutPlayersFits(t *testing.T) {
	board, clock := newStatus(0)
	s := New(Deps{Config: mkConfig(str(config.Motd, strings.Repeat("a", netmsg.MaxStringSize))), Status: board, Now: clock.now})
	doc := s.StatusString(false)
	if doc == "" || len(doc) > netmsg.MaxStringSize || !strings.HasSuffix(doc, "</motd></tsqp>\n") {
		t.Fatalf("uncut or empty status document: %d bytes", len(doc))
	}
	var reply struct {
		XMLName xml.Name `xml:"tsqp"`
		Motd    string   `xml:"motd"`
	}
	if err := xml.Unmarshal([]byte(doc), &reply); err != nil {
		t.Fatalf("cut document is not XML: %v", err)
	}
	out := netmsg.GetOutputMessage()
	defer out.Release()
	out.PutStringRaw(doc)
	if int(out.Size()) != len(doc) {
		t.Fatalf("PutStringRaw wrote %d of %d bytes", out.Size(), len(doc))
	}

	s.d.Config.Store(mkConfig(str(config.Motd, strings.Repeat("&", 3000))).Load())
	escaped := s.StatusString(false)
	if escaped == "" || len(escaped) > netmsg.MaxStringSize || strings.Contains(escaped, "&\"") {
		t.Fatalf("escaped MOTD document: %d bytes", len(escaped))
	}
	if err := xml.Unmarshal([]byte(escaped), &reply); err != nil {
		t.Fatalf("escaped document is not XML: %v", err)
	}

	s.d.Config.Store(mkConfig(str(config.ServerName, strings.Repeat("B", 9000)), str(config.Motd, "")).Load())
	named := s.StatusString(false)
	if named == "" || len(named) > netmsg.MaxStringSize {
		t.Fatalf("long server name document: %d bytes", len(named))
	}
	if err := xml.Unmarshal([]byte(named), &reply); err != nil {
		t.Fatalf("server name document is not XML: %v", err)
	}
}

func fillStatusOutput(out *netmsg.OutputMessage, free int) {
	for out.HasSpace(free + 1) {
		out.PutU8(0)
	}
}

func statusNameMessage(name string) *netmsg.NetworkMessage {
	m := netmsg.NewNetworkMessage()
	raw := lstr(name)
	copy(m.BodyBuffer(), raw)
	m.SetReceived(len(raw))
	return m
}

func TestStatusGetInfoKeepsOpcode21(t *testing.T) {
	board, clock := newStatus(0)
	board.SetPlayers([]world.PlayerInfo{{Name: "Alice", Level: 20}})
	s := New(Deps{Config: mkConfig(), Status: board, Now: clock.now})
	both := uint32(RequestExtPlayersInfo | RequestPlayerStatusInfo | RequestServerSoftwareInfo)
	msg := statusNameMessage("Alice")

	t.Run("four bytes free", func(t *testing.T) {
		out := netmsg.GetOutputMessage()
		defer out.Release()
		fillStatusOutput(out, 4)
		if out.HasSpace(5) || !out.HasSpace(4) {
			t.Fatalf("free space is not 4 bytes")
		}
		before := int(out.Size())
		s.GetInfo(both, out, msg)
		added := out.Payload()[before:]
		if !bytes.Equal(added, []byte{0x21}) {
			t.Fatalf("added %x, want only 0x21", added)
		}
	})
	t.Run("no space left", func(t *testing.T) {
		out := netmsg.GetOutputMessage()
		defer out.Release()
		fillStatusOutput(out, 0)
		before := out.Size()
		s.GetInfo(both, out, msg)
		if out.Size() != before {
			t.Fatalf("full frame gained %x", out.Payload()[before:])
		}
	})
	t.Run("status block still follows when the list was not requested", func(t *testing.T) {
		out := netmsg.GetOutputMessage()
		defer out.Release()
		fillStatusOutput(out, 4)
		before := int(out.Size())
		s.GetInfo(RequestPlayerStatusInfo, out, statusNameMessage("Alice"))
		added := out.Payload()[before:]
		if !bytes.Equal(added, []byte{0x22, 0x01}) {
			t.Fatalf("added %x, want 0x22 and online", added)
		}
	})
	t.Run("room to finish both blocks", func(t *testing.T) {
		out := netmsg.GetOutputMessage()
		defer out.Release()
		s.GetInfo(RequestExtPlayersInfo|RequestPlayerStatusInfo, out, statusNameMessage("Alice"))
		got := out.Payload()
		listAt := bytes.IndexByte(got, 0x21)
		statusAt := bytes.IndexByte(got, 0x22)
		if listAt < 0 || statusAt < listAt {
			t.Fatalf("payload %x", got)
		}
	})
}
