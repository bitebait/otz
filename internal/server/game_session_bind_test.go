// SPDX-License-Identifier: GPL-3.0-or-later

package server_test

import (
	"errors"
	"io"
	"log/slog"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/protogame"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/world"
)

type holdPoster struct {
	refuse bool
	posts  int
	task   dispatch.Task
}

func (p *holdPoster) Post(task dispatch.Task) bool {
	p.posts++
	if p.refuse {
		return false
	}
	p.task = task
	return true
}

type touchConn struct {
	touches atomic.Int32
}

func (c *touchConn) hit() { c.touches.Add(1) }

func (c *touchConn) Read([]byte) (int, error)         { c.hit(); return 0, io.EOF }
func (c *touchConn) Write(p []byte) (int, error)      { c.hit(); return len(p), nil }
func (c *touchConn) Close() error                     { c.hit(); return nil }
func (c *touchConn) LocalAddr() net.Addr              { return tcpAddr(1) }
func (c *touchConn) RemoteAddr() net.Addr             { return tcpAddr(2) }
func (c *touchConn) SetDeadline(time.Time) error      { c.hit(); return nil }
func (c *touchConn) SetReadDeadline(time.Time) error  { c.hit(); return nil }
func (c *touchConn) SetWriteDeadline(time.Time) error { c.hit(); return nil }

func tcpAddr(port int) net.Addr {
	return &net.TCPAddr{IP: net.IPv4(192, 0, 2, 10), Port: port}
}

type idleClient struct{}

func (idleClient) Accept(uint32, bool)            {}
func (idleClient) DisconnectClient(uint8, string) {}
func (idleClient) Disconnect()                    {}
func (idleClient) SendPing()                      {}
func (idleClient) SendReLoginWindow()             {}
func (idleClient) SendWaitingList(uint32, uint8)  {}

func startGameQueue(t *testing.T) (*world.Game, *dispatch.Queue) {
	t.Helper()
	logger := slog.New(slog.DiscardHandler)
	g := world.NewGame(nil, logger)
	q := dispatch.New(dispatch.Options{Logger: logger})
	g.Attach(q)
	go q.Run()
	t.Cleanup(q.Shutdown)
	return g, q
}

func postOnQueue(t *testing.T, q *dispatch.Queue, fn func() error) {
	t.Helper()
	errc := make(chan error, 1)
	if !q.Post(func() { errc <- fn() }) {
		t.Fatal("queue rejected the task")
	}
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
}

func openPublicTicket(t *testing.T, g *world.Game, q *dispatch.Queue, now time.Time) uint64 {
	t.Helper()
	var id uint64
	postOnQueue(t, q, func() error {
		if err := g.EnableAdmissionBarrier("boot-a", func() time.Time { return now }); err != nil {
			return err
		}
		status := g.ApplyAdmissionControl(world.AdmissionControl{Op: "open", Boot: "boot-a", Epoch: 1})
		if status.Err != nil {
			return status.Err
		}
		if !status.OK {
			return errors.New("admission fence did not open")
		}
		var err error
		id, err = g.OpenUnboundAdmissionTicket(false)
		return err
	})
	if id == 0 {
		t.Fatal("ticket id is zero")
	}
	return id
}

func TestGameSession_AdmissionBind(t *testing.T) {
	fixed := time.Unix(1_700_000_000, 0).UTC()
	cases := []struct {
		name        string
		withTicket  bool
		finishFirst bool
		refusePost  bool
		skipGame    bool
		swapTicket  bool
		wantSession bool
		wantPosts   int
		wantBound   bool
	}{
		{name: "binds the captured ticket", withTicket: true, swapTicket: true, wantSession: true, wantPosts: 1, wantBound: true},
		{name: "rejected post returns a nil protocol", withTicket: true, refusePost: true, wantPosts: 1},
		{name: "finish before bind does not publish", withTicket: true, finishFirst: true, wantSession: true, wantPosts: 1},
		{name: "zero ticket does not post", refusePost: true, wantSession: true},
		{name: "missing game returns a nil protocol", withTicket: true, skipGame: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g, q := startGameQueue(t)
			var ticketID uint64
			if tc.withTicket {
				ticketID = openPublicTicket(t, g, q, fixed)
			}
			if tc.finishFirst {
				postOnQueue(t, q, func() error {
					return g.FinishAdmissionTicket(ticketID, persist.WorldSaveCommitted, false)
				})
			}
			touch := &touchConn{}
			m := server.NewManager(server.Options{})
			t.Cleanup(func() { m.Stop(); m.Wait() })
			conn := server.NewConnWithTicket(m, touch, ticketID)
			poster := &holdPoster{refuse: tc.refusePost}
			var game *world.Game
			if !tc.skipGame {
				game = g
			}
			protocol := protogame.New(protogame.Deps{Queue: poster, Game: game}).Service().New(conn)
			if poster.posts != tc.wantPosts {
				t.Fatalf("posts = %d, want %d", poster.posts, tc.wantPosts)
			}
			var session *protogame.Session
			if tc.wantSession {
				if protocol == nil {
					t.Fatal("protocol interface is nil")
				}
				var ok bool
				session, ok = protocol.(*protogame.Session)
				if !ok || session == nil {
					t.Fatalf("protocol %T", protocol)
				}
			} else if protocol != nil {
				t.Fatal("protocol interface is not nil")
			}
			if poster.task == nil {
				return
			}
			if tc.swapTicket {
				server.SetConnTicket(conn, ticketID+50)
			}
			touch.touches.Store(0)
			postOnQueue(t, q, func() error {
				poster.task()
				return nil
			})
			if got := touch.touches.Load(); got != 0 {
				t.Fatalf("socket operations = %d", got)
			}
			postOnQueue(t, q, func() error {
				if g.AdmissionTicketPublished(ticketID) {
					return errors.New("ticket was published")
				}
				err := g.BindAdmissionClient(ticketID, session)
				if tc.wantBound {
					if err != nil {
						return err
					}
					if err = g.BindAdmissionClient(ticketID, &idleClient{}); err == nil {
						return errors.New("a second client bound the ticket")
					}
					return nil
				}
				if err == nil {
					return errors.New("bind succeeded after finish")
				}
				return nil
			})
		})
	}
}
