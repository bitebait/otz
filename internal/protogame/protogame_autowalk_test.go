// SPDX-License-Identifier: GPL-3.0-or-later

package protogame

import (
	"testing"
)

func TestAutoWalk_SkipsInvalidDirection(t *testing.T) {
	e, c := acceptedEnv(t, false)
	c.sendOp(0x64, 4, 0, 1, 9, 3)
	if got := e.next(); got != "AutoWalk(5,[1 0])" {
		t.Fatalf("route = %s", got)
	}
}

func TestAutoWalk_NextRouteAndStop(t *testing.T) {
	e, c := acceptedEnv(t, false)
	c.sendOp(0x64, 2, 1, 3)
	if got := e.next(); got != "AutoWalk(5,[1 0])" {
		t.Fatalf("first route = %s", got)
	}
	c.sendOp(0x64, 1, 5)
	if got := e.next(); got != "AutoWalk(5,[3])" {
		t.Fatalf("replacement route = %s", got)
	}
	c.sendOp(0x69)
	if got := e.next(); got != "StopAutoWalk(5)" {
		t.Fatalf("stop = %s", got)
	}
}
