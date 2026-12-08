// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package main

import (
	"context"
	"io"
	"net"
	"os"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
)

func TestRealisticBlockedConnect(t *testing.T) {
	player := account{"soak-account", "soak-password", "Soak Hunter"}
	for _, tc := range []struct {
		name, hop string
		prior     bool
	}{
		{name: "login", hop: "login"},
		{name: "game", hop: "game"},
		{name: "login-after-session", hop: "login", prior: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			blocked := blockedListener(t)
			var game *net.TCPListener
			var addr string
			if tc.hop == "game" {
				game = blocked
			} else if tc.prior {
				game = maintenanceListener(t)
			}
			if game != nil {
				addr, _ = maintenanceLoginFixture(t, game, player, account{}, nil)
			} else {
				addr = blocked.Addr().String()
			}
			p := realisticFixturePlayer(t, addr, player, nil)
			r := p.r
			r.bots, r.timeout = 1, time.Hour
			if tc.prior {
				admitOnce(t, p, game)
			}
			if tc.hop == "login" && tc.prior {
				r.login = blocked.Addr().String()
			}
			// The socket is the decision point. Ending the round there does not
			// depend on kernel TCP state. The deadline below is only a hang ceiling.
			ready := make(chan struct{})
			var once sync.Once
			var saw string
			var sawMu sync.Mutex
			blockedAddr := blocked.Addr().String()
			parent := testclient.WithDialControl(t.Context(), func(ctx context.Context, network, address string, _ syscall.RawConn) error {
				if address != blockedAddr {
					sawMu.Lock()
					saw = address
					sawMu.Unlock()
					return nil
				}
				once.Do(func() { close(ready) })
				<-ctx.Done()
				return nil
			})
			round := newFiredContext(parent)
			r.pacer.ctx = round
			for range 2 {
				r.pacer.grants <- struct{}{}
			}
			done := make(chan struct{})
			go func() {
				defer close(done)
				p.login()
			}()
			t.Cleanup(func() {
				round.fire(context.DeadlineExceeded)
				select {
				case <-done:
				case <-time.After(15 * time.Second):
				}
			})
			select {
			case <-ready:
			case <-done:
				t.Fatal("login returned before the dial socket existed")
			case <-time.After(15 * time.Second):
				sawMu.Lock()
				got := saw
				sawMu.Unlock()
				t.Fatalf("dial did not reach %s (last socket %q)", blockedAddr, got)
			}
			round.fire(context.DeadlineExceeded)
			select {
			case <-done:
			case <-time.After(15 * time.Second):
				t.Fatal("login did not return")
			}
			if p.game != nil {
				_ = p.game.Close()
				t.Fatal("blocked connect was admitted")
			}
			want := actionCount{}
			if tc.prior {
				want = actionCount{Sent: 1, Confirmed: 1}
			}
			if got := r.result.Actions["login"]; got != want || r.result.Actions["login_maintain_retry"].Sent != 0 ||
				len(r.result.Failures) != 0 || r.result.FirstFailure != nil || r.result.Refusals != 0 {
				t.Fatalf("blocked connect counted login=%+v failures=%v first=%+v", got, r.result.Failures, r.result.FirstFailure)
			}
		})
	}
}

func admitOnce(t *testing.T, p *realPlayer, game *net.TCPListener) {
	t.Helper()
	if err := game.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		p.r.pacer.grants <- struct{}{}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.login()
	}()
	peer, err := game.AcceptTCP()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = peer.Close() })
	if err := peer.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
		t.Fatal(err)
	}
	flags := maintenanceHandshake(t, peer)
	maintenanceFrame(t, peer, flags, func(o *netmsg.OutputMessage) {
		fixtureMap(o, position.New(100, 100, 7))
	})
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("login did not return")
	}
	if p.game == nil {
		t.Fatalf("admission failed: %+v", p.r.result.FirstFailure)
	}
	p.disconnect("")
	var packet [1]byte
	if n, err := peer.Read(packet[:]); n != 0 || err != io.EOF {
		t.Fatalf("server read %d bytes, err=%v, want EOF", n, err)
	}
}

func blockedListener(t *testing.T) *net.TCPListener {
	t.Helper()
	ln := listenBacklog(t, 0)
	tcp, ok := ln.(*net.TCPListener)
	if !ok {
		t.Fatalf("listener type %T", ln)
	}
	held, err := net.Dial("tcp", tcp.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = held.Close()
		_ = tcp.Close()
	})
	return tcp
}

func listenBacklog(t *testing.T, backlog int) net.Listener {
	t.Helper()
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM|syscall.SOCK_NONBLOCK|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1); err != nil {
		_ = syscall.Close(fd)
		t.Fatal(err)
	}
	if err := syscall.Bind(fd, &syscall.SockaddrInet4{Port: 0, Addr: [4]byte{127, 0, 0, 1}}); err != nil {
		_ = syscall.Close(fd)
		t.Fatal(err)
	}
	if err := syscall.Listen(fd, backlog); err != nil {
		_ = syscall.Close(fd)
		t.Fatal(err)
	}
	f := os.NewFile(uintptr(fd), "listen")
	ln, err := net.FileListener(f)
	_ = f.Close()
	if err != nil {
		t.Fatal(err)
	}
	return ln
}
