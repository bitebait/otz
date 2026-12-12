// SPDX-License-Identifier: GPL-3.0-or-later

package protogame

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/netmsg"
)

func extFrame(op byte, payload []byte) []byte {
	frame := make([]byte, 4+len(payload))
	frame[0] = 0x32
	frame[1] = op
	frame[2] = byte(len(payload))
	frame[3] = byte(len(payload) >> 8)
	copy(frame[4:], payload)
	return frame
}

func TestExtendedOpcodeSizes(t *testing.T) {
	e, c := acceptedEnv(t, false)
	cases := []struct {
		n    int
		fill byte
		post bool
	}{
		{n: 0, post: true},
		{n: 1, fill: 'A', post: true},
		{n: netmsg.MaxStringSize, fill: 'B', post: true},
		{n: netmsg.MaxStringSize + 1, fill: 'C', post: false},
	}
	for _, tc := range cases {
		payload := make([]byte, tc.n)
		for i := range payload {
			payload[i] = tc.fill
		}
		e.post.take()
		c.sendOp(extFrame(7, payload)...)
		if !tc.post {
			c.sendOp(0x1E)
			if got := e.next(); got != "Ping(5)" {
				t.Fatalf("size %d: %s", tc.n, got)
			}
			e.noneNow()
			if posts := e.post.take(); len(posts) != 1 || posts[0] != "post" {
				t.Fatalf("size %d posts = %v, want one ping post", tc.n, posts)
			}
			continue
		}
		want := fmt.Sprintf("ExtendedOpcode(5,7,%q)", string(payload))
		if got := e.next(); got != want {
			t.Fatalf("size %d: len %d, want %d", tc.n, len(got), len(want))
		}
		if posts := e.post.take(); len(posts) != 1 || posts[0] != "post" {
			t.Fatalf("size %d posts = %v", tc.n, posts)
		}
	}
}

func TestExtendedOpcodeNUL(t *testing.T) {
	e, c := acceptedEnv(t, false)
	payload := []byte{0, 'A', 0, 0xFF}
	c.sendOp(extFrame(3, payload)...)
	want := fmt.Sprintf("ExtendedOpcode(5,3,%q)", string(payload))
	if got := e.next(); got != want {
		t.Fatalf("got %s", got)
	}
}

func TestExtendedOpcodeRate(t *testing.T) {
	e, c := acceptedEnv(t, false)
	now := time.Unix(1_700_000_000, 0)
	e.srv.d.Now = func() time.Time { return now }
	for i := 0; i < extendedOpcodeBurst; i++ {
		c.sendOp(0x32, 1, 0, 0)
		if got := e.next(); got != `ExtendedOpcode(5,1,"")` {
			t.Fatalf("admission %d: %s", i, got)
		}
	}
	e.post.take()
	c.sendOp(0x32, 1, 0, 0)
	c.sendOp(0x1E)
	if got := e.next(); got != "Ping(5)" {
		t.Fatalf("after the burst: %s", got)
	}
	e.noneNow()
	if posts := e.post.take(); len(posts) != 1 || posts[0] != "post" {
		t.Fatalf("posts after the extra frame = %v", posts)
	}

	now = now.Add(time.Second / extendedOpcodeRate)
	c.sendOp(0x32, 1, 0, 0)
	if got := e.next(); got != `ExtendedOpcode(5,1,"")` {
		t.Fatalf("refilled admission: %s", got)
	}
	now = now.Add(time.Second / extendedOpcodeRate / 2)
	c.sendOp(0x32, 1, 0, 0)
	c.sendOp(0x1E)
	if got := e.next(); got != "Ping(5)" {
		t.Fatalf("half credit: %s", got)
	}
	e.noneNow()
	now = now.Add(time.Second / extendedOpcodeRate / 2)
	c.sendOp(0x32, 1, 0, 0)
	if got := e.next(); got != `ExtendedOpcode(5,1,"")` {
		t.Fatalf("second half: %s", got)
	}

	c.sendOp(0xA0, 2, 1, 1)
	if got := e.next(); got != "FightModes(5,1,1,0)" {
		t.Fatalf("fight modes while the opcode bucket is empty: %s", got)
	}

	other := e.dial()
	e.login(other)
	e.sync()
	e.noneNow()
	other.sendOp(0x32, 1, 0, 0)
	if got := e.next(); got != `ExtendedOpcode(5,1,"")` {
		t.Fatalf("other session: %s", got)
	}
}

func TestExtendedOpcodeClosedSessionDropsPosted(t *testing.T) {
	e, c := acceptedEnv(t, false)
	held := &heldQueue{note: make(chan struct{}, 1)}
	e.srv.d.Queue = held
	c.sendOp(extFrame(4, []byte{'Z'})...)
	held.wait(t, 1)
	c.nc.Close()
	held.wait(t, 2)
	if !c.session.Closing() {
		t.Fatal("session still open")
	}
	held.mu.Lock()
	tasks := append([]dispatch.Task(nil), held.tasks...)
	held.mu.Unlock()
	tasks[0]()
	e.noneNow()
	e.srv.d.Queue = e.post
	tasks[1]()
	if got := e.next(); got != "Detached(5)" {
		t.Fatalf("after close: %s", got)
	}
}

type heldQueue struct {
	mu    sync.Mutex
	tasks []dispatch.Task
	note  chan struct{}
}

func (h *heldQueue) Post(task dispatch.Task) bool {
	h.mu.Lock()
	h.tasks = append(h.tasks, task)
	h.mu.Unlock()
	select {
	case h.note <- struct{}{}:
	default:
	}
	return true
}

func TestExtendedOpcodeBucket(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	s := &Session{d: &Deps{Now: func() time.Time { return now }}}
	msg := netmsg.NewNetworkMessage()
	body := msg.BodyBuffer()
	n := netmsg.MaxStringSize + 1
	body[0] = 9
	body[1] = byte(n)
	body[2] = byte(n >> 8)
	msg.SetReceived(3 + n)
	s.parseExtendedOpcode(nil, msg, 5)
	for i := 0; i < extendedOpcodeBurst; i++ {
		if !s.admitExtendedOpcode(now) {
			t.Fatalf("admission %d after an oversized frame", i)
		}
	}
	if s.admitExtendedOpcode(now) {
		t.Fatal("one past the burst was admitted")
	}
	rewound := now.Add(-time.Hour)
	if s.admitExtendedOpcode(rewound) {
		t.Fatal("a backward clock granted credit")
	}
	now = now.Add(time.Second / extendedOpcodeRate / 2)
	if s.admitExtendedOpcode(now) {
		t.Fatal("half a credit was a full admission")
	}
	now = now.Add(time.Second / extendedOpcodeRate / 2)
	if !s.admitExtendedOpcode(now) {
		t.Fatal("two half credits did not make one admission")
	}
	now = now.Add(2 * time.Second)
	for i := 0; i < extendedOpcodeBurst; i++ {
		if !s.admitExtendedOpcode(now) {
			t.Fatalf("refilled admission %d", i)
		}
	}
	if s.admitExtendedOpcode(now) {
		t.Fatal("refill passed the burst")
	}

	other := &Session{d: s.d}
	if !other.admitExtendedOpcode(now) {
		t.Fatal("a new session did not start full")
	}
}

func TestExtendedOpcodeStatsWire(t *testing.T) {
	stats := statsView{
		Health: 65536, MaxHealth: 90000, FreeCap: -1.25, Experience: 8,
		Level: 65536, LevelPercent: 55, Mana: 70000, MaxMana: 100000,
		MagLevel: 256, MagLevelPercent: 77, Soul: 12, StaminaMinutes: 10,
	}
	eq(t, "0xA0 outbound", payload(func(m *netmsg.OutputMessage) { putStats(m, stats) }),
		0xA0, 0xFF, 0xFF, 0xFF, 0xFF, 0, 0, 0, 0, 8, 0, 0, 0, 0xFF, 0xFF, 55,
		0xFF, 0xFF, 0xFF, 0xFF, 255, 77, 12, 10, 0)

	e, c := acceptedEnv(t, false)
	c.sendOp(0xA0, 2, 1, 1)
	if got := e.next(); got != "FightModes(5,1,1,0)" {
		t.Fatalf("0xA0 inbound: %s", got)
	}
}

func (h *heldQueue) wait(t *testing.T, n int) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		h.mu.Lock()
		got := len(h.tasks)
		h.mu.Unlock()
		if got >= n {
			return
		}
		select {
		case <-h.note:
		case <-deadline:
			t.Fatalf("held tasks = %d, want %d", got, n)
		}
	}
}
