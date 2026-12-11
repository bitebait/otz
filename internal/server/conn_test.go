// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/netmsg"
)

const tcpTestTimeout = 4 * time.Second

type readDeadlineProbe struct {
	phase     atomic.Int32
	timedOut  chan int32
	deadlines chan time.Time
}

// Synchronize Close and deadlines over real TCP sockets.
type observedTCPSocket struct {
	*net.TCPConn
	readProbe     *readDeadlineProbe
	writeTimedOut chan struct{}
	beforeWrite   func([]byte)
}

type observedTCPListener struct {
	net.Listener
	socket observedTCPSocket
}

func openObservedTCPConnection(t *testing.T, opts Options, socket observedTCPSocket, p *proto) (*Manager, *Conn, net.Conn, *atomic.Int32) {
	t.Helper()
	connected := make(chan *Conn, 1)
	p.onConnect = func(c *Conn) { connected <- c }
	p.closed = &atomic.Int32{}
	opts.Listen = func(netip.AddrPort) (net.Listener, error) {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		return observedTCPListener{Listener: l, socket: socket}, nil
	}
	m, addr := start(t, opts, Service{
		ID: 0x42, Name: "M5B", SingleSocket: true, New: func(*Conn) Protocol { return p },
	})
	client := dial(t, addr)
	if err := client.SetWriteDeadline(time.Now().Add(tcpTestTimeout)); err != nil {
		t.Fatal(err)
	}
	return m, awaitTCPEvent(t, connected), client, p.closed
}

func awaitTCPEvent[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(tcpTestTimeout):
		t.Fatal("timed out waiting for event of the connection")
		var zero T
		return zero
	}
}

func writeTCPBytes(t *testing.T, c net.Conn, b []byte) {
	t.Helper()
	if n, err := c.Write(b); n != len(b) || err != nil {
		t.Fatalf("write TCP: %d/%d bytes, %v", n, len(b), err)
	}
}

func requireTCPEOF(t *testing.T, c net.Conn) {
	t.Helper()
	if err := c.SetReadDeadline(time.Now().Add(tcpTestTimeout)); err != nil {
		t.Fatal(err)
	}
	var b [1]byte
	if n, err := c.Read(b[:]); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatalf("end of the session: %d bytes, %v, expected EOF", n, err)
	}
}

func requireConnectionClosedOnce(t *testing.T, m *Manager, c *Conn, closed *atomic.Int32) {
	t.Helper()
	awaitTCPEvent(t, c.Done())
	if n, calls := m.Conns(), closed.Load(); n != 0 || calls != 1 {
		t.Fatalf("connections in the Manager=%d OnClose=%d, expected 0 and 1", n, calls)
	}
}

func TestConn_FrameSizeLimits(t *testing.T) {
	// r3777 accepts frame sizes strictly between zero and 15360 - 16.
	for _, size := range []uint16{1, 15343, 0, 15344, 65535} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			received := make(chan []byte, 2)
			capture := func(_ *Conn, msg *netmsg.NetworkMessage) {
				received <- []byte(msg.GetRaw())
			}
			m, c, client, closed := openObservedTCPConnection(t, Options{}, observedTCPSocket{}, &proto{onFirst: capture, onPacket: capture})
			if size == 1 || size == 15343 {
				want := bytes.Repeat([]byte{'x'}, int(size)-1)
				packet := frame(append([]byte{0x42}, want...), netmsg.SendFlags{})
				next := frame([]byte("next"), netmsg.SendFlags{})
				writeTCPBytes(t, client, append(packet, next...))
				if got := awaitTCPEvent(t, received); !bytes.Equal(got, want) {
					t.Fatalf("body first of the frame: %d bytes, expected %d", len(got), len(want))
				}
				if got := awaitTCPEvent(t, received); string(got) != "next" {
					t.Fatalf("second frame: %q", got)
				}
				if err := client.(*net.TCPConn).CloseWrite(); err != nil {
					t.Fatal(err)
				}
			} else {
				writeTCPBytes(t, client, binary.LittleEndian.AppendUint16(nil, size))
			}
			requireTCPEOF(t, client)
			requireConnectionClosedOnce(t, m, c, closed)
			select {
			case extra := <-received:
				t.Fatalf("unexpected frame of %d bytes", len(extra))
			default:
			}
		})
	}
}

func TestConn_RejectsBadAdler(t *testing.T) {
	plain := netmsg.SendFlags{Checksum: true}
	crypt := netmsg.SendFlags{Checksum: true, Encrypt: true, Key: testKey}
	requests := make(chan string, 3)
	m, c, client, closed := openObservedTCPConnection(t, Options{}, observedTCPSocket{}, &proto{
		onFirst: func(c *Conn, msg *netmsg.NetworkMessage) {
			requests <- msg.GetRaw()
			c.EnableChecksum()
			c.EnableXTEA(testKey)
			reply(c, "ready")
		},
		onPacket: func(_ *Conn, msg *netmsg.NetworkMessage) { requests <- msg.GetRaw() },
	})
	writeTCPBytes(t, client, frame([]byte("\x42start"), plain))
	if got := awaitTCPEvent(t, requests); got != "start" {
		t.Fatalf("first frame with Adler: %q", got)
	}
	if got := readFrame(t, client, crypt); string(got) != "ready" {
		t.Fatalf("ciphered reply: %q", got)
	}
	request := frame([]byte("valid"), crypt)
	writeTCPBytes(t, client, request)
	if got := awaitTCPEvent(t, requests); got != "valid" {
		t.Fatalf("encrypted frame with Adler: %q", got)
	}

	// Reject an invalid Adler checksum before the encrypted session callback.
	request[netmsg.HeaderSize] ^= 1
	writeTCPBytes(t, client, request)
	requireTCPEOF(t, client)
	requireConnectionClosedOnce(t, m, c, closed)
	select {
	case got := <-requests:
		t.Fatalf("Invalid Adler arrived to the protocol: %q", got)
	default:
	}
}

func TestConn_ReadTimeoutUnderLoad(t *testing.T) {
	for _, tc := range []struct {
		name    string
		partial []byte
		phase   int32
	}{
		{"header", []byte{8}, 1},
		{"body", []byte{8, 0, 0x42, 'x', 'y'}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probe := &readDeadlineProbe{timedOut: make(chan int32, 1)}
			dispatched := make(chan struct{}, 1)
			opts := Options{ReadTimeout: 300 * time.Millisecond}
			m, c, client, closed := openObservedTCPConnection(t, opts, observedTCPSocket{readProbe: probe}, &proto{
				onFirst: func(*Conn, *netmsg.NetworkMessage) { dispatched <- struct{}{} },
			})
			writeTCPBytes(t, client, tc.partial)
			if phase := awaitTCPEvent(t, probe.timedOut); phase != tc.phase {
				t.Fatalf("Read expired in phase %d, expected %d", phase, tc.phase)
			}
			requireTCPEOF(t, client)
			requireConnectionClosedOnce(t, m, c, closed)
			select {
			case <-dispatched:
				t.Fatal("a partial frame reached the protocol")
			default:
			}
		})
	}
}

// readDeadlineSocket counts read deadlines without a live socket.
type readDeadlineSocket struct {
	net.Conn
	deadlines int
}

func (s *readDeadlineSocket) RemoteAddr() net.Addr { return nil }

func (s *readDeadlineSocket) SetReadDeadline(time.Time) error {
	s.deadlines++
	return nil
}

func TestConn_ReadDeadlineFollowsBuffer(t *testing.T) {
	body := []byte{0x42, 'o', 'k'}
	raw := frame(body, netmsg.SendFlags{})
	cases := []struct {
		label      string
		payload    []byte
		prefetch   int
		first      bool
		wantCalls  int
		wantClosed int
		wantBody   bool
	}{
		{label: "first frame", payload: raw, prefetch: len(raw), first: true, wantCalls: 2, wantClosed: 1, wantBody: true},
		{label: "short buffer", payload: raw[:1], prefetch: 0, wantCalls: 1, wantClosed: 1},
		{label: "full buffer", payload: raw, prefetch: len(raw), wantCalls: 0, wantClosed: 0, wantBody: true},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			c, r, socket := bufferedRead(t, tc.payload, tc.prefetch, tc.first)
			msg, got := c.readFrame(r)
			if msg != nil {
				// The closed path below reuses msg. Defer evaluates this pointer now.
				defer readPool.Put(msg)
			}
			if tc.wantBody {
				if msg == nil || !bytes.Equal(got, body) {
					t.Fatalf("body %q", got)
				}
			} else if msg != nil {
				t.Fatalf("partial header delivered %d bytes", len(got))
			}
			if socket.deadlines != tc.wantCalls {
				t.Fatalf("deadlines %d, want %d", socket.deadlines, tc.wantCalls)
			}
			closed, cr, cs := bufferedRead(t, tc.payload, tc.prefetch, tc.first)
			closed.closing.Store(true)
			msg, got = closed.readFrame(cr)
			if msg != nil {
				readPool.Put(msg)
			}
			if msg != nil || cs.deadlines != tc.wantClosed {
				t.Fatalf("closed read delivered %d bytes with %d deadlines, want none and %d", len(got), cs.deadlines, tc.wantClosed)
			}
		})
	}
}

func bufferedRead(t *testing.T, payload []byte, prefetch int, first bool) (*Conn, *bufio.Reader, *readDeadlineSocket) {
	t.Helper()
	socket := &readDeadlineSocket{}
	c := newConn(NewManager(Options{}), socket, nil)
	if first {
		c.firstDeadline = time.Now().Add(time.Hour)
	}
	r := bufio.NewReaderSize(bytes.NewReader(payload), 64)
	if prefetch > 0 {
		if _, err := r.Peek(prefetch); err != nil {
			t.Fatal(err)
		}
	}
	return c, r, socket
}

func TestConn_WriteTimeout(t *testing.T) {
	const frames = 256
	timedOut := make(chan struct{}, 1)
	opts := Options{WriteQueue: frames, WriteTimeout: 300 * time.Millisecond}
	m, c, client, closed := openObservedTCPConnection(t, opts, observedTCPSocket{writeTimedOut: timedOut}, &proto{
		onFirst: func(c *Conn, _ *netmsg.NetworkMessage) { reply(c, "ready") },
	})
	writeTCPBytes(t, client, frame([]byte{0x42}, netmsg.SendFlags{}))
	if got := readFrame(t, client, netmsg.SendFlags{}); string(got) != "ready" {
		t.Fatalf("control before the block: %q", got)
	}
	if err := client.(*net.TCPConn).SetReadBuffer(1024); err != nil {
		t.Fatal(err)
	}
	if err := c.nc.(*observedTCPSocket).SetWriteBuffer(1024); err != nil {
		t.Fatal(err)
	}
	// The client leaves the socket unread to fill the TCP buffers.
	payload := strings.Repeat("x", 8192)
	for i := 0; i < frames; i++ {
		o := netmsg.GetOutputMessage()
		o.PutStringRaw(payload)
		if !c.Send(o) {
			break
		}
	}
	awaitTCPEvent(t, timedOut)
	requireConnectionClosedOnce(t, m, c, closed)
	if !c.aborted.Load() {
		t.Fatal("deadline written of expired without Abort")
	}
}

func TestConn_ConcurrentIOAndClose(t *testing.T) {
	const producers, count, marker = 4, 128, "pending"
	writerActive := make(chan struct{})
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	socket := observedTCPSocket{beforeWrite: func(b []byte) {
		if bytes.HasSuffix(b, []byte(marker)) {
			close(writerActive)
			<-release
		}
	}}
	input := make(chan uint16, count+1)
	opts := Options{WriteQueue: producers*count + 1}
	m, c, client, closed := openObservedTCPConnection(t, opts, socket, &proto{
		onPacket: func(_ *Conn, msg *netmsg.NetworkMessage) {
			select {
			case input <- msg.GetU16():
			default:
				t.Error("more frames of entry that expected the")
			}
		},
	})

	burst := func(start <-chan struct{}) <-chan [producers]int {
		done := make(chan [producers]int, 1)
		go func() {
			var sent [producers]int
			var workers sync.WaitGroup
			for id := 0; id < producers; id++ {
				workers.Add(1)
				go func(id int) {
					defer workers.Done()
					<-start
					for i := 0; i < count; i++ {
						o := netmsg.GetOutputMessage()
						o.PutStringRaw(fmt.Sprintf("%d/%d", id, i))
						if !c.Send(o) {
							return
						}
						sent[id]++
					}
				}(id)
			}
			workers.Wait()
			done <- sent
		}()
		return done
	}
	readBurst := func(total int) [producers]int {
		var seen [producers]int
		for i := 0; i < total; i++ {
			got := string(readFrame(t, client, netmsg.SendFlags{}))
			var id, seq int
			if _, err := fmt.Sscanf(got, "%d/%d", &id, &seq); err != nil ||
				id < 0 || id >= producers || seq != seen[id] || got != fmt.Sprintf("%d/%d", id, seq) {
				t.Fatalf("frame %q is invalid or out of order, seen %v", got, seen)
			}
			seen[id]++
		}
		return seen
	}

	data := frame([]byte{0x42}, netmsg.SendFlags{})
	for i := 0; i < count; i++ {
		data = append(data, frame(binary.LittleEndian.AppendUint16(nil, uint16(i)), netmsg.SendFlags{})...)
	}
	written := make(chan error, 1)
	start := make(chan struct{})
	go func() {
		<-start
		n, err := client.Write(data)
		if err == nil && n != len(data) {
			err = io.ErrShortWrite
		}
		written <- err
	}()
	first := burst(start)
	close(start)
	want := [producers]int{count, count, count, count}
	if sent := awaitTCPEvent(t, first); sent != want {
		t.Fatalf("writes admitted=%v, expected %v", sent, want)
	}
	if seen := readBurst(producers * count); seen != want {
		t.Fatalf("frames received=%v, expected %v", seen, want)
	}
	if err := awaitTCPEvent(t, written); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < count; i++ {
		if got := awaitTCPEvent(t, input); got != uint16(i) {
			t.Fatalf("input #%d: %d", i, got)
		}
	}

	reply(c, marker)
	awaitTCPEvent(t, writerActive)
	queued := netmsg.GetOutputMessage()
	queued.PutStringRaw("queued")
	if !c.Send(queued) {
		t.Fatal("Send refused before Close")
	}
	startClose := make(chan struct{})
	second := burst(startClose)
	closeDone := make(chan struct{}, 2)
	for i := 0; i < 2; i++ {
		go func() {
			<-startClose
			c.Close()
			closeDone <- struct{}{}
		}()
	}
	close(startClose)
	awaitTCPEvent(t, closeDone)
	awaitTCPEvent(t, closeDone)
	sent := awaitTCPEvent(t, second)
	if c.Send(netmsg.GetOutputMessage()) {
		t.Fatal("Send accepted message after Close")
	}
	unblock()
	if got := readFrame(t, client, netmsg.SendFlags{}); string(got) != marker {
		t.Fatalf("pending write during Close: %q", got)
	}
	if got := readFrame(t, client, netmsg.SendFlags{}); string(got) != "queued" {
		t.Fatalf("frame that was already in the queue before the Close: %q", got)
	}
	total := 0
	for _, n := range sent {
		total += n
	}
	if seen := readBurst(total); seen != sent {
		t.Fatalf("drain=%v, admitted before Close=%v", seen, sent)
	}
	requireTCPEOF(t, client)
	requireConnectionClosedOnce(t, m, c, closed)
	if c.aborted.Load() || len(input) != 0 {
		t.Fatalf("After Close: Abort=%t, frames of extra entry=%d", c.aborted.Load(), len(input))
	}
}
