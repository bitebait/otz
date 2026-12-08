//go:build stress

// SPDX-License-Identifier: GPL-3.0-or-later

package dispatch

import (
	"bytes"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"
)

func TestNoGoroutineLeak(t *testing.T) {
	// The bubble must finish every goroutine started by the queues.
	synctest.Test(t, func(t *testing.T) {
		for round := 0; round < 20; round++ {
			q := New(Options{})
			done := make(chan struct{})
			go func() { defer close(done); q.Run() }()
			for i := 0; i < 100; i++ {
				q.Post(func() {})
				q.AddEvent(time.Hour, func() {})
			}
			if round%2 == 0 {
				q.Stop()
			}
			q.Shutdown()
			select {
			case <-done:
			case <-time.After(wait):
				t.Fatal("Run did not return")
			}
		}
	})
}

// Producers post concurrently while the queue preserves each producer's order.
func TestQueue_ConcurrentLoad(t *testing.T) {
	const producers, perProducer = 8, 512
	var panicLog bytes.Buffer
	h := start(t, Options{Logger: slog.New(slog.NewTextHandler(&panicLog, nil))})
	release := h.block(t)
	defer release()

	startPosting := make(chan struct{})
	resumePosting := make(chan struct{})
	cancel := make(chan struct{})
	defer close(cancel)
	if !h.Post(func() { close(resumePosting) }) {
		t.Fatal("queue rejected the task that releases the second half")
	}

	ready := make(chan struct{}, producers)
	results := make(chan int, producers)
	var next [producers]int
	var wrongOwner [producers]bool
	for producer := range producers {
		go func() {
			<-startPosting
			posted := 0
			defer func() { results <- posted }()
			for seq := range perProducer {
				if seq == perProducer/2 {
					ready <- struct{}{}
					select {
					case <-resumePosting:
					case <-cancel:
						return
					}
				}
				if !h.Post(func() {
					if next[producer] != seq {
						t.Errorf("producer %d: executed %d when waiting %d", producer, seq, next[producer])
					}
					next[producer]++
					if !h.OnQueue() {
						wrongOwner[producer] = true
					}
				}) {
					if seq < perProducer/2 {
						ready <- struct{}{}
					}
					return
				}
				posted++
			}
		}()
	}
	close(startPosting)
	for range producers {
		select {
		case <-ready:
		case <-time.After(wait):
			t.Fatal("producers did not complete the first half")
		}
	}
	release()

	for range producers {
		select {
		case posted := <-results:
			if posted != perProducer {
				t.Errorf("producer enqueued %d of %d tasks", posted, perProducer)
			}
		case <-time.After(wait):
			t.Fatal("producers did not complete the load")
		}
	}

	// Run waits for the scheduler to exit after draining the queue.
	h.Shutdown()
	select {
	case <-h.done:
	case <-time.After(wait):
		t.Fatal("Run did not return after Shutdown under load")
	}
	for producer, ran := range next {
		if wrongOwner[producer] {
			t.Errorf("producer %d had tasks run outside the queue goroutine", producer)
		}
		if ran != perProducer {
			t.Errorf("producer %d: ran %d of %d tasks", producer, ran, perProducer)
		}
	}
	if panicLog.Len() != 0 {
		t.Errorf("panic during load:\n%s", &panicLog)
	}
}
