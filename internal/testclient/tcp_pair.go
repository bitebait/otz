// SPDX-License-Identifier: GPL-3.0-or-later

package testclient

import (
	"context"
	"net"
	"runtime"
	"time"
)

// Report is the reporter loopback fixtures use.
// *testing.T and *testing.B satisfy it.
type Report interface {
	Helper()
	Cleanup(func())
	Fatal(args ...any)
	Fatalf(format string, args ...any)
}

// PairTCP returns a connected loopback pair on 127.0.0.1.
// Both ends and the listener close when the test ends. The accepted side
// disables Nagle so a short write reaches the kernel queue.
func PairTCP(t Report) (client, server net.Conn) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	accepted := make(chan net.Conn, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		accepted <- c
	}()
	client, err = net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	select {
	case server = <-accepted:
	case <-time.After(2 * time.Second):
		t.Fatal("accept did not return")
	}
	t.Cleanup(func() { _ = server.Close() })
	if tcp, ok := server.(*net.TCPConn); ok {
		_ = tcp.SetNoDelay(true)
	}
	return client, server
}

// WaitRecvQueue returns once PeekQueued reports at least n bytes.
// The probe does not consume them. The wait fails two seconds after it starts.
func WaitRecvQueue(t Report, c net.Conn, n int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	for {
		got, err := PeekQueued(c)
		if err != nil {
			t.Fatal(err)
		}
		if got >= n {
			return
		}
		if !time.Now().Before(deadline) {
			t.Fatalf("queued = %d, want %d", got, n)
		}
		runtime.Gosched()
	}
}
