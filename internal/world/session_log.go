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

// SetOnlineRecordLogger sets the console hook for session lines.
func (g *Game) SetOnlineRecordLogger(output func(string)) {
	l := &g.saves.session.log
	l.mu.Lock()
	l.output = output
	l.mu.Unlock()
}

func (l *sessionLogger) hook() func(string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.output
}

// emit reads the console hook under the lock. A nil hook uses the standard logger.
func (l *sessionLogger) emit(line string) {
	if output := l.hook(); output != nil {
		output(line)
		return
	}
	log.Printf("%s", line)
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
	line := name + " has logged out."
	if joined {
		line = name + " has logged in."
	}
	g.saves.session.log.write(func() { g.saves.session.log.emit(line) })
}

// LogOnlineRecord writes the record announcement to the console without waiting on output.
func (g *Game) LogOnlineRecord(line string) {
	l := &g.saves.session.log
	if l.hook() == nil {
		return
	}
	l.write(func() {
		if output := l.hook(); output != nil {
			output(line)
		}
	})
}
