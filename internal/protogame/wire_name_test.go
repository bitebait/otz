// SPDX-License-Identifier: GPL-3.0-or-later

package protogame

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

func acceptedNamedEnv(t *testing.T, lua string) (*env, *tclient) {
	t.Helper()
	e := newEnv(t, envOpts{lua: lua})
	var session *Session
	var loginSource *tools.NameSource
	e.cmds.onLogin = func(req world.LoginRequest, cl world.GameClient) {
		loginSource = req.NameSource
		session = cl.(*Session)
		cl.Accept(5, false)
	}
	c := e.dial()
	e.login(c)
	e.sync()
	c.session = session
	e.post.take()
	if loginSource != nil {
		t.Fatalf("character login source = %v", *loginSource)
	}
	if got := e.cmds.takeWireNames(); len(got) != 0 {
		t.Fatalf("character login recorded %+v", got)
	}
	return e, c
}

func TestWireNameSourceFollowsClientEncoding(t *testing.T) {
	modes := []struct {
		label, lua, name string
		source           tools.NameSource
	}{
		{label: "latin1", lua: "clientEncoding = \"latin1\"\n", name: "Jos\xe9", source: tools.NameSourceLatin1},
		{label: "raw", lua: "clientEncoding = \"raw\"\n", name: "Jos\xc3\xa9", source: tools.NameSourceRaw},
	}
	for _, mode := range modes {
		t.Run(mode.label, func(t *testing.T) {
			comment := "note " + mode.name
			statement := "speech"
			house := mode.name + "\n*."
			cases := []struct {
				label  string
				packet []byte
				call   string
				named  bool
				kind   string
				field  string
			}{
				{label: "private speech", packet: cat0(0x96, []byte{byte(enums.SPEAK_PRIVATE)}, lstr(mode.name), lstr("hi")),
					call: fmt.Sprintf("Say(5,0,6,%q,%q)", mode.name, "hi"), named: true, kind: "say", field: mode.name},
				{label: "local speech", packet: cat0(0x96, []byte{byte(enums.SPEAK_SAY)}, lstr("exura")),
					call: `Say(5,0,1,"","exura")`, named: true, kind: "say", field: ""},
				{label: "channel speech", packet: cat0(0x96, []byte{byte(enums.SPEAK_CHANNEL_Y)}, le16(9), lstr("selling")),
					call: `Say(5,9,7,"","selling")`, named: true, kind: "say", field: ""},
				{label: "private channel", packet: cat0(0x9A, lstr(mode.name)),
					call: fmt.Sprintf("OpenPrivate(5,%q)", mode.name), named: true, kind: "private", field: mode.name},
				{label: "open report", packet: cat0(0x9B, lstr(mode.name)),
					call: fmt.Sprintf("ProcessRVR(5,%q)", mode.name), named: true, kind: "report", field: mode.name},
				{label: "close report", packet: cat0(0x9C, lstr(mode.name)),
					call: fmt.Sprintf("CloseRVR(5,%q)", mode.name), named: true, kind: "close-report", field: mode.name},
				{label: "empty invite", packet: cat0(0xAB, lstr("")),
					call: `Invite(5,"")`, named: true, kind: "invite", field: ""},
				{label: "invite", packet: cat0(0xAB, lstr(mode.name)),
					call: fmt.Sprintf("Invite(5,%q)", mode.name), named: true, kind: "invite", field: mode.name},
				{label: "exclude", packet: cat0(0xAC, lstr(mode.name)),
					call: fmt.Sprintf("Exclude(5,%q)", mode.name), named: true, kind: "exclude", field: mode.name},
				{label: "vip", packet: cat0(0xDC, lstr(mode.name)),
					call: fmt.Sprintf("AddVIP(5,%q)", mode.name), named: true, kind: "vip", field: mode.name},
				{label: "violation", packet: cat0(0xE7, lstr(mode.name), []byte{1, 2}, lstr(comment), lstr(statement), le16(3), []byte{0}),
					call:  fmt.Sprintf("Violation(5,true,%q,1,2,%q,%q,3,false)", mode.name, comment, statement),
					named: true, kind: "violation", field: mode.name},
				{label: "house list", packet: cat0(0x8A, []byte{0}, le32(77), lstr(house)),
					call: fmt.Sprintf("HouseWindow(5,0,77,%q)", house), named: true, kind: "house", field: house},
				{label: "cancel report", packet: []byte{0x9D}, call: "CancelRVR(5)"},
				{label: "create channel", packet: []byte{0xAA}, call: "CreatePrivate(5)"},
			}
			e, c := acceptedNamedEnv(t, mode.lua)
			for _, tc := range cases {
				c.sendOp(tc.packet...)
				if got := e.next(); got != tc.call {
					t.Fatalf("%s: %s, want %s", tc.label, got, tc.call)
				}
				got := e.cmds.takeWireNames()
				e.post.take()
				if !tc.named {
					if len(got) != 0 {
						t.Fatalf("%s recorded %+v", tc.label, got)
					}
					continue
				}
				if len(got) != 1 || got[0].kind != tc.kind || got[0].field != tc.field || got[0].source != mode.source {
					t.Fatalf("%s: %+v, want %s %q %v", tc.label, got, tc.kind, tc.field, mode.source)
				}
			}
			c.sendOp(append([]byte{0xDC, 33, 0}, strings.Repeat("a", 33)...)...)
			c.sendOp(0x1E)
			if got := e.next(); got != "Ping(5)" {
				t.Fatalf("33-byte VIP dispatched %s", got)
			}
			if got := e.cmds.takeWireNames(); len(got) != 0 {
				t.Fatalf("33-byte VIP recorded %+v", got)
			}
			c.session.viewer.Store(true)
			c.sendOp(cat0(0x96, []byte{byte(enums.SPEAK_SAY)}, lstr("hi"))...)
			if got := e.next(); got != `ViewerSay(true,0,1,"hi")` {
				t.Fatalf("viewer speech: %s", got)
			}
			if got := e.cmds.takeWireNames(); len(got) != 0 {
				t.Fatalf("viewer speech recorded %+v", got)
			}
		})
	}
}

// holdDispatcher stops the worker until release, so the test can reload config
// after the packet is posted and before that task runs.
func holdDispatcher(t *testing.T, e *env) func() {
	t.Helper()
	blocked := make(chan struct{})
	unlock := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(unlock) }) }
	t.Cleanup(release)
	if !e.q.Post(func() {
		close(blocked)
		<-unlock
	}) {
		t.Fatal("queue refused the hold")
	}
	select {
	case <-blocked:
	case <-testWaitDeadline(t):
		t.Fatal("queue did not reach the hold")
	}
	e.post.take()
	return release
}

func TestCastLoginCarriesWireNameSource(t *testing.T) {
	modes := []struct {
		label, lua, name, password, flip string
		source                           tools.NameSource
	}{
		{label: "latin1", lua: "clientEncoding = \"latin1\"\nenableCast = true\n", name: "Jos\xe9", password: "s\xe9", source: tools.NameSourceLatin1},
		{label: "raw", lua: "clientEncoding = \"raw\"\nenableCast = true\n", name: "Jos\xc3\xa9", password: "s\xc3\xa9", source: tools.NameSourceRaw},
		{label: "reload keeps the decoded mode", lua: "clientEncoding = \"latin1\"\nenableCast = true\n", name: "Jos\xe9", password: "s\xe9", flip: "raw", source: tools.NameSourceLatin1},
	}
	for _, mode := range modes {
		t.Run(mode.label, func(t *testing.T) {
			e := newEnv(t, envOpts{lua: mode.lua})
			var gotName, gotPassword string
			var gotSource tools.NameSource
			var saw bool
			e.cmds.onAuthenticateCast = func(name, password string, source tools.NameSource) (world.CastTicket, string) {
				saw, gotName, gotPassword, gotSource = true, name, password, source
				return world.CastTicket{}, ""
			}
			var release func()
			if mode.flip != "" {
				release = holdDispatcher(t, e)
			}
			c := e.dial()
			c.readPayload()
			c.sendFirst(2, 860, false, "", mode.name, mode.password)
			if release != nil {
				e.post.wait(t, 1)
				e.srv.d.Config.Store(encodingSnapshot(t, mode.flip))
				release()
			}
			var req world.LoginRequest
			select {
			case req = <-e.cmds.reqs:
			case <-time.After(3 * time.Second):
				t.Fatal("cast login did not reach the queue")
			}
			e.sync()
			if !saw || gotName != mode.name || gotPassword != mode.password || gotSource != mode.source {
				t.Fatalf("cast auth name %q password %q source %v", gotName, gotPassword, gotSource)
			}
			if req.Mode != world.LoginViewer || req.Name != mode.name || req.NameSource != nil {
				t.Fatalf("login %+v", req)
			}
			got := e.cmds.takeWireNames()
			if len(got) != 1 || got[0].kind != "cast" || got[0].field != mode.name || got[0].source != mode.source {
				t.Fatalf("recorded %+v", got)
			}
		})
	}
}

var errCharacterRow = errors.New("character row")

// passwordCountStore counts legacy password reads and does not bind a character row.
type passwordCountStore struct {
	*fakeStore
	mu    sync.Mutex
	reads int
}

func (p *passwordCountStore) GetPassword(id uint32, character string) (string, bool) {
	p.mu.Lock()
	p.reads++
	p.mu.Unlock()
	return p.fakeStore.GetPassword(id, character)
}

func (p *passwordCountStore) passwordReads() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.reads
}

// boundCharacterStore binds one credential to a canonical admission identity.
type boundCharacterStore struct {
	*fakeStore
	mu            sync.Mutex
	reads         int
	account       uint32
	name          string
	password      string
	source        tools.NameSource
	encoding      config.ClientEncoding
	hasDeadline   bool
	authenticated bool
	result        persist.AdmissionRequest
	ok            bool
	err           error
}

func (b *boundCharacterStore) GetPassword(id uint32, character string) (string, bool) {
	b.mu.Lock()
	b.reads++
	b.mu.Unlock()
	return b.fakeStore.GetPassword(id, character)
}

func (b *boundCharacterStore) AuthenticateWorldCharacter(ctx context.Context, accountID uint32, name, password string, source tools.NameSource, cfg *config.Config) (persist.AdmissionRequest, bool, error) {
	_, hasDeadline := ctx.Deadline()
	b.mu.Lock()
	b.authenticated = true
	b.account = accountID
	b.name = name
	b.password = password
	b.source = source
	b.hasDeadline = hasDeadline
	if cfg != nil {
		b.encoding = cfg.ClientEncoding()
	}
	reads := b.reads
	b.mu.Unlock()
	if reads != 0 {
		return persist.AdmissionRequest{}, false, errors.New("password read before character binding")
	}
	if b.err != nil || !b.ok {
		return persist.AdmissionRequest{}, false, b.err
	}
	return b.result, true, nil
}

func (b *boundCharacterStore) snapshot() (account uint32, name, password string, source tools.NameSource, encoding config.ClientEncoding, hasDeadline, authenticated bool, reads int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.account, b.name, b.password, b.source, b.encoding, b.hasDeadline, b.authenticated, b.reads
}

func TestCharacterLoginBindsAdmissionIdentity(t *testing.T) {
	const rowAccount uint32 = 9
	const rowGUID uint32 = 11
	cases := []struct {
		label, lua, character, password, canonical string
		source                                     tools.NameSource
		encoding                                   config.ClientEncoding
		bind                                       bool
		ok                                         bool
		err                                        error
		refusal                                    string
	}{
		{label: "latin1 selector stays on the request", lua: "clientEncoding = \"latin1\"\n", character: "Jos\xe9", password: "s\xe9", canonical: "Jos\u00e9", source: tools.NameSourceLatin1, encoding: config.ClientEncodingLatin1, bind: true, ok: true},
		{label: "raw selector stays on the request", lua: "clientEncoding = \"raw\"\n", character: "Jos\xc3\xa9", password: "s\xc3\xa9", canonical: "Jose", source: tools.NameSourceRaw, encoding: config.ClientEncodingRaw, bind: true, ok: true},
		{label: "rejected credential does not fall back", lua: "clientEncoding = \"latin1\"\n", character: "Hero", password: "secret", source: tools.NameSourceLatin1, encoding: config.ClientEncodingLatin1, bind: true, refusal: "Invalid password."},
		{label: "read error does not fall back", lua: "clientEncoding = \"raw\"\n", character: "Hero", password: "secret", source: tools.NameSourceRaw, encoding: config.ClientEncodingRaw, bind: true, err: errCharacterRow, refusal: "Your character could not be loaded."},
		{label: "store without binding keeps the password check", lua: "clientEncoding = \"raw\"\n", character: "Hero", password: "secret", canonical: "Hero", source: tools.NameSourceRaw, encoding: config.ClientEncodingRaw},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			e := newEnv(t, envOpts{lua: tc.lua})
			var bound *boundCharacterStore
			var counted *passwordCountStore
			if tc.bind {
				bound = &boundCharacterStore{
					fakeStore: e.store,
					result:    persist.AdmissionRequest{AccountID: rowAccount, GUID: rowGUID, Name: tc.canonical},
					ok:        tc.ok,
					err:       tc.err,
				}
				e.srv.d.Store = bound
			} else {
				counted = &passwordCountStore{fakeStore: e.store}
				e.srv.d.Store = counted
			}
			logged := make(chan struct{})
			var gotReq world.LoginRequest
			var gotChar string
			e.cmds.onLogin = func(req world.LoginRequest, cl world.GameClient) {
				gotReq = req
				gotChar = cl.(*Session).charName
				close(logged)
			}
			c := e.dial()
			c.readPayload()
			c.sendFirst(2, 860, false, "acc", tc.character, tc.password)
			if tc.refusal != "" {
				c.expectDisconnect(0x14, tc.refusal)
				select {
				case req := <-e.cmds.reqs:
					t.Fatalf("login posted: %+v", req)
				default:
				}
				account, name, password, source, encoding, hasDeadline, authenticated, reads := bound.snapshot()
				if !authenticated || reads != 0 || !hasDeadline || account != 7 || name != tc.character || password != tc.password || source != tc.source || encoding != tc.encoding {
					t.Fatalf("auth account %d name %q password %q source %v encoding %v deadline %v calls %v reads %d", account, name, password, source, encoding, hasDeadline, authenticated, reads)
				}
				return
			}
			select {
			case <-logged:
			case <-time.After(3 * time.Second):
				t.Fatal("character login did not reach the queue")
			}
			if gotChar != tc.canonical || gotReq.Name != tc.character || gotReq.AccountID != 7 || gotReq.Mode != world.LoginNormal {
				t.Fatalf("char %q req name %q account %d mode %v", gotChar, gotReq.Name, gotReq.AccountID, gotReq.Mode)
			}
			if tc.bind {
				if gotReq.NameSource == nil || *gotReq.NameSource != tc.source || gotReq.Identity != (persist.AdmissionRequest{AccountID: rowAccount, GUID: rowGUID, Name: tc.canonical}) {
					t.Fatalf("identity %+v source %v", gotReq.Identity, gotReq.NameSource)
				}
				account, name, password, source, encoding, hasDeadline, authenticated, reads := bound.snapshot()
				if !authenticated || reads != 0 || !hasDeadline || account != 7 || name != tc.character || password != tc.password || source != tc.source || encoding != tc.encoding {
					t.Fatalf("auth account %d name %q password %q source %v encoding %v deadline %v calls %v reads %d", account, name, password, source, encoding, hasDeadline, authenticated, reads)
				}
				return
			}
			if gotReq.NameSource != nil || gotReq.Identity != (persist.AdmissionRequest{}) || counted.passwordReads() != 1 {
				t.Fatalf("identity %+v source %v password reads %d", gotReq.Identity, gotReq.NameSource, counted.passwordReads())
			}
		})
	}
}
