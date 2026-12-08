// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	proxyTimeout = 5 * time.Second
	proxyPending = 64
	proxyV1Limit = 107
	proxyV2Limit = 512
	proxyV2Sig   = "\r\n\r\n\x00\r\nQUIT\n"
)

var errProxyHeader = errors.New("server: invalid PROXY header")

type forwardedConn struct {
	net.Conn
	reader *bufio.Reader
	origin netip.Addr
}

// Read continues from the buffer that already consumed the proxy header, so those bytes are not lost.
func (c *forwardedConn) Read(p []byte) (int, error) { return c.reader.Read(p) }

func tcpAddr(a net.Addr) netip.AddrPort {
	if tcp, ok := a.(*net.TCPAddr); ok && tcp != nil {
		ap := tcp.AddrPort()
		return netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())
	}
	return netip.AddrPort{}
}

func effectiveAddr(nc net.Conn) netip.Addr {
	if c, ok := nc.(*forwardedConn); ok {
		return c.origin
	}
	return tcpAddr(nc.RemoteAddr()).Addr()
}

func (m *Manager) startProxy(p *port, nc net.Conn, firstDeadline time.Time) bool {
	peer := tcpAddr(nc.RemoteAddr()).Addr()
	if !slices.ContainsFunc(m.opts.ProxyTrustedCIDRs, func(prefix netip.Prefix) bool {
		return prefix.Contains(peer)
	}) {
		return false
	}

	reservation := m.reserveConnection(nc, true)
	if reservation == nil {
		return false
	}

	deadline := nextReadDeadline(proxyTimeout, firstDeadline)
	go func() {
		defer m.wg.Done()
		c, err := readProxy(nc, deadline)
		if err == nil && p.admit(c, firstDeadline, reservation) {
			return
		}
		m.rejectConnection(nc, reservation)
	}()
	return true
}

func readProxy(nc net.Conn, deadline time.Time) (*forwardedConn, error) {
	if err := nc.SetReadDeadline(deadline); err != nil {
		return nil, err
	}
	r := bufio.NewReaderSize(nc, 128)
	var prefix [6]byte
	if _, err := io.ReadFull(r, prefix[:]); err != nil {
		return nil, err
	}
	var origin netip.Addr
	var err error
	switch string(prefix[:]) {
	case "PROXY ":
		origin, err = readProxyV1(r)
	case proxyV2Sig[:6]:
		origin, err = readProxyV2(r)
	default:
		return nil, errProxyHeader
	}
	if err != nil {
		return nil, err
	}
	if !origin.Is4() || origin.IsUnspecified() || origin.IsMulticast() || origin.As4() == [4]byte{255, 255, 255, 255} {
		return nil, errProxyHeader
	}
	if err := nc.SetReadDeadline(time.Time{}); err != nil {
		return nil, err
	}
	return &forwardedConn{Conn: nc, reader: r, origin: origin}, nil
}

func readProxyV1(r *bufio.Reader) (netip.Addr, error) {
	var line [proxyV1Limit - len("PROXY ")]byte
	for i := range line {
		b, err := r.ReadByte()
		if err != nil {
			return netip.Addr{}, err
		}
		line[i] = b
		if b != '\n' {
			continue
		}
		if i == 0 || line[i-1] != '\r' {
			break
		}
		fields := strings.Split(string(line[:i-1]), " ")
		if len(fields) != 5 || fields[0] != "TCP4" {
			break
		}
		src, _ := netip.ParseAddr(fields[1])
		dst, _ := netip.ParseAddr(fields[2])
		_, srcErr := strconv.ParseUint(fields[3], 10, 16)
		_, dstErr := strconv.ParseUint(fields[4], 10, 16)
		if src.Is4() && dst.Is4() && srcErr == nil && dstErr == nil {
			return src, nil
		}
		break
	}
	return netip.Addr{}, errProxyHeader
}

func readProxyV2(r *bufio.Reader) (netip.Addr, error) {
	var h [10]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return netip.Addr{}, err
	}
	n := int(binary.BigEndian.Uint16(h[8:]))
	if string(h[:6]) != proxyV2Sig[6:] || h[6] != 0x21 || h[7] != 0x11 || n < 12 || n > proxyV2Limit {
		return netip.Addr{}, errProxyHeader
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(r, body); err != nil {
		return netip.Addr{}, err
	}
	for tlvs := body[12:]; len(tlvs) != 0; {
		if len(tlvs) < 3 {
			return netip.Addr{}, errProxyHeader
		}
		end := 3 + int(binary.BigEndian.Uint16(tlvs[1:3]))
		if end > len(tlvs) {
			return netip.Addr{}, errProxyHeader
		}
		tlvs = tlvs[end:]
	}
	return netip.AddrFrom4([4]byte(body[:4])), nil
}
