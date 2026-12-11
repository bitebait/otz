// SPDX-License-Identifier: GPL-3.0-or-later

package dispatch

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

const wait = 5 * time.Second

type harness struct {
	*Queue
	done chan struct{}
}

func start(t *testing.T, opts Options) *harness {
	t.Helper()
	h := &harness{Queue: New(opts), done: make(chan struct{})}
	go func() {
		defer close(h.done)
		h.Run()
	}()
	t.Cleanup(func() { h.shutdown(t) })
	return h
}

func (h *harness) shutdown(t *testing.T) {
	t.Helper()
	h.Shutdown()
	select {
	case <-h.done:
	case <-time.After(wait):
		t.Fatal("Run didn't come back after Shutdown")
	}
}

func (h *harness) block(t *testing.T) (release func()) {
	t.Helper()
	running, gate := make(chan struct{}), make(chan struct{})
	if !h.Post(func() { close(running); <-gate }) {
		t.Fatal("Block post refused")
	}
	select {
	case <-running:
	case <-time.After(wait):
		t.Fatal("lock didn't start")
	}
	var once sync.Once
	return func() { once.Do(func() { close(gate) }) }
}

func (h *harness) sync(t *testing.T) {
	t.Helper()
	done := make(chan struct{})
	if !h.Post(func() { close(done) }) {
		t.Fatal("Post refused")
	}
	select {
	case <-done:
	case <-time.After(wait):
		t.Fatal("queue did not empty")
	}
}

type recorder struct {
	mu  sync.Mutex
	got []string
}

func (r *recorder) add(s string) Task {
	return func() { r.mu.Lock(); r.got = append(r.got, s); r.mu.Unlock() }
}

func (r *recorder) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.got, ",")
}

func eq(t *testing.T, got fmt.Stringer, want string) {
	t.Helper()
	if got.String() != want {
		t.Errorf("order = %s, expected %s", got, want)
	}
}

func TestFIFOAndFront(t *testing.T) {
	h := start(t, Options{})
	release := h.block(t)
	var r recorder
	for _, s := range []string{"a", "b", "c"} {
		if !h.Post(r.add(s)) {
			t.Fatal("Post refused")
		}
	}
	if !h.PostFront(r.add("F1")) || !h.PostFront(r.add("F2")) {
		t.Fatal("PostFront refused")
	}
	if !h.Post(r.add("d")) {
		t.Fatal("Post refused")
	}
	release()
	h.sync(t)
	eq(t, &r, "F2,F1,a,b,c,d")
}

func TestSingleGoroutineAndOnQueue(t *testing.T) {
	h := start(t, Options{})
	if h.OnQueue() {
		t.Error("OnQueue must return false outside the queue")
	}
	var inTask, running int32
	var maxRunning int32
	var wg sync.WaitGroup
	for p := 0; p < 8; p++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 500; i++ {
				h.Post(func() {
					n := atomic.AddInt32(&running, 1)
					if n > atomic.LoadInt32(&maxRunning) {
						atomic.StoreInt32(&maxRunning, n)
					}
					if h.OnQueue() {
						atomic.AddInt32(&inTask, 1)
					}
					atomic.AddInt32(&running, -1)
				})
			}
		}()
	}
	wg.Wait()
	h.sync(t)
	if inTask != 8*500 {
		t.Errorf("OnQueue true in %d of %d tasks", inTask, 8*500)
	}
	if maxRunning != 1 {
		t.Errorf("%d tasks at the same time", maxRunning)
	}
}

func TestPerProducerOrder(t *testing.T) {
	h := start(t, Options{})
	const producers, per = 6, 1000
	last := make([]int, producers)
	for i := range last {
		last[i] = -1
	}
	var bad atomic.Int32
	var wg sync.WaitGroup
	for p := 0; p < producers; p++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < per; i++ {
				h.Post(func() {
					if last[p] != i-1 {
						bad.Add(1)
					}
					last[p] = i
				})
			}
		}()
	}
	wg.Wait()
	h.sync(t)
	if bad.Load() != 0 {
		t.Errorf("%d out of order tasks within the same producer", bad.Load())
	}
	for p, l := range last {
		if l != per-1 {
			t.Errorf("producer %d stopped in %d", p, l)
		}
	}
}

func TestPostBeforeRun(t *testing.T) {
	q := New(Options{})
	var r recorder
	if !q.Post(r.add("x")) {
		t.Fatal("Post before Run must be accepted (the queue starts in RUNNING state)")
	}
	done := make(chan struct{})
	go func() { defer close(done); q.Run() }()
	q.Post(q.Shutdown)
	select {
	case <-done:
	case <-time.After(wait):
		t.Fatal("Run did not return")
	}
	eq(t, &r, "x")
}

func TestRunTwicePanics(t *testing.T) {
	h := start(t, Options{})
	h.sync(t)
	defer func() {
		if recover() == nil {
			t.Error("Second Run should panic.")
		}
	}()
	h.Run()
}

func TestExpiring(t *testing.T) {
	// The bubble clock expires the short task before the owner dequeues it.
	synctest.Test(t, func(t *testing.T) {
		var after atomic.Int32
		h := start(t, Options{AfterTask: func() { after.Add(1) }})
		release := h.block(t)
		var r recorder
		h.PostExpiring(20*time.Millisecond, r.add("expires"))
		h.PostExpiring(time.Hour, r.add("kept"))
		h.Post(r.add("normal"))
		synctest.Sleep(60 * time.Millisecond)
		release()
		h.sync(t)
		h.shutdown(t)
		eq(t, &r, "kept,normal")
		if got := after.Load(); got != 4 {
			t.Errorf("AfterTask ran %d times, expected 4", got)
		}
	})
}

func TestEventDelayAndMinTicks(t *testing.T) {
	// Durations come from the bubble clock, so the lower bound is not the host clock.
	synctest.Test(t, func(t *testing.T) {
		h := start(t, Options{})
		fired := make(chan time.Duration, 2)
		t0 := time.Now()
		id := h.AddEvent(0, func() { fired <- time.Since(t0) })
		if id != 1 {
			t.Errorf("first id = %d, expected 1", id)
		}
		h.AddEvent(120*time.Millisecond, func() { fired <- time.Since(t0) })
		for i, min := range []time.Duration{MinTicks, 120 * time.Millisecond} {
			select {
			case d := <-fired:
				if d < min {
					t.Errorf("Event %d fired after %v, before %v", i, d, min)
				}
			case <-time.After(wait):
				t.Fatalf("Event %d did not fire", i)
			}
		}
		h.shutdown(t)
	})
}

func TestEventsOrderedByDueThenInsertion(t *testing.T) {
	// Advance the bubble clock so both deadlines are queued before the owner runs.
	synctest.Test(t, func(t *testing.T) {
		h := start(t, Options{})
		release := h.block(t)
		var r recorder
		due := time.Now().Add(80 * time.Millisecond)
		for i := 0; i < 40; i++ { // Equal deadlines use insertion order.
			h.addEventAt(due, r.add(fmt.Sprint(i)))
		}
		early := time.Now().Add(60 * time.Millisecond)
		h.addEventAt(early, r.add("early"))
		synctest.Sleep(200 * time.Millisecond)
		release()
		h.sync(t)
		h.shutdown(t)
		var want []string
		want = append(want, "early")
		for i := 0; i < 40; i++ {
			want = append(want, fmt.Sprint(i))
		}
		eq(t, &r, strings.Join(want, ","))
	})
}

func TestEventEntersAtTailAtDueTime(t *testing.T) {
	// The bubble clock reaches the clamped delay before the later task is posted.
	synctest.Test(t, func(t *testing.T) {
		h := start(t, Options{})
		release := h.block(t)
		var r recorder
		h.Post(r.add("before"))
		h.AddEvent(0, r.add("event"))
		synctest.Sleep(MinTicks)
		h.Post(r.add("later"))
		release()
		h.sync(t)
		h.shutdown(t)
		eq(t, &r, "before,event,later")
	})
}

func TestEventEntersWithoutExpiration(t *testing.T) {
	// A scheduled task is handed off without expiration. The bubble clock reaches that delay.
	synctest.Test(t, func(t *testing.T) {
		h := start(t, Options{})
		release := h.block(t)
		var r recorder
		h.AddEvent(0, r.add("event"))
		synctest.Sleep(MinTicks)
		h.mu.Lock()
		n := h.tasks.len()
		var expires time.Time
		if n == 1 {
			expires = h.tasks.buf[h.tasks.head].expires
		}
		h.mu.Unlock()
		if n != 1 || !expires.IsZero() {
			t.Errorf("event due: %d tasks queued, deadline %v (expected 1 task with no deadline)", n, expires)
		}
		release()
		h.sync(t)
		h.shutdown(t)
		eq(t, &r, "event")
	})
}

func TestStopEvent(t *testing.T) {
	// The bubble clock reaches the kept event. The canceled event never runs.
	synctest.Test(t, func(t *testing.T) {
		h := start(t, Options{})
		if h.StopEvent(0) {
			t.Error("StopEvent(0) must be false")
		}
		if h.StopEvent(12345) {
			t.Error("Unknown id StopEvent must be false")
		}
		var r recorder
		stopped := h.AddEvent(100*time.Millisecond, r.add("stopped"))
		kept := h.AddEvent(100*time.Millisecond, r.add("stays"))
		if !h.StopEvent(stopped) {
			t.Error("StopEvent pending event must be true")
		}
		if h.StopEvent(stopped) {
			t.Error("second StopEvent must be false")
		}
		synctest.Sleep(100 * time.Millisecond)
		h.sync(t)
		eq(t, &r, "stays")
		if h.StopEvent(kept) {
			t.Error("StopEvent event already fired must be false")
		}
		h.mu.Lock()
		n, m := len(h.events), len(h.byID)
		h.mu.Unlock()
		if n != 0 || m != 0 {
			t.Errorf("left scheduler status: %d events, %d ids", n, m)
		}
		h.shutdown(t)
	})
}

func TestStopEventRemovesImmediately(t *testing.T) {
	q := New(Options{})
	ids := make([]EventID, 0, 1000)
	for i := 0; i < 1000; i++ {
		ids = append(ids, q.AddEvent(time.Hour, func() {}))
	}
	for _, id := range ids {
		if !q.StopEvent(id) {
			t.Fatalf("StopEvent(%d) false", id)
		}
	}
	if len(q.events) != 0 || len(q.byID) != 0 {
		t.Errorf("Heap with %d events after canceling all", len(q.events))
	}
}

func TestStopDropsPendingEvents(t *testing.T) {
	q := New(Options{})
	id := q.AddEvent(time.Hour, func() {})
	q.Stop()
	if q.StopEvent(id) || len(q.events) != 0 || len(q.byID) != 0 {
		t.Errorf("Stop kept %d pending events", len(q.events))
	}
}

func TestEventIDWrapAndBusy(t *testing.T) {
	q := New(Options{})
	q.lastEvent = 0xFFFFFFFE
	if id := q.AddEvent(time.Hour, func() {}); id != 0xFFFFFFFF {
		t.Errorf("id = %d, expected 0xFFFFFFFF", id)
	}
	if id := q.AddEvent(time.Hour, func() {}); id != 1 {
		t.Errorf("after 0xFFFFFFFF id returns to 1; came %d", id)
	}
	q.lastEvent = 1
	q.AddEvent(time.Hour, func() {})
	q.lastEvent = 1
	if id := q.AddEvent(time.Hour, func() {}); id != 3 {
		t.Errorf("active id cannot repeat; came %d, expected 3", id)
	}
}

func TestStopRefusesButKeepsQueued(t *testing.T) {
	// Stop keeps tasks already queued and drops an event once the bubble clock reaches it.
	synctest.Test(t, func(t *testing.T) {
		h := start(t, Options{})
		release := h.block(t)
		const n = 2000
		var ran atomic.Int32
		var wg sync.WaitGroup
		for i := 0; i < n; i++ {
			wg.Add(1)
			if !h.Post(func() { ran.Add(1); wg.Done() }) {
				wg.Done()
				t.Fatal("Post refused before Stop")
			}
		}
		h.addEventAt(time.Now().Add(150*time.Millisecond), func() { ran.Add(1000000) })
		h.Stop()
		if h.Post(func() {}) || h.PostFront(func() {}) || h.PostExpiring(time.Hour, func() {}) {
			t.Error("Post after Stop must return false")
		}
		if id := h.AddEvent(time.Hour, func() {}); id != 0 {
			t.Errorf("AddEvent after Stop must return 0, came %d", id)
		}
		release()
		wg.Wait()
		synctest.Sleep(150 * time.Millisecond)
		h.shutdown(t)
		if ran.Load() != n {
			t.Errorf("ran %d of %d tasks already queued; event after Stop must not run", ran.Load(), n)
		}
	})
}

func TestCompletionRunsAfterExternalInputCloses(t *testing.T) {
	h := start(t, Options{})
	ran := make(chan bool, 1)
	h.Stop()
	if h.Post(func() {}) || !h.PostCompletion(func() { ran <- h.OnQueue() }) {
		t.Fatal("closing must accept completions only")
	}
	select {
	case owner := <-ran:
		if !owner {
			t.Error("completion ran outside the queue")
		}
	case <-time.After(time.Second):
		t.Fatal("completion did not run")
	}
	h.shutdown(t)
	if h.PostCompletion(func() {}) {
		t.Error("terminated queue accepted a completion")
	}
}

func TestShutdownFromTaskFlushesNested(t *testing.T) {
	var after atomic.Int32
	h := start(t, Options{AfterTask: func() { after.Add(1) }})
	release := h.block(t)
	var r recorder
	var postedDuring, shutdownReturnedAfterFlush atomic.Bool
	h.Post(func() {
		h.Stop()
		h.Shutdown()
		// The nested flush finishes before Shutdown returns.
		shutdownReturnedAfterFlush.Store(r.String() == "1,2,3")
		postedDuring.Store(h.Post(r.add("late")))
	})
	for _, s := range []string{"1", "2", "3"} {
		h.Post(r.add(s))
	}
	h.AddEvent(time.Hour, r.add("event"))
	release()
	select {
	case <-h.done:
	case <-time.After(wait):
		t.Fatal("Run did not return")
	}
	if !shutdownReturnedAfterFlush.Load() {
		t.Error("Shutdown within task must execute the rest of the queue before returning")
	}
	if postedDuring.Load() {
		t.Error("Post after Shutdown must be refused")
	}
	eq(t, &r, "1,2,3")
	if got := after.Load(); got != 5 {
		t.Errorf("AfterTask ran %d times, expected 5", got)
	}
}

func TestShutdownFromOutsideFlushesAndFlushIgnoresExpiration(t *testing.T) {
	h := start(t, Options{})
	release := h.block(t)
	var r recorder
	expired := r.add("expired")
	h.PostExpiring(-time.Second, func() {
		if !h.Flushing() {
			t.Error("expired task ran outside the shutdown flush")
		}
		expired()
	})
	h.Post(r.add("normal"))
	h.AddEvent(time.Hour, r.add("event"))
	h.Shutdown()
	if h.Flushing() {
		t.Error("queue began flushing while its owner was blocked")
	}
	if h.Post(r.add("refused")) {
		t.Error("Post after Shutdown")
	}
	release()
	select {
	case <-h.done:
	case <-time.After(wait):
		t.Fatal("Run did not return")
	}
	if h.Flushing() {
		t.Error("queue is still flushing after Run returned")
	}
	eq(t, &r, "expired,normal")
}

func TestShutdownIdempotentAndWithoutRun(t *testing.T) {
	q := New(Options{})
	q.Post(func() {})
	q.Shutdown()
	q.Shutdown()
	if q.Post(func() {}) || q.AddEvent(time.Hour, func() {}) != 0 {
		t.Error("completed queue refuses all")
	}
	if q.OnQueue() {
		t.Error("OnQueue without Run")
	}
	q.Stop()
	if q.Post(func() {}) {
		t.Error("Stop can't reopen the queue")
	}
}

func TestShutdownReleasesTaskBuffer(t *testing.T) {
	q := New(Options{})
	const count = 4097
	ran := 0
	task := func() { ran++ }
	for i := 0; i < count; i++ {
		if !q.Post(task) {
			t.Fatalf("Post refused on task %d", i)
		}
	}

	q.Shutdown()
	q.Run()

	if ran != count {
		t.Errorf("ran %d out of %d tasks", ran, count)
	}
	if got := q.tasks.len(); got != 0 {
		t.Errorf("There are %d jobs left in the queue", got)
	}
	if got := cap(q.tasks.buf); got != 0 {
		t.Errorf("buffer capacity after Run = %d, expected 0", got)
	}
}

func TestPanicIsRecovered(t *testing.T) {
	var buf bytes.Buffer
	var mu sync.Mutex
	lw := writerFunc(func(p []byte) (int, error) { mu.Lock(); defer mu.Unlock(); return buf.Write(p) })
	var after atomic.Int32
	h := start(t, Options{
		Logger:    slog.New(slog.NewTextHandler(lw, nil)),
		AfterTask: func() { after.Add(1) },
	})
	var r recorder
	h.Post(func() { panic("boom in the game") })
	h.Post(r.add("continues"))
	h.sync(t)
	h.shutdown(t)
	eq(t, &r, "continues")
	if got := after.Load(); got != 3 {
		t.Errorf("AfterTask ran %d times, expected 3", got)
	}
	mu.Lock()
	log := buf.String()
	mu.Unlock()
	for _, want := range []string{"boom in the game", "TestPanicIsRecovered", "stack", "bug"} {
		if !strings.Contains(log, want) {
			t.Errorf("log without %q:\n%s", want, log)
		}
	}
}

func TestAfterTaskPanicIsRecovered(t *testing.T) {
	var n atomic.Int32
	h := start(t, Options{
		Logger:    slog.New(slog.NewTextHandler(discard{}, nil)),
		AfterTask: func() { n.Add(1); panic("flush failed") },
	})
	var r recorder
	h.Post(r.add("a"))
	h.Post(r.add("b"))
	h.sync(t)
	h.shutdown(t)
	eq(t, &r, "a,b")
	if n.Load() != 3 {
		t.Errorf("AfterTask %d times, expected 3", n.Load())
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

func TestNilTaskRefused(t *testing.T) {
	q := New(Options{})
	if q.Post(nil) || q.PostFront(nil) || q.PostExpiring(time.Hour, nil) || q.AddEvent(time.Hour, nil) != 0 {
		t.Error("null task must be refused")
	}
}

func TestTaskCanPostAndSchedule(t *testing.T) {
	h := start(t, Options{})
	done := make(chan string, 1)
	var r recorder
	h.Post(func() {
		h.Post(r.add("child"))
		h.PostFront(r.add("front"))
		h.AddEvent(0, func() { done <- r.String() })
	})
	select {
	case got := <-done:
		if got != "front,child" {
			t.Errorf("order = %s", got)
		}
	case <-time.After(wait):
		t.Fatal("event did not fire")
	}
}

func TestDequeGrowthAndWrap(t *testing.T) {
	mk := func(v int) task { return task{fn: func() {}, expires: time.Unix(int64(v), 0)} }
	var d deque
	var want []int
	next := 0
	pop := func() {
		got := int(d.popFront().expires.Unix())
		if got != want[0] {
			t.Fatalf("pop = %d, expected %d", got, want[0])
		}
		want = want[1:]
	}
	for i := 0; i < 500; i++ {
		if i%3 == 0 {
			d.pushFront(mk(next))
			want = append([]int{next}, want...)
		} else {
			d.pushBack(mk(next))
			want = append(want, next)
		}
		next++
		if i%5 == 0 {
			pop()
		}
	}
	for len(want) > 0 {
		pop()
	}
	if d.len() != 0 {
		t.Errorf("There are %d left", d.len())
	}
}

// Concurrent posts keep each producer's order on the owner goroutine.
func TestConcurrentPostsKeepProducerOrder(t *testing.T) {
	const producers, perProducer = 2, 4
	h := start(t, Options{})
	release := h.block(t)
	defer release()

	startPosting := make(chan struct{})
	var wg sync.WaitGroup
	var next [producers]int
	var wrongOwner [producers]bool
	for producer := range producers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-startPosting
			for seq := range perProducer {
				if !h.Post(func() {
					if next[producer] != seq {
						t.Errorf("producer %d: executed %d when waiting %d", producer, seq, next[producer])
					}
					next[producer]++
					if !h.OnQueue() {
						wrongOwner[producer] = true
					}
				}) {
					t.Errorf("producer %d: post %d refused", producer, seq)
					return
				}
			}
		}()
	}
	close(startPosting)
	posted := make(chan struct{})
	go func() { wg.Wait(); close(posted) }()
	select {
	case <-posted:
	case <-time.After(wait):
		t.Fatal("producers did not finish posting")
	}
	release()
	h.sync(t)
	for producer, ran := range next {
		if wrongOwner[producer] {
			t.Errorf("producer %d had tasks run outside the queue goroutine", producer)
		}
		if ran != perProducer {
			t.Errorf("producer %d: ran %d of %d tasks", producer, ran, perProducer)
		}
	}
}

func TestQueue_ExpirationAndShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		after := 0
		h := start(t, Options{AfterTask: func() { after++ }})
		release := h.block(t)
		defer release()

		var r recorder
		if !h.PostExpiring(time.Second, r.add("expired")) ||
			!h.PostExpiring(3*time.Second, r.add("valid")) ||
			!h.Post(r.add("no deadline")) {
			t.Fatal("queue rejected control tasks")
		}
		if h.AddEvent(time.Hour, r.add("pending")) == 0 {
			t.Fatal("scheduler refused pending event")
		}
		time.Sleep(2 * time.Second)
		release()
		h.sync(t) // Run checks expiration before the shutdown flush.
		releaseFlush := h.block(t)
		defer releaseFlush()
		if !h.Post(r.add("flush")) {
			t.Fatal("queue rejected flush control task")
		}
		h.Shutdown()
		releaseFlush()
		select {
		case <-h.done:
		case <-time.After(wait):
			t.Fatal("Run did not return with an event pending")
		}

		eq(t, &r, "valid,no deadline,flush")
		if after != 6 {
			t.Errorf("AfterTask = %d, expected 6", after)
		}
		if h.Post(r.add("closed task")) || h.AddEvent(time.Hour, r.add("closed event")) != 0 {
			t.Error("closed queue accepted new job")
		}
	})
}

func TestQueue_SignalsWhenIdle(t *testing.T) {
	h := start(t, Options{})
	var n atomic.Int32
	for range 2 {
		if !h.Post(func() { n.Add(1) }) {
			t.Fatal("idle post refused")
		}
		h.sync(t)
	}
	release := h.block(t)
	for range 8 {
		if !h.Post(func() { n.Add(1) }) {
			t.Fatal("burst post refused")
		}
	}
	if !h.PostFront(func() { n.Add(10) }) {
		t.Fatal("PostFront refused")
	}
	release()
	h.sync(t)
	if got := n.Load(); got != 20 {
		t.Fatalf("ran %d tasks, want 20", got)
	}
	h.Stop()
	done := make(chan struct{})
	if !h.PostCompletion(func() { close(done) }) {
		t.Fatal("PostCompletion refused")
	}
	select {
	case <-done:
	case <-time.After(wait):
		t.Fatal("completion did not run")
	}
}

func BenchmarkQueue_Submit(b *testing.B) {
	const batch = 128
	q := New(Options{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		q.Run()
	}()
	b.Cleanup(func() {
		q.Shutdown()
		<-done
	})

	processed := make(chan struct{})
	nop := func() {}
	mark := func() { processed <- struct{}{} }
	b.ReportAllocs()
	for b.Loop() {
		for range batch {
			if !q.Post(nop) {
				b.Fatal("queue rejected a task")
			}
		}
		if !q.Post(mark) {
			b.Fatal("queue rejected bookmark")
		}
		<-processed
	}
	b.ReportMetric(batch*float64(b.N)/b.Elapsed().Seconds(), "tasks/s")
}
