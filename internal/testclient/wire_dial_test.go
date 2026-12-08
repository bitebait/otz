// SPDX-License-Identifier: GPL-3.0-or-later

package testclient

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

func TestDialFromUsesContextDialer(t *testing.T) {
	left, right := net.Pipe()
	t.Cleanup(func() { _ = left.Close(); _ = right.Close() })
	refused := errors.New("dial refused")
	tests := []struct {
		name string
		dial func(string, net.IP) (net.Conn, error)
		want error
		same bool
	}{
		{
			name: "injected connection",
			dial: func(addr string, src net.IP) (net.Conn, error) {
				if addr != "127.0.0.1:9" || src != nil {
					t.Errorf("dial %s %v", addr, src)
				}
				return left, nil
			},
			same: true,
		},
		{
			name: "injected error",
			dial: func(string, net.IP) (net.Conn, error) { return nil, refused },
			want: refused,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := WithConnDial(context.Background(), tc.dial)
			w, err := dialFrom(ctx, "127.0.0.1:9", time.Second, nil)
			if tc.want != nil {
				if !errors.Is(err, tc.want) {
					t.Fatalf("got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = w.Close() })
			if tc.same && w.nc != left {
				t.Fatal("dial ignored the context connection")
			}
		})
	}
}

func TestDialFromSkipsToKernelSocket(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	ctx := WithConnDial(context.Background(), func(string, net.IP) (net.Conn, error) {
		return nil, ErrDialSkipped
	})
	w, err := dialFrom(ctx, ln.Addr().String(), time.Second, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
}
