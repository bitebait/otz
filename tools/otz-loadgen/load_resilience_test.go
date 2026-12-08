// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/netmsg"
)

func TestResilienceRejectsFlags(t *testing.T) {
	dir := t.TempDir()
	accounts := writeAccounts(t, dir)
	base := []string{
		"--scenario", "conn-idle",
		"--login", "127.0.0.1:7171",
		"--game", "127.0.0.1:7172",
		"--ips", "1",
		"--duration", "200ms",
		"--workers", "1",
		"--max-conns", "1",
		"--accounts", accounts,
		"--data", dir,
		"--seed", "1",
		"--timeout", "200ms",
	}
	cases := [][]string{
		{"--scenario", "nope", "--ips", "1", "--accounts", accounts, "--data", dir},
		replaceArg(base, "--ips", "7"),
		replaceArg(base, "--login", "192.0.2.1:7171"),
		replaceArg(base, "--game", "198.51.100.1:7172"),
		replaceArg(base, "--duration", "0s"),
		replaceArg(base, "--workers", "0"),
		replaceArg(base, "--data", accounts),
		append(slices.Clone(base), "--dial-interval", "-1ms"),
		append(slices.Clone(base), "--ip-offset", "-1"),
		append(slices.Clone(base), "--ip-offset", "253"),
		append(slices.Clone(base), "--ips", "32", "--ip-offset", "223"),
		{"extra"},
	}
	for _, args := range cases {
		if code := runResilience(context.Background(), args, io.Discard, io.Discard); code != 2 {
			t.Fatalf("args %q: code %d, want 2", args, code)
		}
	}
}

func TestResilienceSourceIPs(t *testing.T) {
	cases := []struct {
		n, offset   int
		first, last string
		ok          bool
	}{
		{n: 1, offset: 0, first: "127.0.0.2", last: "127.0.0.2", ok: true},
		{n: 32, offset: 0, first: "127.0.0.2", last: "127.0.0.33", ok: true},
		{n: 32, offset: 32, first: "127.0.0.34", last: "127.0.0.65", ok: true},
		{n: 32, offset: 192, first: "127.0.0.194", last: "127.0.0.225", ok: true},
		{n: 1, offset: 252, first: "127.0.0.254", last: "127.0.0.254", ok: true},
		{n: 1, offset: -1, ok: false},
		{n: 1, offset: 253, ok: false},
		{n: 32, offset: 223, ok: false},
		{n: 0, offset: 0, ok: false},
	}
	for _, tc := range cases {
		ips, err := resilienceSourceIPs(tc.n, tc.offset)
		if !tc.ok {
			if err == nil {
				t.Fatalf("n=%d offset=%d accepted %v", tc.n, tc.offset, ips)
			}
			continue
		}
		if err != nil || len(ips) != tc.n || ips[0].String() != tc.first || ips[len(ips)-1].String() != tc.last {
			t.Fatalf("n=%d offset=%d ips=%v err=%v", tc.n, tc.offset, ips, err)
		}
	}
}

func TestResilienceReportIncludesActionCount(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e := newEngine(ctx, cancel, resConfig{
		scenario: "costly-ops",
		ips:      1,
		duration: time.Second,
		maxConns: 1,
		seed:     1,
		sources:  mustSources(t, 1, 0),
	}, nil)
	e.counts.actions.Store(4)
	e.counts.opened.Store(1)
	start := time.Unix(1_700_000_000, 0)
	rep := e.report(start, start.Add(time.Second))
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Actions != 4 || rep.ConnectionsOpened != 1 || !bytes.Contains(raw, []byte(`"actions":4`)) {
		t.Fatalf("actions=%d opened=%d json=%s", rep.Actions, rep.ConnectionsOpened, raw)
	}
}

func mustSources(t *testing.T, n, offset int) []net.IP {
	t.Helper()
	ips, err := resilienceSourceIPs(n, offset)
	if err != nil {
		t.Fatal(err)
	}
	return ips
}

func frameClasses(t *testing.T, seed int64, n int) []int {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	e := newEngine(ctx, cancel, resConfig{seed: seed, duration: time.Second, maxConns: 1}, nil)
	out := make([]int, n)
	for i := range out {
		out[i] = e.nextClass()
	}
	return out
}

func TestResilienceFrameClasses(t *testing.T) {
	a := frameClasses(t, 99, 128)
	b := frameClasses(t, 99, 128)
	c := frameClasses(t, 100, 128)
	if !slices.Equal(a, b) {
		t.Fatal("same seed changed the class sequence")
	}
	if slices.Equal(a, c) {
		t.Fatal("different seeds produced the same sequence")
	}
	for _, class := range a {
		if class < 0 || class >= invalidClassCount {
			t.Fatalf("class %d", class)
		}
	}
}

func TestResilienceScenarios(t *testing.T) {
	login, game := startResilienceListeners(t)
	dir := t.TempDir()
	accounts := writeAccounts(t, dir)
	scenarios := []string{
		"conn-idle", "slow-header", "login-burst", "invalid-frames",
		"oversize", "costly-ops", "idle-sessions",
	}
	for _, scenario := range scenarios {
		t.Run(scenario, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := runBoundResilience(context.Background(), []string{
				"--scenario", scenario,
				"--login", login,
				"--game", game,
				"--ips", "1",
				"--duration", "200ms",
				"--workers", "4",
				"--max-conns", "8",
				"--accounts", accounts,
				"--data", dir,
				"--seed", "1",
				"--timeout", "500ms",
			}, &stdout, &stderr)
			if code != 0 {
				t.Fatalf("code %d\nstderr: %s\nstdout: %s", code, stderr.String(), stdout.String())
			}
			var rep resilienceReport
			if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
				t.Fatal(err)
			}
			wantIP := boundLoopback(net.IPv4(127, 0, 0, 2)).String()
			if rep.Schema != resilienceSchema || rep.Scenario != scenario || !rep.Complete || rep.IPs != 1 ||
				rep.Seed != 1 || rep.DurationS != 0.2 || len(rep.SourceIPs) != 1 || rep.SourceIPs[0] != wantIP ||
				rep.Attempts == 0 || rep.ConnectionsOpened == 0 || rep.RatePerS <= 0 || rep.Errors == nil || rep.Refusals == nil {
				t.Fatalf("report %+v", rep)
			}
		})
	}
}

// boundLoopback returns ip when this host can bind it, otherwise 127.0.0.1.
// Some hosts assign only that one loopback address.
func boundLoopback(ip net.IP) net.IP {
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: ip})
	if err != nil {
		return net.IPv4(127, 0, 0, 1).To4()
	}
	_ = ln.Close()
	return ip
}

// runBoundResilience parses the generator flags, then dials from an address
// this host can bind. The generator's own list stays 127.0.0.2 and up.
func runBoundResilience(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	cfg, err := parseResilience(args, stderr)
	if err != nil {
		return 2
	}
	if len(cfg.sources) > 0 {
		if got := boundLoopback(cfg.sources[0]); !got.Equal(cfg.sources[0]) {
			for i := range cfg.sources {
				cfg.sources[i] = got
			}
		}
	}
	accounts, err := readResilienceAccounts(cfg.accounts)
	if err != nil {
		fmt.Fprintln(stderr, "--accounts:", err)
		return 2
	}
	cfg.items, err = resilienceItemInfo(cfg.data)
	if err != nil {
		fmt.Fprintln(stderr, "--data:", err)
		return 2
	}
	rep := executeResilience(ctx, cfg, accounts)
	if err := json.NewEncoder(stdout).Encode(rep); err != nil {
		fmt.Fprintln(stderr, "write report:", err)
		return 1
	}
	if !rep.Complete {
		return 1
	}
	return 0
}

func startResilienceListeners(t *testing.T) (string, string) {
	t.Helper()
	challenge := resilienceChallenge(t)
	loginLn := listenTCP(t)
	gameLn := listenTCP(t)
	go serveDrain(loginLn, nil)
	go serveDrain(gameLn, challenge)
	return loginLn.Addr().String(), gameLn.Addr().String()
}

func listenTCP(t *testing.T) *net.TCPListener {
	t.Helper()
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return ln
}

func serveDrain(ln net.Listener, greet []byte) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go func(c net.Conn) {
			defer c.Close()
			if len(greet) != 0 {
				_, _ = c.Write(greet)
			}
			_, _ = io.Copy(io.Discard, c)
		}(conn)
	}
}

func resilienceChallenge(t *testing.T) []byte {
	t.Helper()
	msg := netmsg.GetOutputMessage()
	defer msg.Release()
	msg.PutU8(0x1F)
	msg.PutU16(0)
	msg.PutU16(0)
	msg.PutU8(0)
	return append([]byte(nil), msg.Finish(netmsg.SendFlags{Checksum: true})...)
}

func writeAccounts(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "accounts.csv")
	body := "account,password,character\na1,pw1,c1\na2,pw2,c2\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestResilienceRefusalWaitsForWindow(t *testing.T) {
	cases := []struct {
		name     string
		fatal    bool
		cancel   bool
		wantFull bool
	}{
		{name: "refusal holds the window", wantFull: true},
		{name: "fatal ends the window", fatal: true},
		{name: "cancelled window stays incomplete", cancel: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			deadline := make(chan time.Time, 1)
			parked := make(chan struct{})
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			e := newEngine(ctx, cancel, resConfig{
				scenario: "idle-sessions",
				duration: time.Minute,
				workers:  1,
				maxConns: 1,
				seed:     1,
				sources:  mustSources(t, 1, 0),
			}, []account{{"a1", "pw", "c1"}})
			e.newTimer = func(d time.Duration) (<-chan time.Time, func()) {
				if d != time.Minute {
					t.Errorf("window duration = %s", d)
				}
				return deadline, func() {}
			}
			e.onWindowWait = func() {
				if tc.fatal {
					t.Errorf("fatal held the window")
					cancel()
					return
				}
				close(parked)
			}
			e.stopNew.Store(true)
			if tc.fatal {
				e.counts.fatal.Store(true)
				rep := e.execute(time.Now())
				if rep.Complete || e.ranFull.Load() {
					t.Fatalf("complete=%v ranFull=%v", rep.Complete, e.ranFull.Load())
				}
				return
			}
			if tc.cancel {
				go func() {
					<-parked
					cancel()
				}()
			}
			done := make(chan resilienceReport, 1)
			go func() { done <- e.execute(time.Now()) }()
			<-parked
			if !tc.cancel {
				select {
				case rep := <-done:
					t.Fatalf("window ended early: complete=%v", rep.Complete)
				default:
				}
				deadline <- time.Unix(0, 0)
			}
			rep := <-done
			if rep.Complete != tc.wantFull || e.ranFull.Load() != tc.wantFull || rep.DurationS != 60 {
				t.Fatalf("complete=%v ranFull=%v duration=%v", rep.Complete, e.ranFull.Load(), rep.DurationS)
			}
		})
	}
}

func replaceArg(args []string, key, value string) []string {
	out := slices.Clone(args)
	for i := 0; i < len(out)-1; i++ {
		if out[i] == key {
			out[i+1] = value
			return out
		}
	}
	return out
}
