// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"log"
	"sync"
	"sync/atomic"
)

type sessionLogger struct {
	output   func(string)
	mu       sync.Mutex
	closed   bool
	messages chan func()
	done     chan struct{}
	dropped  atomic.Uint64
}

// SetOnlineRecordLogger configures the output for the record broadcast.
func (g *Game) SetOnlineRecordLogger(output func(string)) {
	g.saves.session.log.output = output
}

func (l *sessionLogger) start() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed || l.messages != nil {
		return
	}
	l.messages = make(chan func(), 256)
	l.done = make(chan struct{})
	go func() {
		defer close(l.done)
		for print := range l.messages {
			print()
		}
	}()
}

func (l *sessionLogger) close() uint64 {
	l.mu.Lock()
	first := !l.closed
	l.closed = true
	done := l.done
	if first && done != nil {
		close(l.messages)
	}
	l.mu.Unlock()
	if done != nil {
		<-done
	}
	if first {
		return l.dropped.Load()
	}
	return 0
}

func (l *sessionLogger) write(print func()) {
	l.mu.Lock()
	if l.closed {
		l.dropped.Add(1)
		l.mu.Unlock()
		return
	}
	if l.messages == nil {
		l.mu.Unlock()
		print()
		return
	}
	select {
	case l.messages <- print:
	default:
		l.dropped.Add(1)
	}
	l.mu.Unlock()
}

func (g *Game) logPlayerSession(name string, joined bool) {
	g.saves.session.log.write(func() {
		if joined {
			log.Printf("%s has logged in.", name)
		} else {
			log.Printf("%s has logged out.", name)
		}
	})
}

// LogOnlineRecord writes the record announcement to the console without waiting on output.
func (g *Game) LogOnlineRecord(line string) {
	l := &g.saves.session.log
	if l.output != nil {
		l.write(func() { l.output(line) })
	}
}
