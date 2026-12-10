// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/textlog"
)

func TestRSAWarning_FirstTextIsImmediateAndRepeatsWait(t *testing.T) {
	cur := time.Unix(1_700_000_000, 0)
	m := NewManager(Options{Now: func() time.Time { return cur }})
	log, buf := warnLog()
	ip := uint32(0x0100007F)
	size := netmsg.ErrRSASize
	first := netmsg.ErrRSAFirstByte

	m.ReportRSADecryptFailure(log, ip, size)
	m.ReportRSADecryptFailure(log, ip, size)
	m.ReportRSADecryptFailure(log, ip, first)
	if got := buf.String(); strings.Count(got, size.Error()) != 1 || strings.Count(got, first.Error()) != 1 {
		t.Fatalf("log = %q", got)
	}
	if strings.Contains(buf.String(), "suppressed") {
		t.Fatalf("first warnings included a suppression note: %q", buf.String())
	}

	cur = cur.Add(rsaWarnQuiet)
	m.ReportRSADecryptFailure(log, ip, size)
	if got := buf.String(); strings.Count(got, size.Error()) != 2 || !strings.Contains(got, "(1 similar warnings suppressed)") {
		t.Fatalf("log after the quiet window = %q", got)
	}
	if m.rsaWarn.byIP == nil {
		t.Fatal("warning table was not created on the failure path")
	}
}

func TestRSAWarning_ZeroIPAlwaysLogsAndDoesNotStore(t *testing.T) {
	m := NewManager(Options{})
	log, buf := warnLog()
	m.ReportRSADecryptFailure(log, 0, netmsg.ErrRSASize)
	m.ReportRSADecryptFailure(log, 0, netmsg.ErrRSASize)
	if strings.Count(buf.String(), netmsg.ErrRSASize.Error()) != 2 {
		t.Fatalf("log = %q", buf.String())
	}
	if m.rsaWarn.byIP != nil {
		t.Fatalf("zero address stored %d entries", len(m.rsaWarn.byIP))
	}
}

func TestRSAWarning_NilLoggerDoesNotConsumeTheWindow(t *testing.T) {
	m := NewManager(Options{})
	m.ReportRSADecryptFailure(nil, 0x0100007F, netmsg.ErrRSASize)
	log, buf := warnLog()
	m.ReportRSADecryptFailure(log, 0x0100007F, netmsg.ErrRSASize)
	if strings.Count(buf.String(), netmsg.ErrRSASize.Error()) != 1 {
		t.Fatalf("log = %q", buf.String())
	}
}

func TestRSAWarning_RepeatDoesNotAllocate(t *testing.T) {
	cur := time.Unix(1_700_000_000, 0)
	m := NewManager(Options{Now: func() time.Time { return cur }})
	const ip = uint32(0x0200007F)
	text := netmsg.ErrRSASize.Error()
	if emit, skipped := m.allowRSAWarning(ip, text); !emit || skipped != 0 {
		t.Fatalf("first emit=%v skipped=%d", emit, skipped)
	}
	allocs := testing.AllocsPerRun(20, func() {
		emit, skipped := m.allowRSAWarning(ip, text)
		if emit || skipped != 0 {
			t.Fatalf("repeat emit=%v skipped=%d", emit, skipped)
		}
	})
	if allocs != 0 {
		t.Fatalf("repeat allocs = %v", allocs)
	}
}

func TestRSAWarning_TableStaysAtTheCap(t *testing.T) {
	cur := time.Unix(1_700_000_000, 0)
	m := NewManager(Options{Now: func() time.Time { return cur }})
	for ip := uint32(1); ip <= rsaWarnMaxIP+1; ip++ {
		emit, skipped := m.allowRSAWarning(ip, netmsg.ErrRSASize.Error())
		if !emit || skipped != 0 {
			t.Fatalf("ip %d first warning emit=%v skipped=%d", ip, emit, skipped)
		}
	}
	if got := len(m.rsaWarn.byIP); got != rsaWarnMaxIP {
		t.Fatalf("entries = %d, cap %d", got, rsaWarnMaxIP)
	}
}

func TestRSAWarning_FifthTextReplacesTheOldest(t *testing.T) {
	cur := time.Unix(1_700_000_000, 0)
	m := NewManager(Options{Now: func() time.Time { return cur }})
	const ip = uint32(9)
	texts := []string{"a", "b", "c", "d", "e"}
	for _, text := range texts {
		cur = cur.Add(time.Second)
		if emit, _ := m.allowRSAWarning(ip, text); !emit {
			t.Fatalf("text %q was suppressed on first use", text)
		}
	}
	cur = cur.Add(time.Second)
	if emit, _ := m.allowRSAWarning(ip, "a"); !emit {
		t.Fatal("evicted text was suppressed")
	}
	if emit, _ := m.allowRSAWarning(ip, "e"); emit {
		t.Fatal("newest text was not retained")
	}
}

func TestRSAWarning_OtherAddressLogsWhilePeerIsQuiet(t *testing.T) {
	cur := time.Unix(1_700_000_000, 0)
	m := NewManager(Options{Now: func() time.Time { return cur }})
	log, buf := warnLog()
	const ipA = uint32(0x0100007F)
	const ipB = uint32(0x0200007F)
	m.ReportRSADecryptFailure(log, ipA, netmsg.ErrRSASize)
	m.ReportRSADecryptFailure(log, ipA, netmsg.ErrRSASize)
	m.ReportRSADecryptFailure(log, ipB, netmsg.ErrRSASize)
	got := buf.String()
	if strings.Count(got, netmsg.ErrRSASize.Error()) != 2 {
		t.Fatalf("log = %q", got)
	}
	if strings.Count(got, "(IP: 127.0.0.1)") != 1 || strings.Count(got, "(IP: 127.0.0.2)") != 1 {
		t.Fatalf("addresses = %q", got)
	}
	if strings.Contains(got, "suppressed") {
		t.Fatalf("a quiet peer suppressed the other address: %q", got)
	}
}

func warnLog() (*textlog.Logger, *bytes.Buffer) {
	buf := &bytes.Buffer{}
	return textlog.New(textlog.Options{Console: buf, Now: func() time.Time { return time.Unix(0, 0) }}), buf
}
