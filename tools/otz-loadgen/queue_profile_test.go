// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/testclient"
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
	cases := []struct {
		name string
		args []string
	}{
		{name: "run id has a space", args: []string{"--profile", "partial_write", "--run-id", "bad id", "--duration", "100ms", "--seed", "1", "--peer", "127.0.0.1:1"}},
		{name: "peer is not a literal address", args: []string{"--profile", "partial_write", "--run-id", "ok.1", "--duration", "100ms", "--seed", "1", "--peer", "localhost:1"}},
		{name: "peer is missing the port", args: []string{"--profile", "partial_write", "--run-id", "ok.1", "--duration", "100ms", "--seed", "1", "--peer", "127.0.0.1"}},
		{name: "peer is not loopback", args: []string{"--profile", "partial_write", "--run-id", "ok.1", "--duration", "100ms", "--seed", "1", "--peer", "198.51.100.10:1"}},
		{name: "partial write rejects login", args: []string{"--profile", "partial_write", "--run-id", "ok.1", "--duration", "100ms", "--seed", "1", "--peer", "127.0.0.1:1", "--login", "127.0.0.1:1"}},
		{name: "seed is negative", args: []string{"--profile", "partial_write", "--run-id", "ok.1", "--duration", "100ms", "--seed", "-1", "--peer", "127.0.0.1:1"}},
		{name: "duration is missing", args: []string{"--profile", "partial_write", "--run-id", "ok.1", "--seed", "1", "--peer", "127.0.0.1:1"}},
		{name: "unexpected argument", args: []string{"--profile", "partial_write", "--run-id", "ok.1", "--duration", "100ms", "--seed", "1", "--peer", "127.0.0.1:1", "extra"}},
		{name: "profile is unknown", args: []string{"--profile", "nope", "--run-id", "ok.1", "--duration", "100ms", "--seed", "1"}},
		{name: "slow client accounts overlap", args: append(append([]string{}, "--profile", "slow_client", "--run-id", "ok.1", "--duration", "250ms", "--seed", "1", "--read-interval", "40ms", "--exclude-accounts", same), game...)},
		{name: "rush manifest does not match", args: append(append([]string{}, "--profile", "big_frame_rush", "--run-id", "ok.1", "--duration", "200ms", "--seed", "1", "--min-frame-bytes", "31", "--manifest", manifest, "--exclude-accounts", other), game...)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, rep, stderr, _ := runQueue(t, tc.args...)
			if code != 2 || rep.Schema != "" || stderr == "" {
				t.Fatalf("code=%d report=%+v stderr=%q", code, rep, stderr)
			}
		})
	}
}

func readQueueFrames(t *testing.T, frames [][]byte) ([]queueFrame, int) {
	t.Helper()
	client, server := net.Pipe()
	t.Cleanup(func() {
		_ = client.Close()
		_ = server.Close()
	})
	go func() {
		for _, frame := range frames {
			if _, err := server.Write(frame); err != nil {
				return
			}
		}
	}()
	var wires int
	g := testclient.SessionWith(client, testclient.GameParams{
		Timeout: time.Second,
		NoPong:  true,
		OnFrameRead: func(wire uint16, _ []testclient.Event) {
			wires += int(wire)
		},
	})
	var got []queueFrame
	for len(got) < len(partialWriteExpect(0)) {
		evs, err := g.Recv()
		for _, ev := range evs {
			got = append(got, queueFrame{ev.Op, ev.Text})
		}
		if err != nil {
			break
		}
	}
	return got, wires
}

func TestQueueProfilePartialWriteEvents(t *testing.T) {
	const seed = 4
	frames := queueExpectFrames(seed)
	got, wires := readQueueFrames(t, frames)
	want := partialWriteExpect(seed)
	wantBytes := 0
	for _, frame := range frames {
		wantBytes += len(frame)
	}
	if frameMismatches(want, got) != 0 || len(got) != 3 || wires != wantBytes ||
		got[0].op != 0x14 || got[1].op != 0x15 || got[2].op != 0x28 {
		t.Fatalf("frames=%v wires=%d", got, wires)
	}
}

func TestQueueProfilePartialWriteMismatchEvents(t *testing.T) {
	frames := queueExpectFrames(4)
	frames[0][2] = 0x01
	got, _ := readQueueFrames(t, frames)
	if frameMismatches(partialWriteExpect(4), got) < 1 {
		t.Fatalf("frames=%v", got)
	}
}

// finishQueueWindow applies the partial-write completion rule.
// A positive remainder is returned and not slept, so the default suite does not
// wait on the wall clock. The stress build waits that remainder on a real profile.
func finishQueueWindow(ctx context.Context, now func() time.Time, started time.Time, duration time.Duration, mismatches, got, want int, timedOut bool) (complete bool, remain time.Duration) {
	if ctx.Err() != nil || timedOut || mismatches != 0 || got != want {
		return false, 0
	}
	remain = duration - now().Sub(started)
	if remain > 0 {
		return false, remain
	}
	if !sleepCtx(ctx, remain) {
		return false, remain
	}
	return true, remain
}

func TestQueueProfileWindowFollowsClock(t *testing.T) {
	origin := time.Unix(1_700_000_000, 0)
	want := partialWriteExpect(4)
	match := append([]queueFrame(nil), want...)
	bad := append([]queueFrame(nil), want...)
	bad[0].op = 0x01
	short := want[:1]
	cases := []struct {
		name         string
		got          []queueFrame
		advance      time.Duration
		duration     time.Duration
		timedOut     bool
		cancel       bool
		wantComplete bool
		wantRemain   time.Duration
	}{
		{name: "matching frames finish at the end of the window", got: match, advance: 150 * time.Millisecond, duration: 150 * time.Millisecond, wantComplete: true},
		{name: "matching frames stay open inside the window", got: match, advance: 30 * time.Millisecond, duration: 150 * time.Millisecond, wantRemain: 120 * time.Millisecond},
		{name: "a clock already past the window still finishes", got: match, advance: 200 * time.Millisecond, duration: 150 * time.Millisecond, wantComplete: true, wantRemain: -50 * time.Millisecond},
		{name: "a mismatched opcode returns before a long window", got: bad, advance: 10 * time.Millisecond, duration: time.Hour},
		{name: "a short read returns before a long window", got: short, advance: 10 * time.Millisecond, duration: time.Hour},
		{name: "a read timeout returns before a long window", got: short, advance: 10 * time.Millisecond, duration: time.Hour, timedOut: true},
		{name: "a cancelled context returns before the wait", got: match, duration: time.Hour, cancel: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			if tc.cancel {
				var stop context.CancelFunc
				ctx, stop = context.WithCancel(ctx)
				stop()
			}
			clock := origin.Add(tc.advance)
			complete, remain := finishQueueWindow(ctx, func() time.Time { return clock }, origin, tc.duration, frameMismatches(want, tc.got), len(tc.got), len(want), tc.timedOut)
			if complete != tc.wantComplete || remain != tc.wantRemain {
				t.Fatalf("complete=%v remain=%s", complete, remain)
			}
		})
	}
}
