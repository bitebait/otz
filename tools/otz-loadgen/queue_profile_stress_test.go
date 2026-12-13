//go:build stress

// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"net"
	"sync/atomic"
	"testing"
	"time"
)

func serveQueueFrames(t *testing.T, frames [][]byte) string {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		for _, frame := range frames {
			if _, err := conn.Write(frame); err != nil {
				return
			}
		}
	}()
	return ln.Addr().String()
}

func TestQueueProfilePartialWrite(t *testing.T) {
	const seed = 4
	frames := queueExpectFrames(seed)
	peer := serveQueueFrames(t, frames)
	code, rep, stderr, elapsed := runQueue(t,
		"--profile", "partial_write", "--run-id", "pw.4", "--duration", "150ms", "--seed", "4",
		"--timeout", "2s", "--peer", peer)
	if code != 0 || stderr != "" || !rep.Complete || rep.RC != 0 || rep.Mismatches != 0 || rep.Timeout {
		t.Fatalf("code=%d elapsed=%s report=%+v stderr=%q", code, elapsed, rep, stderr)
	}
	wantBytes := 0
	for _, frame := range frames {
		wantBytes += len(frame)
	}
	if rep.Schema != queueProfileSchema || rep.Profile != profilePartial || rep.Seed != seed ||
		rep.FramesReceived != 3 || rep.WireBytes != wantBytes || rep.PacedReads != 0 || rep.LargeFrames != 0 ||
		len(rep.Order) != 3 || rep.Order[0] != 0x14 || rep.Order[1] != 0x15 || rep.Order[2] != 0x28 ||
		elapsed < 120*time.Millisecond {
		t.Fatalf("elapsed=%s report=%+v", elapsed, rep)
	}
}

func TestQueueProfilePartialWriteMismatch(t *testing.T) {
	frames := queueExpectFrames(4)
	frames[0][2] = 0x01
	peer := serveQueueFrames(t, frames)
	code, rep, _, elapsed := runQueue(t,
		"--profile", "partial_write", "--run-id", "pw.bad", "--duration", "400ms", "--seed", "4",
		"--timeout", "2s", "--peer", peer)
	if code != 1 || rep.Complete || rep.RC != 1 || rep.Mismatches < 1 || rep.Schema != queueProfileSchema ||
		elapsed >= 250*time.Millisecond {
		t.Fatalf("code=%d elapsed=%s report=%+v", code, elapsed, rep)
	}
}

func TestQueueProfileSlowClient(t *testing.T) {
	a := account{"pace", "dummy", "Pace"}
	var logouts atomic.Int32
	login := loadgenListen(t, nil, "queue-pace", a, &logouts)
	data := writeLoadgenItems(t, 20)
	accounts := writeQueueCSV(t, a)
	exclude := writeQueueCSV(t, account{"other", "dummy", "Other"})
	code, rep, stderr, _ := runQueue(t,
		"--profile", "slow_client", "--run-id", "slow.1", "--seed", "3", "--duration", "250ms",
		"--timeout", "2s", "--read-interval", "40ms", "--login", login, "--data", data,
		"--accounts", accounts, "--bots", "1", "--ramp", "4", "--exclude-accounts", exclude)
	if code != 0 || !rep.Complete || rep.RC != 0 || rep.PacedReads < 1 || rep.Mismatches != 0 ||
		rep.Schema != queueProfileSchema || rep.Profile != profileSlow || stderr != "" {
		t.Fatalf("code=%d report=%+v stderr=%q", code, rep, stderr)
	}
}

func TestQueueProfileBigFrameRush(t *testing.T) {
	a := account{"rush", "dummy", "Rush"}
	var logouts atomic.Int32
	login := loadgenListen(t, nil, "queue-rush", a, &logouts)
	data := writeLoadgenItems(t, 20)
	accounts := writeQueueCSV(t, a)
	exclude := writeQueueCSV(t, account{"other", "dummy", "Other"})
	manifest := writeQueueManifest(t, []int{32, 400})
	code, rep, stderr, _ := runQueue(t,
		"--profile", "big_frame_rush", "--run-id", "rush.1", "--seed", "5", "--duration", "200ms",
		"--timeout", "2s", "--login", login, "--data", data, "--accounts", accounts,
		"--bots", "1", "--ramp", "4", "--exclude-accounts", exclude,
		"--min-frame-bytes", "32", "--manifest", manifest)
	if code != 0 || !rep.Complete || rep.RC != 0 || rep.LargeFrames < 2 || rep.Mismatches != 0 ||
		rep.Schema != queueProfileSchema || rep.Profile != profileRush || stderr != "" {
		t.Fatalf("code=%d report=%+v stderr=%q", code, rep, stderr)
	}
}
