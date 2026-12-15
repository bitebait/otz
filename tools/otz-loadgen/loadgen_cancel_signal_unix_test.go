// SPDX-License-Identifier: GPL-3.0-or-later

//go:build unix

package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if os.Getenv("STOP_SIGNAL_CHILD") == "1" {
		os.Exit(stopSignalChild())
	}
	os.Exit(m.Run())
}

func stopSignalChild() int {
	ctx, stop := signal.NotifyContext(context.Background(), stopSignals()...)
	defer stop()
	if err := syscall.Kill(syscall.Getpid(), syscall.SIGINT); err != nil {
		return 2
	}
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		return 3
	}
	if err := syscall.Kill(syscall.Getpid(), syscall.SIGTERM); err != nil {
		return 4
	}
	os.Stdout.WriteString("{\"report\":\"written\"}\n")
	return 0
}

func TestSecondStopSignalWritesTheReport(t *testing.T) {
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "STOP_SIGNAL_CHILD=1")
	out, err := cmd.CombinedOutput()
	if err != nil || !bytes.Contains(out, []byte(`{"report":"written"}`)) {
		t.Fatalf("%v %s", err, out)
	}
}
