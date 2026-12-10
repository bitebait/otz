// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"io"
	"net"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/netmsg"
)

type recordedWriteSocket struct {
	net.Conn
	writes     [][]byte
	deadlines  int
	afterWrite func()
}

func (*recordedWriteSocket) Close() error         { return nil }
func (*recordedWriteSocket) RemoteAddr() net.Addr { return nil }

func (s *recordedWriteSocket) SetWriteDeadline(time.Time) error {
	s.deadlines++
	return nil
}

func (s *recordedWriteSocket) Write(p []byte) (int, error) {
	s.writes = append(s.writes, bytes.Clone(p))
	if s.afterWrite != nil {
		s.afterWrite()
	}
	return len(p), nil
}

func TestWriteLoopBatchesWireFrames(t *testing.T) {
	now := time.Now()
	socket := &recordedWriteSocket{}
	c := newConn(NewManager(Options{Now: func() time.Time { return now }}), socket, nil)
	reply(c, "expired")
	now = now.Add(maxQueuedFrameAge + time.Nanosecond)

	reply(c, "plain")
	c.EnableChecksum()
	reply(c, "checked")
	c.EnableXTEA(testKey)
	reply(c, "encrypted")
	c.SetRaw(true)
	reply(c, "raw")

	c.markClosed(false)
	c.writeQueued(socket.Write)

	want := frame([]byte("plain"), netmsg.SendFlags{})
	inner := frame([]byte("checked"), netmsg.SendFlags{})
	want = append(want, frame(inner, netmsg.SendFlags{Checksum: true})...)
	want = append(want, frame([]byte("encrypted"), netmsg.SendFlags{Checksum: true, Encrypt: true, Key: testKey})...)
	want = append(want, "raw"...)
	if socket.deadlines != 0 || len(socket.writes) != 1 {
		t.Fatalf("deadlines=%d writes=%d, want 0 deadlines and 1 write", socket.deadlines, len(socket.writes))
	}
	if got := socket.writes[0]; !bytes.Equal(got, want) {
		t.Fatalf("wire bytes = %x, want %x", got, want)
	}
	if c.outStaged != 0 {
		t.Fatalf("%d queue slots still reserved after a successful burst", c.outStaged)
	}
}

func TestWriteLoopBoundsBurstBytes(t *testing.T) {
	socket := &recordedWriteSocket{}
	c := newConn(NewManager(Options{}), socket, nil)
	c.SetRaw(true)
	chunk := strings.Repeat("x", netmsg.MaxStringSize)
	for range maxWriteBurstBytes / len(chunk) {
		reply(c, chunk)
	}
	reply(c, "next burst")
	c.markClosed(false)
	c.writeQueued(socket.Write)

	if len(socket.writes) != 2 || socket.deadlines != 1 {
		t.Fatalf("deadlines=%d writes=%d, want 1 deadline and 2 writes", socket.deadlines, len(socket.writes))
	}
	if string(socket.writes[0]) != strings.Repeat(chunk, maxWriteBurstBytes/len(chunk)) ||
		string(socket.writes[1]) != "next burst" {
		t.Fatal("unexpected bytes across burst boundary")
	}
}

func TestWriteLoopBurstClockCanCheckClosing(t *testing.T) {
	now := time.Now()
	var c *Conn
	m := NewManager(Options{Now: func() time.Time {
		if c != nil {
			c.Closing()
		}
		return now
	}})
	socket := &recordedWriteSocket{}
	c = newConn(m, socket, nil)
	c.SetRaw(true)
	reply(c, "first")
	reply(c, "second")
	c.markClosed(false)

	done := make(chan struct{})
	go func() {
		defer close(done)
		c.writeQueued(socket.Write)
	}()
	awaitTCPEvent(t, done)
	if len(socket.writes) != 1 || string(socket.writes[0]) != "firstsecond" || socket.deadlines != 0 {
		t.Fatalf("writes=%q deadlines=%d, want one burst and no deadline", socket.writes, socket.deadlines)
	}
}

func TestWriteLoopBurstDropsFramesThatExpireDuringContention(t *testing.T) {
	now := time.Now()
	expired := now.Add(maxQueuedFrameAge + time.Nanosecond)
	sampled := make(chan struct{})
	var c *Conn
	unlock := sync.OnceFunc(func() { c.mu.Unlock() })
	reads := 0
	m := NewManager(Options{Now: func() time.Time {
		reads++
		switch reads {
		case 3: // The first two reads validate the frames before the burst sample.
			c.mu.Lock()
			close(sampled)
		case 4:
			unlock()
		}
		if reads >= 4 {
			return expired
		}
		return now
	}})
	socket := &recordedWriteSocket{}
	c = newConn(m, socket, nil)
	c.SetRaw(true)
	reply(c, "first")
	reply(c, "second")
	c.markClosed(false)
	reads = 0

	done := make(chan struct{})
	go func() {
		defer close(done)
		c.writeQueued(socket.Write)
	}()
	awaitTCPEvent(t, sampled)
	defer unlock()
	awaitTCPEvent(t, done)
	if len(socket.writes) != 0 || socket.deadlines != 0 || c.outStaged != 0 {
		t.Fatalf("writes=%q deadlines=%d reserved=%d, want all frames discarded", socket.writes, socket.deadlines, c.outStaged)
	}
}

func TestWriteLoopSlowBurstChecksAgeAndRenewsDeadline(t *testing.T) {
	for _, tc := range []struct {
		sent      int
		err       error
		deadlines int
	}{
		{2, nil, 2},
		{len("first"), nil, 1},
		{-1, syscall.EAGAIN, 2},
		{-1, syscall.EINTR, 2},
	} {
		now := time.Now()
		expired := now.Add(maxQueuedFrameAge + time.Nanosecond)
		socket := &recordedWriteSocket{}
		c := newConn(NewManager(Options{Now: func() time.Time { return now }}), socket, nil)
		c.SetRaw(true)
		reply(c, "first")
		reply(c, "expired")
		now = now.Add(time.Second)
		reply(c, "last")
		c.markClosed(false)

		socket.afterWrite = func() {
			if len(socket.writes) != socket.deadlines {
				t.Errorf("prefix %d (%v): write %d started with %d deadlines", tc.sent, tc.err, len(socket.writes), socket.deadlines)
			}
			now = expired
		}
		var wire []byte
		c.writeQueued(func(buf []byte) (int, error) {
			if string(buf) != "firstexpiredlast" {
				t.Fatalf("prefix %d (%v): unexpected burst %q", tc.sent, tc.err, buf)
			}
			if tc.sent > 0 {
				wire = append(wire, buf[:tc.sent]...)
				now = expired
			}
			return tc.sent, tc.err
		})
		for _, b := range socket.writes {
			wire = append(wire, b...)
		}
		if string(wire) != "firstlast" || socket.deadlines != tc.deadlines {
			t.Errorf("prefix %d (%v): wire=%q deadlines=%d, want firstlast and %d deadlines", tc.sent, tc.err, wire, socket.deadlines, tc.deadlines)
		}
		if c.outStaged != 0 {
			t.Errorf("prefix %d (%v): %d queue slots still reserved after the slow burst", tc.sent, tc.err, c.outStaged)
		}
	}
}

func TestWriteBurstPublishesQueueSlotsTogether(t *testing.T) {
	for _, tc := range []struct {
		name      string
		sent      int
		wantSlots int
	}{
		{"complete", 8, 3},
		{"boundary", 2, 1},
		{"middle", 3, 1},
		{"two_complete", 4, 2},
		{"no_progress", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const queueSize = 3
			sender, receiver := net.Pipe()
			defer func() { _ = receiver.Close() }()
			c := newConn(NewManager(Options{WriteQueue: queueSize}), sender, nil)
			defer c.Abort()
			c.SetRaw(true)
			for _, frame := range []string{"b2", "c3", "d4"} {
				reply(c, frame)
			}

			attempting, resume, writerDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
			release := sync.OnceFunc(func() { close(resume) })
			defer release()
			go func() {
				defer close(writerDone)
				c.writeBurst([]byte("a1"), time.Now(), queueSize, func(buf []byte) (int, error) {
					if string(buf) != "a1b2c3d4" {
						t.Errorf("burst = %q", buf)
					}
					close(attempting)
					<-resume
					return tc.sent, nil
				})
			}()
			awaitTCPEvent(t, attempting)
			if c.mu.TryLock() {
				c.mu.Unlock()
				t.Fatal("the burst attempt did not hold the Send mutex")
			}

			sending := make(chan struct{})
			accepted := make(chan bool, queueSize+1)
			go func() {
				close(sending)
				for range tc.wantSlots + 1 {
					accepted <- c.Send(netmsg.GetOutputMessage())
				}
			}()
			awaitTCPEvent(t, sending)
			release()
			for i := range tc.wantSlots + 1 {
				if got, want := awaitTCPEvent(t, accepted), i < tc.wantSlots; got != want {
					t.Errorf("Send %d accepted=%v, want %v", i+1, got, want)
				}
			}
			c.Abort()
			awaitTCPEvent(t, writerDone)
			c.writeQueued(nil)
			if c.outStaged != 0 {
				t.Fatalf("%d slots still reserved", c.outStaged)
			}
		})
	}
}

func TestWriteLoopClosesDuringBurst(t *testing.T) {
	for _, tc := range []struct {
		name        string
		action      func(*Conn) bool
		err         error
		want        string
		wantAborted bool
	}{
		{"close", func(c *Conn) bool { c.Close(); return false }, nil, "firstsecondthird", false},
		{"abort", func(c *Conn) bool { c.Abort(); return false }, nil, "firsts", true},
		{"fatal", func(c *Conn) bool { return c.Send(netmsg.GetOutputMessage()) }, syscall.EPIPE, "firsts", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sender, receiver := net.Pipe()
			defer func() { _ = receiver.Close() }()
			if err := receiver.SetReadDeadline(time.Now().Add(tcpTestTimeout)); err != nil {
				t.Fatal(err)
			}
			c := newConn(NewManager(Options{}), sender, nil)
			defer c.Abort()
			c.SetRaw(true)
			for _, frame := range []string{"first", "second", "third"} {
				reply(c, frame)
			}

			attempted := make(chan string, 1)
			resume, writerDone := make(chan struct{}), make(chan struct{})
			release := sync.OnceFunc(func() { close(resume) })
			defer release()
			go func() {
				defer close(writerDone)
				defer func() { _ = sender.Close() }()
				c.writeQueued(func(buf []byte) (int, error) {
					prefix := "firsts"
					attempted <- string(buf[:len(prefix)])
					<-resume
					return len(prefix), tc.err
				})
			}()
			prefix := awaitTCPEvent(t, attempted)
			started, result := make(chan struct{}), make(chan bool, 1)
			go func() {
				close(started)
				result <- tc.action(c)
			}()
			awaitTCPEvent(t, started)
			release()
			if awaitTCPEvent(t, result) {
				t.Error("Send accepted a frame during a fatal write")
			}
			suffix, err := io.ReadAll(receiver)
			if got := prefix + string(suffix); got != tc.want || err != nil {
				t.Errorf("wire=%q err=%v, want %q", got, err, tc.want)
			}
			awaitTCPEvent(t, writerDone)
			if !c.Closing() || c.aborted.Load() != tc.wantAborted || c.outStaged != 0 {
				t.Errorf("closing=%v aborted=%v reserved=%d", c.Closing(), c.aborted.Load(), c.outStaged)
			}
		})
	}
}

func TestWriteLoopSlowBurstKeepsQueueLimit(t *testing.T) {
	const queueSize = 4
	sender, receiver := net.Pipe()
	defer func() { _ = receiver.Close() }()
	c := newConn(NewManager(Options{WriteQueue: queueSize}), sender, nil)
	defer c.Abort()
	send := func() bool {
		msg := netmsg.GetOutputMessage()
		msg.PutU8(0x42)
		return c.Send(msg)
	}
	for i := range queueSize {
		if !send() {
			t.Fatalf("queued frame %d rejected before the writer started", i)
		}
	}

	attempted := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.writeQueued(func([]byte) (int, error) {
			close(attempted)
			return 0, nil
		})
	}()
	awaitTCPEvent(t, attempted)
	if !send() {
		t.Fatal("the active write should free one queue slot")
	}
	if send() || !c.aborted.Load() {
		t.Fatal("a full queue should reject the next frame and abort the connection")
	}
	awaitTCPEvent(t, done)
	if c.outStaged != 0 {
		t.Fatalf("%d queue slots still reserved after abort", c.outStaged)
	}
	var buf [1]byte
	if n, err := receiver.Read(buf[:]); n != 0 || err != io.EOF {
		t.Fatalf("closed peer returned %d bytes and %v, want EOF", n, err)
	}
}

func TestWriteLoopSocketBurst(t *testing.T) {
	sender, receiver := loopbackTCPPair(t)
	if socketBurstWriter(sender) == nil {
		t.Skip("nonblocking TCP bursts unavailable")
	}
	if err := sender.SetWriteDeadline(time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := receiver.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	c := newConn(NewManager(Options{}), sender, nil)
	close(c.readerDone)
	c.SetRaw(true)
	reply(c, "first")
	reply(c, "second")
	c.markClosed(false)
	c.writeLoop()
	buf, err := io.ReadAll(receiver)
	if err != nil || string(buf) != "firstsecond" || c.aborted.Load() {
		t.Fatalf("wire=%q err=%v aborted=%v", buf, err, c.aborted.Load())
	}
}
