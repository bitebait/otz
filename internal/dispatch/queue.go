// SPDX-License-Identifier: GPL-3.0-or-later

// Equal deadlines are resolved in insertion order. Due events enter the task queue with no expiration.

package dispatch

import (
	"bytes"
	"container/heap"
	"log/slog"
	"reflect"
	"runtime"
	"runtime/debug"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

type state uint8

const (
	stateRunning state = iota
	stateClosing
	stateTerminated
)

// Options controls task callbacks and timing metrics for the dispatcher queue.
type Options struct {
	// AfterTask runs on the owner goroutine, including during shutdown flushes. Expired tasks skip it.
	AfterTask func()
	// Logger receives recovered panics and slow tick reports. A nil value uses slog.Default.
	Logger *slog.Logger
	// SlowTickThreshold enables slow tick reporting when positive.
	SlowTickThreshold time.Duration
	// ObserveTaskDuration enables the task duration histogram.
	ObserveTaskDuration bool
}

type task struct {
	fn      Task
	expires time.Time
}

// Expiration is strict: a task is still valid at its exact deadline.
func (t task) hasExpired() bool {
	return !t.expires.IsZero() && t.expires.Before(time.Now())
}

type event struct {
	id  EventID
	due time.Time
	seq uint64 // Tie-breaks equal deadlines.
	fn  Task
	idx int
}

type eventHeap []*event

// Len reports how many events are waiting.
func (h eventHeap) Len() int { return len(h) }

// Less orders an earlier deadline first. Equal deadlines keep insertion order.
func (h eventHeap) Less(i, j int) bool {
	if !h[i].due.Equal(h[j].due) {
		return h[i].due.Before(h[j].due)
	}
	return h[i].seq < h[j].seq
}

// Swap exchanges two events and updates their heap indexes.
func (h eventHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].idx, h[j].idx = i, j
}

// Push adds an event at the end before the heap restores order.
func (h *eventHeap) Push(x any) {
	e := x.(*event)
	e.idx = len(*h)
	*h = append(*h, e)
}

// Pop removes the last event after the heap has moved it there.
func (h *eventHeap) Pop() any {
	old := *h
	n := len(old)
	e := old[n-1]
	old[n-1] = nil
	*h = old[:n-1]
	e.idx = -1
	return e
}

type deque struct {
	buf         []task
	head, count int
}

func (d *deque) len() int { return d.count }

func (d *deque) grow() {
	if d.count < len(d.buf) {
		return
	}
	n := len(d.buf) * 2
	if n == 0 {
		n = 64
	}
	nb := make([]task, n)
	for i := 0; i < d.count; i++ {
		nb[i] = d.buf[(d.head+i)%len(d.buf)]
	}
	d.buf, d.head = nb, 0
}

func (d *deque) pushBack(t task) {
	d.grow()
	d.buf[(d.head+d.count)%len(d.buf)] = t
	d.count++
}

func (d *deque) pushFront(t task) {
	d.grow()
	d.head = (d.head - 1 + len(d.buf)) % len(d.buf)
	d.buf[d.head] = t
	d.count++
}

func (d *deque) popFront() task {
	t := d.buf[d.head]
	d.buf[d.head] = task{}
	d.head = (d.head + 1) % len(d.buf)
	d.count--
	return t
}

// Queue runs tasks and events on one owner goroutine.
type Queue struct {
	opts Options
	log  *slog.Logger

	tickNow         func() time.Time
	slowTicks       atomic.Pointer[TickMetrics]
	recoveredPanics atomic.Uint64
	taskDuration    taskDurationRecorder

	mu    sync.Mutex
	cond  *sync.Cond
	state state
	tasks deque

	events    eventHeap
	byID      map[EventID]*event
	lastEvent uint32
	seq       uint64
	evWake    chan struct{}

	owner    atomic.Uint64 // Owner goroutine ID, or zero outside Initialize and Run.
	started  atomic.Bool
	flushing atomic.Bool
}

// New accepts posts immediately. The tasks start running in Run.
func New(opts Options) *Queue {
	q := &Queue{
		opts:    opts,
		log:     opts.Logger,
		tickNow: time.Now,
		byID:    make(map[EventID]*event),
		evWake:  make(chan struct{}, 1),
	}
	if q.log == nil {
		q.log = slog.Default()
	}
	q.cond = sync.NewCond(&q.mu)
	return q
}

// Initialize grants queue ownership before Run without executing posted tasks.
func (q *Queue) Initialize(fn Task) {
	if q.started.Load() || !q.owner.CompareAndSwap(0, goid()) {
		panic("dispatch: Initialize requires an unowned queue before Run")
	}
	defer q.owner.Store(0)
	fn()
}

// Run owns the queue until Shutdown and the final flush. It may run only once.
func (q *Queue) Run() {
	if !q.started.CompareAndSwap(false, true) {
		panic("dispatch: Run called more than once")
	}
	if !q.owner.CompareAndSwap(0, goid()) {
		panic("dispatch: Run called during initialization")
	}
	defer q.owner.Store(0)

	schedDone := make(chan struct{})
	go func() {
		defer close(schedDone)
		q.schedulerLoop()
	}()

	q.mu.Lock()
	for q.state != stateTerminated {
		if q.tasks.len() == 0 {
			q.cond.Wait()
			continue
		}
		t := q.tasks.popFront()
		q.mu.Unlock()
		if !t.hasExpired() {
			q.exec(t)
		}
		q.mu.Lock()
	}
	q.mu.Unlock()

	// An off-queue shutdown leaves the final flush to the owner.
	q.flush()
	q.wakeScheduler()
	<-schedDone
}

// Post queues a task at the tail and returns false once the queue stops accepting work.
func (q *Queue) Post(t Task) bool { return q.post(task{fn: t}, false, false) }

// PostCompletion returns accepted work to the owner while external input is closed.
func (q *Queue) PostCompletion(t Task) bool { return q.post(task{fn: t}, false, true) }

// PostFront queues a task at the head and returns false once the queue stops accepting work.
func (q *Queue) PostFront(t Task) bool { return q.post(task{fn: t}, true, false) }

// PostExpiring discards a task if its deadline has passed when dequeued.
func (q *Queue) PostExpiring(d time.Duration, t Task) bool {
	return q.post(task{fn: t, expires: time.Now().Add(d)}, false, false)
}

func (q *Queue) post(t task, front, completion bool) bool {
	if t.fn == nil {
		return false
	}
	q.mu.Lock()
	if q.state == stateTerminated || q.state == stateClosing && !completion {
		q.mu.Unlock()
		return false
	}
	// The owner drains until empty, so only an idle queue needs a wake.
	// The scheduler and shutdown paths signal themselves.
	wasEmpty := q.tasks.len() == 0
	if front {
		q.tasks.pushFront(t)
	} else {
		q.tasks.pushBack(t)
	}
	q.mu.Unlock()
	if wasEmpty {
		q.cond.Signal()
	}
	return true
}

// AddEvent clamps the delay to MinTicks and returns zero if the queue is closing.
func (q *Queue) AddEvent(delay time.Duration, t Task) EventID {
	if delay < MinTicks {
		delay = MinTicks
	}
	return q.addEventAt(time.Now().Add(delay), t)
}

func (q *Queue) addEventAt(due time.Time, t Task) EventID {
	if t == nil {
		return 0
	}
	q.mu.Lock()
	if q.state != stateRunning {
		q.mu.Unlock()
		return 0
	}
	// Skip IDs still active after wraparound.
	var id EventID
	for {
		if q.lastEvent == 0xFFFFFFFF {
			q.lastEvent = 0
		}
		q.lastEvent++
		id = EventID(q.lastEvent)
		if _, busy := q.byID[id]; !busy {
			break
		}
	}
	q.seq++
	ev := &event{id: id, due: due, seq: q.seq, fn: t}
	heap.Push(&q.events, ev)
	q.byID[id] = ev
	top := q.events[0] == ev
	q.mu.Unlock()
	if top {
		q.wakeScheduler()
	}
	return id
}

// StopEvent cancels a pending event. Once queued as a task, it cannot be canceled here.
func (q *Queue) StopEvent(id EventID) bool {
	if id == 0 {
		return false
	}
	q.mu.Lock()
	ev, ok := q.byID[id]
	if !ok {
		q.mu.Unlock()
		return false
	}
	delete(q.byID, id)
	heap.Remove(&q.events, ev.idx)
	q.mu.Unlock()
	return true
}

// Stop rejects new work and drops pending events. Already queued tasks continue.
func (q *Queue) Stop() {
	q.mu.Lock()
	if q.state == stateRunning {
		q.state = stateClosing
		q.events = nil
		clear(q.byID)
	}
	q.mu.Unlock()
	q.wakeScheduler()
}

// Shutdown drops pending events and flushes queued tasks without checking expiration.
// An owner calling Shutdown flushes inline. Other callers leave the flush to Run.
func (q *Queue) Shutdown() {
	q.mu.Lock()
	q.state = stateTerminated
	q.events = nil
	clear(q.byID)
	q.mu.Unlock()
	q.cond.Broadcast()
	q.wakeScheduler()
	if q.OnQueue() {
		q.flush()
	}
}

// Flushing reports whether the queue is draining accepted tasks during shutdown.
func (q *Queue) Flushing() bool { return q.flushing.Load() }

// OnQueue checks ownership by reading the goroutine ID from the stack. Keep it off hot paths.
func (q *Queue) OnQueue() bool {
	owner := q.owner.Load()
	return owner != 0 && owner == goid()
}

func (q *Queue) wakeScheduler() {
	select {
	case q.evWake <- struct{}{}:
	default:
	}
}

// schedulerLoop hands off due events without executing game code.
func (q *Queue) schedulerLoop() {
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		q.mu.Lock()
		if q.state == stateTerminated {
			q.mu.Unlock()
			return
		}
		if len(q.events) == 0 {
			q.mu.Unlock()
			<-q.evWake
			continue
		}
		now := time.Now()
		delivered := false
		for len(q.events) > 0 && !q.events[0].due.After(now) {
			ev := heap.Pop(&q.events).(*event)
			delete(q.byID, ev.id)
			if q.state == stateRunning {
				q.tasks.pushBack(task{fn: ev.fn}) // Clear the expiration when handing off a scheduled event.
				delivered = true
			}
		}
		wait := time.Duration(-1)
		if len(q.events) > 0 {
			wait = q.events[0].due.Sub(now)
		}
		q.mu.Unlock()
		if delivered {
			q.cond.Signal()
		}

		if wait < 0 {
			<-q.evWake
			continue
		}
		timer.Reset(wait)
		select {
		case <-timer.C:
		case <-q.evWake:
			timer.Stop()
		}
	}
}

func (q *Queue) flush() {
	if q.flushing.Swap(true) {
		return
	}
	defer q.flushing.Store(false)
	for {
		q.mu.Lock()
		if q.tasks.len() == 0 {
			q.tasks = deque{}
			q.mu.Unlock()
			return
		}
		t := q.tasks.popFront()
		q.mu.Unlock()
		q.exec(t)
	}
}

func (q *Queue) exec(t task) {
	threshold := q.opts.SlowTickThreshold
	observe := q.opts.ObserveTaskDuration
	measure := observe || threshold > 0
	var started time.Time
	if measure {
		started = q.tickNow()
	}
	q.protect("", t.fn)
	if q.opts.AfterTask != nil {
		q.protect("AfterTask", q.opts.AfterTask)
	}
	if !measure {
		return
	}
	elapsed := q.tickNow().Sub(started)
	if observe {
		q.taskDuration.record(elapsed)
	}
	if threshold > 0 && elapsed >= threshold {
		q.recordSlowTick(elapsed)
	}
}

// Resolve the task name only on panic because it requires reflection.
func (q *Queue) protect(what string, fn func()) {
	defer func() {
		if r := recover(); r != nil {
			q.recoveredPanics.Add(1)
			if what == "" {
				what = "task " + funcName(fn)
			}
			q.log.Error("[Error - Dispatcher] panic recovered; this is a bug",
				"origin", what, "panic", r, "stack", string(debug.Stack()))
		}
	}()
	fn()
}

func funcName(fn func()) string {
	if f := runtime.FuncForPC(reflect.ValueOf(fn).Pointer()); f != nil {
		return f.Name()
	}
	return "?"
}

func goid() uint64 {
	var buf [32]byte
	s := buf[:runtime.Stack(buf[:], false)]
	s = bytes.TrimPrefix(s, []byte("goroutine "))
	if i := bytes.IndexByte(s, ' '); i > 0 {
		s = s[:i]
	}
	id, _ := strconv.ParseUint(string(s), 10, 64)
	return id
}
