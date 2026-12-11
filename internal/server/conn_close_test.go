// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bufio"
	"bytes"
	"io"
	"net"
	"net/netip"
	"os"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/netmsg"
)

// closeStubSocket is a connected socket whose deadlines do not block the test.
type closeStubSocket struct {
	local, remote net.Addr
	writeErr      error
	short         bool
}

func (s *closeStubSocket) Read([]byte) (int, error) { return 0, io.EOF }
func (s *closeStubSocket) Write(p []byte) (int, error) {
	if s.writeErr != nil {
		return 0, s.writeErr
	}
	if s.short {
		return 0, nil
	}
	return len(p), nil
}
func (s *closeStubSocket) Close() error                     { return nil }
func (s *closeStubSocket) SetDeadline(time.Time) error      { return nil }
func (s *closeStubSocket) SetReadDeadline(time.Time) error  { return nil }
func (s *closeStubSocket) SetWriteDeadline(time.Time) error { return nil }
func (s *closeStubSocket) LocalAddr() net.Addr {
	if s.local != nil {
		return s.local
	}
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1}
}
func (s *closeStubSocket) RemoteAddr() net.Addr {
	if s.remote != nil {
		return s.remote
	}
	return &net.TCPAddr{IP: net.IPv4(192, 0, 2, 10), Port: 2}
}

func newCloseConn(opts Options, nc net.Conn) *Conn {
	if nc == nil {
		nc = &closeStubSocket{}
	}
	return newConn(NewManager(opts), nc, nil)
}

func expectOnlyClose(t *testing.T, m *Manager, protocol, reason string) {
	t.Helper()
	totals := m.CloseTotals()
	if len(totals) != 1 || totals[0].Protocol != protocol || totals[0].Reason != reason || totals[0].Total != 1 {
		t.Fatalf("totals = %+v, want one %s/%s", totals, protocol, reason)
	}
}

func TestConnCloseReason(t *testing.T) {
	t.Run("requested", func(t *testing.T) {
		c := newCloseConn(Options{}, nil)
		c.Close()
		c.Close()
		expectOnlyClose(t, c.m, "none", "requested")
	})

	t.Run("read_timeout", func(t *testing.T) {
		c := newCloseConn(Options{}, nil)
		if c.readOK(os.ErrDeadlineExceeded) {
			t.Fatal("deadline kept the read loop running")
		}
		expectOnlyClose(t, c.m, "none", "read_timeout")
	})

	t.Run("read_error", func(t *testing.T) {
		c := newCloseConn(Options{}, nil)
		if c.readPacket(bufio.NewReader(bytes.NewReader(nil))) {
			t.Fatal("empty read continued")
		}
		c.Close()
		expectOnlyClose(t, c.m, "none", "read_error")
	})

	t.Run("frame_invalid_size", func(t *testing.T) {
		c := newCloseConn(Options{}, nil)
		if c.readPacket(bufio.NewReader(bytes.NewReader([]byte{0, 0}))) {
			t.Fatal("empty frame continued")
		}
		c.Close()
		expectOnlyClose(t, c.m, "none", "frame_invalid")
	})

	t.Run("frame_invalid_checksum", func(t *testing.T) {
		c := newCloseConn(Options{}, nil)
		c.EnableXTEA(testKey)
		msg := netmsg.NewNetworkMessage()
		msg.SetReceived(1)
		if c.nextPacket(msg, false) {
			t.Fatal("bad checksum continued")
		}
		c.Close()
		expectOnlyClose(t, c.m, "none", "frame_invalid")
	})

	t.Run("frame_invalid_decrypt", func(t *testing.T) {
		c := newCloseConn(Options{}, nil)
		c.EnableXTEA(testKey)
		msg := netmsg.NewNetworkMessage()
		msg.SetReceived(0)
		if c.nextPacket(msg, true) {
			t.Fatal("undecryptable frame continued")
		}
		c.Close()
		expectOnlyClose(t, c.m, "none", "frame_invalid")
	})

	t.Run("write_queue_full", func(t *testing.T) {
		c := newCloseConn(Options{WriteQueue: 1}, nil)
		c.rememberProtocol(0x01)
		if !c.Send(netmsg.GetOutputMessage()) {
			t.Fatal("first frame was refused")
		}
		if c.Send(netmsg.GetOutputMessage()) {
			t.Fatal("full queue accepted a frame")
		}
		expectOnlyClose(t, c.m, "login", "write_queue_full")
	})

	t.Run("write_error", func(t *testing.T) {
		c := newCloseConn(Options{}, &closeStubSocket{writeErr: io.ErrClosedPipe})
		c.write([]byte{1})
		expectOnlyClose(t, c.m, "none", "write_error")
	})

	t.Run("write_error_short", func(t *testing.T) {
		c := newCloseConn(Options{}, &closeStubSocket{short: true})
		c.write([]byte{1, 2})
		expectOnlyClose(t, c.m, "none", "write_error")
	})

	t.Run("write_error_burst", func(t *testing.T) {
		oldest := time.Unix(1_700_000_000, 0)
		c := newCloseConn(Options{Now: func() time.Time { return oldest }}, nil)
		c.rememberProtocol(0x0A)
		stamp := c.m.queueStamp(oldest)
		boundaries := []frameBoundary{{end: 1, queuedAt: stamp}, {end: 2, queuedAt: stamp}}
		_, _, ok := c.writeBurstPrefix([]byte{1, 2}, boundaries, stamp, func([]byte) (int, error) {
			return 0, io.ErrClosedPipe
		})
		if ok {
			t.Fatal("burst write error was ignored")
		}
		expectOnlyClose(t, c.m, "game", "write_error")
	})

	t.Run("packet_rate", func(t *testing.T) {
		now := time.Unix(50, 0)
		c := newCloseConn(Options{Now: func() time.Time { return now }, MaxPacketsPerSecond: 1}, nil)
		c.packets.credit = 0
		c.packets.last = now
		frame := []byte{1, 0, 0x01}
		if c.readPacket(bufio.NewReader(bytes.NewReader(frame))) {
			t.Fatal("rate limit let the frame through")
		}
		expectOnlyClose(t, c.m, "none", "packet_rate")
	})

	t.Run("panic", func(t *testing.T) {
		c := newCloseConn(Options{}, nil)
		if c.safe("test", func() { panic("fail") }) {
			t.Fatal("panic was treated as success")
		}
		expectOnlyClose(t, c.m, "none", "panic")
	})

	t.Run("protocol_rejected_loopback", func(t *testing.T) {
		sock := &closeStubSocket{remote: &net.TCPAddr{IP: net.IPv4(192, 0, 2, 10), Port: 9}}
		c := newCloseConn(Options{}, sock)
		svc := &Service{ID: 0xFE, LoopbackOnly: true, Name: "admin", New: func(*Conn) Protocol {
			t.Fatal("rejected admin protocol was created")
			return nil
		}}
		if c.newProtocol(svc) != nil {
			t.Fatal("non-loopback admin connection was accepted")
		}
		c.Abort()
		expectOnlyClose(t, c.m, "admin", "protocol_rejected")
	})

	t.Run("protocol_rejected_unknown", func(t *testing.T) {
		m := NewManager(Options{})
		c := newConn(m, &closeStubSocket{}, &port{m: m, services: []Service{{ID: 0x01, Name: "login"}}})
		msg := netmsg.NewNetworkMessage()
		msg.BodyBuffer()[0] = 0x42
		msg.SetReceived(1)
		if c.firstPacket(msg, false) {
			t.Fatal("unknown service continued")
		}
		c.Close()
		expectOnlyClose(t, m, "none", "protocol_rejected")
	})

	t.Run("write_queue_age", func(t *testing.T) {
		start := time.Unix(1_700_000_000, 0)
		agedAt := start.Add(maxQueuedFrameAge + time.Second)
		tests := []struct {
			name string
			want uint64
			run  func(t *testing.T) *Conn
		}{
			{
				name: "queued",
				want: 1,
				run: func(t *testing.T) *Conn {
					t.Helper()
					now := start
					socket := &recordedWriteSocket{}
					c := newAgeConn(t, func() time.Time { return now }, socket)
					reply(c, "old")
					now = agedAt
					c.markClosed(false)
					c.writeQueued(socket.Write)
					if len(socket.writes) != 0 {
						t.Fatalf("dropped frame was written: %q", socket.writes)
					}
					return c
				},
			},
			{
				name: "batch",
				want: 1,
				run: func(t *testing.T) *Conn {
					t.Helper()
					now := start
					socket := &recordedWriteSocket{}
					c := newAgeConn(t, func() time.Time { return now }, socket)
					reply(c, "head")
					now = start.Add(-maxQueuedFrameAge - time.Second)
					reply(c, "old")
					now = start
					c.markClosed(false)
					c.writeQueued(socket.Write)
					if len(socket.writes) != 1 || string(socket.writes[0]) != "head" {
						t.Fatalf("writes = %q, want head", socket.writes)
					}
					return c
				},
			},
			{
				name: "remainder",
				want: 2,
				run: func(t *testing.T) *Conn {
					t.Helper()
					// The first two reads accept the frames. Later reads are past the limit,
					// so the burst is left to the remainder and each frame is counted once.
					armed := false
					reads := 0
					socket := &recordedWriteSocket{}
					c := newAgeConn(t, func() time.Time {
						if !armed {
							return start
						}
						reads++
						if reads >= 3 {
							return agedAt
						}
						return start
					}, socket)
					reply(c, "one")
					reply(c, "two")
					armed = true
					c.markClosed(false)
					c.writeQueued(socket.Write)
					if len(socket.writes) != 0 || reads < 5 {
						t.Fatalf("writes=%q clock reads=%d, want both frames dropped after they were accepted", socket.writes, reads)
					}
					return c
				},
			},
			{
				name: "aborted",
				want: 0,
				run: func(t *testing.T) *Conn {
					t.Helper()
					now := start
					socket := &recordedWriteSocket{}
					c := newAgeConn(t, func() time.Time { return now }, socket)
					reply(c, "old")
					now = agedAt
					c.markClosed(true)
					c.writeQueued(socket.Write)
					if len(socket.writes) != 0 {
						t.Fatalf("aborted frame was written: %q", socket.writes)
					}
					return c
				},
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				c := tc.run(t)
				if got := c.m.CloseCount("game", "write_queue_age"); got != tc.want {
					t.Fatalf("write_queue_age = %d, want %d, totals %+v", got, tc.want, c.m.CloseTotals())
				}
			})
		}
	})
}

func newAgeConn(t *testing.T, now func() time.Time, socket net.Conn) *Conn {
	t.Helper()
	c := newCloseConn(Options{Now: now}, socket)
	c.rememberProtocol(0x0A)
	c.SetRaw(true)
	return c
}

func TestCloseProtocolLabel(t *testing.T) {
	for _, test := range []struct {
		id   uint8
		name string
	}{
		{0x01, "login"},
		{0x0A, "game"},
		{0xFF, "status"},
		{0xFE, "admin"},
		{0xFD, "manager"},
		{0x42, "none"},
	} {
		t.Run(test.name, func(t *testing.T) {
			c := newCloseConn(Options{}, nil)
			svc := &Service{ID: test.id, Name: test.name, New: func(*Conn) Protocol { return &proto{} }}
			if c.newProtocol(svc) == nil {
				t.Fatal("protocol was not created")
			}
			c.Close()
			expectOnlyClose(t, c.m, test.name, "requested")
		})
	}
}

func TestManagerStopRecordsServerStop(t *testing.T) {
	m := NewManager(Options{
		StopGrace:   time.Hour,
		ReadTimeout: time.Hour,
		Listen: func(netip.AddrPort) (net.Listener, error) {
			return net.Listen("tcp", "127.0.0.1:0")
		},
	})
	var client net.Conn
	t.Cleanup(func() {
		if client != nil {
			_ = client.Close()
		}
		m.Stop()
		m.Wait()
	})
	connected := make(chan struct{})
	err := m.Add(Service{
		ID: 0x0A, SingleSocket: true, Name: "game",
		New: func(*Conn) Protocol {
			return &proto{onConnect: func(*Conn) { close(connected) }}
		},
	}, 7171, []netip.Addr{netip.MustParseAddr("127.0.0.1")})
	if err != nil {
		t.Fatal(err)
	}
	addrs := m.Addrs()
	if len(addrs) != 1 {
		t.Fatalf("listeners = %d", len(addrs))
	}
	client, err = net.Dial("tcp", addrs[0].String())
	if err != nil {
		t.Fatal(err)
	}
	<-connected
	m.Stop()
	_ = client.Close()
	m.Wait()
	expectOnlyClose(t, m, "game", "server_stop")
}
