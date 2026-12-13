// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/netmsg"
)

func writeQueueCSV(t *testing.T, rows ...account) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "accounts.csv")
	var b bytes.Buffer
	b.WriteString("account,password,character\n")
	for _, row := range rows {
		b.WriteString(row.name + "," + row.password + "," + row.character + "\n")
	}
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeQueueManifest(t *testing.T, sizes []int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "manifest.json")
	raw, err := json.Marshal(queueManifest{ExpectedWireBytes: sizes})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func queueClearFrame(op byte, text string) []byte {
	o := netmsg.GetOutputMessage()
	defer o.Release()
	o.PutU8(op)
	if text != "" || op != 0x28 {
		o.PutString(text)
	}
	return append([]byte(nil), o.Finish(netmsg.SendFlags{})...)
}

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

func queueExpectFrames(seed int64) [][]byte {
	want := partialWriteExpect(seed)
	frames := make([][]byte, len(want))
	for i, frame := range want {
		text := frame.text
		if frame.op == 0x28 {
			text = ""
		}
		frames[i] = queueClearFrame(frame.op, text)
	}
	return frames
}

func runQueue(t *testing.T, args ...string) (int, queueProfileReport, string, time.Duration) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	started := time.Now()
	code := run(context.Background(), append([]string{"queue-profile"}, args...), &stdout, &stderr)
	elapsed := time.Since(started)
	var rep queueProfileReport
	if stdout.Len() != 0 {
		if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
			t.Fatalf("stdout %q: %v\nstderr: %s", stdout.Bytes(), err, stderr.String())
		}
	}
	return code, rep, stderr.String(), elapsed
}

func TestQueueProfileHelp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := runQueueProfile(context.Background(), []string{"-h"}, &stdout, &stderr)
	if code != 0 || stdout.Len() != 0 || !bytes.Contains(stderr.Bytes(), []byte("queue-profile")) {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}

func TestQueueProfileRejectsBadInput(t *testing.T) {
	data := writeLoadgenItems(t, 20)
	accounts := writeQueueCSV(t, account{"pace", "dummy", "Pace"})
	other := writeQueueCSV(t, account{"other", "dummy", "Other"})
	same := writeQueueCSV(t, account{"Pace", "dummy", "pace"})
	manifest := writeQueueManifest(t, []int{32, 400})
	game := []string{
		"--login", "127.0.0.1:1", "--data", data, "--accounts", accounts,
		"--bots", "1", "--ramp", "4", "--timeout", "2s",
	}
	cases := [][]string{
		{"--profile", "partial_write", "--run-id", "bad id", "--duration", "100ms", "--seed", "1", "--peer", "127.0.0.1:1"},
		{"--profile", "partial_write", "--run-id", "ok.1", "--duration", "100ms", "--seed", "1", "--peer", "localhost:1"},
		{"--profile", "partial_write", "--run-id", "ok.1", "--duration", "100ms", "--seed", "1", "--peer", "127.0.0.1"},
		{"--profile", "partial_write", "--run-id", "ok.1", "--duration", "100ms", "--seed", "1", "--peer", "198.51.100.10:1"},
		{"--profile", "partial_write", "--run-id", "ok.1", "--duration", "100ms", "--seed", "1", "--peer", "127.0.0.1:1", "--login", "127.0.0.1:1"},
		{"--profile", "partial_write", "--run-id", "ok.1", "--duration", "100ms", "--seed", "-1", "--peer", "127.0.0.1:1"},
		{"--profile", "partial_write", "--run-id", "ok.1", "--seed", "1", "--peer", "127.0.0.1:1"},
		{"--profile", "partial_write", "--run-id", "ok.1", "--duration", "100ms", "--seed", "1", "--peer", "127.0.0.1:1", "extra"},
		{"--profile", "nope", "--run-id", "ok.1", "--duration", "100ms", "--seed", "1"},
		append(append([]string{}, "--profile", "slow_client", "--run-id", "ok.1", "--duration", "250ms", "--seed", "1", "--read-interval", "40ms", "--exclude-accounts", same), game...),
		append(append([]string{}, "--profile", "big_frame_rush", "--run-id", "ok.1", "--duration", "200ms", "--seed", "1", "--min-frame-bytes", "31", "--manifest", manifest, "--exclude-accounts", other), game...),
	}
	for _, args := range cases {
		code, rep, stderr, _ := runQueue(t, args...)
		if code != 2 || rep.Schema != "" || stderr == "" {
			t.Fatalf("args %q code=%d report=%+v stderr=%q", args, code, rep, stderr)
		}
	}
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
