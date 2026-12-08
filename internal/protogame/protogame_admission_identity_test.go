// SPDX-License-Identifier: GPL-3.0-or-later

package protogame

import (
	"slices"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/world"
)

func (e *env) expectCancel(t *testing.T) world.SessionClient {
	t.Helper()
	select {
	case c := <-e.cmds.cancels:
		return c
	case <-time.After(3 * time.Second):
		t.Fatal("CancelLogin did not arrive at the queue")
	}
	return nil
}

func (e *env) loginOrder() []string {
	e.cmds.orderMu.Lock()
	defer e.cmds.orderMu.Unlock()
	return slices.Clone(e.cmds.order)
}

// The network leaves the identity to the world worker and only bounds the attempt with the read deadline.
func TestLoginLeavesIdentityZeroWithAttemptDeadline(t *testing.T) {
	for _, character := range []string{"Hero", "Account Manager"} {
		t.Run(character, func(t *testing.T) {
			e := newEnv(t, envOpts{lua: "accountManager = true\n"})
			c := e.dial()
			c.readPayload()
			before := time.Now()
			c.sendFirst(2, 860, false, "acc", character, "secret")
			req := <-e.cmds.reqs
			if req.Identity != (persist.AdmissionRequest{}) {
				t.Fatalf("identity = %+v", req.Identity)
			}
			if req.Ctx == nil || req.Ctx.Err() != nil {
				t.Fatalf("ctx = %v", req.Ctx)
			}
			deadline, ok := req.Ctx.Deadline()
			if !ok || deadline.Before(before.Add(29*time.Second)) || deadline.After(time.Now().Add(31*time.Second)) {
				t.Fatalf("deadline = %v, ok %v", deadline, ok)
			}
		})
	}
}

// A peer that disconnects right after the login packet cancels the attempt without blocking the reader.
func TestPeerEOFAfterLoginCancelsAttempt(t *testing.T) {
	e := newEnv(t, envOpts{})
	c := e.dial()
	req := e.login(c)
	if req.Ctx.Err() != nil {
		t.Fatalf("ctx cancelled early: %v", req.Ctx.Err())
	}
	_ = c.nc.Close()
	select {
	case <-req.Ctx.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("ctx not cancelled by the peer EOF")
	}
	if e.expectCancel(t) == nil {
		t.Fatal("CancelLogin without client")
	}
	if got := e.loginOrder(); !slices.Equal(got, []string{"Login", "CancelLogin"}) {
		t.Fatalf("queue order = %v", got)
	}
}

func TestCloseBeforeLoginStillCancelsLogin(t *testing.T) {
	e := newEnv(t, envOpts{})
	c := e.dial()
	c.readPayload()
	_ = c.nc.Close()
	e.expectCancel(t)
	e.noneNow()
	if got := e.loginOrder(); !slices.Equal(got, []string{"CancelLogin"}) {
		t.Fatalf("queue order = %v", got)
	}
}
