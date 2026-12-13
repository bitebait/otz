// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/script"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/textlog"
	"github.com/bitebait/otz/internal/world"
)

type destinationAddrConn struct {
	net.Conn
	local net.Addr
}

func (c destinationAddrConn) LocalAddr() net.Addr { return c.local }

type externalDestinationListener struct{ net.Listener }

func (l externalDestinationListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return destinationAddrConn{Conn: c, local: &net.TCPAddr{IP: net.ParseIP("192.0.2.1"), Port: c.LocalAddr().(*net.TCPAddr).Port}}, nil
}

func TestManagerPortZeroIsDisabled(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.lua")
	if err := os.WriteFile(path, []byte("managerPort = 0"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	logger := textlog.New(textlog.Options{Console: &out})
	manager := server.NewManager(server.Options{Log: logger})
	s := Server{
		Config: cfg, Game: &world.Game{}, Scripts: &script.ScriptManager{},
		Logger: logger, out: newConsole(&out),
	}
	s.bindManager(manager, func(server.Service, int32) { t.Error("registered a disabled service") }, func() {})
	if got := out.String(); got != "> Manager protocol disabled (managerPort = 0).\n" || len(manager.Ports()) != 0 {
		t.Fatalf("ports = %v, log = %q", manager.Ports(), got)
	}
}

func TestManagerOutputReachesExternalDestination860(t *testing.T) {
	for _, shared := range []bool{true, false} {
		t.Run(fmt.Sprintf("shared=%t", shared), func(t *testing.T) {
			env := newReservedEnv(t, "managerPassword='manager-secret-not-logged'\nmanagerLogs=true\nbindOnlyGlobalAddress=true\n")
			d, err := sql.Open("sqlite", env.dbFile)
			if err != nil {
				t.Fatal(err)
			}
			seedAlice(t, d)
			if err = d.Close(); err != nil {
				t.Fatal(err)
			}
			port := env.ports[3]
			if shared {
				port = env.ports[0]
				f, err := os.OpenFile(env.opts.Overrides.ConfigFile, os.O_APPEND|os.O_WRONLY, 0600)
				if err != nil {
					t.Fatal(err)
				}
				_, err = fmt.Fprintf(f, "\nmanagerPort=%d\n", port)
				if err != nil {
					t.Fatal(err)
				}
				if err = f.Close(); err != nil {
					t.Fatal(err)
				}
			}
			env.opts.ForceLoopback = false
			requested := make(map[uint16]netip.AddrPort)
			listen := env.opts.listen
			env.opts.listen = func(a netip.AddrPort) (net.Listener, error) {
				l, err := checkedLoopbackListener(t, listen, a)
				if err != nil {
					return nil, err
				}
				requested[a.Port()] = a
				if shared && int(a.Port()) == port {
					return externalDestinationListener{l}, nil
				}
				return l, nil
			}
			s, done := startRun(t, env)
			t.Cleanup(func() {
				s.Shutdown()
				select {
				case err := <-done:
					if err != nil {
						t.Error(err)
					}
				case <-time.After(10 * time.Second):
					t.Error("shutdown timeout")
				}
			})
			if t.Failed() {
				t.FailNow()
			}
			a := requested[uint16(port)]
			if shared && !a.Addr().IsUnspecified() {
				t.Fatalf("requested shared bind=%v", a)
			}
			if !shared && a.Addr().String() != "127.0.0.1" {
				t.Fatalf("requested dedicated bind=%v", a)
			}
			for _, addr := range s.Services.Addrs() {
				if tcp, ok := addr.(*net.TCPAddr); !ok || !tcp.IP.IsLoopback() {
					t.Fatalf("non-local listener: %v", addr)
				}
			}
			addr := net.JoinHostPort("127.0.0.1", fmt.Sprint(port))
			c, err := testclient.DialManager(addr, 3*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			if shared {
				if err := c.Login("manager-secret-not-logged"); err != nil {
					t.Fatalf("sending the test credentials: %v", err)
				}
			}
			frame, err := c.Recv()
			if shared {
				if (!errors.Is(err, io.EOF) && !isConnReset(err)) || len(frame) != 0 {
					t.Fatalf("external destination: table=%x error=%v", frame, err)
				}
				sessions := make(chan int, 1)
				if !s.Queue.Post(func() { sessions <- reflect.ValueOf(s.manager).Elem().FieldByName("clients").Len() }) {
					t.Fatal("queue rejected session inspection")
				}
				if n := <-sessions; n != 0 {
					t.Fatalf("open sessions after refusal: %d", n)
				}
				logData, err := os.ReadFile(filepath.Join(env.dir, "logs", "admin.log"))
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(string(logData), "forbidden connection attempt") {
					t.Fatalf("Absent refusal of admin.log: %s", logData)
				}
				if strings.Contains(env.out.String(), "manager-secret-not-logged") || strings.Contains(string(logData), "manager-secret-not-logged") {
					t.Fatal("credential appeared in the log")
				}
				rep, err := testclient.Login(addr, testclient.LoginParams{Account: "tester", Password: "pw", Timeout: 3 * time.Second})
				if err != nil || rep.Refusal != nil || len(rep.Chars) == 0 {
					t.Fatalf("shared login: %+v %v", rep, err)
				}
			} else if err != nil || len(frame) == 0 || frame[0] != 4 {
				t.Fatalf("dedicated HELLO=%x: %v", frame, err)
			}
		})
	}
}

// Manager 0xFD crosses the real service and boot VM on dedicated and shared ports.
func TestManagerOutputReachesRegisteredClient860(t *testing.T) {
	for _, shared := range []bool{false, true} {
		t.Run(fmt.Sprintf("shared=%t", shared), func(t *testing.T) {
			env := newReservedEnv(t, "managerPassword='manager-pass'\nmanagerLocalhostOnly=true\nmanagerLogs=false\n")
			port := env.ports[3]
			if shared {
				port = env.ports[0]
				f, err := os.OpenFile(env.opts.Overrides.ConfigFile, os.O_APPEND|os.O_WRONLY, 0600)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = fmt.Fprintf(f, "\nmanagerPort=%d\n", port); err != nil {
					t.Fatal(err)
				}
				if err = f.Close(); err != nil {
					t.Fatal(err)
				}
			}
			s, done := startRun(t, env)
			t.Cleanup(func() {
				s.Shutdown()
				select {
				case err := <-done:
					if err != nil {
						t.Error(err)
					}
				case <-time.After(10 * time.Second):
					t.Error("shutdown timeout")
				}
			})
			c, err := testclient.DialManager(net.JoinHostPort("127.0.0.1", fmt.Sprint(port)), 5*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			frame, err := c.Recv()
			if err != nil || !bytes.Equal(frame, []byte{4, 1, 0, 0, 0, 9, 0, 'T', 'F', 'M', 'A', 'N', 'A', 'G', 'E', 'R'}) {
				t.Fatalf("HELLO %x: %v", frame, err)
			}
			if err := c.Login("manager-pass"); err != nil {
				t.Fatal(err)
			}
			frame, err = c.Recv()
			if err != nil || len(frame) == 0 || frame[0] != 8 {
				t.Fatalf("login %x: %v", frame, err)
			}
			script := "std.clog('manager-output')"
			msg := binary.LittleEndian.AppendUint16([]byte{5}, uint16(len(script)))
			if err := c.Raw(append(msg, script...)...); err != nil {
				t.Fatal(err)
			}
			frame, err = c.Recv()
			if err != nil || len(frame) < 4 || frame[0] != 7 {
				t.Fatalf("OUTPUT/SUCCESS %x: %v", frame, err)
			}
			n := int(binary.LittleEndian.Uint16(frame[1:3]))
			if len(frame) != 3+n+1 || !bytes.Contains(frame[3:3+n], []byte("manager-output")) || frame[3+n] != 2 {
				t.Fatalf("OUTPUT/SUCCESS in the same table: %x", frame)
			}
		})
	}
}

// reentrantSink simulates a full 0xFD write queue. Output logs a warning that
// reenters managerOutput on the same stack.
type reentrantSink struct {
	s        *Server
	got      []string
	depth    int
	maxDepth int
}

func (f *reentrantSink) Output(line string) {
	f.depth++
	f.maxDepth = max(f.maxDepth, f.depth)
	f.got = append(f.got, line)
	if line == "line\n" {
		f.s.managerOutput("queue full warning\n")
	}
	f.depth--
}

func (f *reentrantSink) Shutdown() {}

// On the queue, OUTPUT goes straight to the buffer. The nested line arrives later
// through Post, preventing recursive Output calls.
func TestManagerOutputQueuesNestedWarnings(t *testing.T) {
	q := dispatch.New(dispatch.Options{})
	s := &Server{Queue: q}
	sink := &reentrantSink{s: s}
	s.manager = sink

	done := make(chan struct{})
	go func() { defer close(done); q.Run() }()
	q.Post(func() { s.managerOutput("line\n") })
	q.Post(q.Shutdown)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("queue not finished")
	}

	if want := []string{"line\n", "queue full warning\n"}; !slices.Equal(sink.got, want) {
		t.Fatalf("Output received %q, want %q", sink.got, want)
	}
	if sink.maxDepth != 1 {
		t.Fatalf("Output reentered: depth %d", sink.maxDepth)
	}
}

// Effective bind ports are u16. managerPort 7171 + 65536 shares login's port;
// otherwise 0xFD would bind only to loopback first and login would inherit it.
func TestManagerPortSharedUsesEffectiveUint16Port(t *testing.T) {
	load := func(t *testing.T, body string) *config.Config {
		t.Helper()
		path := filepath.Join(t.TempDir(), "config.lua")
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := config.LoadWith(path, config.Overrides{})
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	cfg := load(t, "loginPort = 7171\ngamePort = 7172\nstatusPort = 7171\nmanagerPort = 72707\n")
	if mp := uint16(cfg.Number(config.ManagerPort)); !managerPortShared(cfg, mp) {
		t.Fatalf("managerPort 72707 (u16 %d) should share the login port 7171", mp)
	}
	cfg = load(t, "loginPort = 7171\ngamePort = 7172\nstatusPort = 7171\nmanagerPort = 7171\n")
	if !managerPortShared(cfg, uint16(cfg.Number(config.ManagerPort))) {
		t.Fatal("managerPort equal to login should be shared")
	}
	cfg = load(t, "loginPort = 7171\ngamePort = 7172\nstatusPort = 7171\nmanagerPort = 7173\n")
	if managerPortShared(cfg, uint16(cfg.Number(config.ManagerPort))) {
		t.Fatal("managerPort 7173 is dedicated")
	}
}

func TestLoginHistorySurvivesConfigReloadAndUsesUpdatedTimeout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.lua")
	writeConfig := func(contents string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeConfig("loginTries = 1\nloginTimeout = 0\n")
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	holder := config.NewHolder(cfg)
	now := time.Unix(1_700_000_000, 0)
	m := server.NewManager(server.Options{
		Now:        func() time.Time { return now },
		LimitsFunc: func() server.Limits { return loginLimits(holder.Load()) },
	})

	const originalIP, otherIP = 1, 2
	m.AddAttempt(originalIP, 1, false)
	m.AddAttempt(originalIP, 1, false)
	now = now.Add(61 * time.Minute)
	m.AddAttempt(otherIP, 1, false) // Trigger disposal before reload.
	if m.IsDisabled(originalIP, 2) {
		t.Fatal("loginTimeout of zero should allow login")
	}

	writeConfig("loginTries = 1\nloginTimeout = 7200999\n")
	reloaded, err := holder.Load().Reload()
	if err != nil {
		t.Fatal(err)
	}
	holder.Store(reloaded)
	if !m.IsDisabled(originalIP, 2) {
		t.Fatal("reload to 2h should use previous failures")
	}
	now = now.Add(59 * time.Minute)
	if m.IsDisabled(originalIP, 2) {
		t.Fatal("7200999 ms should expire in 7200 whole seconds")
	}
}
