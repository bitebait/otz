// SPDX-License-Identifier: GPL-3.0-or-later

package testclient

import (
	"bytes"
	"errors"
	"io"
	"net"
	"strings"
	"syscall"
	"testing"
	"testing/iotest"
	"time"
)

type frameTestConn struct {
	net.Conn
	reader io.Reader
}

func (c frameTestConn) Read(b []byte) (int, error) { return c.reader.Read(b) }

func (frameTestConn) SetReadDeadline(time.Time) error { return nil }

func TestWaitResumesPartialFrame(t *testing.T) {
	frame := []byte{2, 0, 0x28, 0x28}
	for split := 1; split < len(frame); split++ {
		client, server := net.Pipe()
		t.Cleanup(func() { _ = client.Close(); _ = server.Close() })
		game := &Game{w: &wire{nc: client, timeout: time.Second}, V: newView()}
		go func() { _, _ = server.Write(frame[:split]) }()
		_, err := game.WaitOp(0x28, 100*time.Millisecond)
		if !errors.Is(err, ErrReadTimeout) || !isTimeout(err) {
			t.Fatalf("split %d: expected a read timeout, got %v", split, err)
		}
		go func() { _, _ = server.Write(frame[split:]) }()
		if _, err := game.WaitOp(0x28, time.Second); err != nil {
			t.Fatalf("split %d: could not resume frame: %v", split, err)
		}
	}
}

func TestServiceQueuesTheFrameForTheNextRead(t *testing.T) {
	client, server := net.Pipe()
	t.Cleanup(func() { _ = client.Close(); _ = server.Close() })
	game := &Game{
		w:       &wire{nc: client, timeout: time.Second},
		p:       GameParams{NoPong: true},
		V:       newView(),
		pending: []Event{{Op: 0xAA}},
	}
	go func() { _, _ = server.Write([]byte{1, 0, 0x1E}) }()
	if err := game.Service(time.Second); err != nil {
		t.Fatal(err)
	}
	_ = server.Close()
	events, err := game.RecvFor(50 * time.Millisecond)
	if err != nil || len(events) != 2 || events[0].Op != 0xAA || events[1].Op != 0x1E {
		t.Fatalf("queued %+v err %v", events, err)
	}
}

func TestWaitReportsPongWriteTimeout(t *testing.T) {
	client, server := net.Pipe()
	t.Cleanup(func() { _ = client.Close(); _ = server.Close() })
	game := &Game{w: &wire{nc: client, timeout: 50 * time.Millisecond}, V: newView()}
	go func() { _, _ = server.Write([]byte{1, 0, 0x1E}) }()
	_, err := game.WaitOp(0x1E, time.Second)
	if !isTimeout(err) || errors.Is(err, ErrReadTimeout) || !strings.Contains(err.Error(), "pong") {
		t.Fatalf("expected a pong write timeout, got %v", err)
	}
}

func TestExpectClosedAcrossFrameBoundary(t *testing.T) {
	for _, end := range []struct {
		name string
		err  error
	}{
		{name: "EOF", err: io.EOF},
		{name: "RST", err: &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}},
	} {
		for _, frame := range []struct {
			name      string
			fragment  []byte
			truncated bool
		}{
			{name: "between frames"},
			{name: "incomplete header", fragment: []byte{2}, truncated: true},
			{name: "missing body", fragment: []byte{2, 0}, truncated: true},
			{name: "incomplete body", fragment: []byte{2, 0, 0x28}, truncated: true},
		} {
			t.Run(end.name+"/"+frame.name, func(t *testing.T) {
				data := append([]byte{1, 0, 0x28}, frame.fragment...)
				conn := frameTestConn{reader: io.MultiReader(bytes.NewReader(data), iotest.ErrReader(end.err))}
				game := &Game{w: &wire{nc: conn}, V: newView()}
				err := game.ExpectClosed(time.Second)
				switch {
				case frame.truncated:
					if !errors.Is(err, ErrTruncatedFrame) || errors.Is(err, end.err) || game.Closed {
						t.Fatalf("incomplete frame: error=%v, Closed=%t", err, game.Closed)
					}
				case end.err == io.EOF:
					if err != nil || !game.Closed {
						t.Fatalf("EOF between frames: error=%v, Closed=%t", err, game.Closed)
					}
				default:
					if !errors.Is(err, syscall.ECONNRESET) || !game.Closed {
						t.Fatalf("RST between frames: error=%v, Closed=%t", err, game.Closed)
					}
				}
				if len(game.Hist) != 1 || game.Hist[0].Op != 0x28 {
					t.Fatalf("events read: %+v", game.Hist)
				}
			})
		}
	}
}
