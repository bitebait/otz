// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"net/netip"
	"testing"
	"time"
)

type proxyFuzzInput struct{ packetInput }

func (proxyFuzzInput) RemoteAddr() net.Addr {
	return net.TCPAddrFromAddrPort(netip.MustParseAddrPort("127.0.0.1:123"))
}

func FuzzProxyPreamble(f *testing.F) {
	origin := netip.MustParseAddr("192.0.2.7")
	v1 := []byte("PROXY TCP4 192.0.2.7 127.0.0.1 123 7171\r\n")
	v2 := v2Header(origin.As4(), []byte{4, 0, 2, 1, 2})
	f.Add(byte(0), []byte("payload"))
	f.Add(byte(1), []byte("payload"))
	f.Add(byte(2), []byte{18})
	f.Add(byte(6), []byte{18})
	f.Add(byte(3), []byte{})
	f.Add(byte(3), v1)
	f.Add(byte(3), v2)

	f.Fuzz(func(t *testing.T, mode byte, data []byte) {
		if len(data) > 4096 {
			t.Skip()
		}
		stream := data
		switch mode & 3 {
		case 0:
			stream = append(bytes.Clone(v1), data...)
		case 1:
			stream = append(bytes.Clone(v2), data...)
		case 2:
			header := v1
			if mode&4 != 0 {
				header = v2
			}
			stream = header[:len(data)%len(header)]
		}

		m := NewManager(proxyOpts(nil))
		var gotIP netip.Addr
		var gotPayload []byte
		var readErr error
		p := &port{m: m}
		p.addService(Service{ProxyProtocol: true, SingleSocket: true, New: func(c *Conn) Protocol {
			gotIP = c.Addr()
			gotPayload, readErr = io.ReadAll(c.nc)
			return &proto{}
		}})
		nc := &proxyFuzzInput{packetInput{reader: bytes.NewReader(stream)}}
		if !m.startProxy(p, nc, time.Time{}) {
			t.Fatal("trusted test peer could not start a preamble")
		}
		m.wg.Wait()
		if len(m.preambles) != 0 {
			t.Fatal("preamble slot was not released")
		}
		if readErr != nil {
			t.Fatal(readErr)
		}
		switch mode & 3 {
		case 0, 1:
			if gotIP != origin || !bytes.Equal(gotPayload, data) {
				t.Fatalf("forwarded IP = %s, payload length = %d", gotIP, len(gotPayload))
			}
		case 2:
			if gotIP.IsValid() {
				t.Fatal("truncated preamble admitted")
			}
		case 3:
			if !gotIP.IsValid() {
				return
			}
			headerSize := 0
			switch {
			case bytes.HasPrefix(stream, []byte("PROXY TCP4 ")):
				if end := bytes.Index(stream, []byte("\r\n")); end >= 0 && end+2 <= proxyV1Limit {
					headerSize = end + 2
				}
			case len(stream) >= 16 && bytes.HasPrefix(stream, []byte(proxyV2Sig)) && stream[12] == 0x21 && stream[13] == 0x11:
				if n := int(binary.BigEndian.Uint16(stream[14:16])); n >= 12 && n <= proxyV2Limit {
					headerSize = 16 + n
				}
			}
			if headerSize == 0 || headerSize > len(stream) || !bytes.Equal(gotPayload, stream[headerSize:]) {
				t.Fatal("invalid preamble boundary or corrupted payload")
			}
		}
	})
}
