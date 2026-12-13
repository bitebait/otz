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

type queueDeadlineConn struct{}

func (queueDeadlineConn) Read([]byte) (int, error)         { return 0, os.ErrDeadlineExceeded }
func (queueDeadlineConn) Write(p []byte) (int, error)      { return len(p), nil }
func (queueDeadlineConn) Close() error                     { return nil }
func (queueDeadlineConn) LocalAddr() net.Addr              { return queueDeadlineAddr{} }
func (queueDeadlineConn) RemoteAddr() net.Addr             { return queueDeadlineAddr{} }
func (queueDeadlineConn) SetDeadline(time.Time) error      { return nil }
func (queueDeadlineConn) SetReadDeadline(time.Time) error  { return nil }
func (queueDeadlineConn) SetWriteDeadline(time.Time) error { return nil }

type queueDeadlineAddr struct{}

func (queueDeadlineAddr) Network() string { return "pipe" }
func (queueDeadlineAddr) String() string  { return "deadline" }

func queuePipeConn(t *testing.T, frames [][]byte) net.Conn {
	t.Helper()
	client, server := net.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer server.Close()
		for _, frame := range frames {
			if _, err := server.Write(frame); err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() {
		_ = client.Close()
		_ = server.Close()
		<-done
	})
	return client
}

func TestQueueProfileWindowFollowsClock(t *testing.T) {
	origin := time.Unix(1_700_000_000, 0)
	const seed = 4
	const window = 150 * time.Millisecond
	good := queueExpectFrames(seed)
	bad := queueExpectFrames(seed)
	bad[0] = queueClearFrame(0x14, "other-note")
	one := good[:1]
	sum, badSum := 0, 0
	for _, frame := range good {
		sum += len(frame)
	}
	for _, frame := range bad {
		badSum += len(frame)
	}
	oneBytes := len(one[0])
	cases := []struct {
		name         string
		frames       [][]byte
		deadline     bool
		at           time.Duration
		duration     time.Duration
		cancelBefore bool
		cancelInWait bool
		wantWaits    int
		wantWait     time.Duration
		wantComplete bool
		wantCode     int
		wantTimeout  bool
		mismatchMin  int
		mismatchMax  int
		wantFrames   int
		wantBytes    int
		wantOrder    bool
	}{
		{name: "matching frames finish after the remaining window", frames: good, at: 30 * time.Millisecond, duration: window, wantWaits: 1, wantWait: 120 * time.Millisecond, wantComplete: true, wantFrames: 3, wantBytes: sum, wantOrder: true},
		{name: "matching frames finish when the clock is on the window", frames: good, at: window, duration: window, wantWaits: 1, wantComplete: true, wantFrames: 3, wantBytes: sum, wantOrder: true},
		{name: "matching frames finish when the clock is past the window", frames: good, at: 200 * time.Millisecond, duration: window, wantWaits: 1, wantWait: -50 * time.Millisecond, wantComplete: true, wantFrames: 3, wantBytes: sum, wantOrder: true},
		{name: "a cancelled wait keeps the valid frames and fails", frames: good, at: 30 * time.Millisecond, duration: window, cancelInWait: true, wantWaits: 1, wantWait: 120 * time.Millisecond, wantCode: 1, wantFrames: 3, wantBytes: sum, wantOrder: true},
		{name: "a divergent frame returns before a long window", frames: bad, at: 10 * time.Millisecond, duration: time.Hour, wantCode: 1, mismatchMin: 1, mismatchMax: 8, wantFrames: 3, wantBytes: badSum},
		{name: "an early end of file returns before a long window", frames: one, at: 10 * time.Millisecond, duration: time.Hour, wantCode: 1, mismatchMin: 1, mismatchMax: 8, wantFrames: 1, wantBytes: oneBytes},
		{name: "a read deadline returns before a long window", deadline: true, at: 10 * time.Millisecond, duration: time.Hour, wantCode: 1, wantTimeout: true, mismatchMin: 1, mismatchMax: 8},
		{name: "a cancelled context returns before the wait", frames: good, duration: time.Hour, cancelBefore: true, wantCode: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			if tc.cancelBefore {
				stop()
			}
			clock := origin.Add(tc.at)
			var waits []time.Duration
			var dialBudget time.Duration
			cfg := queueConfig{
				profile: profilePartial, runID: "window.4", seed: seed,
				duration: tc.duration, timeout: 2 * time.Second, peer: "127.0.0.1:9",
			}
			rep, code := runPartialWrite(ctx, cfg, origin, partialWriteDeps{
				dial: func(_ context.Context, addr string, budget time.Duration) (net.Conn, error) {
					dialBudget = budget
					if addr != cfg.peer {
						t.Errorf("peer=%s", addr)
					}
					if tc.deadline {
						return queueDeadlineConn{}, nil
					}
					return queuePipeConn(t, tc.frames), nil
				},
				now: func() time.Time { return clock },
				wait: func(ctx context.Context, d time.Duration) bool {
					waits = append(waits, d)
					if tc.cancelInWait {
						stop()
						return false
					}
					if d > 0 {
						clock = clock.Add(d)
					}
					return ctx.Err() == nil
				},
			})
			wantBudget := cfg.timeout
			if cfg.duration < wantBudget {
				wantBudget = cfg.duration
			}
			if dialBudget != wantBudget {
				t.Fatalf("budget=%s want=%s", dialBudget, wantBudget)
			}
			if rep.Schema != queueProfileSchema || rep.Profile != profilePartial || rep.RunID != cfg.runID || rep.Seed != seed ||
				rep.PacedReads != 0 || rep.LargeFrames != 0 {
				t.Fatalf("report=%+v", rep)
			}
			if rep.Complete != tc.wantComplete || code != tc.wantCode || rep.RC != tc.wantCode || rep.Timeout != tc.wantTimeout {
				t.Fatalf("code=%d complete=%v rc=%d timeout=%v", code, rep.Complete, rep.RC, rep.Timeout)
			}
			if len(waits) != tc.wantWaits || (tc.wantWaits == 1 && waits[0] != tc.wantWait) {
				t.Fatalf("waits=%v want n=%d d=%s", waits, tc.wantWaits, tc.wantWait)
			}
			if rep.Mismatches < tc.mismatchMin || rep.Mismatches > tc.mismatchMax {
				t.Fatalf("mismatches=%d", rep.Mismatches)
			}
			if rep.FramesReceived != tc.wantFrames || rep.WireBytes != tc.wantBytes {
				t.Fatalf("frames=%d bytes=%d", rep.FramesReceived, rep.WireBytes)
			}
			if tc.wantOrder && (len(rep.Order) != 3 || rep.Order[0] != 0x14 || rep.Order[1] != 0x15 || rep.Order[2] != 0x28) {
				t.Fatalf("order=%v", rep.Order)
			}
			if tc.wantComplete && tc.wantWaits == 1 {
				end := origin.Add(tc.at)
				if tc.wantWait > 0 {
					end = origin.Add(tc.duration)
				}
				if !clock.Equal(end) {
					t.Fatalf("clock=%s want=%s", clock.Sub(origin), end.Sub(origin))
				}
			}
		})
	}
}
