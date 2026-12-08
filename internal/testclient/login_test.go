// SPDX-License-Identifier: GPL-3.0-or-later

package testclient

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"testing"
	"testing/synctest"
	"time"

	"github.com/bitebait/otz/internal/server/servertest"
)

func TestLoginContext(t *testing.T) {
	for _, tc := range []struct {
		name         string
		sendReply    bool
		cancel       bool
		contextLimit time.Duration
		socketLimit  time.Duration
		wantCtxErr   error
	}{
		{name: "cancel while reading reply", cancel: true, socketLimit: time.Second, wantCtxErr: context.Canceled},
		{name: "deadline awaiting server close", sendReply: true, contextLimit: 150 * time.Millisecond, socketLimit: time.Second, wantCtxErr: context.DeadlineExceeded},
		{name: "socket timeout", socketLimit: 150 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				loginContextCase(t, tc.sendReply, tc.cancel, tc.contextLimit, tc.socketLimit, tc.wantCtxErr)
			})
		})
	}
}

// loginContextCase uses the bubble clock. The in-process conn arms each read
// deadline with time.AfterFunc, so a cancel or a context deadline closes the
// login socket without waiting on the host clock. The context limit stays
// shorter than the socket limit, so the wait for the server close is the
// context error rather than the read deadline.
func loginContextCase(t *testing.T, sendReply, cancel bool, contextLimit, socketLimit time.Duration, wantCtxErr error) {
	t.Helper()
	netw := servertest.New()
	ln, err := netw.Listen(netip.MustParseAddr("127.0.0.1"))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ctx := WithConnDial(t.Context(), netw.Dial)
	if contextLimit > 0 {
		var stop context.CancelFunc
		ctx, stop = context.WithTimeout(ctx, contextLimit)
		defer stop()
	}
	var stopRead context.CancelFunc
	if cancel {
		ctx, stopRead = context.WithCancel(ctx)
		defer stopRead()
	}
	result := make(chan error, 1)
	go func() {
		_, err := LoginContext(ctx, ln.Addr().String(), LoginParams{Account: "fixture", Password: "fixture", Timeout: socketLimit})
		result <- err
	}()
	conn, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	readLoginRequest(t, conn)
	if sendReply {
		w := &wire{nc: conn, timeout: time.Second, key: defaultKey}
		if err := w.writeXTEA(append([]byte{0x0A}, str("fixture refusal")...)); err != nil {
			t.Fatal(err)
		}
	}
	if cancel || contextLimit > 0 {
		// Wait returns once the client is blocked in the read and does not
		// advance the clock, so the socket deadline is still in the future.
		synctest.Wait()
	}
	if cancel {
		stopRead()
	}
	var extra [2]byte
	if n, err := conn.Read(extra[:]); n != 0 || err != io.EOF {
		t.Fatalf("login socket remained open: %d %v", n, err)
	}
	if err := <-result; wantCtxErr != nil {
		if !errors.Is(err, wantCtxErr) {
			t.Fatalf("want %v, got %v", wantCtxErr, err)
		}
	} else if !isTimeout(err) || ctx.Err() != nil {
		t.Fatalf("want socket timeout with live context, got %v (ctx %v)", err, ctx.Err())
	}
}

func readLoginRequest(t *testing.T, conn net.Conn) {
	t.Helper()
	var header [2]byte
	if _, err := io.ReadFull(conn, header[:]); err != nil {
		t.Fatal(err)
	}
	if _, err := io.CopyN(io.Discard, conn, int64(binary.LittleEndian.Uint16(header[:]))); err != nil {
		t.Fatal(err)
	}
}
