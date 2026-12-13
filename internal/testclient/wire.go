// SPDX-License-Identifier: GPL-3.0-or-later

package testclient

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"syscall"
	"time"

	"github.com/bitebait/otz/internal/netmsg"
)

// Use a shorter default read timeout than the server's 30 s.
const DefaultTimeout = 5 * time.Second

type wire struct {
	nc        net.Conn
	reader    *bufio.Reader
	timeout   time.Duration
	key       [4]uint32
	xtea      bool   // XTEA applies in both directions.
	sum       bool   // Login and game frames carry an Adler checksum. Status frames omit it.
	frameWire uint16 // Length of the frame just read, including its length prefix. Cleared on the next read.
}

func dial(addr string, timeout time.Duration) (*wire, error) {
	return dialFrom(context.Background(), addr, timeout, nil)
}

var errDialTimeout = errors.New("testclient: connection timed out")

type dialControlKey struct{}

// WithDialControl runs control after the socket exists and before connect.
// The context passed to control is canceled when the dial's context ends, so
// the caller can stop the attempt there instead of waiting on the kernel.
func WithDialControl(parent context.Context, control func(ctx context.Context, network, address string, c syscall.RawConn) error) context.Context {
	return context.WithValue(parent, dialControlKey{}, control)
}

type connDialKey struct{}

// ErrDialSkipped tells dialFrom to open a kernel socket. The dialer from
// WithConnDial returns it for an address it does not own.
var ErrDialSkipped = errors.New("testclient: dial skipped")

// WithConnDial serves addr from dial when dial owns it. dial returns
// ErrDialSkipped to open a kernel socket instead. The function is stored on
// the context, so callers do not share mutable package state.
func WithConnDial(parent context.Context, dial func(addr string, src net.IP) (net.Conn, error)) context.Context {
	return context.WithValue(parent, connDialKey{}, dial)
}

func dialFrom(ctx context.Context, addr string, timeout time.Duration, localIP net.IP) (*wire, error) {
	if localIP != nil && !localIP.IsLoopback() {
		return nil, fmt.Errorf("testclient: source IP %v must be loopback", localIP)
	}
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	dialCtx, cancel := context.WithTimeoutCause(ctx, timeout, errDialTimeout)
	defer cancel()
	if dial, ok := ctx.Value(connDialKey{}).(func(string, net.IP) (net.Conn, error)); ok && dial != nil && dialCtx.Err() == nil {
		nc, err := dial(addr, localIP)
		if err == nil {
			return &wire{nc: nc, timeout: timeout, sum: true}, nil
		}
		if !errors.Is(err, ErrDialSkipped) {
			return nil, err
		}
	}
	var d net.Dialer
	if localIP != nil {
		d.LocalAddr = &net.TCPAddr{IP: localIP}
	}
	if control, ok := ctx.Value(dialControlKey{}).(func(context.Context, string, string, syscall.RawConn) error); ok && control != nil {
		d.ControlContext = control
	}
	nc, err := d.DialContext(dialCtx, "tcp", addr)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil && errors.Is(err, ctxErr) && context.Cause(dialCtx) != errDialTimeout {
			return nil, ctxErr
		}
		return nil, err
	}
	return &wire{nc: nc, timeout: timeout, sum: true}, nil
}

// Close closes the underlying connection.
func (w *wire) Close() error { return w.nc.Close() }

// Initial login and game frames carry Adler without XTEA.
func (w *wire) writeRaw(payload []byte) error {
	body := make([]byte, 4, 4+len(payload))
	binary.LittleEndian.PutUint32(body, netmsg.AdlerChecksum(payload))
	return w.writeLen(append(body, payload...), time.Now().Add(w.timeout))
}

// Plain frames carry a size prefix without Adler.
func (w *wire) writePlain(payload []byte) error {
	return w.writeLen(payload, time.Now().Add(w.timeout))
}

func (w *wire) writeLen(body []byte, deadline time.Time) error {
	if len(body) == 0 || len(body) >= netmsg.MaxSize-16 {
		return fmt.Errorf("testclient: body of %d bytes is over the limit", len(body))
	}
	buf := append([]byte{byte(len(body)), byte(len(body) >> 8)}, body...)
	_ = w.nc.SetWriteDeadline(deadline)
	_, err := w.nc.Write(buf)
	return err
}

// Only the inner size, payload and 0x33 padding are encrypted.
func (w *wire) writeXTEA(payload []byte) error {
	o := netmsg.GetOutputMessage()
	defer o.Release()
	for _, b := range payload {
		o.PutU8(b)
	}
	frame := o.Finish(netmsg.SendFlags{Checksum: true, Encrypt: true, Key: w.key})
	_ = w.nc.SetWriteDeadline(time.Now().Add(w.timeout))
	_, err := w.nc.Write(frame)
	return err
}

// ErrChecksum is a server Adler checksum that does not match the payload.
var ErrChecksum = errors.New("testclient: server Adler checksum does not match")

// ErrTruncatedFrame is a frame shorter than its declared size.
var ErrTruncatedFrame = errors.New("testclient: truncated frame")

func (w *wire) takeFrameWire() uint16 {
	n := w.frameWire
	w.frameWire = 0
	return n
}

func (w *wire) readFrame() ([]byte, error) {
	return w.readFrameWithin(w.timeout)
}

func (w *wire) input() *bufio.Reader {
	if w.reader == nil {
		w.reader = bufio.NewReaderSize(w.nc, netmsg.MaxSize)
	}
	return w.reader
}

func (w *wire) received() int {
	if w == nil {
		return 0
	}
	n := 0
	if w.reader != nil {
		n += w.reader.Buffered()
	}
	return n + queuedBytes(w.nc)
}

func (w *wire) readFrameWithin(timeout time.Duration) ([]byte, error) {
	w.frameWire = 0
	_ = w.nc.SetReadDeadline(time.Now().Add(timeout))
	r := w.input()
	// Keep partial bytes in the buffer when a polling deadline expires.
	const headerSize = 2
	h, err := r.Peek(headerSize)
	if err != nil {
		if len(h) == 0 || isTimeout(err) || errors.Is(err, net.ErrClosed) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: header (%d/%d bytes): %v", ErrTruncatedFrame, len(h), headerSize, err)
	}
	n := int(binary.LittleEndian.Uint16(h[:]))
	if n == 0 || n >= netmsg.MaxSize-16 {
		_, _ = r.Discard(headerSize)
		return nil, fmt.Errorf("testclient: invalid frame size (%d)", n)
	}
	frame, err := r.Peek(headerSize + n)
	if err != nil {
		if isTimeout(err) || errors.Is(err, net.ErrClosed) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: body (%d/%d bytes): %v", ErrTruncatedFrame, len(frame)-headerSize, n, err)
	}
	m := netmsg.NewNetworkMessage()
	body := m.BodyBuffer()[:n]
	copy(body, frame[headerSize:])
	_, _ = r.Discard(len(frame))
	if wireLen := headerSize + n; wireLen > 0 && wireLen <= 65535 {
		w.frameWire = uint16(wireLen)
	}
	m.SetReceived(n)
	if w.sum {
		if n < 4 || m.PeekU32() != netmsg.AdlerChecksum(body[4:]) {
			return nil, ErrChecksum
		}
		m.Skip(4)
	}
	if w.xtea {
		if err := m.XTEADecrypt(w.key); err != nil {
			return nil, err
		}
	} else if w.sum {
		size := int(m.GetU16())
		if m.Overrun() || size != m.Remaining() {
			return nil, fmt.Errorf("testclient: invalid inner size (%d)", size)
		}
	}
	return []byte(m.GetRaw()), nil
}

// XML status replies are unframed and end at EOF.
func (w *wire) readAll() ([]byte, error) {
	_ = w.nc.SetReadDeadline(time.Now().Add(w.timeout))
	b, err := io.ReadAll(w.nc)
	return b, err
}

func (w *wire) expectClosed() error {
	_ = w.nc.SetReadDeadline(time.Now().Add(w.timeout))
	if extra, err := w.input().ReadByte(); !errors.Is(err, io.EOF) {
		if err == nil {
			return fmt.Errorf("testclient: extra byte 0x%02X after the login reply", extra)
		}
		return fmt.Errorf("testclient: expected EOF after login: %w", err)
	}
	return nil
}

// The RSA block starts with zero, the XTEA key and request fields.
func rsaBlock(key [4]uint32, prefix []byte, fields ...string) ([]byte, error) {
	blk := make([]byte, netmsg.RSABlockSize)
	for i, k := range key {
		binary.LittleEndian.PutUint32(blk[1+4*i:], k)
	}
	off := 17 + copy(blk[17:], prefix)
	for _, field := range fields {
		if len(field) > len(blk)-off-2 {
			return nil, errors.New("testclient: fields do not fit in the RSA block")
		}
		binary.LittleEndian.PutUint16(blk[off:], uint16(len(field)))
		off += 2 + copy(blk[off+2:], field)
	}
	netmsg.DefaultRSA().EncryptPublic(blk)
	return blk, nil
}

var defaultKey = [4]uint32{0x1F2E3D4C, 0x5B6A7988, 0x97A6B5C4, 0xD3E2F100}
