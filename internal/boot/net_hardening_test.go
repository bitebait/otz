// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/script"
	"github.com/bitebait/otz/internal/world"
)

func TestBindServicesNetworkShield(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.lua")
	if err := os.WriteFile(path, []byte(`
ip = "127.0.0.1"
bindOnlyGlobalAddress = true
maxConnections = 1
firstPacketTimeoutMs = 1500
`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	addresses := make(chan string, 1)
	s := &Server{
		Config: cfg, ConfigHolder: config.NewHolder(cfg),
		Game: world.NewGame(nil, nil), Scripts: &script.ScriptManager{},
		out: newConsole(io.Discard),
		opts: Options{listen: func(endpoint netip.AddrPort) (net.Listener, error) {
			ln, err := net.Listen("tcp4", "127.0.0.1:0")
			if err == nil && endpoint.Port() == uint16(cfg.Number(config.StatusPort)) {
				select {
				case addresses <- ln.Addr().String():
				default:
				}
			}
			return ln, err
		}},
	}
	if err := s.bindServices(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Services.Stop(); s.Services.Wait() })
	var addr string
	select {
	case addr = <-addresses:
	default:
		t.Fatal("status listener was not bound")
	}
	s.Services.StartAccepting()
	dial := func() net.Conn {
		t.Helper()
		c, err := net.DialTimeout("tcp4", addr, 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		return c
	}
	expectEOF := func(c net.Conn, wait time.Duration) {
		t.Helper()
		if err := c.SetReadDeadline(time.Now().Add(wait)); err != nil {
			t.Fatal(err)
		}
		var b [1]byte
		if n, err := c.Read(b[:]); n != 0 || !errors.Is(err, io.EOF) {
			t.Fatalf("read got %d bytes, %v, want EOF", n, err)
		}
	}

	slow := dial()
	if _, err := slow.Write([]byte{8}); err != nil {
		t.Fatal(err)
	}
	removedConns(t, s, 1)
	expectEOF(dial(), 5*time.Second)
	expectEOF(slow, 5*time.Second)
	removedConns(t, s, 0)
}
