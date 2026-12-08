// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"sync"
	"testing"
)

func TestSessionLogDropsDoNotFailPersistenceDrain(t *testing.T) {
	g := NewGame(nil, nil)
	l := &g.saves.session.log
	l.start()
	started, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(func() {
		unblock()
		l.close()
	})
	l.write(func() {
		close(started)
		<-release
	})
	nextSessionValue(t, started)
	printed := 0
	for range cap(l.messages) {
		l.write(func() { printed++ })
	}
	discard := func() { t.Error("discarded message was printed") }
	l.write(discard)
	if got := l.dropped.Load(); got != 1 {
		t.Fatalf("drops with full buffer = %d, want 1", got)
	}
	drained := make(chan error, 1)
	g.drainSessionWrites(func(err error) { drained <- err })
	if err := nextSessionValue(t, drained); err != nil {
		t.Fatal(err)
	}
	unblock()
	if got := l.close(); got != 1 || printed != cap(l.messages) {
		t.Fatalf("after close, dropped = %d, printed = %d", got, printed)
	}
	l.write(discard)
	if got := l.dropped.Load(); got != 2 {
		t.Errorf("drops after close = %d, want 2", got)
	}
	if got := l.close(); got != 0 {
		t.Errorf("repeated close reported %d drops", got)
	}
}
