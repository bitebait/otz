// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/netmsg"
)

type benchWriteSocket struct {
	net.Conn
	writes, deadlines int
}

func (*benchWriteSocket) Close() error { return nil }

func (s *benchWriteSocket) Write(p []byte) (int, error) {
	s.writes++
	return s.Conn.Write(p)
}

func (s *benchWriteSocket) SetWriteDeadline(deadline time.Time) error {
	s.deadlines++
	return s.Conn.SetWriteDeadline(deadline)
}

func loopbackTCPPair(b testing.TB) (net.Conn, net.Conn) {
	b.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	sender, err := net.Dial("tcp4", ln.Addr().String())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = sender.Close() })
	receiver, err := ln.Accept()
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = receiver.Close() })
	return sender, receiver
}

func BenchmarkWriteLoop(b *testing.B) {
	for _, frames := range []int{1, 16, 64} {
		b.Run(strconv.Itoa(frames), func(b *testing.B) {
			sender, receiver := loopbackTCPPair(b)
			drained := make(chan error, 1)
			go func() {
				_, err := io.Copy(io.Discard, receiver)
				drained <- err
			}()
			b.Cleanup(func() {
				_ = sender.Close()
				err := <-drained
				if err != nil {
					b.Error(err)
				}
			})

			socket := &benchWriteSocket{Conn: sender}
			tryBurst := socketBurstWriter(sender)
			if tryBurst != nil {
				send := tryBurst
				tryBurst = func(buf []byte) (int, error) {
					socket.writes++
					return send(buf)
				}
			}
			mgr := NewManager(Options{WriteQueue: frames})
			c := newConn(mgr, socket, nil)
			payload := strings.Repeat("x", 128)
			b.ReportAllocs()
			b.SetBytes(int64(frames * (len(payload) + netmsg.HeaderSize)))
			for b.Loop() {
				c.out = make(chan outFrame, frames)
				stamp := c.m.queueStamp(time.Now())
				for range frames {
					msg := netmsg.GetOutputMessage()
					msg.PutStringRaw(payload)
					c.out <- outFrame{msg: msg, queuedAt: stamp}
				}
				close(c.out)
				c.writeQueued(tryBurst)
				if c.aborted.Load() {
					b.Fatal("writer aborted")
				}
			}
			b.ReportMetric(float64(socket.writes)/float64(b.N*frames), "writes/frame")
			b.ReportMetric(float64(socket.deadlines)/float64(b.N*frames), "deadlines/frame")
		})
	}
}

type benchReadSocket struct {
	net.Conn
	reads, deadlines int
}

func (s *benchReadSocket) Read(p []byte) (int, error) {
	s.reads++
	return s.Conn.Read(p)
}

func (s *benchReadSocket) SetReadDeadline(deadline time.Time) error {
	s.deadlines++
	return s.Conn.SetReadDeadline(deadline)
}

func BenchmarkConn_Closing(b *testing.B) {
	c := newConn(NewManager(Options{}), &recordedWriteSocket{}, nil)
	b.ReportAllocs()
	for b.Loop() {
		if c.Closing() {
			b.Fatal("open connection reported closing")
		}
	}
}

func BenchmarkReadConn(b *testing.B) {
	for _, frames := range []int{1, 64} {
		b.Run(strconv.Itoa(frames), func(b *testing.B) {
			sender, receiver := loopbackTCPPair(b)
			raw := frame([]byte(strings.Repeat("x", 128)), netmsg.SendFlags{})
			stream := []byte(strings.Repeat(string(raw), frames))
			socket := &benchReadSocket{Conn: receiver}
			mgr := NewManager(Options{WriteQueue: 1})
			remaining := 0
			consume := func(c *Conn, _ *netmsg.NetworkMessage) {
				remaining--
				if remaining == 0 {
					c.Close()
				}
			}
			p := &proto{onFirst: consume, onPacket: consume}
			b.ReportAllocs()
			b.SetBytes(int64(len(stream)))
			for b.Loop() {
				c := newConn(mgr, socket, nil)
				c.proto = p
				remaining = frames
				if _, err := sender.Write(stream); err != nil {
					b.Fatal(err)
				}
				c.readLoop()
				if remaining != 0 {
					b.Fatalf("remaining frames: %d", remaining)
				}
			}
			b.ReportMetric(float64(socket.reads)/float64(b.N*frames), "reads/frame")
			b.ReportMetric(float64(socket.deadlines)/float64(b.N*frames), "deadlines/frame")
		})
	}
}
