// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"net"
	"os"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
)

// servedConn answers one server ping, then reports a read deadline.
// The bubble clock can pass the server's read deadline without a wall wait.
type servedConn struct {
	mu     sync.Mutex
	reads  int
	writes int
	last   time.Time
	origin time.Time
}

func (c *servedConn) Read(b []byte) (int, error) {
	c.mu.Lock()
	c.reads++
	first := c.reads == 1
	c.last = time.Now()
	c.mu.Unlock()
	if first {
		copy(b, []byte{1, 0, 0x1E})
		return 3, nil
	}
	return 0, os.ErrDeadlineExceeded
}

func (c *servedConn) Write(b []byte) (int, error) {
	c.mu.Lock()
	c.writes++
	c.mu.Unlock()
	return len(b), nil
}

func (c *servedConn) Close() error                     { return nil }
func (c *servedConn) LocalAddr() net.Addr              { return servedAddr{} }
func (c *servedConn) RemoteAddr() net.Addr             { return servedAddr{} }
func (c *servedConn) SetDeadline(time.Time) error      { return nil }
func (c *servedConn) SetReadDeadline(time.Time) error  { return nil }
func (c *servedConn) SetWriteDeadline(time.Time) error { return nil }

type servedAddr struct{}

func (servedAddr) Network() string { return "tcp" }
func (servedAddr) String() string  { return "127.0.0.1:9" }

func (c *servedConn) snapshot() (reads, writes int, last time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reads, c.writes, c.last
}

func TestCloserMonsterIsChosenOverAnEarlierID(t *testing.T) {
	const far = uint32(1<<30 | 1)
	const near = uint32(1<<30 | 2)
	here := position.Position{X: 100, Y: 100, Z: 7}
	view := &testclient.View{
		Pos: here,
		Creatures: map[uint32]*testclient.Creature{
			far:  {Name: "Lab Rat", Health: 80},
			near: {Name: "Lab Rat", Health: 80},
		},
		CreaturePos: map[uint32]position.Position{
			far:  {X: 104, Y: 100, Z: 7},
			near: {X: 101, Y: 100, Z: 7},
		},
	}
	if got := nearestNamedMonster(view, "Lab Rat"); got != near {
		t.Fatalf("closest monster %d, want %d", got, near)
	}
	if got := visibleTarget(view, "Lab Rat"); got != far {
		t.Fatalf("lowest id %d, want %d", got, far)
	}
	view.Creatures[near].Health = 0
	if got := nearestNamedMonster(view, "Lab Rat"); got != far {
		t.Fatalf("dead neighbor left %d, want %d", got, far)
	}
	view.Creatures[near].Health = 80
	view.CreaturePos[near] = position.Position{X: 109, Y: 100, Z: 7}
	if got := nearestNamedMonster(view, "Lab Rat"); got != far {
		t.Fatalf("off-screen neighbor left %d, want %d", got, far)
	}
	p := &realPlayer{r: &realisticRun{target: "lab rat"}, game: &testclient.Game{V: view}}
	view.CreaturePos[near] = position.Position{X: 101, Y: 100, Z: 7}
	if got := p.xlogTarget(); got != near {
		t.Fatalf("exit target %d, want %d", got, near)
	}
}

func TestLivePartnerIsServicedWhileAdmissionWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		p := realisticFixturePlayer(t, "", account{}, nil)
		p.r.pacer.ctx = ctx
		conn := &servedConn{origin: time.Now()}
		peer := &realPlayer{r: p.r, game: testclient.SessionConn(conn, time.Second)}
		p.partner = peer
		done := make(chan struct{})
		go func() {
			defer close(done)
			p.login()
		}()
		synctest.Wait()
		// The grant stays withheld past the server read deadline.
		time.Sleep(31 * time.Second)
		synctest.Wait()
		reads, writes, last := conn.snapshot()
		if reads < 2 || writes < 1 || last.Sub(conn.origin) < 30*time.Second {
			t.Fatalf("partner idle while admission waited: reads=%d writes=%d idle=%s", reads, writes, last.Sub(conn.origin))
		}
		cancel()
		synctest.Wait()
		<-done
		if peer.broken || peer.game == nil {
			t.Fatal("servicing the partner closed its session")
		}
	})
}
