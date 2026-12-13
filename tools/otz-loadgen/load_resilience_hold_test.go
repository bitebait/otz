// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/testclient"
)

func TestDecodeErrorThenPingStillCountsTheClose(t *testing.T) {
	ln := listenTCP(t)
	errCh := make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			errCh <- err
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		// One unknown opcode, then a ping. Each frame carries its own length.
		if err := writePlainFrame(conn, 0x00); err != nil {
			errCh <- err
			return
		}
		if err := writePlainFrame(conn, 0x1E); err != nil {
			errCh <- err
			return
		}
		frame, err := readClientFrame(conn)
		if err != nil {
			errCh <- err
			return
		}
		op, err := plainOpcode(frame)
		if err != nil {
			errCh <- err
			return
		}
		if op != 0x1E {
			errCh <- errors.New("pong opcode mismatch")
			return
		}
		errCh <- nil
	}()

	client, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	e := newEngine(ctx, cancel, resConfig{
		scenario: "idle-sessions",
		ips:      1,
		duration: time.Second,
		maxConns: 1,
		seed:     1,
		sources:  mustSources(t, 1, 0),
	}, nil)
	game := testclient.SessionConn(client, 2*time.Second)
	e.wg.Add(1)
	done := make(chan struct{})
	go func() {
		e.holdSession(game, time.Now())
		close(done)
	}()

	select {
	case err := <-errCh:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("pong did not arrive")
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("session did not count the close")
	}
	rep := e.report(time.Now(), time.Now())
	if rep.Errors["protocol"] != 1 || rep.ServerClosed != 1 || rep.ConnectionsOpened != 1 {
		t.Fatalf("errors=%v closed=%d opened=%d", rep.Errors, rep.ServerClosed, rep.ConnectionsOpened)
	}
}

func writePlainFrame(conn net.Conn, payload ...byte) error {
	buf := []byte{byte(len(payload)), byte(len(payload) >> 8)}
	_, err := conn.Write(append(buf, payload...))
	return err
}

func readClientFrame(conn net.Conn) ([]byte, error) {
	var hdr [2]byte
	if _, err := io.ReadFull(conn, hdr[:]); err != nil {
		return nil, err
	}
	n := int(binary.LittleEndian.Uint16(hdr[:]))
	frame := make([]byte, 2+n)
	copy(frame, hdr[:])
	if _, err := io.ReadFull(conn, frame[2:]); err != nil {
		return nil, err
	}
	return frame, nil
}

// SessionConn answers a ping with the zero key. The checksum covers the ciphertext.
func plainOpcode(frame []byte) (byte, error) {
	if len(frame) < 6 {
		return 0, errors.New("short client frame")
	}
	body := frame[2:]
	if binary.LittleEndian.Uint32(body[:4]) != netmsg.AdlerChecksum(body[4:]) {
		return 0, errors.New("pong checksum mismatch")
	}
	m := netmsg.NewNetworkMessage()
	copy(m.BodyBuffer(), body)
	m.SetReceived(len(body))
	m.Skip(4)
	if err := m.XTEADecrypt([4]uint32{}); err != nil {
		return 0, err
	}
	return m.GetU8(), nil
}

func TestBrokenStreamCountsOneClose(t *testing.T) {
	ping := []byte{1, 0, 0x1E}
	cases := []struct {
		name      string
		payload   []byte
		closePeer bool
		readErr   error
		writeErr  error
	}{
		{name: "truncated header", payload: []byte{2}, closePeer: true},
		{name: "missing body", payload: []byte{2, 0}, closePeer: true},
		{name: "partial body", payload: []byte{2, 0, 0x28}, closePeer: true},
		{name: "end of stream", closePeer: true},
		{name: "reset", readErr: syscall.ECONNRESET, closePeer: true},
		{name: "rejected length", payload: []byte{0, 0}},
		{name: "failed write", payload: ping, writeErr: io.ErrClosedPipe},
		{name: "read timeout", readErr: &net.OpError{Op: "read", Err: syscall.ETIMEDOUT}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, server := net.Pipe()
			t.Cleanup(func() {
				_ = client.Close()
				_ = server.Close()
			})
			go func() {
				if len(tc.payload) > 0 {
					_, _ = server.Write(tc.payload)
				}
				if tc.closePeer {
					_ = server.Close()
				}
			}()
			conn := net.Conn(client)
			if tc.readErr != nil || tc.writeErr != nil {
				conn = faultConn{Conn: client, readErr: tc.readErr, writeErr: tc.writeErr}
			}
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			e := newEngine(ctx, cancel, resConfig{
				scenario: "idle-sessions",
				ips:      1,
				duration: time.Second,
				maxConns: 1,
				seed:     1,
				sources:  mustSources(t, 1, 0),
			}, nil)
			game := testclient.SessionConn(conn, 30*time.Second)
			e.wg.Add(1)
			done := make(chan struct{})
			go func() {
				e.holdSession(game, time.Now())
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("session did not return before the guard")
			}
			if ctx.Err() != nil {
				t.Fatal("context ended before the session returned")
			}
			rep := e.report(time.Now(), time.Now())
			n := 0
			for _, v := range rep.Errors {
				n += v
			}
			if n > 1 || rep.ServerClosed != 1 || rep.ConnectionsOpened != 1 {
				t.Fatalf("errors=%v (%d) closed=%d opened=%d", rep.Errors, n, rep.ServerClosed, rep.ConnectionsOpened)
			}
		})
	}
}

type faultConn struct {
	net.Conn
	readErr  error
	writeErr error
}

func (c faultConn) Read(b []byte) (int, error) {
	if c.readErr != nil {
		return 0, c.readErr
	}
	return c.Conn.Read(b)
}

func (c faultConn) Write(b []byte) (int, error) {
	if c.writeErr != nil {
		return 0, c.writeErr
	}
	return c.Conn.Write(b)
}

func (c faultConn) SyscallConn() (syscall.RawConn, error) { return forwardSyscall(c.Conn) }

func (c faultConn) Underlying() net.Conn { return c.Conn }

func TestItemCatalogFollowsTheDatapack(t *testing.T) {
	cases := []struct {
		name         string
		absent       bool
		dataIsFile   bool
		itemsDirOnly bool
	}{
		{name: "missing", absent: true},
		{name: "missing catalog file", absent: true, itemsDirOnly: true},
		{name: "not a directory"},
		{name: "data is a file", dataIsFile: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			data := dir
			if tc.dataIsFile {
				data = filepath.Join(dir, "pack")
				if err := os.WriteFile(data, []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
			} else if tc.itemsDirOnly {
				if err := os.Mkdir(filepath.Join(dir, "items"), 0o700); err != nil {
					t.Fatal(err)
				}
			} else if !tc.absent {
				if err := os.WriteFile(filepath.Join(dir, "items"), []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			info, err := resilienceItemInfo(data)
			if tc.absent {
				if info != nil || err != nil {
					t.Fatalf("info=%v err=%v", info != nil, err)
				}
				return
			}
			if info != nil || err == nil || errors.Is(err, fs.ErrNotExist) || !errors.Is(err, syscall.ENOTDIR) {
				t.Fatalf("info=%v err=%v", info != nil, err)
			}
		})
	}
	t.Run("present", func(t *testing.T) {
		dir := t.TempDir()
		writeCatalog(t, filepath.Join(dir, "items"))
		info, err := resilienceItemInfo(dir)
		if err != nil || info == nil {
			t.Fatalf("info=%v err=%v", info != nil, err)
		}
		kind := info(100)
		if !kind.HasCount || !kind.Ground || !kind.OnTop {
			t.Fatalf("kind = %+v", kind)
		}
		if unknown := info(1); unknown != (testclient.ItemKind{}) {
			t.Fatalf("unknown = %+v", unknown)
		}
	})
	t.Run("unreadable file", func(t *testing.T) {
		skipIfModeDoesNotDenyAccess(t)
		dir := t.TempDir()
		itemsDir := filepath.Join(dir, "items")
		writeCatalog(t, itemsDir)
		otb := filepath.Join(itemsDir, "items.otb")
		if err := os.Chmod(otb, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(otb, 0o600) })
		info, err := resilienceItemInfo(dir)
		if info != nil || err == nil || !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("info=%v err=%v", info != nil, err)
		}
	})
	t.Run("unreadable", func(t *testing.T) {
		skipIfModeDoesNotDenyAccess(t)
		dir := t.TempDir()
		itemsDir := filepath.Join(dir, "items")
		if err := os.Mkdir(itemsDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(itemsDir, "items.otb"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(itemsDir, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(itemsDir, 0o700) })
		info, err := resilienceItemInfo(dir)
		if info != nil || err == nil || !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("info=%v err=%v", info != nil, err)
		}
	})
}

// Windows chmod only flips the read-only bit, and root ignores the mode.
func skipIfModeDoesNotDenyAccess(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("file mode does not deny access on this system")
	}
}

func writeCatalog(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "items.otb"), catalogOTB(3, items.ClientVersion860), 0o600); err != nil {
		t.Fatal(err)
	}
	xml := `<?xml version="1.0"?><items><item id="100" name="thing"/></items>`
	rand := `<randomization><config defaultChance="50"/></randomization>`
	if err := os.WriteFile(filepath.Join(dir, "items.xml"), []byte(xml), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "randomization.xml"), []byte(rand), 0o600); err != nil {
		t.Fatal(err)
	}
}

// One ground item: server id 100, client id 100, stackable and always on top.
func catalogOTB(major, minor uint32) []byte {
	esc := func(b []byte) []byte {
		var o []byte
		for _, c := range b {
			if c == 0xFD || c == 0xFE || c == 0xFF {
				o = append(o, 0xFD)
			}
			o = append(o, c)
		}
		return o
	}
	le32 := func(v uint32) []byte { return []byte{byte(v), byte(v >> 8), byte(v >> 16), byte(v >> 24)} }
	le16 := func(v uint16) []byte { return []byte{byte(v), byte(v >> 8)} }
	b := []byte{0, 0, 0, 0, 0xFE, 0}
	root := append(le32(0), 0x01, 140, 0)
	root = append(root, le32(major)...)
	root = append(root, le32(minor)...)
	root = append(root, le32(1)...)
	root = append(root, make([]byte, 128)...)
	b = append(b, esc(root)...)
	b = append(b, 0xFE, byte(items.GroupGround))
	flags := uint32(1<<7) | uint32(1<<13)
	p := le32(flags)
	p = append(p, 0x10, 2, 0)
	p = append(p, le16(100)...)
	p = append(p, 0x11, 2, 0)
	p = append(p, le16(100)...)
	b = append(b, esc(p)...)
	b = append(b, 0xFF)
	return append(b, 0xFF)
}
