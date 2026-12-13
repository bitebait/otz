// SPDX-License-Identifier: GPL-3.0-or-later

package testclient

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"syscall"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

// GameParams names the account, character, and dial options for a game session.
type GameParams struct {
	Account, Password, Character string
	GM                           bool
	Version                      uint16 // Defaults to 860.
	OS                           uint16 // Defaults to 2 (Windows).
	Items                        ItemInfo
	LocalIP                      net.IP // Optional loopback source address.
	NoPong                       bool   // Suppress pong replies to exercise the server timeout.
	Timeout                      time.Duration
	// OnFrameRead, when set, runs after a frame decodes.
	// wireBytes is this read's length prefix plus its payload.
	// events is valid only for the call and must not be retained.
	OnFrameRead func(wireBytes uint16, events []Event)
}

// Game is owned by one goroutine.
type Game struct {
	w        *wire
	p        GameParams
	pending  []Event // Unread events from the last Wait.
	V        *View
	Hist     []Event
	Closed   bool
	seenOp   bool
	lastOp   byte
	lastOpAt time.Time
}

// DialGame reads the 0x1F challenge before sending its request.
func DialGame(addr string, p GameParams) (*Game, error) {
	return DialGameContext(context.Background(), addr, p)
}

// SessionConn is a session on a connection the caller already owns.
// One goroutine reads and writes it.
func SessionConn(conn net.Conn, timeout time.Duration) *Game {
	return SessionWith(conn, GameParams{Timeout: timeout})
}

// SessionWith is a session on a connection the caller already owns.
// One goroutine reads and writes it. A non-positive timeout uses DefaultTimeout.
func SessionWith(conn net.Conn, p GameParams) *Game {
	if p.Timeout <= 0 {
		p.Timeout = DefaultTimeout
	}
	return &Game{w: &wire{nc: conn, timeout: p.Timeout}, p: p, V: newView()}
}

// DialGameContext uses ctx through the login write. The returned session uses p.Timeout.
// Interruption returns ctx.Err() directly. Transport and protocol errors retain their causes.
func DialGameContext(ctx context.Context, addr string, p GameParams) (game *Game, err error) {
	w, err := dialFrom(ctx, addr, p.Timeout, p.LocalIP)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = w.Close() })
	defer func() {
		stop()
		if ctxErr := ctx.Err(); ctxErr != nil && (err == nil || errors.Is(err, net.ErrClosed)) {
			game, err = nil, ctxErr
		}
		if err != nil {
			_ = w.Close()
		}
	}()
	g := &Game{w: w, p: p, V: newView()}
	if g.p.Version == 0 {
		g.p.Version = 860
	}
	if g.p.OS == 0 {
		g.p.OS = 2
	}
	ch, err := w.readFrame()
	if err != nil {
		return nil, fmt.Errorf("lendo o desafio: %w", err)
	}
	if len(ch) != 6 || ch[0] != 0x1F {
		return nil, fmt.Errorf("testclient: desafio inesperado: % x", ch)
	}
	g.Hist = append(g.Hist, Event{Op: 0x1F})
	w.key = defaultKey
	var gm byte
	if g.p.GM {
		gm = 1
	}
	blk, err := rsaBlock(w.key, []byte{gm}, g.p.Account, g.p.Character, g.p.Password)
	if err != nil {
		return nil, err
	}
	pkt := []byte{0x0A, byte(g.p.OS), byte(g.p.OS >> 8), byte(g.p.Version), byte(g.p.Version >> 8)}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := w.writeRaw(append(pkt, blk...)); err != nil {
		return nil, err
	}
	w.xtea = true
	return g, nil
}

// Close closes the game socket.
func (g *Game) Close() error { return g.w.Close() }

// LastInput reports the last opcode applied to the view and when that frame was read.
func (g *Game) LastInput() (byte, time.Time, bool) {
	if g == nil || !g.seenOp {
		return 0, time.Time{}, false
	}
	return g.lastOp, g.lastOpAt, true
}

// LocalPort reports the local TCP port of the session socket.
func (g *Game) LocalPort() int {
	if g == nil || g.w == nil || g.w.nc == nil || g.w.nc.LocalAddr() == nil {
		return 0
	}
	tcp, ok := g.w.nc.LocalAddr().(*net.TCPAddr)
	if !ok || tcp == nil {
		return 0
	}
	return tcp.Port
}

// ErrReadTimeout reports an elapsed game read or wait deadline.
var ErrReadTimeout = errors.New("testclient: read timed out")

// Recv serves any unread events before reading the next frame.
func (g *Game) Recv() ([]Event, error) {
	return g.recvWithin(g.w.timeout)
}

// RecvFor reads events until the given deadline.
func (g *Game) RecvFor(timeout time.Duration) ([]Event, error) { return g.recvWithin(timeout) }

func (g *Game) recvWithin(timeout time.Duration) ([]Event, error) {
	if len(g.pending) != 0 {
		evs := g.pending
		g.pending = nil
		return evs, nil
	}
	return g.readSocket(timeout)
}

// Unread keeps events ahead of the next receive.
// They are returned even when the deadline has already passed, and the
// socket is left unread. A frame that is only in the socket is not kept.
func (g *Game) Unread(events []Event) {
	if g == nil || len(events) == 0 {
		return
	}
	g.pending = append(g.pending, append([]Event(nil), events...)...)
}

// Service reads one frame while another session of the same pair is busy.
// The server closes a game connection that never answers a ping, and the
// events stay queued so the owner still sees them.
func (g *Game) Service(timeout time.Duration) error {
	evs, err := g.readSocket(timeout)
	if len(evs) > 0 {
		g.pending = append(g.pending, evs...)
	}
	return err
}

func (g *Game) readSocket(timeout time.Duration) ([]Event, error) {
	payload, err := g.w.readFrameWithin(timeout)
	if err != nil {
		g.Closed = errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET)
		if isTimeout(err) {
			return nil, fmt.Errorf("%w: %w", ErrReadTimeout, err)
		}
		return nil, err
	}
	evs, err := parsePayload(payload, g.V, g.p.Items)
	g.Hist = append(g.Hist, evs...)
	if n := len(evs); n > 0 {
		g.seenOp = true
		g.lastOp = evs[n-1].Op
		g.lastOpAt = time.Now()
	}
	if err != nil {
		return evs, err
	}
	if g.p.OnFrameRead != nil {
		g.p.OnFrameRead(g.w.takeFrameWire(), evs)
	}
	for _, e := range evs {
		if e.Op == 0x1E && !g.p.NoPong {
			if err := g.Ping(); err != nil {
				return evs, fmt.Errorf("testclient: enviando pong: %w", err)
			}
		}
	}
	return evs, nil
}

// Wait returns the next event that matches the predicate.
func (g *Game) Wait(pred func(Event) bool, d time.Duration) (Event, error) {
	end := time.Now().Add(d)
	for {
		left := time.Until(end)
		if left <= 0 {
			return Event{}, fmt.Errorf("testclient: expected event did not arrive in %v: %w", d, ErrReadTimeout)
		}
		evs, err := g.recvWithin(left)
		if err != nil {
			return Event{}, err
		}
		for i, e := range evs {
			if pred(e) {
				g.pending = evs[i+1:]
				return e, nil
			}
		}
	}
}

// WaitOp returns the next event with the given opcode.
func (g *Game) WaitOp(op byte, d time.Duration) (Event, error) {
	return g.Wait(func(e Event) bool { return e.Op == op }, d)
}

// Drain stops after d elapses without an event.
func (g *Game) Drain(d time.Duration) ([]Event, error) {
	var all []Event
	for {
		evs, err := g.recvWithin(d)
		all = append(all, evs...)
		if err != nil {
			if errors.Is(err, ErrReadTimeout) {
				return all, nil
			}
			return all, err
		}
	}
}

// ExpectClosed returns when the server closes the socket.
func (g *Game) ExpectClosed(d time.Duration) error {
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		_, err := g.recvWithin(time.Until(end))
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("testclient: expected close, got: %w", err)
		}
	}
	return fmt.Errorf("testclient: server did not close the connection in %v", d)
}

// Raw writes one encrypted game packet.
func (g *Game) Raw(payload ...byte) error { return g.w.writeXTEA(payload) }

// Logout sends the 0x14 logout request.
func (g *Game) Logout() error { return g.Raw(0x14) }

// Ping sends the 0x1E ping.
func (g *Game) Ping() error { return g.Raw(0x1E) }

// StopWalk sends the 0x69 stop request.
func (g *Game) StopWalk() error { return g.Raw(0x69) }

// CancelMove sends the 0xBE cancel-move request.
func (g *Game) CancelMove() error { return g.Raw(0xBE) }

// Move sends a step in one direction.
func (g *Game) Move(d position.Direction) error {
	switch d {
	case position.NORTH, position.EAST, position.SOUTH, position.WEST:
		return g.Raw(0x65 + byte(d))
	case position.NORTHEAST:
		return g.Raw(0x6A)
	case position.SOUTHEAST:
		return g.Raw(0x6B)
	case position.SOUTHWEST:
		return g.Raw(0x6C)
	case position.NORTHWEST:
		return g.Raw(0x6D)
	}
	return fmt.Errorf("testclient: invalid direction %d", d)
}

// Turn sends a turn to one of the four cardinal directions.
func (g *Game) Turn(d position.Direction) error {
	if d < position.NORTH || d > position.WEST {
		return fmt.Errorf("testclient: only 4 directions can turn, got %d", d)
	}
	return g.Raw(0x6F + byte(d))
}

// AutoWalk sends the 0x64 path request.
func (g *Game) AutoWalk(path []position.Direction) error {
	if len(path) > 255 {
		return fmt.Errorf("testclient: path of %d steps exceeds 255", len(path))
	}
	pkt := []byte{0x64, byte(len(path))}
	for _, d := range path {
		c, ok := autoWalkCode[d]
		if !ok {
			return fmt.Errorf("testclient: invalid direction %d in the path", d)
		}
		pkt = append(pkt, c)
	}
	return g.Raw(pkt...)
}

// Look sends the 0x8C look request.
func (g *Game) Look(pos position.Position, sprite uint16, stack int8) error {
	return g.Raw(0x8C, byte(pos.X), byte(pos.X>>8), byte(pos.Y), byte(pos.Y>>8), byte(pos.Z),
		byte(sprite), byte(sprite>>8), byte(stack))
}

func str(s string) []byte { return append([]byte{byte(len(s)), byte(len(s) >> 8)}, s...) }

// Say sends a 0x96 speech packet for the given class.
func (g *Game) Say(class enums.SpeakClasses, text string) error {
	return g.Raw(append([]byte{0x96, byte(class)}, str(text)...)...)
}

// SayPrivate sends a 0x96 private message.
func (g *Game) SayPrivate(receiver, text string) error {
	pkt := append([]byte{0x96, byte(enums.SPEAK_PRIVATE)}, str(receiver)...)
	return g.Raw(append(pkt, str(text)...)...)
}

// SayChannel sends a 0x96 message on one channel.
func (g *Game) SayChannel(channel uint16, text string) error {
	pkt := []byte{0x96, byte(enums.SPEAK_CHANNEL_Y), byte(channel), byte(channel >> 8)}
	return g.Raw(append(pkt, str(text)...)...)
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}
