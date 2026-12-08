// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"net"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/netmsg"
)

type packetInput struct {
	net.Conn
	reader *bytes.Reader
}

func (c packetInput) Read(p []byte) (int, error)    { return c.reader.Read(p) }
func (packetInput) RemoteAddr() net.Addr            { return nil }
func (packetInput) SetReadDeadline(time.Time) error { return nil }
func (packetInput) Close() error                    { return nil }

func FuzzReadPacket(f *testing.F) {
	plain := netmsg.SendFlags{}
	checked := netmsg.SendFlags{Checksum: true}
	encrypted := netmsg.SendFlags{Checksum: true, Encrypt: true, Key: testKey}
	f.Add(false, []byte{})
	f.Add(false, []byte{1})
	f.Add(false, []byte{0, 0})
	f.Add(false, []byte{2, 0, 0x42})
	f.Add(false, binary.LittleEndian.AppendUint16(nil, netmsg.MaxSize-16))
	f.Add(false, frame([]byte{0x42}, plain))
	f.Add(false, append(frame([]byte{0x42, 0x01}, checked), frame([]byte{0x02}, checked)...))
	f.Add(true, frame(nil, encrypted))
	f.Add(true, frame([]byte{0x01}, encrypted))
	f.Add(true, frame([]byte{0x01}, checked))

	mgr := NewManager(Options{PoisonRecv: true})
	f.Fuzz(func(t *testing.T, established bool, stream []byte) {
		checkBounds := func(_ *Conn, m *netmsg.NetworkMessage) {
			if m.Position() > m.End() || m.End() > netmsg.MaxSize {
				t.Fatalf("invalid packet bounds: pos=%d end=%d", m.Position(), m.End())
			}
		}
		p := &proto{onFirst: checkBounds, onPacket: checkBounds}
		factory := func(*Conn) Protocol { return p }
		port := &port{services: []Service{
			{ID: 0x42, Checksum: true, New: factory},
			{ID: 0x42, New: factory},
		}}
		reader := bytes.NewReader(stream)
		c := newConn(mgr, packetInput{reader: reader}, port)
		if established {
			c.firstDone = true
			c.proto = p
			c.EnableXTEA(testKey)
		}
		buf := bufio.NewReader(c.nc)
		for before := reader.Len(); c.readPacket(buf); before = reader.Len() + buf.Buffered() {
			if before-reader.Len()-buf.Buffered() <= netmsg.HeaderSize {
				t.Fatal("accepted a packet without consuming a complete frame")
			}
		}
		if c.aborted.Load() {
			t.Fatal("readPacket aborted while invoking a protocol callback")
		}
	})
}
