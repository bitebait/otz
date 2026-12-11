// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
	"unsafe"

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
				var backlog writeBacklog
				c.writeBurst([]byte("a1"), c.m.queueStamp(time.Now()), queueSize, func(buf []byte) (int, error) {
					if string(buf) != "a1b2c3d4" {
						t.Errorf("burst = %q", buf)
					}
					close(attempting)
					<-resume
					return tc.sent, nil
				}, &backlog)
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

func TestClosingDoesNotTakeQueueLock(t *testing.T) {
	c := newConn(NewManager(Options{}), &recordedWriteSocket{}, nil)
	c.mu.Lock()
	var release sync.Once
	releaseLock := func() { release.Do(c.mu.Unlock) }
	done := make(chan bool, 1)
	finished := make(chan struct{})
	go func() {
		done <- c.Closing()
		close(finished)
	}()
	// Closing must not take the queue lock. If it does, this still unlocks and waits
	// so the goroutine is not left blocked when the deadline fails the test.
	t.Cleanup(func() {
		releaseLock()
		<-finished
	})
	select {
	case got := <-done:
		if got {
			t.Fatal("a new connection reported close")
		}
	case <-time.After(time.Second):
		t.Fatal("Closing waited on the queue lock")
	}
	releaseLock()
	c.mu.Lock()
	c.finishCloseLocked(false, CloseRequested)
	c.mu.Unlock()
	if !c.Closing() {
		t.Fatal("close was not published")
	}
}

func TestQueuedFrameAgeIsStrict(t *testing.T) {
	start := time.Unix(1_700_000_000, 0)
	cases := []struct {
		label    string
		at       time.Time
		aged     bool
		wantCall bool
	}{
		{label: "before", at: start.Add(maxQueuedFrameAge - time.Nanosecond), aged: false, wantCall: true},
		{label: "exact", at: start.Add(maxQueuedFrameAge), aged: false, wantCall: true},
		{label: "after", at: start.Add(maxQueuedFrameAge + time.Nanosecond), aged: true, wantCall: false},
		{label: "backwards", at: start.Add(-time.Hour), aged: false, wantCall: true},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			now := start
			c := newAgeConn(t, func() time.Time { return now }, &recordedWriteSocket{})
			if c.m.queueStamp(start) != 0 {
				t.Fatal("origin moved off the first sample")
			}
			msg := netmsg.GetOutputMessage()
			msg.PutU8(1)
			if !c.Send(msg) {
				t.Fatal("send refused")
			}
			frame := <-c.out
			now = tc.at
			if got := c.countIfAged(frame.queuedAt); got != tc.aged {
				t.Fatalf("aged=%v want %v", got, tc.aged)
			}
			frame.msg.Release()
			var wantCount uint64
			if tc.aged {
				wantCount = 1
			}
			called := false
			boundaries := []frameBoundary{{end: 1, queuedAt: 0}, {end: 2, queuedAt: 0}}
			_, _, ok := c.writeBurstPrefix([]byte{1, 2}, boundaries, 0, func([]byte) (int, error) {
				called = true
				return 2, nil
			})
			if !ok || called != tc.wantCall {
				t.Fatalf("ok=%v called=%v want called=%v", ok, called, tc.wantCall)
			}
			if got := c.m.CloseCount("game", "write_queue_age"); got != wantCount {
				t.Fatalf("write_queue_age=%d want %d", got, wantCount)
			}
		})
	}
}

func TestWriteBacklogSuffixPrecedesLaterFrame(t *testing.T) {
	c := newConn(NewManager(Options{}), &recordedWriteSocket{}, nil)
	c.SetRaw(true)
	chunk := strings.Repeat("q", netmsg.MaxStringSize)
	for range maxWriteBurstBytes / len(chunk) {
		reply(c, chunk)
	}
	reply(c, "suffix")

	var backlog writeBacklog
	first, ok := c.nextOutFrame(&backlog)
	if !ok {
		t.Fatal("missing first frame")
	}
	buf := first.msg.Finish(first.flags)
	c.writeBurst(buf, first.queuedAt, len(c.out), func(p []byte) (int, error) {
		return len(p), nil
	}, &backlog)
	first.msg.Release()
	if backlog.size != 1 || c.outStaged != 1 {
		t.Fatalf("suffix size=%d reserved=%d, want 1 and 1", backlog.size, c.outStaged)
	}

	later := netmsg.GetOutputMessage()
	later.PutStringRaw("later")
	if !c.Send(later) {
		t.Fatal("later frame refused")
	}
	next, ok := c.nextOutFrame(&backlog)
	if !ok {
		t.Fatal("missing suffix")
	}
	got := string(next.msg.Finish(next.flags))
	next.msg.Release()
	if got != "suffix" {
		t.Fatalf("next frame %q, want suffix ahead of the channel", got)
	}
	if len(c.out) != 1 || c.outStaged != 0 {
		t.Fatalf("channel=%d reserved=%d, want the later frame and no reservation", len(c.out), c.outStaged)
	}
	for i := range backlog.frames {
		if backlog.frames[i].msg != nil {
			t.Fatalf("slot %d still holds a message", i)
		}
	}
	waiting := <-c.out
	waiting.msg.Release()
}

func TestWriteQueuedReleasesStagedSuffix(t *testing.T) {
	chunk := strings.Repeat("q", netmsg.MaxStringSize)
	clock := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	cases := []struct {
		label    string
		abort    bool
		omit     bool
		full     bool
		wantDiag bool
	}{
		{label: "abort", abort: true, full: true},
		{label: "close", full: true},
		{label: "omitted", omit: true, wantDiag: true},
		{label: "unstaged", wantDiag: true},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			diag := diagnoseStagedSuffix(t, chunk, clock, tc.abort, tc.omit, tc.full)
			if tc.wantDiag {
				if diag == "" {
					t.Fatal("missing diagnosis")
				}
				return
			}
			if diag != "" {
				t.Fatal(diag)
			}
		})
	}
}

// diagnoseStagedSuffix runs the writer on an in-memory socket and a fixed clock.
// The callback always requests close. A missing callback is closed after Wait,
// so the diagnosis does not wait on the real clock.
func diagnoseStagedSuffix(t *testing.T, chunk string, clock time.Time, abort, omit, full bool) (diag string) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		socket := &recordedWriteSocket{}
		c := newConn(NewManager(Options{Now: func() time.Time { return clock }}), socket, nil)
		c.SetRaw(true)
		done := make(chan struct{})
		send := func(text string) {
			t.Helper()
			msg := netmsg.GetOutputMessage()
			msg.PutStringRaw(text)
			if !c.Send(msg) {
				t.Fatal("send refused")
			}
		}
		if omit {
			send("only")
		} else {
			n := 2
			if full {
				n = maxWriteBurstBytes / len(chunk)
			}
			for range n {
				send(chunk)
			}
			send("suffix")
		}
		var called, stagedOK, stopped bool
		var reserved, channel, burstLen, backlogSize int
		go func() {
			defer close(done)
			c.writeQueued(func(p []byte) (int, error) {
				called = true
				// Popped burst frames stay staged until this call returns. The
				// active frame is not staged, so one staged slot is the suffix.
				chunks := len(p) / len(chunk)
				reserved = c.outStaged
				backlogSize = reserved - (chunks - 1)
				channel = len(c.out)
				burstLen = len(p)
				wantChunks := maxWriteBurstBytes / len(chunk)
				stagedOK = chunks == wantChunks && reserved == wantChunks && backlogSize == 1 &&
					channel == 0 && !bytes.Contains(p, []byte("suffix"))
				// writeBurstPrefix holds c.mu. Close takes that lock, so drop it
				// and take it again before returning.
				c.mu.Unlock()
				if abort {
					c.abortWith(CloseRequested)
					stopped = c.Closing()
				} else {
					stopped = c.markClosed(false)
				}
				c.mu.Lock()
				return len(p), nil
			})
		}()
		synctest.Wait()
		forcedClose := !c.Closing()
		if forcedClose {
			c.markClosed(false)
		}
		<-done
		if !called || !stagedOK || !stopped || forcedClose {
			diag = fmt.Sprintf("called=%v staged=%v stopped=%v forced=%v reserved=%d channel=%d burst=%d backlog=%d",
				called, stagedOK, stopped, forcedClose, reserved, channel, burstLen, backlogSize)
			return
		}
		if !c.Closing() || c.outStaged != 0 || len(c.out) != 0 {
			diag = fmt.Sprintf("closing=%v reserved=%d channel=%d, want an empty queue", c.Closing(), c.outStaged, len(c.out))
			return
		}
		if abort {
			if !c.aborted.Load() || len(socket.writes) != 0 {
				diag = fmt.Sprintf("aborted=%v writes=%d, want the suffix discarded", c.aborted.Load(), len(socket.writes))
			}
			return
		}
		if c.aborted.Load() || len(socket.writes) != 1 || string(socket.writes[0]) != "suffix" {
			diag = fmt.Sprintf("aborted=%v writes=%q, want the suffix written", c.aborted.Load(), socket.writes)
		}
	})
	return diag
}

func TestSendRejectsWhileStagedSuffixFillsQueue(t *testing.T) {
	stage := func(t *testing.T) (*Conn, *writeBacklog) {
		t.Helper()
		c := newConn(NewManager(Options{WriteQueue: 2}), &recordedWriteSocket{}, nil)
		c.SetRaw(true)
		held := netmsg.GetOutputMessage()
		held.PutStringRaw("held")
		c.out <- outFrame{msg: held, flags: c.SendFlags(), queuedAt: c.m.queueStamp(c.m.now())}
		suffix := netmsg.GetOutputMessage()
		suffix.PutStringRaw("suffix")
		backlog := &writeBacklog{}
		backlog.push(outFrame{msg: suffix, flags: c.SendFlags(), queuedAt: c.m.queueStamp(c.m.now())})
		c.outStaged = 1
		if backlog.size != 1 || len(c.out)+c.outStaged != cap(c.out) || len(c.out) >= cap(c.out) {
			t.Fatalf("len=%d staged=%d cap=%d backlog=%d", len(c.out), c.outStaged, cap(c.out), backlog.size)
		}
		t.Cleanup(func() {
			for {
				select {
				case frame, ok := <-c.out:
					if !ok {
						return
					}
					frame.msg.Release()
				default:
					return
				}
			}
		})
		return c, backlog
	}
	t.Run("full", func(t *testing.T) {
		c, backlog := stage(t)
		refused := netmsg.GetOutputMessage()
		refused.PutU8(7)
		if c.Send(refused) || !c.aborted.Load() || !c.Closing() {
			t.Fatal("send accepted while the staged suffix filled the queue")
		}
		if backlog.size != 1 || c.outStaged != 1 || len(c.out) != 1 {
			t.Fatalf("len=%d staged=%d backlog=%d, want the suffix still staged", len(c.out), c.outStaged, backlog.size)
		}
		held, ok := <-c.out
		suffix, popped := backlog.pop()
		if !ok || !popped || held.msg == refused || suffix.msg == refused {
			t.Fatal("refused frame stayed in the queue")
		}
		held.msg.Release()
		suffix.msg.Release()
	})
	t.Run("promoted", func(t *testing.T) {
		c, backlog := stage(t)
		frame, ok := c.nextOutFrame(backlog)
		got := ""
		if ok {
			got = string(frame.msg.Finish(frame.flags))
			frame.msg.Release()
		}
		if !ok || got != "suffix" || c.outStaged != 0 || backlog.size != 0 {
			t.Fatalf("promoted=%q ok=%v reserved=%d backlog=%d", got, ok, c.outStaged, backlog.size)
		}
		next := netmsg.GetOutputMessage()
		next.PutStringRaw("next")
		if !c.Send(next) {
			t.Fatal("send refused after the suffix left the backlog")
		}
	})
}

func TestOutFrameOmitsLocationPointer(t *testing.T) {
	slot := reflect.TypeOf(outFrame{})
	for i := 0; i < slot.NumField(); i++ {
		field := slot.Field(i)
		if field.Type == reflect.TypeOf(time.Time{}) || field.Type == reflect.TypeOf((*time.Location)(nil)) {
			t.Fatalf("field %s stores a clock location", field.Name)
		}
	}
	stamp, ok := slot.FieldByName("queuedAt")
	if !ok || stamp.Type.Kind() != reflect.Int64 {
		t.Fatal("queuedAt is not an integer stamp")
	}
	flags := reflect.TypeOf(netmsg.SendFlags{})
	for i := 0; i < flags.NumField(); i++ {
		field := flags.Field(i)
		kind := field.Type.Kind()
		if kind == reflect.Pointer || kind == reflect.UnsafePointer || kind == reflect.Slice ||
			kind == reflect.Map || kind == reflect.Chan || kind == reflect.Func || kind == reflect.Interface ||
			field.Type == reflect.TypeOf(time.Time{}) {
			t.Fatalf("flags field %s stores a pointer", field.Name)
		}
		if kind == reflect.Array && field.Type.Elem().Kind() != reflect.Uint32 {
			t.Fatalf("flags field %s array elem %s", field.Name, field.Type.Elem())
		}
	}
	clock := struct {
		msg      *netmsg.OutputMessage
		flags    netmsg.SendFlags
		queuedAt time.Time
	}{}
	_ = clock.msg
	_ = clock.flags
	_ = clock.queuedAt
	got := unsafe.Sizeof(outFrame{})
	want := unsafe.Sizeof(clock)
	t.Logf("outFrame=%d clockFrame=%d", got, want)
	if got >= want {
		t.Fatalf("outFrame=%d clock frame=%d", got, want)
	}
}
