// SPDX-License-Identifier: GPL-3.0-or-later

package testclient

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/bitebait/otz/internal/netmsg"
)

// LoginParams names the account and dial options for a login request.
type LoginParams struct {
	Account, Password string
	Version           uint16 // Defaults to 860.
	OS                uint16 // Defaults to 2 (Windows).
	Timeout           time.Duration
	LocalIP           net.IP // Optional loopback source address.
}

// Char is one character on the login list.
type Char struct {
	Name  string
	World string // World name, or Online/Offline with onOrOffCharlist.
	IP    uint32 // First IPv4 octet in the least significant byte.
	Port  uint16
}

// A refusal uses 0x0A on login and 0x14 in game.
type Refusal struct {
	Code uint8
	Text string
}

// Error formats the refusal code and text.
func (r *Refusal) Error() string { return fmt.Sprintf("recusado (0x%02X): %s", r.Code, r.Text) }

// LoginReply is the motd, character list, or refusal from login.
type LoginReply struct {
	MotdID   int
	Motd     string
	Chars    []Char
	Premium  uint16
	Refusal  *Refusal
	ClosedBy bool // r3777 closes after replying.
}

// Login dials the login server and returns its reply.
func Login(addr string, p LoginParams) (*LoginReply, error) {
	return LoginContext(context.Background(), addr, p)
}

// LoginContext uses ctx through the server's reply and close.
func LoginContext(ctx context.Context, addr string, p LoginParams) (reply *LoginReply, err error) {
	w, err := dialFrom(ctx, addr, p.Timeout, p.LocalIP)
	if err != nil {
		return nil, err
	}
	defer w.Close()
	stop := context.AfterFunc(ctx, func() { _ = w.Close() })
	defer func() {
		stop()
		if ctxErr := ctx.Err(); ctxErr != nil && (err == nil || errors.Is(err, net.ErrClosed)) {
			reply, err = nil, ctxErr
		}
	}()
	if p.Version == 0 {
		p.Version = 860
	}
	if p.OS == 0 {
		p.OS = 2
	}
	return loginOn(w, p, 0x01)
}

func loginOn(w *wire, p LoginParams, protocolID byte) (*LoginReply, error) {
	w.key = defaultKey
	blk, err := rsaBlock(w.key, nil, p.Account, p.Password)
	if err != nil {
		return nil, err
	}
	pkt := []byte{protocolID, byte(p.OS), byte(p.OS >> 8), byte(p.Version), byte(p.Version >> 8)}
	pkt = append(pkt, make([]byte, 12)...) // dat, spr and pic signatures.
	pkt = append(pkt, blk...)
	if err := w.writeRaw(pkt); err != nil {
		return nil, err
	}
	w.xtea = true // Switch to XTEA after the server reads the key.
	payload, err := w.readFrame()
	if err != nil {
		return nil, err
	}
	rep, err := parseLoginReply(payload)
	if err != nil {
		return nil, err
	}
	if err := w.expectClosed(); err != nil {
		return nil, err
	}
	rep.ClosedBy = true
	return rep, nil
}

func parseLoginReply(b []byte) (*LoginReply, error) {
	m := netmsg.NewNetworkMessage()
	copy(m.BodyBuffer(), b)
	m.SetReceived(len(b))
	op := m.GetU8()
	rep := &LoginReply{}
	if op == 0x0A || op == 0x0B {
		rep.Refusal = &Refusal{Code: op, Text: m.GetString()}
		return rep, check(m)
	}
	if op != 0x14 {
		return nil, fmt.Errorf("testclient: login reply starts with 0x%02X", op)
	}
	motd := m.GetString()
	rep.Motd = motd
	if i := strings.IndexByte(motd, '\n'); i >= 0 {
		rep.MotdID, _ = strconv.Atoi(motd[:i])
		rep.Motd = motd[i+1:]
	}
	if op := m.GetU8(); op != 0x64 {
		return nil, fmt.Errorf("testclient: character list starts with 0x%02X", op)
	}
	n := int(m.GetU8())
	for i := 0; i < n; i++ {
		c := Char{Name: m.GetString(), World: m.GetString(), IP: m.GetU32(), Port: m.GetU16()}
		rep.Chars = append(rep.Chars, c)
	}
	rep.Premium = m.GetU16()
	return rep, check(m)
}

func check(m *netmsg.NetworkMessage) error {
	if m.Overrun() {
		return fmt.Errorf("testclient: login reply is too short")
	}
	if m.Remaining() != 0 {
		return fmt.Errorf("testclient: %d extra bytes in the reply", m.Remaining())
	}
	return nil
}
