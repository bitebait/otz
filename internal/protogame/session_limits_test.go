// SPDX-License-Identifier: GPL-3.0-or-later

package protogame

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/textlog"
	"github.com/bitebait/otz/internal/world"
)

type sessionLimitQueue chan dispatch.Task

func (q sessionLimitQueue) Post(task dispatch.Task) bool {
	q <- task
	return true
}

type sessionLimitCommands struct {
	GameCommands
	moves []position.Direction
	pings int
}

func (c *sessionLimitCommands) PlayerReceivePing(uint32) { c.pings++ }
func (c *sessionLimitCommands) PlayerMove(_ uint32, dir position.Direction) {
	c.moves = append(c.moves, dir)
}

type sessionLimitConn struct{ net.Conn }

func (sessionLimitConn) RemoteAddr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1234}
}

type sessionLimitListener struct {
	conn   net.Conn
	closed chan struct{}
}

func (l *sessionLimitListener) Accept() (net.Conn, error) {
	if c := l.conn; c != nil {
		l.conn = nil
		return c, nil
	}
	<-l.closed
	return nil, net.ErrClosed
}

func (l *sessionLimitListener) Close() error { close(l.closed); return nil }
func (*sessionLimitListener) Addr() net.Addr { return &net.TCPAddr{} }

type sessionLimitProtocol struct{ *Session }

func (sessionLimitProtocol) OnConnect(*server.Conn)                                  {}
func (sessionLimitProtocol) OnRecvFirstMessage(*server.Conn, *netmsg.NetworkMessage) {}

func sessionForLimits(t *testing.T, queue Poster, cmds GameCommands, lg *textlog.Logger) (*Session, net.Conn) {
	t.Helper()
	peer, conn := net.Pipe()
	listener := &sessionLimitListener{conn: sessionLimitConn{conn}, closed: make(chan struct{})}
	manager := server.NewManager(server.Options{
		Log:    lg,
		Listen: func(netip.AddrPort) (net.Listener, error) { return listener, nil },
	})
	t.Cleanup(func() {
		_ = peer.Close()
		manager.Stop()
		manager.Wait()
	})

	game := New(Deps{Queue: queue, Cmds: cmds, Status: world.NewStatusBoard()})
	created := make(chan *Session, 1)
	service := game.Service()
	service.New = func(conn *server.Conn) server.Protocol {
		session := game.newSession(conn)
		session.charName = "Hero"
		session.accepted.Store(true)
		created <- session
		return sessionLimitProtocol{session}
	}
	if err := manager.Add(service, 7172, []netip.Addr{netip.MustParseAddr("127.0.0.1")}); err != nil {
		t.Fatal(err)
	}
	return <-created, peer
}

func sessionLimitLogger(t *testing.T) (*textlog.Logger, string) {
	t.Helper()
	dir := t.TempDir()
	logger := textlog.New(textlog.Options{LogsDir: dir + string(os.PathSeparator), Console: io.Discard})
	t.Cleanup(logger.Close)
	if err := logger.Open(); err != nil {
		t.Fatal(err)
	}
	return logger, dir
}

func sessionLimitSay(size int) []byte {
	packet := binary.LittleEndian.AppendUint16([]byte{0x96, byte(enums.SPEAK_SAY)}, uint16(size))
	return append(packet, strings.Repeat("x", size)...)
}

func TestSessionLimitOversizedSay(t *testing.T) {
	for _, tc := range []struct {
		name   string
		viewer bool
	}{
		{name: "player"},
		{name: "viewer", viewer: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				log, dir := sessionLimitLogger(t)
				queue := make(sessionLimitQueue, 32)
				owner, peer := sessionForLimits(t, queue, nil, log)
				sender := owner
				noticeName := "Hero"
				if tc.viewer {
					sender, peer = sessionForLimits(t, queue, nil, log)
					sender.viewer.Store(true)
					noticeName = "Cast viewer of Hero (127.0.0.1:1234)"
				}

				packet := sessionLimitSay(256)
				frame := binary.LittleEndian.AppendUint16(nil, uint16(len(packet)))
				frame = append(frame, packet...)
				burst := append([]byte{1, 0, ProtocolID}, bytes.Repeat(frame, 1_000)...)
				if _, err := peer.Write(burst); !errors.Is(err, io.ErrClosedPipe) {
					t.Fatalf("writing oversized speech: got %v, want closed pipe", err)
				}
				<-sender.conn.Done()
				if sender.oversizedSays != 8 {
					t.Fatalf("processed %d oversized messages, want 8", sender.oversizedSays)
				}
				if tc.viewer && owner.Closing() {
					t.Fatal("closing the viewer also closed the cast owner")
				}
				checkSingleLogLine(t, filepath.Join(dir, "bots", "Hero.log"),
					"Attempt to send message with size 256 - client is limited to 255 characters.")
				checkSingleLogLine(t, filepath.Join(dir, "admin.log"),
					"(Notice - "+parsePacketLogSource+") PLAYER: "+noticeName+" disconnected after 8 oversized messages")
				if len(queue) != 1 {
					t.Fatalf("posted %d tasks, want only the session release", len(queue))
				}
			})
		})
	}
}

func checkSingleLogLine(t *testing.T, path, want string) {
	t.Helper()
	log, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Split(strings.TrimSpace(string(log)), "\n"); len(lines) != 1 || !strings.Contains(lines[0], want) {
		t.Fatalf("log %s = %q, want one line containing %q", filepath.Base(path), log, want)
	}
}

func TestSessionLimitAccepts255ByteSay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log, dir := sessionLimitLogger(t)
		queue := make(sessionLimitQueue, 32)
		session, _ := sessionForLimits(t, queue, nil, log)
		parsePostAcceptTestPacket(session, sessionLimitSay(255))
		if session.Closing() || len(queue) != 1 {
			t.Fatalf("valid speech: closing=%t, queued=%d", session.Closing(), len(queue))
		}
		if _, err := os.Stat(filepath.Join(dir, "bots", "Hero.log")); !os.IsNotExist(err) {
			t.Fatalf("bot log for valid speech: stat error = %v", err)
		}
	})
}

func TestSessionLimitReaderBackpressure(t *testing.T) {
	const pingCount = 10_000
	for _, tc := range []struct {
		name       string
		drain      bool
		wantQueued int
		wantPings  int
	}{
		{name: "drain", drain: true, wantQueued: 32, wantPings: pingCount},
		// Closing queues the release without taking a gameplay slot.
		{name: "close", wantQueued: 33, wantPings: 32},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				queue := make(sessionLimitQueue, 64)
				cmds := &sessionLimitCommands{}
				session, _ := sessionForLimits(t, queue, cmds, nil)
				readerDone := make(chan struct{})
				go func() {
					defer close(readerDone)
					ping := netmsg.NewNetworkMessage()
					ping.BodyBuffer()[0] = 0x1E
					for range pingCount {
						ping.SetReceived(1)
						session.ParsePacket(session.conn, ping)
						if session.Closing() {
							return
						}
					}
				}()

				synctest.Wait()
				if len(queue) != 32 || len(session.inflight) != 32 {
					t.Fatalf("queued=%d, in flight=%d, want 32 each", len(queue), len(session.inflight))
				}
				select {
				case <-readerDone:
					t.Fatal("reader returned while the queue was full")
				default:
				}

				if tc.drain {
					(<-queue)()
				} else {
					session.conn.Close()
					<-readerDone
				}

				synctest.Wait()
				if len(queue) != tc.wantQueued || len(session.inflight) != 32 {
					t.Fatalf("after %s: queued=%d, in flight=%d, want %d and 32",
						tc.name, len(queue), len(session.inflight), tc.wantQueued)
				}
				for cmds.pings < tc.wantPings {
					(<-queue)()
				}
				<-readerDone
				if cmds.pings != tc.wantPings {
					t.Fatalf("processed %d pings, want %d", cmds.pings, tc.wantPings)
				}
				if len(session.inflight) != 0 {
					t.Fatalf("slots still reserved: %d", len(session.inflight))
				}
			})
		})
	}
}

func TestSessionLimitExpiredTaskReleasesSlot(t *testing.T) {
	for _, tc := range []struct {
		name  string
		flush bool
	}{
		{name: "normal"},
		{name: "shutdown", flush: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				queue := dispatch.New(dispatch.Options{})
				session, _ := sessionForLimits(t, queue, nil, nil)
				var ran, ranBeforeSave bool
				shutdown := func() {
					queue.Shutdown()
					ranBeforeSave = ran
				}
				if tc.flush && !queue.Post(shutdown) {
					t.Fatal("could not queue shutdown before the timed task")
				}
				session.postTimed(func() { ran = true })
				if !tc.flush {
					if !queue.Post(shutdown) {
						t.Fatal("could not queue shutdown after the timed task")
					}
					queue.Stop()
				}
				time.Sleep(dispatch.TaskExpiration + time.Nanosecond)
				queue.Run()
				if ran != tc.flush || ranBeforeSave != tc.flush {
					t.Fatalf("expired task ran=%t, ran before save=%t, want %t for both", ran, ranBeforeSave, tc.flush)
				}
				if len(session.inflight) != 0 {
					t.Fatal("expired task kept its slot")
				}
			})
		})
	}
}

func TestSessionLimitPreservesMoveOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue := make(sessionLimitQueue, 128)
		cmds := &sessionLimitCommands{}
		session, _ := sessionForLimits(t, queue, cmds, nil)
		want := make([]position.Direction, 100)
		for i := range want {
			want[i] = position.Direction((i + i/4) % 4)
		}
		readerDone := make(chan struct{})
		go func() {
			defer close(readerDone)
			for _, direction := range want {
				parsePostAcceptTestPacket(session, []byte{0x65 + byte(direction)})
			}
		}()
		synctest.Wait()
		if len(queue) != 32 {
			t.Fatalf("queued=%d, want 32 before draining", len(queue))
		}
		for range want {
			(<-queue)()
		}
		<-readerDone
		if !slices.Equal(cmds.moves, want) {
			t.Fatalf("moves = %v, want %v", cmds.moves, want)
		}
	})
}
