// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestStopSignalsCoverInterrupt(t *testing.T) {
	var interrupt, term bool
	for _, sig := range stopSignals() {
		if sig == os.Interrupt {
			interrupt = true
		}
		if sig == syscall.SIGTERM {
			term = true
		}
	}
	if !interrupt || !term {
		t.Fatal("stop signals must include interrupt and termination")
	}
}

func TestCancelledRoundWritesFirstFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	o := options{login: "127.0.0.1:1", ramp: 8, seed: 1, target: "Training Monk",
		spell: "utevo lux", duration: 200 * time.Millisecond, timeout: 50 * time.Millisecond, bots: 1}
	got := runRound(ctx, o, []account{{"example", "dummy", "Alice"}}, nil)
	if got.Complete || got.Failures["round_cancelled"] != 1 || got.FirstFailure == nil ||
		got.FirstFailure.Category != "round_cancelled" || got.FirstFailure.Phase != "shutdown" ||
		got.FirstFailure.Error == "" {
		t.Fatalf("%+v", got)
	}
	data, err := json.Marshal(got)
	if err != nil || !bytes.Contains(data, []byte(`"first_failure":{"category":"round_cancelled","phase":"shutdown"`)) {
		t.Fatalf("report JSON = %s, error = %v", data, err)
	}
}

func TestCancelledRunWritesFirstFailure(t *testing.T) {
	a := account{"soak-account", "soak-password", "Soak Hunter"}
	dir := realisticData(t)
	csv := filepath.Join(dir, "accounts.csv")
	if err := os.WriteFile(csv, []byte("account,password,character\n"+a.name+","+a.password+","+a.character+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var out, stderr bytes.Buffer
	exit := run(ctx, []string{"--realistic", "--bots", "1", "--login", "127.0.0.1:1",
		"--accounts", csv, "--data", dir, "--duration", "200ms", "--timeout", "50ms",
		"--session-min", "1ms", "--session-max", "1ms", "--think-min", "1ms", "--think-max", "1ms",
		"--target", "Training Monk", "--spell", "utevo lux"}, &out, &stderr)
	dec := json.NewDecoder(&out)
	var got realisticReport
	if err := dec.Decode(&got); err != nil {
		t.Fatalf("%v exit=%d stderr=%s out=%s", err, exit, stderr.String(), out.String())
	}
	if dec.More() || exit == 0 || got.Complete || got.FirstFailure == nil ||
		got.FirstFailure.Category != "run_cancelled" || got.FirstFailure.Phase != "shutdown" ||
		got.FirstFailure.Error == "" || got.Failures["run_cancelled"] != 1 {
		t.Fatalf("exit=%d report=%s stderr=%s", exit, out.String(), stderr.String())
	}
}

func TestCancelledRunKeepsEarlierFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	earlier := failureDetail{Category: "login_refused", Phase: "login", Error: "refused", AtSeconds: 1}
	r := &realisticRun{start: time.Now(), result: realisticReport{
		report: report{Failures: map[string]int{"login_refused": 1}, FirstFailure: &earlier, Actions: map[string]actionCount{}},
	}}
	got := r.finishReport(ctx, false)
	if got.Failures["run_cancelled"] != 1 || got.Failures["login_refused"] != 1 || got.Complete ||
		got.FirstFailure == nil || got.FirstFailure.Category != "login_refused" || got.FirstFailure.AtSeconds != 1 {
		t.Fatalf("first=%+v failures=%v", got.FirstFailure, got.Failures)
	}
}

func TestCancelledRunInFlightWritesReport(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	addr := ln.Addr().String()
	if strings.HasSuffix(addr, ":7171") {
		t.Fatal("listener picked the well-known login port")
	}
	accepted := make(chan struct{}, 1)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			select {
			case accepted <- struct{}{}:
			default:
			}
			_, _ = io.Copy(io.Discard, c)
			_ = c.Close()
		}
	}()
	a := account{"soak-account", "soak-password", "Soak Hunter"}
	dir := realisticData(t)
	csv := filepath.Join(dir, "accounts.csv")
	if err := os.WriteFile(csv, []byte("account,password,character\n"+a.name+","+a.password+","+a.character+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		select {
		case <-accepted:
			cancel()
		case <-ctx.Done():
		}
	}()
	var out, stderr bytes.Buffer
	exit := run(ctx, []string{"--realistic", "--bots", "1", "--login", addr,
		"--accounts", csv, "--data", dir, "--duration", "5s", "--timeout", "2s",
		"--session-min", "1ms", "--session-max", "1ms", "--think-min", "1ms", "--think-max", "1ms",
		"--target", "Training Monk", "--spell", "utevo lux"}, &out, &stderr)
	var got realisticReport
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("%v exit=%d stderr=%s out=%s", err, exit, stderr.String(), out.String())
	}
	if exit == 0 || got.Complete || got.Failures["run_cancelled"] != 1 || got.FirstFailure == nil ||
		got.FirstFailure.Category != "run_cancelled" {
		t.Fatalf("exit=%d report=%s stderr=%s", exit, out.String(), stderr.String())
	}
}
