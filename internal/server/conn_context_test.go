// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/netmsg"
)

func contextDone(t *testing.T, ctx context.Context, what string) {
	t.Helper()
	select {
	case <-ctx.Done():
		if ctx.Err() != context.Canceled {
			t.Fatalf("%s: err = %v", what, ctx.Err())
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("%s: context not cancelled", what)
	}
}

// Close and Abort must cancel the context while the reader is still busy in a protocol callback.
func TestConnContextCancelledWhileReaderBusy(t *testing.T) {
	for _, k := range []struct {
		name  string
		close func(*Conn)
	}{
		{"Close", (*Conn).Close},
		{"Abort", (*Conn).Abort},
	} {
		t.Run(k.name, func(t *testing.T) {
			conns := make(chan *Conn, 1)
			release := make(chan struct{})
			svc := Service{ID: 0x42, Name: "c", New: func(*Conn) Protocol {
				return &proto{onFirst: func(c *Conn, _ *netmsg.NetworkMessage) {
					conns <- c
					<-release
				}}
			}}
			_, addr := start(t, loopbackOpts(nil), svc)
			cl := dial(t, addr)
			if _, err := cl.Write(frame([]byte("\x42"), netmsg.SendFlags{Checksum: true})); err != nil {
				t.Fatal(err)
			}
			var c *Conn
			select {
			case c = <-conns:
			case <-time.After(2 * time.Second):
				t.Fatal("first message did not arrive")
			}
			defer close(release)
			if c.Context().Err() != nil {
				t.Fatalf("context cancelled early: %v", c.Context().Err())
			}
			k.close(c)
			contextDone(t, c.Context(), k.name)
		})
	}
}

func TestConnContextCancelledWhenPeerCloses(t *testing.T) {
	conns := make(chan *Conn, 1)
	svc := Service{ID: 0x42, Name: "c", New: func(*Conn) Protocol {
		return &proto{onFirst: func(c *Conn, _ *netmsg.NetworkMessage) { conns <- c }}
	}}
	_, addr := start(t, loopbackOpts(nil), svc)
	cl := dial(t, addr)
	if _, err := cl.Write(frame([]byte("\x42"), netmsg.SendFlags{Checksum: true})); err != nil {
		t.Fatal(err)
	}
	c := <-conns
	_ = cl.Close()
	contextDone(t, c.Context(), "peer close")
}
