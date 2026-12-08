// SPDX-License-Identifier: GPL-3.0-or-later

package protostatus

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/server/servertest"
)

type fuzzStatusProtocol struct {
	server.Protocol
	panicked *atomic.Bool
}

func (p fuzzStatusProtocol) OnRecvFirstMessage(c *server.Conn, msg *netmsg.NetworkMessage) {
	defer func() {
		if v := recover(); v != nil {
			p.panicked.Store(true)
			panic(v)
		}
	}()
	p.Protocol.OnRecvFirstMessage(c, msg)
}

func FuzzStatusFirstMessage(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte("\xffinfo"))
	f.Add([]byte("\xffinfo\x01"))
	f.Add([]byte("\xffinf"))
	f.Add([]byte{0x01})
	f.Add(cat([]byte{0x01, 0xff, 0}, lstr("Alice")))
	f.Add([]byte{0x01, RequestPlayerStatusInfo, 0, 4, 0, 'A'})

	f.Fuzz(func(t *testing.T, message []byte) {
		if len(message) >= netmsg.MaxSize-16-5 {
			t.Skip()
		}
		s, _, ck := testServer(t, 5000)
		var panicked atomic.Bool
		svc := s.Service()
		newProtocol := svc.New
		svc.New = func(c *server.Conn) server.Protocol {
			return fuzzStatusProtocol{Protocol: newProtocol(c), panicked: &panicked}
		}
		netw := servertest.New()
		m := server.NewManager(server.Options{
			PoisonRecv: true,
			Listen: func(netip.AddrPort) (net.Listener, error) {
				return netw.Listen(netip.MustParseAddr("127.0.0.1"))
			},
		})
		t.Cleanup(func() { m.Stop(); m.Wait() })
		if err := m.AddLoopback(svc, 7171); err != nil {
			t.Fatal(err)
		}
		addr := statusEP{net: netw, addr: m.Addrs()[0].String()}
		body := append([]byte{svc.ID}, message...)
		request := append(binary.LittleEndian.AppendUint32(nil, netmsg.AdlerChecksum(body)), body...)
		got := query(t, addr, request)
		switch {
		case bytes.HasPrefix(message, []byte("\xffinfo")):
			var status struct {
				XMLName xml.Name `xml:"tsqp"`
			}
			if err := xml.Unmarshal(got, &status); err != nil {
				t.Fatalf("invalid status XML: %v", err)
			}
		case len(message) > 0 && message[0] == 0x01:
			if len(got) < netmsg.HeaderSize || int(binary.LittleEndian.Uint16(got)) != len(got)-netmsg.HeaderSize {
				t.Fatalf("invalid binary status frame of length %d", len(got))
			}
		default:
			if len(got) != 0 {
				t.Fatalf("unexpected status response of length %d", len(got))
			}
		}
		ck.advance(4999 * time.Millisecond)
		if got := query(t, addr, []byte("\xff\xffinfo")); len(got) != 0 {
			t.Fatal("same IP received a response within statusTimeout")
		}
		if panicked.Load() {
			t.Fatal("status handler panicked")
		}
	})
}

func FuzzStatusPlayerStatus(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{4})
	f.Add([]byte{0xff, 0xff, 'x'})
	f.Add(lstr("Al~"))
	f.Add(lstr("Alice"))
	f.Fuzz(func(t *testing.T, body []byte) {
		if len(body) >= netmsg.MaxSize-16 {
			t.Skip()
		}
		s, _, _ := testServer(t, 0)
		m := netmsg.NewNetworkMessage()
		copy(m.BodyBuffer(), body)
		m.SetReceived(len(body))
		out := netmsg.GetOutputMessage()
		defer out.Release()
		s.GetInfo(RequestPlayerStatusInfo, out, m)
		got := out.OutputBuffer()
		if len(got) != 2 || got[0] != 0x22 || got[1] > 1 {
			t.Fatalf("invalid player status block: %x", got)
		}
		if (len(body) < 2 || int(binary.LittleEndian.Uint16(body)) > len(body)-2) && got[1] != 0 {
			t.Fatalf("truncated name matched a player: %x", got)
		}
	})
}
