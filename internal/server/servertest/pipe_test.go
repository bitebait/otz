// SPDX-License-Identifier: GPL-3.0-or-later

package servertest

import (
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestDialDoesNotBindEphemeralPorts(t *testing.T) {
	// One past the whole TCP port space, which is wider than the ephemeral range.
	const rounds = 65536
	n := New()
	for range rounds {
		ln, err := n.Listen(netip.Addr{})
		check(t, err)
		c, err := n.Dial(ln.Addr().String(), nil)
		check(t, err)
		check(t, c.Close())
		check(t, ln.Close())
	}
}

func TestDialStaysInsideOneNetwork(t *testing.T) {
	a := New()
	b := New()
	ln, err := a.Listen(netip.MustParseAddr("192.0.2.1"))
	check(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	if _, err := b.Dial(ln.Addr().String(), nil); !errors.Is(err, ErrNotListening) {
		t.Fatalf("other network dial: %v", err)
	}
	c, err := a.Dial(ln.Addr().String(), nil)
	check(t, err)
	check(t, c.Close())
}

func TestListenRejectsNonIPv4(t *testing.T) {
	n := New()
	if _, err := n.Listen(netip.MustParseAddr("2001:db8::1")); err == nil {
		t.Fatal("IPv6 listen succeeded")
	}
	ln, err := n.Listen(netip.MustParseAddr("::ffff:192.0.2.1"))
	check(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	tcp, ok := ln.Addr().(*net.TCPAddr)
	if !ok || !tcp.IP.Equal(net.ParseIP("192.0.2.1").To4()) {
		t.Fatalf("mapped address %v", ln.Addr())
	}
}

func check(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		return
	}
	if strings.Contains(err.Error(), "address already in use") {
		t.Fatalf("address already in use: %v", err)
	}
	t.Fatal(err)
}

func TestConnHalfCloseDeadlineAndPeerAddress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		testConnHalfCloseDeadlineAndPeerAddress(t)
	})
}

func testConnHalfCloseDeadlineAndPeerAddress(t *testing.T) {
	client, server := dialPair(t, "127.0.0.2")
	peer, ok := server.RemoteAddr().(*net.TCPAddr)
	if !ok || !peer.IP.Equal(net.ParseIP("127.0.0.2").To4()) || peer.Port == 0 {
		t.Fatalf("peer address %v", server.RemoteAddr())
	}
	if _, ok := client.LocalAddr().(*net.TCPAddr); !ok {
		t.Fatalf("local address %T", client.LocalAddr())
	}

	if _, err := client.Write([]byte{1, 2}); err != nil {
		t.Fatal(err)
	}
	if err := client.(interface{ CloseWrite() error }).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	n, err := server.Read(buf)
	if err != nil || n != 2 || buf[0] != 1 || buf[1] != 2 {
		t.Fatalf("queued bytes %d %v %v", n, buf[:n], err)
	}
	if _, err := server.Read(buf); !errors.Is(err, io.EOF) {
		t.Fatalf("half-close read: %v", err)
	}
	if _, err := server.Write([]byte{9}); err != nil {
		t.Fatal(err)
	}
	n, err = client.Read(buf)
	if err != nil || n != 1 || buf[0] != 9 {
		t.Fatalf("reverse write after half-close: %d %v %v", n, buf[:n], err)
	}

	other, remote := dialPair(t, "")
	if _, err := remote.Write([]byte{4, 5}); err != nil {
		t.Fatal(err)
	}
	if err := remote.Close(); err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(other)
	if err != nil || string(out) != "\x04\x05" {
		t.Fatalf("full close delivered %v, %v", out, err)
	}

	waiting, _ := dialPair(t, "")
	if err := waiting.SetWriteDeadline(time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := waiting.Write([]byte{7}); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("write deadline: %v", err)
	}
	if err := waiting.SetWriteDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
	if _, err := waiting.Write([]byte{7}); err != nil {
		t.Fatal(err)
	}
	queued, remote := dialPair(t, "")
	if _, err := remote.Write([]byte{1, 2}); err != nil {
		t.Fatal(err)
	}
	if err := queued.SetReadDeadline(time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	if _, err := queued.Read(buf); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("deadline before queued bytes: %v", err)
	}
	if err := queued.SetReadDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
	n, err = queued.Read(buf)
	if err != nil || n != 2 || buf[0] != 1 || buf[1] != 2 {
		t.Fatalf("bytes after deadline: %d %v %v", n, buf[:n], err)
	}
	if _, err := remote.Write([]byte{3}); err != nil {
		t.Fatal(err)
	}
	if err := queued.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := queued.Read(buf); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("local close before queued bytes: %v", err)
	}

	blocked := make(chan error, 1)
	go func() {
		_, err := waiting.Read(buf)
		blocked <- err
	}()
	if err := waiting.SetReadDeadline(time.Now()); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-blocked:
		var ne net.Error
		if !errors.As(err, &ne) || !ne.Timeout() || !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("read deadline: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("read did not observe the deadline")
	}
}

func dialPair(t *testing.T, src string) (client, server net.Conn) {
	t.Helper()
	n := New()
	ln, err := n.Listen(netip.MustParseAddr("127.0.0.1"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	var ip net.IP
	if src != "" {
		ip = net.ParseIP(src)
	}
	client, err = n.Dial(ln.Addr().String(), ip)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	server, err = ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	return client, server
}

func TestExpireEmptyReadDoesNotWaitOrDropQueuedBytes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var idle net.Conn
		if ExpireEmptyRead(idle, true) {
			t.Fatal("nil conn armed")
		}
		client, remote := dialPair(t, "")
		if !ExpireEmptyRead(client, true) {
			t.Fatal("idle read was not armed")
		}
		buf := make([]byte, 2)
		for _, wait := range []time.Duration{20 * time.Millisecond, 100 * time.Millisecond} {
			if _, err := remote.Write([]byte{1, 2}); err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			if err := client.SetReadDeadline(start.Add(wait)); err != nil {
				t.Fatal(err)
			}
			n, err := client.Read(buf)
			if err != nil || n != 2 || buf[0] != 1 || buf[1] != 2 || !time.Now().Equal(start) {
				t.Fatalf("future %s: n=%d err=%v clock=%s", wait, n, err, time.Since(start))
			}
		}
		if _, err := remote.Write([]byte{9, 8}); err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		if err := client.SetReadDeadline(now); err != nil {
			t.Fatal(err)
		}
		if _, err := client.Read(buf); !errors.Is(err, os.ErrDeadlineExceeded) || !time.Now().Equal(now) {
			t.Fatalf("deadline equal to the clock: %v", err)
		}
		if err := client.SetReadDeadline(time.Now().Add(20 * time.Millisecond)); err != nil {
			t.Fatal(err)
		}
		if n, err := client.Read(buf); err != nil || n != 2 || buf[0] != 9 || buf[1] != 8 {
			t.Fatalf("reread after equal deadline: %d %v %v", n, buf[:n], err)
		}
		if _, err := remote.Write([]byte{3}); err != nil {
			t.Fatal(err)
		}
		if err := client.SetReadDeadline(time.Unix(1, 0)); err != nil {
			t.Fatal(err)
		}
		if _, err := client.Read(buf); !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("past deadline: %v", err)
		}
		if err := client.SetReadDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
			t.Fatal(err)
		}
		if n, err := client.Read(buf); err != nil || n != 1 || buf[0] != 3 {
			t.Fatalf("bytes after past deadline: %d %v %v", n, buf[:n], err)
		}
		start := time.Now()
		if err := client.SetReadDeadline(start.Add(100 * time.Millisecond)); err != nil {
			t.Fatal(err)
		}
		if _, err := client.Read(buf); !errors.Is(err, os.ErrDeadlineExceeded) || !time.Now().Equal(start) {
			t.Fatalf("empty queue advanced the clock: %v %s", err, time.Since(start))
		}
	})
}
