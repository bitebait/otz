//go:build !linux

// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"testing"
	"time"
)

// Builds without a nonblocking burst deliver each clear frame through the plain write.
func TestPlainSocketBurstWriterKeepsFrameOrder(t *testing.T) {
	frames := proofFrames(1)
	sender, receiver := loopbackTCPPair(t)
	if socketBurstWriter(sender) != nil {
		t.Fatal("plain socket returned a burst writer")
	}
	tap := &writeTap{Conn: sender}
	c := newConn(NewManager(Options{}), tap, nil)
	queueClearFrames(t, c, frames)
	c.writeQueued(socketBurstWriter(sender))
	got := readClearSession(receiver, frames, 3*time.Second)
	if c.aborted.Load() || got.timedOut || got.err != nil || got.mismatches != 0 {
		t.Fatalf("aborted=%t timeout=%t mismatches=%d err=%v", c.aborted.Load(), got.timedOut, got.mismatches, got.err)
	}
	if tap.writes != len(frames) || tap.bytes != got.wire || got.wire == 0 {
		t.Fatalf("plain writes=%d bytes=%d wire=%d, want one write per frame", tap.writes, tap.bytes, got.wire)
	}
	if !sameInts(intsFrom(wantOps(frames)), intsFrom(got.ops)) {
		t.Fatalf("order %v, want %v", got.ops, wantOps(frames))
	}
}
