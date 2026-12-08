// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package main

import (
	"context"
	"net"
	"testing"
	"time"
)

// A host that only configures 127.0.0.1 rejects a bind to 127.0.0.231.
func TestRealisticConnectUsesConfiguredSource(t *testing.T) {
	ln := listenTCP(t)
	accepted := make(chan string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		addr, ok := conn.RemoteAddr().(*net.TCPAddr)
		if !ok {
			accepted <- ""
			return
		}
		accepted <- addr.IP.String()
	}()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := &realisticRun{
		options: options{
			login:            ln.Addr().String(),
			timeout:          time.Second,
			realisticOptions: realisticOptions{ipFirst: 231, ipCount: 1},
		},
		sourceIndex: map[string]int{"a1": 0},
		sources:     newSourceLoad(),
		pacer:       &round{ctx: ctx, grants: make(chan struct{}, 1)},
	}
	r.pacer.grants <- struct{}{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _, _, _ = r.connect(account{name: "a1", password: "pw", character: "c1"}, false)
	}()
	guard := time.NewTimer(5 * time.Second)
	t.Cleanup(func() { guard.Stop() })
	select {
	case got := <-accepted:
		if got != "127.0.0.231" {
			t.Fatalf("remote %s", got)
		}
	case <-guard.C:
		t.Fatal("dial did not arrive")
	}
	cancel()
	select {
	case <-done:
	case <-guard.C:
		t.Fatal("connect did not return")
	}
	rows := r.sources.snapshot()
	if len(rows) != 1 || rows[0].IP != "127.0.0.231" || rows[0].Connections != 1 || rows[0].MaxConnections10s != 1 {
		t.Fatalf("rows %+v", rows)
	}
}
