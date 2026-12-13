// SPDX-License-Identifier: GPL-3.0-or-later

package protogame

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/persist/persisttest"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/server/servertest"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/textlog"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

func acceptedEnv(t *testing.T, accountManager bool) (*env, *tclient) {
	t.Helper()
	return acceptedEnvAfter(t, accountManager, nil)
}

// Run the hook on the dispatcher between Login and Accept.
func acceptedEnvAfter(t *testing.T, accountManager bool, beforeAccept func()) (*env, *tclient) {
	t.Helper()
	e := newEnv(t, envOpts{})
	var session *Session
	e.cmds.onLogin = func(req world.LoginRequest, cl world.GameClient) {
		session = cl.(*Session)
		if beforeAccept != nil {
			beforeAccept()
		}
		cl.Accept(5, accountManager)
	}
	c := e.dial()
	e.login(c)
	e.sync()
	c.session = session
	e.post.take()
	return e, c
}

func acceptedTestclient(t *testing.T) (*env, *testclient.Game) {
	t.Helper()
	e := newEnv(t, envOpts{})
	e.cmds.onLogin = func(_ world.LoginRequest, cl world.GameClient) { cl.Accept(5, false) }
	g := dialTestclientHero(t, e, nil)
	select {
	case <-e.cmds.reqs:
	case <-time.After(3 * time.Second):
		t.Fatal("login did not reach the dispatcher")
	}
	e.sync()
	e.post.take()
	return e, g
}

func dialTestclientHero(t *testing.T, e *env, itemKind func(uint16) testclient.ItemKind) *testclient.Game {
	t.Helper()
	g, err := e.dialGame(testclient.GameParams{
		Account: "acc", Character: "Hero", Password: "secret", Timeout: 3 * time.Second, Items: itemKind,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = g.Close() })
	return g
}

func catalogItemKind(cat *items.Catalog) func(uint16) testclient.ItemKind {
	return func(cid uint16) testclient.ItemKind {
		if it := cat.ByClientID(int32(cid)); it != nil {
			return testclient.ItemKind{
				HasCount: it.Stackable || it.IsSplash() || it.IsFluidContainer(),
				Ground:   it.IsGroundTile(),
				OnTop:    it.AlwaysOnTop,
			}
		}
		return testclient.ItemKind{}
	}
}

func waitForLoginStats(t *testing.T, g *testclient.Game) {
	t.Helper()
	if _, err := g.Wait(func(ev testclient.Event) bool { return ev.Op == 0xA1 }, 3*time.Second); err != nil {
		t.Fatalf("login: %v", err)
	}
}

func le16(v int) []byte { return []byte{byte(v), byte(v >> 8)} }

func TestDecodeOpcodes(t *testing.T) {
	say := func(class byte, rest ...byte) []byte {
		b := append([]byte{0x96, class}, rest...)
		return b
	}
	str := func(s string) []byte { return append(le16(len(s)), s...) }
	cat := func(parts ...[]byte) []byte {
		var out []byte
		for _, p := range parts {
			out = append(out, p...)
		}
		return out
	}
	cases := []struct {
		name string
		pkt  []byte
		want string
		kind string
	}{
		{"0x14 logout", []byte{0x14}, "Logout(5)", "post"},
		{"0x1E ping", []byte{0x1E}, "Ping(5)", "post"},
		{"0x64 autowalk", []byte{0x64, 9, 1, 2, 3, 4, 5, 6, 7, 8, 9}, "AutoWalk(5,[1 7 0 6 3 4 2 5])", "post"},
		{"0x64 empty", []byte{0x64, 0}, "AutoWalk(5,[])", "post"},
		{"0x65 north", []byte{0x65}, "Move(5,0)", "post"},
		{"0x66 east", []byte{0x66}, "Move(5,1)", "post"},
		{"0x67 south", []byte{0x67}, "Move(5,2)", "post"},
		{"0x68 west", []byte{0x68}, "Move(5,3)", "post"},
		{"0x69 stop", []byte{0x69}, "StopAutoWalk(5)", "post"},
		{"0x6A northeast", []byte{0x6A}, "Move(5,7)", "post"},
		{"0x6B southeast", []byte{0x6B}, "Move(5,5)", "post"},
		{"0x6C southwest", []byte{0x6C}, "Move(5,4)", "post"},
		{"0x6D northwest", []byte{0x6D}, "Move(5,6)", "post"},
		{"0x6F turn north", []byte{0x6F}, "Turn(5,0)", "post"},
		{"0x70 turn east", []byte{0x70}, "Turn(5,1)", "post"},
		{"0x71 turn south", []byte{0x71}, "Turn(5,2)", "post"},
		{"0x72 turn west", []byte{0x72}, "Turn(5,3)", "post"},
		{"0x8C look", cat([]byte{0x8C}, le16(32000), le16(31000), []byte{7}, le16(2160), []byte{0xFF}), "LookAt(5,32000/31000/7,2160,-1)", "post"},
		{"0x82 use on the map", cat([]byte{0x82}, le16(32000), le16(31000), []byte{7}, le16(1387), []byte{2, 0}),
			"UseItem(5,32000/31000/7,2,0,1387,false)", "post"},
		{"0x82 stackpos 255 = -1 and index", cat([]byte{0x82}, le16(100), le16(200), []byte{6}, le16(0x0102), []byte{0xFF, 9}),
			"UseItem(5,100/200/6,-1,9,258,false)", "post"},
		{"0x82 inventory (y = slot)", cat([]byte{0x82}, le16(0xFFFF), le16(6), []byte{0}, le16(2376), []byte{0, 0}),
			"UseItem(5,65535/6/0,0,0,2376,false)", "post"},
		{"0x82 hotkey", cat([]byte{0x82}, le16(0xFFFF), le16(0), []byte{0}, le16(2273), []byte{0, 0}),
			"UseItem(5,65535/0/0,0,0,2273,true)", "post"},
		{"0x82 near hotkey (z != 0)", cat([]byte{0x82}, le16(0xFFFF), le16(0), []byte{1}, le16(2273), []byte{0, 0}),
			"UseItem(5,65535/0/1,0,0,2273,false)", "post"},
		{"0x83 use with", cat([]byte{0x83}, le16(0xFFFF), le16(6), []byte{0}, le16(2268), []byte{3},
			le16(101), le16(199), []byte{7}, le16(1387), []byte{1}),
			"UseItemEx(5,65535/6/0,3,2268,101/199/7,1,1387,false)", "post"},
		{"0x83 hotkey, stackpos 255 on both", cat([]byte{0x83}, le16(0xFFFF), le16(0), []byte{0}, le16(2268), []byte{0xFF},
			le16(0xFFFF), le16(7), []byte{0}, le16(0), []byte{0xFF}),
			"UseItemEx(5,65535/0/0,-1,2268,65535/7/0,-1,0,true)", "post"},
		{"0x84 battle window", cat([]byte{0x84}, le16(0xFFFF), le16(6), []byte{0}, le16(2268), []byte{0},
			[]byte{0x78, 0x56, 0x34, 0x12}),
			"UseBattleWindow(5,65535/6/0,0,305419896,2268,false)", "post"},
		{"0x84 hotkey", cat([]byte{0x84}, le16(0xFFFF), le16(0), []byte{0}, le16(2268), []byte{0xFF},
			[]byte{1, 0, 0, 0x10}),
			"UseBattleWindow(5,65535/0/0,-1,268435457,2268,true)", "post"},
		{"0x96 say", say(1, str("exura")...), `Say(5,0,1,"","exura")`, "post"},
		{"0x96 whisper", say(2, str("psst")...), `Say(5,0,2,"","psst")`, "post"},
		{"0x96 yell", say(3, str("HEY")...), `Say(5,0,3,"","HEY")`, "post"},
		{"0x96 private", cat(say(6), str("Bob"), str("oi")), `Say(5,0,6,"Bob","oi")`, "post"},
		{"0x96 channel", cat(say(7), le16(9), str("ola")), `Say(5,9,7,"","ola")`, "post"},
		{"0xA0 balanced", []byte{0xA0, 2, 1, 1}, "FightModes(5,1,1,0)", "post"},
		{"0xA0 defense", []byte{0xA0, 3, 0, 0}, "FightModes(5,2,0,1)", "post"},
		{"0xA0 default", []byte{0xA0, 255, 2, 2}, "FightModes(5,0,0,1)", "post"},
		{"0xA1 with two reserved bytes", []byte{0xA1, 0x78, 0x56, 0x34, 0x12, 1, 2, 3, 4, 5, 6, 7, 8}, "Attack(5,305419896)", "post"},
		{"0xA1 with one reserved byte", []byte{0xA1, 0x78, 0x56, 0x34, 0x12, 1, 2, 3, 4}, "Attack(5,305419896)", "post"},
		{"0xA1 with no reserved bytes", []byte{0xA1, 0x98, 0xBA, 0xDC, 0xFE}, "Attack(5,4275878552)", "post"},
		{"0xA1 reserved field truncated", []byte{0xA1, 0x78, 0x56, 0x34, 0x12, 1, 2, 3, 4, 5}, "Attack(5,305419896)", "post"},
		{"0xA1 zero target", []byte{0xA1, 0, 0, 0, 0}, "Attack(5,0)", "post"},
		{"0xA2 follow", []byte{0xA2, 0x98, 0xBA, 0xDC, 0xFE}, "Follow(5,4275878552)", "post"},
		{"0xBE cancel", []byte{0xBE}, "CancelAttack(5)", "post"},
	}
	e, c := acceptedEnv(t, false)
	for _, k := range cases {
		c.sendOp(k.pkt...)
		if got := e.next(); got != k.want {
			t.Errorf("%s: %s, expected %s", k.name, got, k.want)
		}
		if got := e.post.take(); len(got) != 1 || got[0] != k.kind {
			t.Errorf("%s: posted task %v, expected [%s]", k.name, got, k.kind)
		}
	}
	e.none()
}

func (f *fakeCmds) PlayerUnknownByte(pid uint32, client world.SessionClient) {
	f.rec("UnknownByte(%d,%t)", pid, client == f.currentClient)
}

func TestAutoWalkUnsignedCount(t *testing.T) {
	e, c := acceptedEnv(t, false)
	for _, count := range []byte{127, 128, 255} {
		pkt := append([]byte{0x64, count}, bytes.Repeat([]byte{1}, int(count)-1)...)
		c.sendOp(append(pkt, 3)...)
		want := "AutoWalk(5,[" + strings.Repeat("1 ", int(count)-1) + "0])"
		if got := e.next(); got != want {
			t.Fatalf("count %d: received route wrong: %s", count, got)
		}
	}
	c.sendOp(0x69)
	if got := e.next(); got != "StopAutoWalk(5)" {
		t.Fatalf("cancellation after 0x64: %s", got)
	}
}

func TestUnknownBytePostsForCurrentPlayer(t *testing.T) {
	e, c := acceptedEnv(t, false)
	cfg, err := e.srv.d.Config.Load().WithBool(config.BanUnknownBytes, true)
	if err != nil {
		t.Fatal(err)
	}
	e.srv.d.Config.Store(cfg)

	c.sendOp(0xF9)
	if got := e.next(); got != "UnknownByte(5,true)" {
		t.Fatalf("command for the player and the accepted session: %s", got)
	}
	if got := e.post.take(); len(got) != 1 || got[0] != "post" {
		t.Fatalf("expected one task without a deadline: %v", got)
	}

	replacement := make(chan world.GameClient, 1)
	defer close(replacement)
	e.q.Post(func() { e.cmds.currentClient = <-replacement })
	c.sendOp(0xF9)
	c.sendOp(0x1E)
	posted := e.post.wait(t, 2)
	if len(posted) != 2 || posted[0] != "post" || posted[1] != "post" {
		t.Fatalf("expected violation and queued ping before the switch: %v", posted)
	}
	replacement <- &Session{}
	if got := e.next(); got != "Ping(5)" {
		t.Fatalf("the replaced session's command reached the World: %s", got)
	}
}

func TestOverrunClosesSession(t *testing.T) {
	cases := map[string][]byte{
		"short look":                   {0x8C, 1, 2, 3},
		"short autowalk":               {0x64, 5, 1, 2},
		"say without text":             {0x96, 1},
		"say truncated text":           {0x96, 1, 9, 0, 'a'},
		"short private say":            {0x96, 6, 4, 0, 'B'},
		"short channel say":            {0x96, 7, 1},
		"short modes":                  {0xA0, 2, 1},
		"short attack":                 {0xA1, 1, 2, 3},
		"short follow":                 {0xA2, 1, 2, 3},
		"use without index":            {0x82, 1, 0, 2, 0, 7, 3, 0, 5},
		"short use":                    {0x82, 1, 0, 2},
		"use-with without destination": {0x83, 1, 0, 2, 0, 7, 3, 0, 5, 1, 0, 2, 0, 7, 3, 0},
		"use-with short":               {0x83, 1, 0, 2, 0, 7},
		"window without creature":      {0x84, 1, 0, 2, 0, 7, 3, 0, 5, 1, 2, 3},
		"short window":                 {0x84, 1, 0},
	}
	for name, pkt := range cases {
		t.Run(name, func(t *testing.T) {
			e, c := acceptedEnv(t, false)
			c.sendOp(pkt...)
			c.expectClosed()
			if got := e.next(); got != "Detached(5)" {
				t.Fatalf("got %s", got)
			}
			e.noneNow() // Detached follows all commands posted by the reader.
		})
	}
}

func TestOverrunClosesSessionWithSlowAccept(t *testing.T) {
	e := newEnv(t, envOpts{})
	entered := make(chan struct{})
	hold := make(chan struct{})
	var session *Session
	e.cmds.onLogin = func(_ world.LoginRequest, cl world.GameClient) {
		session = cl.(*Session)
		close(entered)
		<-hold
		cl.Accept(5, false)
	}
	c := e.dial()
	loginDone := make(chan struct{})
	go func() {
		e.login(c)
		close(loginDone)
	}()
	deadline := testWaitDeadline(t)
	select {
	case <-entered:
	case <-deadline:
		t.Fatal("login did not reach Accept")
	}
	// The login task is inside onLogin. A witness posted now cannot run until Accept returns.
	witness := make(chan struct{})
	if !e.q.Post(func() { close(witness) }) {
		t.Fatal("queue refused the witness")
	}
	select {
	case <-witness:
		t.Fatal("queue ran work while Accept was held")
	default:
	}
	close(hold)
	select {
	case <-witness:
	case <-deadline:
		t.Fatal("Accept did not release the queue")
	}
	select {
	case <-loginDone:
	case <-deadline:
		t.Fatal("login did not finish")
	}
	c.session = session
	e.post.take()
	c.sendOp(0x8C, 1, 2, 3)
	c.expectClosed()
	if got := e.next(); got != "Detached(5)" {
		t.Fatalf("got %s", got)
	}
	e.noneNow()
}

// A barrier must wait for the preceding slow login.
func TestEnvSyncWaitsForQueuedWork(t *testing.T) {
	e := newEnv(t, envOpts{})
	gate := make(chan struct{})
	entered := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	defer release()
	var ran atomic.Bool
	if !e.q.Post(func() {
		close(entered)
		<-gate
		ran.Store(true)
	}) {
		t.Fatal("queue refused the task")
	}
	deadline := testWaitDeadline(t)
	select {
	case <-entered:
	case <-deadline:
		t.Fatal("the queued task did not start")
	}
	// Post returns once the witness is queued. The worker is inside the
	// previous task, so the witness cannot have run.
	witness := make(chan struct{})
	if !e.q.Post(func() { close(witness) }) {
		t.Fatal("queue refused the witness")
	}
	select {
	case <-witness:
		t.Fatal("sync would return while the previous task still holds the queue")
	default:
	}
	result := make(chan error, 1)
	go func() { result <- e.syncErr() }()
	release()
	select {
	case <-witness:
	case <-deadline:
		t.Fatal("the queued task did not finish")
	}
	select {
	case err := <-result:
		if err != nil {
			t.Errorf("sync: %v", err)
		}
	case <-deadline:
		t.Error("sync did not return after the task finishes")
	}
	if !ran.Load() {
		t.Error("the previous task did not run before the barrier")
	}
}

func TestAccountManagerBranch(t *testing.T) {
	e, c := acceptedEnv(t, true)
	c.sendOp(0x14)
	if got := e.next(); got != "Logout(5)" {
		t.Fatalf("got %s", got)
	}
	c.sendOp(0x96, 1, 2, 0, 'o', 'i')
	if got := e.next(); got != `Say(5,0,1,"","oi")` {
		t.Fatalf("got %s", got)
	}
	e.post.take()
	c.sendOp(0x65)
	c.sendOp(0x1E)
	c.sendOp(0xA0, 2, 1, 1)
	c.sendOp(0xA1, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)
	c.sendOp(0xBE)
	c.sendOp(0x82, 1, 0, 2, 0, 7, 3, 0, 5, 0)
	c.sendOp(0x83, 1)
	c.sendOp(0x84, 1)
	e.none()
	waitKinds(t, e, 8)
}

func waitKinds(t *testing.T, e *env, n int) {
	t.Helper()
	all := e.post.wait(t, n)
	if len(all) != n {
		t.Fatalf("posted tasks = %v", all)
	}
	for _, k := range all {
		if k != "post" {
			t.Fatalf("expected Post, came %v", all)
		}
	}
}

// EndFrame hands buffered output to the writer after a dispatcher task.
func TestEndFrameDeliversPendingOnce(t *testing.T) {
	e := newEnv(t, envOpts{})
	e.cmds.onLogin = func(req world.LoginRequest, cl world.GameClient) {
		cl.Accept(5, false)
		cl.SendTextMessage(enums.MSG_STATUS_SMALL, "hi")
		cl.SendCancel("no")
		cl.SendVIP(9, "Al", true)
	}
	c := e.dial()
	e.login(c)
	got := c.readPayload()
	want := []byte{0xB4, 0x1A, 2, 0, 'h', 'i', 0xB4, 0x1A, 2, 0, 'n', 'o', 0xD2, 9, 0, 0, 0, 2, 0, 'A', 'l', 1}
	if string(got) != string(want) {
		t.Fatalf("frame = % x\nexpected % x", got, want)
	}

	c.sendOp(0x1E)
	if got := e.next(); got != "Ping(5)" {
		t.Fatalf("got %s", got)
	}
	e.cmds.onLogin = nil
	e.sync()
	c.expectNothing()
}

func TestInitialFramesWaitForLoginDecision(t *testing.T) {
	for _, accept := range []bool{true, false} {
		name := "accepted"
		if !accept {
			name = "refused"
		}
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, envOpts{})
			var s *Session
			e.cmds.onLogin = func(_ world.LoginRequest, cl world.GameClient) {
				s = cl.(*Session)
				s.HoldLoginOutput()
				s.SendCancel("first")
				s.outWithSpace(netmsg.MaxSize).PutU8(0x1E)
			}
			c := e.dial()
			e.login(c)
			c.expectNothing()
			if !e.q.Post(func() {
				if accept {
					s.Accept(5, false)
				} else {
					s.DisconnectClient(0x14, "refused")
				}
			}) {
				t.Fatal("dispatch rejected login decision")
			}
			if !accept {
				if got, want := c.readPayload(), []byte{0x14, 7, 0, 'r', 'e', 'f', 'u', 's', 'e', 'd'}; !bytes.Equal(got, want) {
					t.Fatalf("refusal frame = % x, want % x", got, want)
				}
				return
			}
			if got, want := c.readPayload(), []byte{0xB4, 0x1A, 5, 0, 'f', 'i', 'r', 's', 't'}; !bytes.Equal(got, want) {
				t.Fatalf("first frame = % x, want % x", got, want)
			}
			if got := c.readPayload(); !bytes.Equal(got, []byte{0x1E}) {
				t.Fatalf("second frame = % x, want 1e", got)
			}
		})
	}
}

func TestSendWorldLightAfterLogin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "groups.xml")
	const xml = `<groups><group id="0" name="Player"/><group id="1" name="Full Light" customFlags="2048"/></groups>`
	if err := os.WriteFile(path, []byte(xml), 0600); err != nil {
		t.Fatal(err)
	}
	groups, _, err := datapack.LoadGroups(path)
	if err != nil {
		t.Fatal(err)
	}

	pos := position.Position{X: 100, Y: 200, Z: 7}
	h := loginHeroWith(t, envOpts{}, groups, pos, pos.X, pos.X, pos.Y, pos.Y)
	light := enums.LightInfo{Level: 0x12A, Color: 0x1D7}
	h.onQueue(func() { h.client.SendWorldLight(light) })
	eq(t, "ambient light", h.c.readPayload(), 0x82, 0x2A, 0xD7)

	h.onQueue(func() {
		h.game.PlayerByID(h.pid).SetGroup(1)
		h.client.SendWorldLight(light)
	})
	eq(t, "ambient light with full light", h.c.readPayload(), 0x82, 0xFF, 0xD7)
}

func disconnectPayload(code byte, text string) []byte {
	return append([]byte{code, byte(len(text)), byte(len(text) >> 8)}, text...)
}

func (c *tclient) expectDisconnect(code byte, text string) {
	c.t.Helper()
	got := c.readPayload()
	if want := disconnectPayload(code, text); string(got) != string(want) {
		c.t.Fatalf("reply\n got %q\nwant %q", got, want)
	}
	c.expectClosed()
}

func TestChallengeOnConnect(t *testing.T) {
	e := newEnv(t, envOpts{})
	c := e.dial()
	// Outer size, Adler-32, inner size and the unencrypted challenge.
	want := []byte{0x0C, 0, 0x26, 0, 0xF2, 0, 6, 0, 0x1F, 0, 0, 0, 0, 0}
	got := make([]byte, len(want))
	if err := c.nc.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(c.nc, got); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("challenge = %x, want %x", got, want)
	}
}

func TestFirstPacketRefusals(t *testing.T) {
	type tc struct {
		name  string
		setup func(e *env)
		send  func(c *tclient)
		code  byte
		text  string
		lua   string
	}
	good := func(c *tclient) { c.sendFirst(2, 860, false, "acc", "Hero", "secret") }
	cases := []tc{
		{name: "wrong version", send: func(c *tclient) { c.sendFirst(2, 859, false, "acc", "Hero", "secret") }, code: 0x14, text: "Only clients with protocol 8.6 allowed!"},
		{name: "starting", setup: func(e *env) { e.status.SetState(world.GAMESTATE_STARTUP) }, send: good, code: 0x14, text: "Gameworld is just starting up, please wait."},
		{name: "init", setup: func(e *env) { e.status.SetState(world.GAMESTATE_INIT) }, send: good, code: 0x14, text: "Gameworld is just starting up, please wait."},
		{name: "maintenance", setup: func(e *env) { e.status.SetState(world.GAMESTATE_MAINTAIN) }, send: good, code: 0x14, text: "Gameworld is under maintenance, please re-connect in a while."},
		{name: "banned IP", setup: func(e *env) { e.store.ipBan = true }, send: good, code: 0x14, text: "Your IP is banished!"},
		{name: "missing account", send: func(c *tclient) { c.sendFirst(2, 860, false, "nope", "Hero", "secret") }, code: 0x14, text: "Invalid account name."},
		{name: "wrong password", send: func(c *tclient) { c.sendFirst(2, 860, false, "acc", "Hero", "wrong") }, code: 0x14, text: "Invalid password."},
		{name: "character from another account", send: func(c *tclient) { c.sendFirst(2, 860, false, "acc", "Stranger", "secret") }, code: 0x14, text: "Invalid password."},
		{name: "empty name without account manager or cast", send: func(c *tclient) { c.sendFirst(2, 860, false, "", "Hero", "") }, code: 0x0A, text: "Invalid account name."},
		{name: "cast without list", code: 0x14, text: "Cast not found.\nPlease refresh your login list.", lua: "enableCast = true\n"},
	}
	for _, k := range cases {
		t.Run(k.name, func(t *testing.T) {
			e := newEnv(t, envOpts{lua: k.lua})
			if k.setup != nil {
				k.setup(e)
			}
			c := e.dial()
			c.readPayload()
			if k.send != nil {
				k.send(c)
			} else {
				c.sendFirst(2, 860, false, "", "Hero", "")
			}
			c.expectDisconnect(k.code, k.text)
			select {
			case r := <-e.cmds.reqs:
				t.Fatalf("Login should not be posted: %+v", r)
			default:
			}
		})
	}
}

func TestFirstPacketShutdownClosesSilently(t *testing.T) {
	e := newEnv(t, envOpts{})
	e.status.SetState(world.GAMESTATE_SHUTDOWN)
	c := e.dial()
	c.readPayload()
	c.sendFirst(2, 860, false, "acc", "Hero", "secret")
	c.expectClosed()
}

func TestFirstPacketBadRSAClosesSilently(t *testing.T) {
	e := newEnv(t, envOpts{})
	c := e.dial()
	c.readPayload()
	c.writeRaw([]byte{0x0A, 2, 0, 0x5C, 0x03, 1, 2, 3})
	c.expectClosed()
}

func TestTooManyAttempts(t *testing.T) {
	e := newEnv(t, envOpts{})
	for i := 0; i < 4; i++ {
		e.mgr.AddAttempt(0x0100007F, 0x01, false)
	}
	c := e.dial()
	c.readPayload()
	c.sendFirst(2, 860, false, "acc", "Hero", "secret")
	c.expectDisconnect(0x14, "Too many connection attempts from your IP address, please try again later.")
}

func TestBannedAccountText(t *testing.T) {
	// The ban text uses the process zone, so the expected clock is formatted the same way.
	added := uint32(time.Date(2026, 3, 5, 14, 3, 9, 0, time.UTC).Unix())
	expires := int32(time.Date(2026, 4, 1, 0, 0, 5, 0, time.UTC).Unix())
	addedAt := time.Unix(int64(added), 0).Format("02 Jan 2006, 15:04:05")
	expiresAt := time.Unix(int64(expires), 0).Format("02 Jan 2006, 15:04:05")
	cases := []struct {
		name string
		ban  persist.BanRecord
		want string
	}{
		{"ban with admin", persist.BanRecord{Value: 7, Added: added, Expires: expires, AdminID: 3, Reason: 13,
			Action: enums.ACTION_BANISHMENT, Comment: "no bots"},
			"Your account has been banished at:\n" + addedAt + " by: Gamemaster Jo,\nfor the following reason:\nHacking" +
				".\nThe action taken was:\nBanishment.\nThe comment given was:\nno bots.\nYour banishment will be lifted at:\n" + expiresAt + "."},
		{"automatic ban", persist.BanRecord{Value: 7, Added: added, Expires: expires, Reason: 99,
			Action: enums.ACTION_BANFINAL, Comment: "x"},
			"Your account has been banished at:\n" + addedAt + " by: Automatic banishment,\nfor the following reason:\nUnknown Reason" +
				".\nThe action taken was:\nBanishment + Final Warning.\nThe comment given was:\nx.\nYour banishment will be lifted at:\n" + expiresAt + "."},
		{"deletion", persist.BanRecord{Value: 7, Added: added, Expires: -1, AdminID: 99, Reason: 0,
			Action: enums.ACTION_DELETION, Comment: "bye"},
			"Your account has been deleted at:\n" + addedAt + " by: Automatic ,\nfor the following reason:\nOffensive Name" +
				".\nThe action taken was:\nDeletion.\nThe comment given was:\nbye.\nYour account won't be undeleted.."},
	}
	for _, k := range cases {
		t.Run(k.name, func(t *testing.T) {
			e := newEnv(t, envOpts{})
			b := k.ban
			e.store.ban = &b
			c := e.dial()
			c.readPayload()
			c.sendFirst(2, 860, false, "acc", "Hero", "secret")
			c.expectDisconnect(0x14, k.want)
		})
	}

	e := newEnv(t, envOpts{})
	b := cases[0].ban
	e.store.ban = &b
	e.store.noBanFlag = true
	c := e.dial()
	e.login(c)
}

func TestLoginRequest(t *testing.T) {
	e := newEnv(t, envOpts{})
	c := e.dial()
	c.readPayload()
	c.sendFirst(2, 860, true, "acc", "Hero", "secret")
	req := <-e.cmds.reqs
	want := world.LoginRequest{Name: "Hero", AccountID: 7, OS: enums.CLIENTOS_WINDOWS, Version: 860, GameMaster: true, IP: 0x0100007F}
	if req.Ctx == nil {
		t.Fatal("LoginRequest.Ctx is nil")
	}
	req.Ctx = nil
	if req != want {
		t.Fatalf("LoginRequest = %+v", req)
	}
	if k := e.post.take(); len(k) != 1 || k[0] != "post" {
		t.Fatalf("tasks = %v", k)
	}
}

func TestExtendedOpcodeForOTClient(t *testing.T) {
	e := newEnv(t, envOpts{})
	c := e.dial()
	c.readPayload()
	c.sendFirst(0x0A, 860, false, "acc", "Hero", "secret")
	got := c.readPayload()
	if want := []byte{0x32, 0x00, 0x00, 0x00}; string(got) != string(want) {
		t.Fatalf("extended opcode = %x", got)
	}
	<-e.cmds.reqs
}

func TestPacketsDroppedUntilAccept(t *testing.T) {
	e := newEnv(t, envOpts{})
	c := e.dial()
	e.login(c)
	c.sendOp(0x1E)
	c.sendOp(0x65)
	e.none()
}

func TestDetachedAfterClose(t *testing.T) {
	e := newEnv(t, envOpts{})
	e.cmds.onLogin = func(req world.LoginRequest, cl world.GameClient) { cl.Accept(55, false) }
	c := e.dial()
	e.login(c)
	c.nc.Close()
	if got := e.next(); got != "Detached(55)" {
		t.Fatalf("got %s", got)
	}
	e.none()
}

var testKey = [4]uint32{0x01020304, 0x05060708, 0x090A0B0C, 0x0D0E0F10}

type fakeStore struct {
	persisttest.Stub

	mu        sync.Mutex
	accounts  map[string]uint32
	passwords map[uint32]string
	chars     map[uint32]map[string]bool
	ipBan     bool
	ban       *persist.BanRecord
	noBanFlag bool
	names     map[uint32]string
	flagCalls int
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		accounts:  map[string]uint32{"1": 1, "acc": 7},
		passwords: map[uint32]string{1: "1", 7: "secret"},
		chars:     map[uint32]map[string]bool{7: {"Hero": true}, 1: {"Account Manager": true}},
		names:     map[uint32]string{3: "Gamemaster Jo"},
	}
}

func (f *fakeStore) GetAccountID(name string) (uint32, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id, ok := f.accounts[name]
	return id, ok
}
func (f *fakeStore) LoadAccount(id uint32, preLoad bool) persist.Account { return persist.Account{} }
func (f *fakeStore) RemovePremium(a persist.Account)                     {}
func (f *fakeStore) GetPassword(id uint32, character string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.passwords[id]
	if !ok {
		return "", false
	}
	if character != "" && character != "Account Manager" && !f.chars[id][character] {
		return "", false
	}
	return p, true
}
func (f *fakeStore) HasFlag(id uint32, flag enums.PlayerFlags) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.flagCalls++
	return flag == enums.PlayerFlag_CannotBeBanned && f.noBanFlag
}
func (f *fakeStore) HasCustomFlag(uint32, enums.PlayerCustomFlags) bool { return false }
func (f *fakeStore) GetNameByGUID(guid uint32, multiworld bool) (string, bool) {
	n, ok := f.names[guid]
	return n, ok
}
func (f *fakeStore) LoadPlayer(string, bool) (persist.PlayerRecord, bool) {
	return persist.PlayerRecord{}, false
}
func (f *fakeStore) SavePlayer(*persist.PlayerRecord, bool, bool) bool { return true }
func (f *fakeStore) UpdateOnlineStatus(uint32, bool) bool              { return true }
func (f *fakeStore) IsIPBanished(ip, mask uint32) bool                 { return f.ipBan }
func (f *fakeStore) IsPlayerBanished(uint32, persist.PlayerBan) bool   { return false }
func (f *fakeStore) IsAccountBanished(uint32, uint32) bool             { return false }
func (f *fakeStore) GetBanData(b persist.BanRecord) (persist.BanRecord, bool) {
	if f.ban != nil && b.Type == persist.BanAccount && b.Value == f.ban.Value {
		return *f.ban, true
	}
	return b, false
}
func (f *fakeStore) LoadMotd() (int32, string, bool) { return 0, "", false }
func (f *fakeStore) SaveMotd(int32, string) bool     { return true }
func (f *fakeStore) LoadRecord() (uint32, bool)      { return 0, false }

var _ LoginStore = (*fakeStore)(nil)

type fakeCmds struct {
	statementID        uint32
	calls              chan string
	onLogin            func(req world.LoginRequest, c world.GameClient)
	onAttack           func(pid, targetID uint32)
	onAuthenticateCast func(name, password string, source tools.NameSource) (world.CastTicket, string)
	nameMu             sync.Mutex
	wireNames          []wireName
	onRecordStatement  func(world.SessionClient, uint32, world.StatementEmission)
	onViewerPing       func(world.SessionClient)
	onPlayerLogout     func(uint32)
	reqs               chan world.LoginRequest
	cancels            chan world.SessionClient // CancelLogin calls, kept apart from calls.
	orderMu            sync.Mutex
	order              []string // Login and CancelLogin in queue order.
	currentClient      world.GameClient
}

func newFakeCmds() *fakeCmds {
	return &fakeCmds{calls: make(chan string, 256), reqs: make(chan world.LoginRequest, 8), cancels: make(chan world.SessionClient, 8)}
}

// wireName is one client name field and the encoding captured with it.
type wireName struct {
	kind, field string
	source      tools.NameSource
}

func (f *fakeCmds) noteWireName(kind, field string, source tools.NameSource) {
	f.nameMu.Lock()
	f.wireNames = append(f.wireNames, wireName{kind: kind, field: field, source: source})
	f.nameMu.Unlock()
}

func (f *fakeCmds) takeWireNames() []wireName {
	f.nameMu.Lock()
	defer f.nameMu.Unlock()
	out := append([]wireName(nil), f.wireNames...)
	f.wireNames = nil
	return out
}

func (f *fakeCmds) AuthenticateCastFrom(name, password string, source tools.NameSource) (world.CastTicket, string) {
	f.noteWireName("cast", name, source)
	if f.onAuthenticateCast != nil {
		return f.onAuthenticateCast(name, password, source)
	}
	return f.AuthenticateCast(name, password)
}

func (f *fakeCmds) PlayerSayFrom(pid uint32, ch uint16, class enums.SpeakClasses, recv, text string, source tools.NameSource) {
	f.noteWireName("say", recv, source)
	f.PlayerSay(pid, ch, class, recv, text)
}

func (f *fakeCmds) PlayerOpenPrivateChannelFrom(pid uint32, name string, source tools.NameSource) {
	f.noteWireName("private", name, source)
	f.PlayerOpenPrivateChannel(pid, name)
}

func (f *fakeCmds) PlayerChannelInviteFrom(pid uint32, name string, source tools.NameSource) {
	f.noteWireName("invite", name, source)
	f.PlayerChannelInvite(pid, name)
}

func (f *fakeCmds) PlayerChannelExcludeFrom(pid uint32, name string, source tools.NameSource) {
	f.noteWireName("exclude", name, source)
	f.PlayerChannelExclude(pid, name)
}

func (f *fakeCmds) PlayerProcessRuleViolationFrom(pid uint32, name string, source tools.NameSource) {
	f.noteWireName("report", name, source)
	f.PlayerProcessRuleViolation(pid, name)
}

func (f *fakeCmds) PlayerCloseRuleViolationFrom(pid uint32, name string, source tools.NameSource) {
	f.noteWireName("close-report", name, source)
	f.PlayerCloseRuleViolation(pid, name)
}

func (f *fakeCmds) PlayerAddVIPFrom(pid uint32, name string, source tools.NameSource) {
	f.noteWireName("vip", name, source)
	f.PlayerAddVIP(pid, name)
}

func (f *fakeCmds) PlayerViolationWindowFrom(pid uint32, client world.SessionClient, req world.RuleViolationRequest, source tools.NameSource) {
	f.noteWireName("violation", req.Target, source)
	f.PlayerViolationWindow(pid, client, req)
}

func (f *fakeCmds) PlayerUpdateHouseWindowFrom(pid uint32, list uint8, id uint32, text string, source tools.NameSource) {
	f.noteWireName("house", text, source)
	f.PlayerUpdateHouseWindow(pid, list, id, text)
}

func (f *fakeCmds) rec(format string, a ...any) { f.calls <- fmt.Sprintf(format, a...) }

func (f *fakeCmds) Login(req world.LoginRequest, c world.GameClient) {
	f.orderMu.Lock()
	f.order = append(f.order, "Login")
	f.orderMu.Unlock()
	f.currentClient = c
	f.reqs <- req
	if f.onLogin != nil {
		f.onLogin(req, c)
	}
}
func (f *fakeCmds) CancelLogin(c world.SessionClient) {
	f.orderMu.Lock()
	f.order = append(f.order, "CancelLogin")
	f.orderMu.Unlock()
	select {
	case f.cancels <- c:
	default:
	}
}
func (f *fakeCmds) ClientDetached(pid uint32, c world.SessionClient) {
	if f.currentClient == c {
		f.currentClient = nil
	}
	f.rec("Detached(%d)", pid)
}
func (f *fakeCmds) IsCurrentPlayerClient(_ uint32, c world.SessionClient) bool {
	return c == f.currentClient
}
func (f *fakeCmds) ReserveStatementID() uint32 {
	f.statementID++
	return f.statementID
}
func (f *fakeCmds) RecordStatement(c world.SessionClient, id uint32, emission world.StatementEmission) {
	if f.onRecordStatement != nil {
		f.onRecordStatement(c, id, emission)
	}
}
func (f *fakeCmds) ViewerPing(c world.SessionClient) {
	if f.onViewerPing != nil {
		f.onViewerPing(c)
	}
}
func (f *fakeCmds) AuthenticateCast(name, password string) (world.CastTicket, string) {
	return world.CastTicket{}, "Cast not found.\nPlease refresh your login list."
}
func (f *fakeCmds) ViewerSay(client world.SessionClient, ch uint16, class enums.SpeakClasses, text string) {
	f.rec("ViewerSay(%t,%d,%d,%q)", client == f.currentClient, ch, class, text)
}
func (f *fakeCmds) PlayerInviteToParty(pid, other uint32) { f.rec("InviteParty(%d,%d)", pid, other) }
func (f *fakeCmds) PlayerJoinParty(pid, leader uint32) {
	f.rec("JoinParty(%d,%d)", pid, leader)
}
func (f *fakeCmds) PlayerRevokePartyInvitation(pid, target uint32) {
	f.rec("RevokeParty(%d,%d)", pid, target)
}
func (f *fakeCmds) PlayerPassPartyLeadership(pid, target uint32) {
	f.rec("PassParty(%d,%d)", pid, target)
}
func (f *fakeCmds) PlayerLeaveParty(pid uint32) { f.rec("LeaveParty(%d)", pid) }
func (f *fakeCmds) PlayerSharePartyExperience(pid uint32, on bool) {
	f.rec("ShareExperience(%d,%t)", pid, on)
}
func (f *fakeCmds) PlayerAddVIP(pid uint32, name string) { f.rec("AddVIP(%d,%q)", pid, name) }
func (f *fakeCmds) PlayerRemoveVIP(pid, guid uint32)     { f.rec("RemoveVIP(%d,%d)", pid, guid) }
func (f *fakeCmds) PlayerQuestLog(pid uint32)            { f.rec("QuestLog(%d)", pid) }
func (f *fakeCmds) PlayerRequestOutfit(pid uint32)       { f.rec("RequestOutfit(%d)", pid) }
func (f *fakeCmds) PlayerChangeOutfit(pid uint32, o enums.Outfit) {
	f.rec("ChangeOutfit(%d,%d)", pid, o.LookType)
}
func (f *fakeCmds) ViewerLogout(world.SessionClient)          { f.rec("ViewerLogout()") }
func (f *fakeCmds) ViewerRequestChannels(world.SessionClient) { f.rec("ViewerChannels()") }
func (f *fakeCmds) ViewerOpenChannel(world.SessionClient)     { f.rec("ViewerOpenChannel()") }
func (f *fakeCmds) PlayerRotateItem(pid uint32, pos position.Position, sprite uint16, stack int16) {
	f.rec("Rotate(%d,%d/%d/%d,%d,%d)", pid, pos.X, pos.Y, pos.Z, sprite, stack)
}
func (f *fakeCmds) PlayerQuestLine(pid uint32, id uint16) { f.rec("QuestLine(%d,%d)", pid, id) }
func (f *fakeCmds) PlayerViolationWindow(pid uint32, client world.SessionClient, req world.RuleViolationRequest) {
	f.rec("Violation(%d,%t,%q,%d,%d,%q,%q,%d,%t)", pid, client == f.currentClient, req.Target,
		req.Reason, req.Action, req.Comment, req.Statement, req.StatementID, req.IPBan)
}
func (f *fakeCmds) PlayerLogout(pid uint32) {
	f.rec("Logout(%d)", pid)
	if f.onPlayerLogout != nil {
		f.onPlayerLogout(pid)
	}
}
func (f *fakeCmds) PlayerMove(pid uint32, d position.Direction) {
	f.rec("Move(%d,%d)", pid, int(d))
}
func (f *fakeCmds) PlayerAutoWalk(pid uint32, p []position.Direction) {
	ints := make([]int, len(p))
	for i, d := range p {
		ints[i] = int(d)
	}
	f.rec("AutoWalk(%d,%v)", pid, ints)
}
func (f *fakeCmds) PlayerStopAutoWalk(pid uint32)               { f.rec("StopAutoWalk(%d)", pid) }
func (f *fakeCmds) PlayerTurn(pid uint32, d position.Direction) { f.rec("Turn(%d,%d)", pid, int(d)) }
func (f *fakeCmds) PlayerSetFightModes(pid uint32, fight world.FightMode, chase world.ChaseMode, secure world.SecureMode) {
	f.rec("FightModes(%d,%d,%d,%d)", pid, fight, chase, secure)
}
func (f *fakeCmds) PlayerSetAttackedCreature(pid, targetID uint32) {
	if f.onAttack != nil {
		f.onAttack(pid, targetID)
	}
	f.rec("Attack(%d,%d)", pid, targetID)
}
func (f *fakeCmds) PlayerFollow(pid, targetID uint32)      { f.rec("Follow(%d,%d)", pid, targetID) }
func (f *fakeCmds) PlayerCancelAttackAndFollow(pid uint32) { f.rec("CancelAttack(%d)", pid) }
func (f *fakeCmds) PlayerReceivePing(pid uint32)           { f.rec("Ping(%d)", pid) }
func (f *fakeCmds) PlayerLookAt(pid uint32, pos position.Position, sprite uint16, stack int16) {
	f.rec("LookAt(%d,%d/%d/%d,%d,%d)", pid, pos.X, pos.Y, pos.Z, sprite, stack)
}
func (f *fakeCmds) PlayerSay(pid uint32, ch uint16, class enums.SpeakClasses, recv, text string) {
	f.rec("Say(%d,%d,%d,%q,%q)", pid, ch, class, recv, text)
}

func (f *fakeCmds) PlayerUseItem(pid uint32, pos position.Position, stackpos int16, index uint8, spriteID uint16, isHotkey bool) {
	f.rec("UseItem(%d,%d/%d/%d,%d,%d,%d,%t)", pid, pos.X, pos.Y, pos.Z, stackpos, index, spriteID, isHotkey)
}
func (f *fakeCmds) PlayerUseItemEx(pid uint32, from position.Position, fromStack int16, fromSprite uint16,
	to position.Position, toStack int16, toSprite uint16, isHotkey bool) {
	f.rec("UseItemEx(%d,%d/%d/%d,%d,%d,%d/%d/%d,%d,%d,%t)", pid, from.X, from.Y, from.Z, fromStack, fromSprite,
		to.X, to.Y, to.Z, toStack, toSprite, isHotkey)
}
func (f *fakeCmds) PlayerUseBattleWindow(pid uint32, from position.Position, fromStack int16, creatureID uint32,
	spriteID uint16, isHotkey bool) {
	f.rec("UseBattleWindow(%d,%d/%d/%d,%d,%d,%d,%t)", pid, from.X, from.Y, from.Z, fromStack, creatureID, spriteID, isHotkey)
}

func (f *fakeCmds) PlayerMoveThing(pid uint32, from position.Position, spriteID uint16, stack int16,
	to position.Position, count uint8) {
	f.rec("MoveThing(%d,%d/%d/%d,%d,%d,%d/%d/%d,%d)", pid, from.X, from.Y, from.Z, spriteID, stack,
		to.X, to.Y, to.Z, count)
}

func (f *fakeCmds) PlayerRequestChannels(pid uint32)         { f.rec("RequestChannels(%d)", pid) }
func (f *fakeCmds) PlayerOpenChannel(pid uint32, ch uint16)  { f.rec("OpenChannel(%d,%d)", pid, ch) }
func (f *fakeCmds) PlayerCloseChannel(pid uint32, ch uint16) { f.rec("CloseChannel(%d,%d)", pid, ch) }
func (f *fakeCmds) PlayerOpenPrivateChannel(pid uint32, n string) {
	f.rec("OpenPrivate(%d,%q)", pid, n)
}
func (f *fakeCmds) PlayerProcessRuleViolation(pid uint32, n string) {
	f.rec("ProcessRVR(%d,%q)", pid, n)
}
func (f *fakeCmds) PlayerCloseRuleViolation(pid uint32, n string) { f.rec("CloseRVR(%d,%q)", pid, n) }
func (f *fakeCmds) PlayerCancelRuleViolation(pid uint32)          { f.rec("CancelRVR(%d)", pid) }
func (f *fakeCmds) PlayerCreatePrivateChannel(pid uint32)         { f.rec("CreatePrivate(%d)", pid) }
func (f *fakeCmds) PlayerChannelInvite(pid uint32, n string)      { f.rec("Invite(%d,%q)", pid, n) }
func (f *fakeCmds) PlayerChannelExclude(pid uint32, n string)     { f.rec("Exclude(%d,%q)", pid, n) }
func (f *fakeCmds) PlayerReportBug(pid uint32, c string)          { f.rec("ReportBug(%d,%q)", pid, c) }
func (f *fakeCmds) PlayerExtendedOpcode(pid uint32, op uint8, b string) {
	f.rec("ExtendedOpcode(%d,%d,%q)", pid, op, b)
}
func (f *fakeCmds) PlayerWriteItem(pid, id uint32, text string) {
	f.rec("WriteItem(%d,%d,%q)", pid, id, text)
}
func (f *fakeCmds) PlayerUpdateHouseWindow(pid uint32, list uint8, id uint32, text string) {
	f.rec("HouseWindow(%d,%d,%d,%q)", pid, list, id, text)
}

func (f *fakeCmds) PlayerLookInShop(pid uint32, spriteID uint16, count uint8) {
	f.rec("LookInShop(%d,%d,%d)", pid, spriteID, count)
}
func (f *fakeCmds) PlayerPurchaseItem(pid uint32, spriteID uint16, sub, amount uint8, ignore, backpacks bool) {
	f.rec("PurchaseItem(%d,%d,%d,%d,%t,%t)", pid, spriteID, sub, amount, ignore, backpacks)
}
func (f *fakeCmds) PlayerSellItem(pid uint32, spriteID uint16, sub, amount uint8, ignore bool) {
	f.rec("SellItem(%d,%d,%d,%d,%t)", pid, spriteID, sub, amount, ignore)
}
func (f *fakeCmds) PlayerCloseShop(pid uint32)       { f.rec("CloseShop(%d)", pid) }
func (f *fakeCmds) PlayerCloseNPCChannel(pid uint32) { f.rec("CloseNPCChannel(%d)", pid) }
func (f *fakeCmds) PlayerRequestTrade(pid uint32, pos position.Position, stack int16, partnerID uint32, spriteID uint16) {
	f.rec("RequestTrade(%d,%d/%d/%d,%d,%d,%d)", pid, pos.X, pos.Y, pos.Z, stack, partnerID, spriteID)
}
func (f *fakeCmds) PlayerLookInTrade(pid uint32, counter bool, index int32) {
	f.rec("LookInTrade(%d,%t,%d)", pid, counter, index)
}
func (f *fakeCmds) PlayerAcceptTrade(pid uint32) { f.rec("AcceptTrade(%d)", pid) }
func (f *fakeCmds) PlayerCloseTrade(pid uint32)  { f.rec("CloseTrade(%d)", pid) }
func (f *fakeCmds) PlayerCloseContainer(pid uint32, cid uint8) {
	f.rec("CloseContainer(%d,%d)", pid, cid)
}
func (f *fakeCmds) PlayerMoveUpContainer(pid uint32, cid uint8) {
	f.rec("MoveUpContainer(%d,%d)", pid, cid)
}
func (f *fakeCmds) PlayerUpdateContainer(pid uint32, cid uint8) {
	f.rec("UpdateContainer(%d,%d)", pid, cid)
}

var _ GameCommands = (*fakeCmds)(nil)

type recPoster struct {
	q     *dispatch.Queue
	mu    sync.Mutex
	kinds []string
	note  chan struct{}
}

func (p *recPoster) signalLocked() {
	select {
	case p.note <- struct{}{}:
	default:
	}
}

func (p *recPoster) Post(t dispatch.Task) bool {
	p.mu.Lock()
	p.kinds = append(p.kinds, "post")
	p.signalLocked()
	p.mu.Unlock()
	return p.q.Post(t)
}
func (p *recPoster) PostExpiring(d time.Duration, t dispatch.Task) bool {
	p.mu.Lock()
	p.kinds = append(p.kinds, "exp:"+d.String())
	p.signalLocked()
	p.mu.Unlock()
	return p.q.PostExpiring(d, t)
}
func (p *recPoster) take() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	k := p.kinds
	p.kinds = nil
	return k
}

// wait blocks until n posts are recorded. The note is checked only after the
// slice, so a signal that arrives early is not lost.
func (p *recPoster) wait(t *testing.T, n int) []string {
	t.Helper()
	deadline := testWaitDeadline(t)
	for {
		p.mu.Lock()
		if len(p.kinds) >= n {
			out := append([]string(nil), p.kinds[:n]...)
			p.kinds = append([]string(nil), p.kinds[n:]...)
			p.mu.Unlock()
			return out
		}
		p.mu.Unlock()
		select {
		case <-p.note:
		case <-deadline:
			p.mu.Lock()
			got := append([]string(nil), p.kinds...)
			p.mu.Unlock()
			t.Fatalf("posted tasks = %v, want %d", got, n)
		}
	}
}

type env struct {
	t           *testing.T
	mgr         *server.Manager
	q           *dispatch.Queue
	cmds        *fakeCmds
	store       *fakeStore
	status      *world.StatusBoard
	post        *recPoster
	srv         *Server
	log         *textlog.Logger
	logs        string
	console     *syncBuf
	net         *servertest.Network
	addr        string
	proxyHeader string
	// now pins log timestamps. The zero time keeps the wall clock.
	now time.Time
}

type envOpts struct {
	lua         string
	proxyHeader string
}

func newEnv(t *testing.T, o envOpts) *env {
	t.Helper()
	logs := t.TempDir() + "/"
	con := &syncBuf{}
	e := &env{}
	lg := textlog.New(textlog.Options{
		LogsDir: logs,
		Console: con,
		Now: func() time.Time {
			if e.now.IsZero() {
				return time.Now()
			}
			return e.now
		},
	})
	if err := lg.Open(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(lg.Close)

	cfgPath := filepath.Join(t.TempDir(), "config.lua")
	lua := "accountManager = false\nenableCast = false\nencryptionType = \"plain\"\n" + o.lua
	if err := os.WriteFile(cfgPath, []byte(lua), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}

	netw := servertest.New()
	q := dispatch.New(dispatch.Options{AfterTask: func() { e.srv.EndFrame() }})
	*e = env{t: t, q: q, cmds: newFakeCmds(), store: newFakeStore(), log: lg, logs: logs, console: con,
		status: world.NewStatusBoard(time.Now()), net: netw, proxyHeader: o.proxyHeader}
	e.status.SetState(world.GAMESTATE_NORMAL)
	e.post = &recPoster{q: q, note: make(chan struct{}, 1)}
	e.srv = New(Deps{Queue: e.post, Cmds: e.cmds, Status: e.status, Store: e.store, Config: config.NewHolder(cfg),
		RSA: netmsg.DefaultRSA(), Rand: func(lo, hi int) int { return lo }})

	opts := server.Options{
		Log: lg, PoisonRecv: true,
		Listen: func(netip.AddrPort) (net.Listener, error) {
			return netw.Listen(netip.MustParseAddr("127.0.0.1"))
		},
	}
	svc := e.srv.Service()
	if o.proxyHeader != "" {
		opts.ProxyTrustedCIDRs = []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}
		svc.ProxyProtocol = true
	}
	e.mgr = server.NewManager(opts)
	if err := e.mgr.Add(svc, 7172, []netip.Addr{netip.MustParseAddr("127.0.0.1")}); err != nil {
		t.Fatal(err)
	}
	e.addr = e.mgr.Addrs()[0].String()
	done := make(chan struct{})
	go func() { q.Run(); close(done) }()
	t.Cleanup(func() { e.mgr.Stop(); e.mgr.Wait(); q.Shutdown(); <-done })
	return e
}

type syncBuf struct {
	mu sync.Mutex
	b  []byte
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	s.b = append(s.b, p...)
	s.mu.Unlock()
	return len(p), nil
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return string(s.b)
}

type tclient struct {
	t       *testing.T
	e       *env
	nc      net.Conn
	flag    netmsg.SendFlags
	session *Session
}

func (e *env) dial() *tclient {
	e.t.Helper()
	nc, err := e.net.Dial(e.addr, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { nc.Close() })
	if e.proxyHeader != "" {
		_ = nc.SetWriteDeadline(time.Now().Add(time.Second))
		if _, err := nc.Write([]byte(e.proxyHeader)); err != nil {
			e.t.Fatal(err)
		}
		_ = nc.SetWriteDeadline(time.Time{})
	}
	return &tclient{t: e.t, e: e, nc: nc, flag: netmsg.SendFlags{Checksum: true}}
}

func (e *env) dialGame(p testclient.GameParams) (*testclient.Game, error) {
	ctx := testclient.WithConnDial(context.Background(), e.net.Dial)
	return testclient.DialGameContext(ctx, e.addr, p)
}

func (c *tclient) readPayload() []byte {
	c.t.Helper()
	_ = c.nc.SetReadDeadline(time.Now().Add(3 * time.Second))
	var h [2]byte
	if err := readAll(c.nc, h[:]); err != nil {
		c.t.Fatalf("reading size: %v", err)
	}
	n := int(binary.LittleEndian.Uint16(h[:]))
	m := netmsg.NewNetworkMessage()
	body := m.BodyBuffer()[:n]
	if err := readAll(c.nc, body); err != nil {
		c.t.Fatalf("reading body: %v", err)
	}
	m.SetReceived(n)
	if got, want := m.PeekU32(), netmsg.AdlerChecksum(body[4:]); got != want {
		c.t.Fatalf("Adler %#x, expected %#x", got, want)
	}
	m.Skip(4)
	if c.flag.Encrypt {
		if err := m.XTEADecrypt(c.flag.Key); err != nil {
			c.t.Fatal(err)
		}
	} else {
		m.Skip(2)
	}
	return []byte(m.GetRaw())
}

func readAll(nc net.Conn, b []byte) error {
	for n := 0; n < len(b); {
		k, err := nc.Read(b[n:])
		n += k
		if err != nil && n < len(b) {
			return err
		}
	}
	return nil
}

func (c *tclient) expectClosed() {
	c.t.Helper()
	_ = c.nc.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 256)
	for {
		if _, err := c.nc.Read(buf); err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				c.t.Fatal("the server did not close the connection")
			}
			return
		}
	}
}

func (c *tclient) sendFirst(os, version uint16, gm bool, account, character, password string) {
	c.t.Helper()
	blk := make([]byte, 128)
	for i := 0; i < 4; i++ {
		binary.LittleEndian.PutUint32(blk[1+4*i:], testKey[i])
	}
	p := 17
	if gm {
		blk[p] = 1
	}
	p++
	for _, s := range []string{account, character, password} {
		binary.LittleEndian.PutUint16(blk[p:], uint16(len(s)))
		p += 2
		p += copy(blk[p:], s)
	}
	netmsg.DefaultRSA().EncryptPublic(blk)
	payload := []byte{0x0A, byte(os), byte(os >> 8), byte(version), byte(version >> 8)}
	payload = append(payload, blk...)
	c.writeRaw(payload)
	c.flag = netmsg.SendFlags{Checksum: true, Encrypt: true, Key: testKey}
}

func (c *tclient) writeRaw(payload []byte) {
	var a [4]byte
	binary.LittleEndian.PutUint32(a[:], netmsg.AdlerChecksum(payload))
	body := append(a[:], payload...)
	if _, err := c.nc.Write(append([]byte{byte(len(body)), byte(len(body) >> 8)}, body...)); err != nil {
		c.t.Fatal(err)
	}
}

func (c *tclient) sendOp(payload ...byte) {
	c.t.Helper()
	o := netmsg.GetOutputMessage()
	defer o.Release()
	for _, b := range payload {
		o.PutU8(b)
	}
	frame := o.Finish(netmsg.SendFlags{Checksum: true, Encrypt: true, Key: testKey})
	if _, err := c.nc.Write(frame); err != nil {
		c.t.Fatal(err)
	}
}

func (e *env) login(c *tclient) world.LoginRequest {
	e.t.Helper()
	c.readPayload()
	c.sendFirst(2, 860, false, "acc", "Hero", "secret")
	select {
	case req := <-e.cmds.reqs:
		return req
	case <-time.After(3 * time.Second):
		e.t.Fatal("Login did not arrive at the queue")
	}
	return world.LoginRequest{}
}

func (e *env) next() string {
	e.t.Helper()
	select {
	case s := <-e.cmds.calls:
		return s
	case <-time.After(3 * time.Second):
		e.t.Fatal("no call arrived at the queue")
	}
	return ""
}

// Wait for all previously posted dispatcher work, including Login and Accept.
func (e *env) sync() {
	e.t.Helper()
	if err := e.syncErr(); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) syncErr() error {
	done := make(chan struct{})
	if !e.q.Post(func() { close(done) }) {
		return errors.New("the queue refused the barrier")
	}
	select {
	case <-done:
		return nil
	case <-time.After(5 * time.Second):
		return errors.New("the queue did not arrive at the barrier")
	}
}

// Use this nonblocking assertion only after synchronizing with the producer.
func (e *env) noneNow() {
	e.t.Helper()
	select {
	case s := <-e.cmds.calls:
		e.t.Fatalf("unexpected call: %s", s)
	default:
	}
}

func (e *env) none() {
	e.t.Helper()
	e.sync()
	e.noneNow()
}

func (c *tclient) expectNothing() {
	c.t.Helper()
	// EndFrame runs before the next queue task, so sync publishes every byte
	// the session already decided to send.
	if c.e != nil {
		c.e.sync()
	}
	c.expectNothingNow()
}

// expectNothingNow reads what is already buffered. Callers that hold the
// queue must use this instead of expectNothing, which would deadlock on sync.
func (c *tclient) expectNothingNow() {
	c.t.Helper()
	if n, buf, err := readReady(c.t, c.nc); n > 0 {
		c.t.Fatalf("arrived %d bytes without send*: % x (%v)", n, buf, err)
	}
}

// drainReady discards frames the session already queued. It stops when the
// read blocks with an empty buffer, which is the idle state. Callers that
// used to wait out a short deadline were throwing those frames away, not
// asserting silence.
func (c *tclient) drainReady() {
	c.t.Helper()
	if c.e != nil {
		c.e.sync()
	}
	for {
		n, _, _ := readReady(c.t, c.nc)
		if n == 0 {
			return
		}
	}
}

// readReady returns bytes already buffered on an in-memory pipe.
// The pipe reports a past deadline before copying, so that wake hides a
// write that lands in the same window. Silence is a reader blocked on an
// empty pipe and every writer blocked on its queue. The second read copies
// whatever that wake left behind.
func readReady(t *testing.T, nc net.Conn) (int, []byte, error) {
	t.Helper()
	n, buf, err := readUntilIdle(t, nc)
	if n > 0 || !isNetTimeout(err) {
		return n, buf, err
	}
	return readUntilIdle(t, nc)
}

func isNetTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

func testWaitDeadline(t *testing.T) <-chan time.Time {
	t.Helper()
	return servertest.Deadline(t)
}

func readUntilIdle(t *testing.T, nc net.Conn) (int, []byte, error) {
	t.Helper()
	deadline := testWaitDeadline(t)
	if err := nc.SetReadDeadline(time.Time{}); err != nil {
		t.Fatalf("clear read deadline: %v", err)
	}
	type result struct {
		n   int
		err error
		b   []byte
	}
	ch := make(chan result, 1)
	idCh := make(chan uint64, 1)
	go func() {
		idCh <- currentGoid()
		buf := make([]byte, 65536)
		n, err := nc.Read(buf)
		ch <- result{n, err, append([]byte(nil), buf[:n]...)}
	}()
	var id uint64
	select {
	case id = <-idCh:
	case <-deadline:
		_ = nc.SetReadDeadline(time.Unix(1, 0))
		t.Fatal("read did not start")
	}
	defer func() { _ = nc.SetReadDeadline(time.Time{}) }()
	for {
		select {
		case r := <-ch:
			return r.n, r.b, r.err
		default:
		}
		// Queue receive means the writer has no frame in hand. A later send
		// needs the dispatcher, which the caller has already synchronized.
		if goroutineInCondWait(id) && writersBlockedOnQueue() {
			_ = nc.SetReadDeadline(time.Unix(1, 0))
			select {
			case r := <-ch:
				return r.n, r.b, r.err
			case <-deadline:
				t.Fatal("read did not return after the idle deadline")
			}
		}
		select {
		case <-deadline:
			_ = nc.SetReadDeadline(time.Unix(1, 0))
			t.Fatal("read did not settle")
		default:
			runtime.Gosched()
		}
	}
}

// writersBlockedOnQueue is true when a connection writer exists and each one
// is parked on its output queue. A writer inside Write is not idle.
func writersBlockedOnQueue() bool {
	buf := make([]byte, 1<<16)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			saw := false
			for _, g := range bytes.Split(buf[:n], []byte("\n\n")) {
				if !bytes.Contains(g, []byte("(*Conn).writeLoop")) {
					continue
				}
				saw = true
				line, _, _ := bytes.Cut(g, []byte("\n"))
				if !bytes.Contains(line, []byte("[chan receive]")) {
					return false
				}
			}
			return saw
		}
		buf = make([]byte, len(buf)*2)
	}
}

func currentGoid() uint64 {
	var buf [32]byte
	s := buf[:runtime.Stack(buf[:], false)]
	s = bytes.TrimPrefix(s, []byte("goroutine "))
	if i := bytes.IndexByte(s, ' '); i > 0 {
		s = s[:i]
	}
	id, _ := strconv.ParseUint(string(s), 10, 64)
	return id
}

func goroutineInCondWait(id uint64) bool {
	buf := make([]byte, 1<<16)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			return stackInCondWait(buf[:n], id)
		}
		buf = make([]byte, len(buf)*2)
	}
}

func stackInCondWait(stack []byte, id uint64) bool {
	marker := []byte("goroutine " + strconv.FormatUint(id, 10) + " ")
	i := bytes.Index(stack, marker)
	if i < 0 {
		return false
	}
	body := stack[i:]
	if next := bytes.Index(body[len(marker):], []byte("\ngoroutine ")); next >= 0 {
		body = body[:len(marker)+next]
	}
	return bytes.Contains(body, []byte("sync.(*Cond).Wait"))
}

// A removed player is still available through the session pointer during logout.

type logoutCmds struct {
	*fakeCmds
	f *removedFixture
}

func (c logoutCmds) ClientDetached(pid uint32, cl world.SessionClient) {
	c.fakeCmds.ClientDetached(pid, cl)
	c.f.game.ClientDetached(pid, cl)
}

func (c logoutCmds) PlayerLogout(pid uint32) {
	c.fakeCmds.PlayerLogout(pid)
	if c.f.onLogout != nil {
		c.f.onLogout()
	}
}

type removedFixture struct {
	t      *testing.T
	e      *env
	game   *world.Game
	g      *testclient.Game
	client world.GameClient
	pid    uint32
	got    chan world.GameClient

	onLogout func()
}

// committingStore lets the logout save commit, as RemoveCreature requires a durable save.
type committingStore struct{ combatStore }

func (committingStore) Transfer(context.Context, persist.TransferBatch) persist.WorldSaveResult {
	return persist.WorldSaveResult{Outcome: persist.WorldSaveCommitted}
}

func newRemovedFixture(t *testing.T) *removedFixture {
	t.Helper()
	pos := position.Position{X: 100, Y: 200, Z: 7}
	e := newEnv(t, envOpts{})
	cat := realCatalog(t)
	ground, _, _ := pickTypes(t, cat)
	game := world.NewGame(cat, nil)
	loadFlat(t, game, ground, 100, 101, 200, 200, pos.Z)
	game.SetPersistence(committingStore{combatStore{fakeStore: e.store, heroPos: pos}})
	e.srv.d.Game = game
	f := &removedFixture{t: t, e: e, game: game}
	e.srv.d.Cmds = logoutCmds{fakeCmds: e.cmds, f: f}
	f.got = make(chan world.GameClient, 4)
	e.cmds.onLogin = func(req world.LoginRequest, cl world.GameClient) { f.got <- cl; game.Login(req, cl) }
	f.g, f.client, f.pid = f.dial()
	return f
}

func (f *removedFixture) dial() (*testclient.Game, world.GameClient, uint32) {
	f.t.Helper()
	g, err := f.e.dialGame(testclient.GameParams{
		Account: "acc", Character: "Hero", Password: "secret", Timeout: 3 * time.Second,
		Items: func(uint16) testclient.ItemKind { return testclient.ItemKind{} },
	})
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = g.Close() })
	var cl world.GameClient
	select {
	case cl = <-f.got:
	case <-time.After(3 * time.Second):
		f.t.Fatal("the login did not arrive at the world")
	}
	if _, err := g.Wait(func(ev testclient.Event) bool { return ev.Op == 0xA1 }, 3*time.Second); err != nil {
		f.t.Fatalf("login: %v", err)
	}
	return g, cl, g.V.Self
}

func (f *removedFixture) post(fn func()) {
	f.t.Helper()
	done := make(chan struct{})
	if !f.e.q.Post(func() { fn(); close(done) }) {
		f.t.Fatal("queue refused the task")
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		f.t.Fatal("task did not run")
	}
}

func (f *removedFixture) removeWithoutDisconnect() string {
	f.e.cmds.currentClient = nil
	f.game.ClientDetached(f.pid, f.client)
	c := f.game.CreatureByID(f.pid)
	switch {
	case c == nil:
		return "the player is not in the world"
	case !f.game.RemoveCreature(c):
		return "the world did not remove the player"
	case f.game.PlayerByID(f.pid) != nil:
		return "the player is still in the world"
	}
	return ""
}

func (f *removedFixture) open(what string) {
	f.t.Helper()
	// Logout records the call and then decides whether to close. The barrier
	// runs after that task, so Closing is the decision, not a short timeout.
	f.e.sync()
	s, ok := f.client.(*Session)
	if !ok || s == nil || s.conn == nil {
		f.t.Fatalf("%s: missing session", what)
	}
	if s.conn.Closing() {
		f.t.Fatalf("%s: the socket was already closed", what)
	}
}

func TestLogoutClosesSessionOfRemovedPlayer(t *testing.T) {
	t.Run("player already removed", func(t *testing.T) {
		f := newRemovedFixture(t)
		var problem string
		f.post(func() { problem = f.removeWithoutDisconnect() })
		if problem != "" {
			t.Fatal(problem)
		}
		f.open("after removal, before 0x14")
		if err := f.g.Raw(0x14); err != nil {
			t.Fatal(err)
		}
		if err := f.g.ExpectClosed(3 * time.Second); err != nil {
			t.Fatalf("the socket remained open with the removed player: %v", err)
		}
		if got := f.e.next(); got != fmt.Sprintf("Detached(%d)", f.pid) {
			t.Fatalf("after the close: %s", got)
		}
		f.e.none()
	})

	t.Run("logout remove without disconnect", func(t *testing.T) {
		f := newRemovedFixture(t)
		var problem string
		f.post(func() { f.onLogout = func() { problem = f.removeWithoutDisconnect() } })
		if err := f.g.Logout(); err != nil {
			t.Fatal(err)
		}
		if got := f.e.next(); got != fmt.Sprintf("Logout(%d)", f.pid) {
			t.Fatalf("command after 0x14 = %s", got)
		}
		if err := f.g.ExpectClosed(3 * time.Second); err != nil {
			t.Fatalf("logout did not close with EOF: %v", err)
		}
		if got := f.e.next(); got != fmt.Sprintf("Detached(%d)", f.pid) {
			t.Fatalf("command after EOF = %s", got)
		}
		if problem != "" {
			t.Fatal(problem)
		}
		f.e.noneNow()
	})

	t.Run("living player stays in control", func(t *testing.T) {
		f := newRemovedFixture(t)
		if err := f.g.Raw(0x14); err != nil {
			t.Fatal(err)
		}
		if got := f.e.next(); got != fmt.Sprintf("Logout(%d)", f.pid) {
			t.Fatalf("the logout did not arrive at the world: %s", got)
		}
		f.open("living player")
		if f.game.PlayerByID(f.pid) == nil {
			t.Fatal("the living player left the world")
		}
	})
}

type hero struct {
	e      *env
	c      *tclient
	game   *world.Game
	client world.GameClient
	pid    uint32
	id     []byte
	pos    position.Position
	ground *items.ItemType
	down   *items.ItemType
}

func loginHero(t *testing.T, pos position.Position, x0, x1, y0, y1 uint16) *hero {
	t.Helper()
	return loginHeroWith(t, envOpts{}, nil, pos, x0, x1, y0, y1)
}

func loginHeroWith(t *testing.T, o envOpts, groups *datapack.Groups, pos position.Position, x0, x1, y0, y1 uint16) *hero {
	t.Helper()
	e := newEnv(t, o)
	_, game, ground, _, down := newMapSession(t)
	game.Groups = groups
	loadFlat(t, game, ground, x0, x1, y0, y1, pos.Z)
	game.SetPersistence(combatStore{fakeStore: e.store, heroPos: pos})
	e.srv.d.Game = game
	h := &hero{e: e, game: game, pos: pos, ground: ground, down: down}
	got := make(chan world.GameClient, 1)
	e.cmds.onLogin = func(req world.LoginRequest, cl world.GameClient) {
		got <- cl
		game.Login(req, cl)
	}
	h.c = e.dial()
	e.login(h.c)
	h.client = <-got
	login := h.c.readPayload()
	if len(login) < 5 || login[0] != 0x0A {
		t.Fatalf("login: % x", login)
	}
	h.pid = binary.LittleEndian.Uint32(login[1:5])
	h.id = login[1:5]
	return h
}

func (h *hero) onQueue(f func()) {
	done := make(chan struct{})
	h.e.q.Post(func() { f(); close(done) })
	<-done
}

func TestSendFYIBox(t *testing.T) {
	h := loginHero(t, position.Position{X: 100, Y: 200, Z: 7}, 100, 100, 200, 200)
	fc, ok := h.client.(sessionUpdateSender)
	if !ok {
		t.Fatal("client without the methods of the batch 4a")
	}
	long := strings.Repeat("a", 1018)
	h.onQueue(func() {
		fc.SendFYIBox("")
		fc.SendFYIBox(strings.Repeat("b", 1019))
		fc.SendFYIBox("oi")
		fc.SendFYIBox(long)
	})
	eq(t, "frame", h.c.readPayload(), join(
		[]byte{0x15}, le16(2), []byte("oi"),
		[]byte{0x15}, le16(1018), []byte(long),
	)...)
	all := h.e.console.String()
	if n := strings.Count(all, "[Warning - ProtocolGame::sendFYIBox] Trying to send an empty or oversized message."); n != 2 {
		t.Errorf("warnings in the log = %d, expected 2 (empty and 1019 bytes)\nlogs: %q", n, all)
	}
}

func (c *tclient) expectEOFOnly() {
	c.t.Helper()
	_ = c.nc.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 64)
	n, err := c.nc.Read(buf)
	if n > 0 {
		c.t.Fatalf("packet the more after the 0x28: % x", buf[:n])
	}
	if ne, ok := err.(net.Error); ok && ne.Timeout() {
		c.t.Fatal("the server did not close the connection")
	}
}

func removedEnv(t *testing.T, accountManager bool) (*env, *tclient, sessionUpdateSender) {
	t.Helper()
	e := newEnv(t, envOpts{})
	got := make(chan world.GameClient, 1)
	e.cmds.onLogin = func(req world.LoginRequest, c world.GameClient) { got <- c; c.Accept(5, accountManager) }
	c := e.dial()
	e.login(c)
	cl := <-got
	e.sync()
	e.post.take()
	rc, ok := cl.(sessionUpdateSender)
	if !ok {
		t.Fatal("client without the methods of the batch 4a")
	}
	return e, c, rc
}

// Death leaves only the logout opcode enabled and skips the World logout path.
func TestRemovedSessionOnlyLogout(t *testing.T) {
	for _, mgr := range []bool{false, true} {
		name := "player"
		if mgr {
			name = "account manager"
		}
		t.Run(name, func(t *testing.T) {
			e, c, rc := removedEnv(t, mgr)
			e.q.Post(func() { rc.SendReLoginWindow() })
			eq(t, "0x28", c.readPayload(), 0x28)

			c.sendOp(0x65)
			c.sendOp(0x1E)
			c.sendOp(0x96, 1, 2, 0, 'o', 'i')
			c.sendOp(0xA1, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)
			c.sendOp(join([]byte{0x82, 0xFF, 0xFF, 3, 0, 0}, le16(1988), []byte{0, 0})...)
			c.sendOp(join([]byte{0x78, 100, 0, 200, 0, 7}, le16(3079), []byte{1, 101, 0, 200, 0, 7, 1})...)
			e.none()
			if got := e.post.take(); len(got) != 0 {
				t.Fatalf("opcodes of one session removed posted %v", got)
			}

			c.sendOp(0x14)
			c.expectEOFOnly()
			if got := e.next(); got != "Detached(5)" {
				t.Fatalf("got %s, expected only the ClientDetached of the close", got)
			}
			e.none()
		})
	}
}

func TestNotRemovedSessionLogoutReachesWorld(t *testing.T) {
	e, c, _ := removedEnv(t, false)
	c.sendOp(0x65)
	if got := e.next(); got != "Move(5,0)" {
		t.Fatalf("got %s", got)
	}
	c.sendOp(0x14)
	if got := e.next(); got != "Logout(5)" {
		t.Fatalf("got %s", got)
	}
}

// A removed connection must not log out the replacement session.
func TestRemovedSessionLogoutDoesNotTouchNewSession(t *testing.T) {
	e, c1, rc := removedEnv(t, false)
	e.q.Post(func() { rc.SendReLoginWindow() })
	eq(t, "0x28", c1.readPayload(), 0x28)

	e.cmds.onLogin = func(req world.LoginRequest, c world.GameClient) { c.Accept(6, false) }
	c2 := e.dial()
	e.login(c2)
	e.sync()
	e.post.take()

	c1.sendOp(0x14)
	c1.expectEOFOnly()
	if got := e.next(); got != "Detached(5)" {
		t.Fatalf("got %s", got)
	}
	c2.sendOp(0x1E)
	if got := e.next(); got != "Ping(6)" {
		t.Fatalf("the new session stopped responding: %s", got)
	}
	c2.sendOp(0x65)
	if got := e.next(); got != "Move(6,0)" {
		t.Fatalf("the new session stopped walking: %s", got)
	}
	e.none()
}

func TestReLoginWindowOrderInFrame(t *testing.T) {
	e, c, rc := removedEnv(t, false)
	e.q.Post(func() {
		rc.SendCloseContainer(2)
		rc.SendReLoginWindow()
	})
	eq(t, "frame", c.readPayload(), 0x6F, 2, 0x28)
}

var violationPacket = []byte{0xE7, 1, 0, 'B', 0x80, 0xFF, 1, 0, 'c', 1, 0, 's', 0xFE, 0xFF, 0x80}

func TestViolationRechecksSession(t *testing.T) {
	e, c := acceptedEnv(t, false)
	entered := make(chan struct{})
	replacement := make(chan struct{}, 1)
	defer close(replacement)
	e.q.Post(func() {
		close(entered)
		<-replacement
		e.cmds.currentClient = &Session{}
	})
	<-entered
	c.sendOp(violationPacket...)
	waitKinds(t, e, 1)
	replacement <- struct{}{}
	c.sendOp(0x1E)
	if got := e.next(); got != "Ping(5)" {
		t.Fatalf("command of executed moderation after the switch: %s", got)
	}
}

func TestWaitingFrameCloses(t *testing.T) {
	e := newEnv(t, envOpts{})
	e.cmds.onLogin = func(req world.LoginRequest, c world.GameClient) {
		c.SendWaitingList(20, 60)
	}
	g, err := e.dialGame(testclient.GameParams{Account: "acc", Character: "Hero", Password: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	ev, err := g.Recv()
	if err != nil || len(ev) != 1 || ev[0].Op != 0x16 || ev[0].Value != 60 ||
		ev[0].Text != "Too many players online.\nYou are at 20 place on the waiting list." {
		t.Fatalf("wait: %+v, %v", ev, err)
	}
	if _, err := g.Recv(); !errors.Is(err, io.EOF) {
		t.Fatalf("connection after 0x16: %v", err)
	}
}

func payload(f func(m *netmsg.OutputMessage)) []byte {
	m := netmsg.GetOutputMessage()
	defer m.Release()
	f(m)
	return append([]byte(nil), m.Payload()...)
}

func eq(t *testing.T, name string, got []byte, want ...byte) {
	t.Helper()
	if !bytes.Equal(got, want) {
		t.Errorf("%s\n got % x\nwant % x", name, got, want)
	}
}

func TestPutStatsSkills(t *testing.T) {
	st := statsView{Health: 150, MaxHealth: 200, FreeCap: 123.456, Experience: 0x1FFFFFFFF, Level: 70, LevelPercent: 55,
		Mana: 300, MaxMana: 400, MagLevel: 12, MagLevelPercent: 33, Soul: 100, StaminaMinutes: 2520}
	eq(t, "stats", payload(func(m *netmsg.OutputMessage) { putStats(m, st) }),
		0xA0, 0x96, 0x00, 0xC8, 0x00, 0x39, 0x30, 0x00, 0x00, 0xFF, 0xFF, 0xFF, 0x7F, 0x46, 0x00, 0x37,
		0x2C, 0x01, 0x90, 0x01, 0x0C, 0x21, 0x64, 0xD8, 0x09)
	st.Experience = 1234
	eq(t, "small experience", payload(func(m *netmsg.OutputMessage) { putStats(m, st) })[9:13], 0xD2, 0x04, 0x00, 0x00)

	var sk [7][2]int32
	for i := range sk {
		sk[i] = [2]int32{int32(10 + i), int32(20 + i)}
	}
	eq(t, "skills", payload(func(m *netmsg.OutputMessage) { putSkills(m, sk) }),
		0xA1, 10, 20, 11, 21, 12, 22, 13, 23, 14, 24, 15, 25, 16, 26)
}

func TestMRHighRateStatsAndSkillsSaturate(t *testing.T) {
	stats := statsView{
		Health: 65536, MaxHealth: 90000, FreeCap: -1.25, Experience: 8,
		Level: 65536, LevelPercent: 55, Mana: 70000, MaxMana: 100000,
		MagLevel: 256, MagLevelPercent: 77, Soul: 12, StaminaMinutes: 10,
	}
	eq(t, "stats above the limits", payload(func(m *netmsg.OutputMessage) { putStats(m, stats) }),
		0xA0, 0xFF, 0xFF, 0xFF, 0xFF, 0, 0, 0, 0, 8, 0, 0, 0, 0xFF, 0xFF, 55,
		0xFF, 0xFF, 0xFF, 0xFF, 255, 77, 12, 10, 0)
	stats.Health, stats.Mana, stats.FreeCap = -1, -1, 43000000
	eq(t, "negative life and mana, capacity above u32", payload(func(m *netmsg.OutputMessage) { putStats(m, stats) }),
		0xA0, 0, 0, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 8, 0, 0, 0, 0xFF, 0xFF, 55,
		0, 0, 0xFF, 0xFF, 255, 77, 12, 10, 0)

	skills := [7][2]int32{{255, 23}, {256, 12}, {1024, 256}, {15, 255}, {-1, -1}, {17, 13}, {256, 0}}
	eq(t, "skills at the limits and above", payload(func(m *netmsg.OutputMessage) { putSkills(m, skills) }),
		0xA1, 255, 23, 255, 12, 255, 255, 15, 255, 0, 0, 17, 13, 255, 0)
}

func TestPutSmallMessages(t *testing.T) {
	eq(t, "text", payload(func(m *netmsg.OutputMessage) { putTextMessage(m, enums.MSG_STATUS_SMALL, "Sorry") }),
		0xB4, 0x1A, 0x05, 0x00, 'S', 'o', 'r', 'r', 'y')
	pos := position.Position{X: 32000, Y: 31000, Z: 7}
	eq(t, "effect (+1)", payload(func(m *netmsg.OutputMessage) { putMagicEffect(m, pos, 10) }), 0x83, 0x00, 0x7D, 0x18, 0x79, 0x07, 11)
	eq(t, "world light", payload(func(m *netmsg.OutputMessage) { putWorldLight(m, 250, 215, false) }), 0x82, 0xFA, 0xD7)
	eq(t, "full world light", payload(func(m *netmsg.OutputMessage) { putWorldLight(m, 250, 215, true) }), 0x82, 0xFF, 0xD7)
	eq(t, "creature light", payload(func(m *netmsg.OutputMessage) { putCreatureLight(m, 0x10000001, 6, 206, false) }),
		0x8D, 0x01, 0x00, 0x00, 0x10, 0x06, 0xCE)
	eq(t, "full creature light", payload(func(m *netmsg.OutputMessage) { putCreatureLight(m, 1, 6, 206, true) }),
		0x8D, 0x01, 0x00, 0x00, 0x00, 0xFF, 0xCE)
	eq(t, "remove tile item", payload(func(m *netmsg.OutputMessage) { putRemoveTileItem(m, pos, 3) }), 0x6C, 0x00, 0x7D, 0x18, 0x79, 0x07, 0x03)
	eq(t, "stackpos 10 does not write", payload(func(m *netmsg.OutputMessage) { putRemoveTileItem(m, pos, 10) }))
	eq(t, "remove from inventory", payload(func(m *netmsg.OutputMessage) { putInventoryItem(m, 3, nil) }), 0x79, 0x03)
	eq(t, "VIP", payload(func(m *netmsg.OutputMessage) { putVIP(m, 0x0102, "Al", true) }), 0xD2, 0x02, 0x01, 0x00, 0x00, 0x02, 0x00, 'A', 'l', 0x01)
}

func TestPutLoginHeader(t *testing.T) {
	eq(t, "without group", payload(func(m *netmsg.OutputMessage) { putLoginHeader(m, 0x10000002, true, 0, 0, 0) }),
		0x0A, 0x02, 0x00, 0x00, 0x10, 0x32, 0x00, 0x01)
	eq(t, "one reason does not send 0x0B", payload(func(m *netmsg.OutputMessage) { putLoginHeader(m, 1, false, 1, 9, 9) }),
		0x0A, 0x01, 0x00, 0x00, 0x00, 0x32, 0x00, 0x00)
	want := []byte{0x0A, 0x05, 0x00, 0x00, 0x00, 0x32, 0x00, 0x00, 0x0B, 7, 7, 7, 7, 5, 5}
	want = append(want, make([]byte, 14)...)
	eq(t, "6 reasons", payload(func(m *netmsg.OutputMessage) { putLoginHeader(m, 5, false, 6, 7, 5) }), want...)
}

// releaseProtocol clears the old client even if the player has been removed from the ID registry.

func (f *removedFixture) waitDetached(pid uint32) {
	f.t.Helper()
	if got := f.e.next(); got != fmt.Sprintf("Detached(%d)", pid) {
		f.t.Fatalf("after the close: %s", got)
	}
	f.post(func() {})
}

func TestReleaseProtocolClearsRemovedPlayerLink(t *testing.T) {
	f := newRemovedFixture(t)
	var old *world.Player
	f.post(func() { old = f.game.PlayerByID(f.pid) })
	if old == nil || !old.HasClient() {
		t.Fatal("the player entered without session")
	}

	f.post(func() { f.game.KickPlayer(f.pid, true) })
	if err := f.g.ExpectClosed(3 * time.Second); err != nil {
		t.Fatalf("the wire close changed: %v", err)
	}
	f.waitDetached(f.pid)
	var registered, holds bool
	f.post(func() {
		registered = f.game.PlayerByID(f.pid) != nil
		holds = old.HasClient()
	})
	if registered {
		t.Fatal("the player is still registered: the fixture does not reproduce the player removed")
	}
	if holds {
		t.Error("the removed player still points to the session after OnClose")
	}

	// A late detach from the old session must leave the relogin attached.
	g2, client2, pid2 := f.dial()
	if pid2 == f.pid {
		t.Fatalf("the relogin reused the old player: pid=%d", pid2)
	}
	var fresh *world.Player
	var freshHolds, oldHolds bool
	f.post(func() {
		fresh = f.game.PlayerByID(pid2)
		old.ReleaseClient(f.client)
		freshHolds, oldHolds = fresh != nil && fresh.HasClient(), old.HasClient()
	})
	if fresh == nil || fresh == old || !freshHolds {
		t.Errorf("the new session lost the binding: fresh=%v sameObject=%v binding=%v", fresh != nil, fresh == old, freshHolds)
	}
	if oldHolds {
		t.Error("the old player points to a session again")
	}
	f.post(func() { fresh.ReleaseClient(client2) })
	var after bool
	f.post(func() { after = fresh.HasClient() })
	if after {
		t.Error("the current session did not release its own binding")
	}
	_ = g2
}

func TestReleaseProtocolKeepsRegisteredPlayerDetach(t *testing.T) {
	f := newRemovedFixture(t)
	if err := f.g.Close(); err != nil {
		t.Logf("closing the client: %v", err)
	}
	f.waitDetached(f.pid)
	var online, holds bool
	f.post(func() {
		p := f.game.PlayerByID(f.pid)
		online = p != nil
		holds = p != nil && p.HasClient()
	})
	if !online {
		t.Fatal("the crash of the client removed the player of the world")
	}
	if holds {
		t.Error("the player in the world still points to the closed session")
	}
}
