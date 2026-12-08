// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"slices"
	"testing"
	"time"
)

func TestSourceWindowKeepsTheClosingStamp(t *testing.T) {
	origin := time.Unix(1_700_000_000, 0)
	var now time.Time
	ip := net.IPv4(127, 0, 0, 226).To4()
	inside := newSourceLoad()
	inside.now = func() time.Time { return now }
	for i := 0; i <= 10; i++ {
		now = origin.Add(time.Duration(i) * time.Second)
		inside.note(ip)
	}
	rows := inside.snapshot()
	if len(rows) != 1 || rows[0].Connections != 11 || rows[0].MaxConnections10s != 11 {
		t.Fatalf("inside window %+v", rows)
	}
	outside := newSourceLoad()
	outside.now = func() time.Time { return now }
	now = origin
	outside.note(ip)
	now = origin.Add(10*time.Second + time.Nanosecond)
	outside.note(ip)
	rows = outside.snapshot()
	if len(rows) != 1 || rows[0].Connections != 2 || rows[0].MaxConnections10s != 1 {
		t.Fatalf("stamp outside the window %+v", rows)
	}
}

func TestSourceReserveHoldsTheTenthDial(t *testing.T) {
	origin := time.Unix(1_700_000_000, 0)
	now := origin
	s := newSourceLoad()
	s.now = func() time.Time { return now }
	s.wait = func(d time.Duration) (<-chan time.Time, func()) {
		now = now.Add(d)
		ch := make(chan time.Time, 1)
		ch <- now
		return ch, func() {}
	}
	ip := net.IPv4(127, 0, 0, 231).To4()
	for range 10 {
		if err := s.reserve(context.Background(), ip); err != nil {
			t.Fatal(err)
		}
	}
	if now != origin {
		t.Fatal("the first ten dials waited")
	}
	if err := s.reserve(context.Background(), ip); err != nil {
		t.Fatal(err)
	}
	if !now.After(origin.Add(10 * time.Second)) {
		t.Fatalf("eleventh dial at %s", now)
	}
	rows := s.snapshot()
	if len(rows) != 1 || rows[0].Connections != 11 || rows[0].MaxConnections10s != 10 {
		t.Fatalf("capped %+v", rows)
	}
}

func TestRealisticBotsSpreadAcrossSourceRange(t *testing.T) {
	const bots, count, first = 100, 24, 231
	r := &realisticRun{
		options:     options{realisticOptions: realisticOptions{ipFirst: first, ipCount: count}},
		sourceIndex: make(map[string]int, bots),
		sources:     newSourceLoad(),
	}
	origin := time.Unix(1_700_000_000, 0)
	r.sources.now = func() time.Time { return origin }
	for i := range bots {
		name := fmt.Sprintf("bot-%d", i)
		r.sourceIndex[name] = i
		ip := r.sourceFor(account{name: name})
		want := fmt.Sprintf("127.0.0.%d", first+i%count)
		if ip == nil || ip.String() != want {
			t.Fatalf("bot %d ip %v want %s", i, ip, want)
		}
		r.sources.note(ip)
		r.sources.note(ip)
	}
	if r.sourceFor(account{name: "gm"}) != nil {
		t.Fatal("unlisted account got a source address")
	}
	rows := r.sources.snapshot()
	if len(rows) != count {
		t.Fatalf("addresses %d", len(rows))
	}
	var maxSeen int64
	for _, row := range rows {
		if row.Connections > 10 || row.MaxConnections10s > 10 || row.Connections != row.MaxConnections10s {
			t.Fatalf("row %+v", row)
		}
		if row.MaxConnections10s > maxSeen {
			maxSeen = row.MaxConnections10s
		}
	}
	if maxSeen != 10 {
		t.Fatalf("max in 10s = %d, want 10", maxSeen)
	}
	rep := realisticReport{SourceIPs: rows}
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, []byte(`"max_connections_10s":10`)) {
		t.Fatalf("json %s", raw)
	}
	bare, err := json.Marshal(realisticReport{})
	if err != nil || bytes.Contains(bare, []byte("source_ips")) {
		t.Fatalf("unconfigured report %s", bare)
	}
}

func TestRealisticSourceFlags(t *testing.T) {
	base := []string{
		"--realistic", "--login", "127.0.0.1:7171", "--bots", "1",
		"--accounts", "accounts.csv", "--data", "data",
		"--duration", "1s", "--timeout", "1s",
	}
	rejected := [][]string{
		append(slices.Clone(base), "--ip-first", "1", "--ip-count", "1"),
		append(slices.Clone(base), "--ip-first", "255", "--ip-count", "1"),
		append(slices.Clone(base), "--ip-first", "231"),
		append(slices.Clone(base), "--ip-count", "24"),
		{"--login", "127.0.0.1:7171", "--bots", "1", "--accounts", "accounts.csv", "--data", "data",
			"--duration", "1s", "--timeout", "1s", "--ip-first", "231", "--ip-count", "24"},
	}
	for _, args := range rejected {
		if _, err := parseOptions(args, io.Discard); err == nil {
			t.Fatalf("accepted %q", args)
		}
	}
	got, err := parseOptions(append(slices.Clone(base), "--ip-first", "231", "--ip-count", "24"), io.Discard)
	if err != nil || got.ipFirst != 231 || got.ipCount != 24 {
		t.Fatalf("range: %v first=%d count=%d", err, got.ipFirst, got.ipCount)
	}
	got, err = parseOptions(base, io.Discard)
	if err != nil || got.ipFirst != 0 || got.ipCount != 0 {
		t.Fatalf("default: %v first=%d count=%d", err, got.ipFirst, got.ipCount)
	}
}
