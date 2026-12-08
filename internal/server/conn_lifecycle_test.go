// SPDX-License-Identifier: GPL-3.0-or-later

package server_test

import (
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/protogame"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/world"
)

const connectionEventTimeout = 3 * time.Second

// Block a socket write without depending on TCP buffer sizes.
type blockingWriteSocket struct {
	net.Conn
	blockNext atomic.Bool
	writing   chan struct{}
	allow     chan struct{}
	closed    chan struct{}
	closeOnce sync.Once
	reading   chan struct{}
	readErr   chan error
}

type blockingWriteListener struct {
	net.Listener
	sockets chan<- *blockingWriteSocket
}

func startWithBlockingWriteListener(t *testing.T, opts server.Options, svc server.Service) (string, <-chan *blockingWriteSocket) {
	t.Helper()
	sockets := make(chan *blockingWriteSocket, 2)
	opts.WriteTimeout = time.Minute
	opts.StopGrace = 100 * time.Millisecond
	opts.Listen = func(netip.AddrPort) (net.Listener, error) {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		return blockingWriteListener{Listener: l, sockets: sockets}, nil
	}
	m := server.NewManager(opts)
	t.Cleanup(func() { m.Stop(); m.Wait() })
	if err := m.AddLoopback(svc, 7172); err != nil {
		t.Fatal(err)
	}
	addrs := m.Addrs()
	if len(addrs) != 1 {
		t.Fatalf("listeners loopback: %v", addrs)
	}
	return addrs[0].String(), sockets
}

func awaitConnectionEvent[T any](t *testing.T, ch <-chan T, action string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(connectionEventTimeout):
		t.Fatalf("timed out: %s", action)
		var zero T
		return zero
	}
}

func sendConnectionPayload(t *testing.T, c *server.Conn, payload string) {
	t.Helper()
	out := netmsg.GetOutputMessage()
	out.PutStringRaw(payload)
	if !c.Send(out) {
		t.Fatalf("Send refused %q", payload)
	}
}

type sessionLoginStore struct{ protogame.LoginStore }

// The real dispatcher owns all simulated client transitions.
type sessionBindingRecorder struct {
	protogame.GameCommands
	current  world.GameClient
	logins   chan world.GameClient
	detaches chan world.SessionClient
	pings    chan world.GameClient
}

func TestConn_ReleaseBeforeDrain(t *testing.T) {
	q := dispatch.New(dispatch.Options{})
	qDone := make(chan struct{})
	go func() {
		q.Run()
		close(qDone)
	}()
	t.Cleanup(func() {
		q.Shutdown()
		awaitConnectionEvent(t, qDone, "close dispatcher")
	})

	binding := &sessionBindingRecorder{
		logins: make(chan world.GameClient, 2), detaches: make(chan world.SessionClient, 4), pings: make(chan world.GameClient, 1),
	}
	status := world.NewStatusBoard()
	status.SetState(world.GAMESTATE_NORMAL)
	game := protogame.New(protogame.Deps{
		Queue: q, Cmds: binding, Status: status, Store: sessionLoginStore{},
		Config: config.NewHolder(&config.Config{}), RSA: netmsg.DefaultRSA(),
	})
	svc := game.Service()
	newSession := svc.New
	conns := make(chan *server.Conn, 2)
	svc.New = func(c *server.Conn) server.Protocol {
		conns <- c
		return newSession(c)
	}
	addr, sockets := startWithBlockingWriteListener(t, server.Options{}, svc)
	login := func() *testclient.Game {
		t.Helper()
		client, err := testclient.DialGame(addr, testclient.GameParams{
			Account: "tester", Character: "Alice", Password: "pw", Timeout: connectionEventTimeout,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = client.Close() })
		return client
	}

	first := login()
	old := awaitConnectionEvent(t, conns, "old connection")
	socket := awaitConnectionEvent(t, sockets, "old socket")
	oldClient := awaitConnectionEvent(t, binding.logins, "first login")
	socket.blockNext.Store(true)
	sendConnectionPayload(t, old, "em voo")
	awaitConnectionEvent(t, socket.writing, "old write blocked")

	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if err := awaitConnectionEvent(t, socket.readErr, "remote EOF"); !errors.Is(err, io.EOF) {
		t.Fatalf("old read: %v", err)
	}
	if detached := awaitConnectionEvent(t, binding.detaches, "release the binding before draining"); detached != oldClient {
		t.Fatal("the dispatcher released other binding")
	}
	select {
	case <-old.Done():
		t.Fatal("written the stopped pending be before the relogin")
	default:
	}

	next := login()
	replacement := awaitConnectionEvent(t, binding.logins, "relogin")
	if replacement == nil || replacement == oldClient {
		t.Fatal("relogin did not take the released binding")
	}
	close(socket.allow)
	awaitConnectionEvent(t, old.Done(), "end of the old socket")
	if err := next.Ping(); err != nil {
		t.Fatal(err)
	}
	if got := awaitConnectionEvent(t, binding.pings, "ping of the replacement session"); got != replacement {
		t.Fatal("old shutdown removed the replacement binding")
	}
}

type rawConnectionProtocol struct {
	server.Protocol
}

func openRawConnection(t *testing.T, opts server.Options) (*server.Conn, *blockingWriteSocket, net.Conn) {
	t.Helper()
	connected := make(chan *server.Conn, 1)
	addr, sockets := startWithBlockingWriteListener(t, opts, server.Service{
		ID: 1, SingleSocket: true, Name: "M5 Core",
		New: func(c *server.Conn) server.Protocol {
			connected <- c
			return rawConnectionProtocol{}
		},
	})
	client, err := net.DialTimeout("tcp4", addr, connectionEventTimeout)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	c := awaitConnectionEvent(t, connected, "connection")
	s := awaitConnectionEvent(t, sockets, "socket")
	awaitConnectionEvent(t, s.reading, "read pending")
	return c, s, client
}

func readConnectionToEOF(t *testing.T, client net.Conn) string {
	t.Helper()
	if err := client.SetReadDeadline(time.Now().Add(connectionEventTimeout)); err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(client)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestConn_ReadTimeout(t *testing.T) {
	for _, requested := range []bool{false, true} {
		name := "deadline expired"
		if requested {
			name = "close requested"
		}
		t.Run(name, func(t *testing.T) {
			c, socket, client := openRawConnection(t, server.Options{})
			socket.blockNext.Store(true)
			sendConnectionPayload(t, c, "last reply")
			awaitConnectionEvent(t, socket.writing, "write in flight")
			sendConnectionPayload(t, c, " and queued frame")

			var want string
			if requested {
				c.Close()
				want = "last reply and queued frame"
			} else if err := socket.SetReadDeadline(time.Now()); err != nil {
				t.Fatal(err)
			}
			if err := awaitConnectionEvent(t, socket.readErr, "read deadline"); !errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatalf("read did not expire: %v", err)
			}
			if requested {
				close(socket.allow)
			} else {
				awaitConnectionEvent(t, c.Done(), "read deadline stops the write")
			}
			if got := readConnectionToEOF(t, client); got != want {
				t.Fatalf("reply %q, expected %q", got, want)
			}
			awaitConnectionEvent(t, c.Done(), "connection close")
		})
	}
}

func TestConn_ExpiresQueuedFrames(t *testing.T) {
	start := time.Now()
	var elapsed atomic.Int64
	c, socket, client := openRawConnection(t, server.Options{
		WriteQueue: 8, Now: func() time.Time { return start.Add(time.Duration(elapsed.Load())) },
	})
	socket.blockNext.Store(true)
	sendConnectionPayload(t, c, "em voo;")
	awaitConnectionEvent(t, socket.writing, "write in flight")
	sendConnectionPayload(t, c, "vencido;")
	elapsed.Store(int64(time.Second))
	sendConnectionPayload(t, c, "no limite;")
	elapsed.Store(int64(5 * time.Second))
	sendConnectionPayload(t, c, "recente A;")
	elapsed.Store(int64(11 * time.Second))
	sendConnectionPayload(t, c, "recente B;")

	c.Close()
	close(socket.allow)
	const want = "em voo;no limite;recente A;recente B;"
	if got := readConnectionToEOF(t, client); got != want {
		t.Fatalf("reply %q, expected %q", got, want)
	}
	awaitConnectionEvent(t, c.Done(), "connection close")
}
