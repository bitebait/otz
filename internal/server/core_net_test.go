// SPDX-License-Identifier: GPL-3.0-or-later

package server_test

import (
	"net"

	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/world"
)

func (s *blockingWriteSocket) Read(b []byte) (int, error) {
	select {
	case s.reading <- struct{}{}:
	default:
	}
	n, err := s.Conn.Read(b)
	if err != nil {
		select {
		case s.readErr <- err:
		default:
		}
	}
	return n, err
}

func (s *blockingWriteSocket) Write(b []byte) (int, error) {
	if s.blockNext.Swap(false) {
		close(s.writing)
		select {
		case <-s.allow:
		case <-s.closed:
			return 0, net.ErrClosed
		}
	}
	return s.Conn.Write(b)
}

func (s *blockingWriteSocket) Close() error {
	s.closeOnce.Do(func() { close(s.closed) })
	return s.Conn.Close()
}

func (l blockingWriteListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	s := &blockingWriteSocket{
		Conn: c, writing: make(chan struct{}), allow: make(chan struct{}),
		closed: make(chan struct{}), reading: make(chan struct{}, 1), readErr: make(chan error, 1),
	}
	l.sockets <- s
	return s, nil
}

func (sessionLoginStore) GetAccountID(string) (uint32, bool)        { return 1, true }
func (sessionLoginStore) GetPassword(uint32, string) (string, bool) { return "pw", true }
func (sessionLoginStore) IsIPBanished(uint32, uint32) bool          { return false }
func (sessionLoginStore) GetBanData(persist.BanRecord) (persist.BanRecord, bool) {
	return persist.BanRecord{}, false
}

func (b *sessionBindingRecorder) Login(_ world.LoginRequest, client world.GameClient) {
	if b.current == nil {
		b.current = client
		client.Accept(1, false)
	}
	b.logins <- b.current
}

func (b *sessionBindingRecorder) CancelLogin(world.SessionClient) {}

func (b *sessionBindingRecorder) ClientDetached(_ uint32, client world.SessionClient) {
	if b.current == client {
		b.current = nil
	}
	b.detaches <- client
}

func (b *sessionBindingRecorder) PlayerReceivePing(uint32) { b.pings <- b.current }

func (rawConnectionProtocol) OnConnect(c *server.Conn) { c.SetRaw(true) }
func (rawConnectionProtocol) OnClose(*server.Conn)     {}
