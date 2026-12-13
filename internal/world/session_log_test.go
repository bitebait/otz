// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"bytes"
	"log"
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

func TestSessionLogPublishesLoginThroughOutput(t *testing.T) {
	g := NewGame(nil, nil)
	l := &g.saves.session.log
	l.start()
	var mu sync.Mutex
	var got []string
	hook := func(line string) {
		mu.Lock()
		got = append(got, line)
		mu.Unlock()
	}
	g.SetOnlineRecordLogger(hook)
	const n = 32
	var wg sync.WaitGroup
	wg.Add(n * 2)
	for i := range n {
		joined := i%2 == 0
		go func() {
			defer wg.Done()
			g.SetOnlineRecordLogger(hook)
		}()
		go func() {
			defer wg.Done()
			g.logPlayerSession("Ada", joined)
		}()
	}
	wg.Wait()
	if dropped := l.close(); dropped != 0 {
		t.Fatalf("dropped %d session lines", dropped)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != n {
		t.Fatalf("lines = %d, want %d", len(got), n)
	}
	for _, line := range got {
		if line != "Ada has logged in." && line != "Ada has logged out." {
			t.Fatalf("line %q", line)
		}
	}
}

func TestSessionLogFallsBackToStandardLogger(t *testing.T) {
	for _, tc := range []struct {
		name  string
		async bool
	}{
		{name: "before the worker starts", async: false},
		{name: "after the worker starts", async: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			prev, flags := log.Writer(), log.Flags()
			log.SetOutput(&buf)
			log.SetFlags(0)
			t.Cleanup(func() {
				log.SetOutput(prev)
				log.SetFlags(flags)
			})
			g := NewGame(nil, nil)
			logger := &g.saves.session.log
			if tc.async {
				logger.start()
			}
			g.logPlayerSession("Ada", true)
			g.logPlayerSession("Ada", false)
			if tc.async {
				if dropped := logger.close(); dropped != 0 {
					t.Fatalf("dropped %d session lines", dropped)
				}
			}
			if got := buf.String(); got != "Ada has logged in.\nAda has logged out.\n" {
				t.Fatalf("fallback log = %q", got)
			}
		})
	}
}

func TestSessionLogOnlineRecordStaysSilentWithoutOutput(t *testing.T) {
	var buf bytes.Buffer
	prev, flags := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(prev)
		log.SetFlags(flags)
	})
	g := NewGame(nil, nil)
	g.LogOnlineRecord("record")
	if buf.Len() != 0 {
		t.Fatalf("record without a hook wrote %q", buf.String())
	}
	var got string
	g.SetOnlineRecordLogger(func(line string) { got = line })
	g.LogOnlineRecord("record")
	if got != "record" || buf.Len() != 0 {
		t.Fatalf("record hook = %q log = %q", got, buf.String())
	}
}
