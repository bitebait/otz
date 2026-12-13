// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"net"
	"reflect"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/netmsg"
)

// memoryConn is an in-memory connection with no reader and no writer.
// Queue tests only count admission slots, so they never touch TCP.
func memoryConn(t *testing.T) net.Conn {
	t.Helper()
	left, right := net.Pipe()
	t.Cleanup(func() {
		_ = left.Close()
		_ = right.Close()
	})
	return left
}

func queuePair(t *testing.T, opts Options) (*Manager, *Conn) {
	t.Helper()
	if opts.WriteQueue == 0 {
		opts.WriteQueue = 4
	}
	left := memoryConn(t)
	m := NewManager(opts)
	c := newConn(m, left, nil)
	m.mu.Lock()
	m.conns[c] = struct{}{}
	m.mu.Unlock()
	t.Cleanup(func() {
		if !c.closing.Load() {
			c.mu.Lock()
			if !c.closing.Load() {
				close(c.out)
				c.closing.Store(true)
			}
			c.mu.Unlock()
		}
		for {
			select {
			case f, ok := <-c.out:
				if !ok {
					return
				}
				if f.msg != nil {
					f.msg.Release()
				}
			default:
				return
			}
		}
	})
	return m, c
}

func sendText(t *testing.T, c *Conn, text string) *netmsg.OutputMessage {
	t.Helper()
	msg := netmsg.GetOutputMessage()
	if text != "" {
		msg.PutString(text)
	}
	if !c.Send(msg) {
		t.Fatalf("queue rejected %q", text)
	}
	return msg
}

func TestWriteQueueSnapshotDisabled(t *testing.T) {
	m, c := queuePair(t, Options{})
	sendText(t, c, "hi")
	got, ok := m.WriteQueueSnapshot()
	if ok || got != (WriteQueueSnapshot{}) || c.qSlots != nil {
		t.Fatalf("disabled sample=%+v ok=%v ring=%v", got, ok, c.qSlots != nil)
	}
}

func TestWriteQueueSnapshotEmpty(t *testing.T) {
	m := NewManager(Options{ObserveWriteQueue: true})
	got, ok := m.WriteQueueSnapshot()
	if !ok || got != (WriteQueueSnapshot{}) {
		t.Fatalf("empty sample=%+v ok=%v", got, ok)
	}
}

func TestWriteQueueSnapshotCountsQueuedFrame(t *testing.T) {
	m, c := queuePair(t, Options{ObserveWriteQueue: true})
	msg := netmsg.GetOutputMessage()
	msg.PutString("hi")
	flags := c.SendFlags()
	want := msg.WireSize(flags)
	twin := netmsg.GetOutputMessage()
	twin.PutString("hi")
	if got := len(twin.Finish(flags)); got != int(want) {
		t.Fatalf("WireSize=%d Finish=%d", want, got)
	}
	twin.Release()
	if !c.Send(msg) {
		t.Fatal("send failed")
	}
	got, ok := m.WriteQueueSnapshot()
	if !ok || got.Frames != 1 || got.Bytes != uint64(want) {
		t.Fatalf("sample=%+v ok=%v want 1 frame and %d bytes", got, ok, want)
	}
	c.EnableChecksum()
	again, ok := m.WriteQueueSnapshot()
	if !ok || again.Bytes != uint64(want) {
		t.Fatalf("flag change rewrote the queued size: %+v", again)
	}
}

func TestWriteQueueSnapshotEmptyRaw(t *testing.T) {
	m, c := queuePair(t, Options{ObserveWriteQueue: true})
	c.SetRaw(true)
	msg := netmsg.GetOutputMessage()
	if msg.WireSize(c.SendFlags()) != 0 {
		t.Fatal("empty raw size is not zero")
	}
	if !c.Send(msg) {
		t.Fatal("send failed")
	}
	got, ok := m.WriteQueueSnapshot()
	if !ok || got.Frames != 1 || got.Bytes != 0 {
		t.Fatalf("sample=%+v ok=%v", got, ok)
	}
}

func TestWriteQueueSnapshotSkipsActiveFrame(t *testing.T) {
	m, c := queuePair(t, Options{ObserveWriteQueue: true, WriteQueue: 4})
	sendText(t, c, "one")
	second := netmsg.GetOutputMessage()
	second.PutString("two")
	want := second.WireSize(c.SendFlags())
	if !c.Send(second) {
		t.Fatal("send failed")
	}
	active, ok := c.nextOutFrame(&writeBacklog{})
	if !ok {
		t.Fatal("missing active frame")
	}
	active.msg.Release()
	got, ok := m.WriteQueueSnapshot()
	if !ok || got.Frames != 1 || got.Bytes != uint64(want) {
		t.Fatalf("after receive sample=%+v ok=%v", got, ok)
	}
	c.mu.Lock()
	var backlog writeBacklog
	backlog.push(<-c.out)
	c.outStaged++
	c.mu.Unlock()
	staged, ok := m.WriteQueueSnapshot()
	if !ok || staged.Frames != 1 || staged.Bytes != uint64(want) {
		t.Fatalf("staged sample=%+v ok=%v", staged, ok)
	}
	c.releaseStaged(1)
	if stagedFrame, ok := backlog.pop(); ok && stagedFrame.msg != nil {
		stagedFrame.msg.Release()
	}
	after, ok := m.WriteQueueSnapshot()
	if !ok || after != (WriteQueueSnapshot{}) {
		t.Fatalf("after release sample=%+v ok=%v", after, ok)
	}
}

func TestWriteQueueSnapshotAge(t *testing.T) {
	origin := time.Unix(1_700_000_000, 0)
	at := origin
	m, c := queuePair(t, Options{ObserveWriteQueue: true, Now: func() time.Time { return at }})
	sendText(t, c, "age")
	at = origin.Add(-time.Second)
	back, ok := m.WriteQueueSnapshot()
	if !ok || back.Frames != 1 || back.OldestAgeNanoseconds != 0 {
		t.Fatalf("backwards sample=%+v ok=%v", back, ok)
	}
	at = origin.Add(5 * time.Second)
	fwd, ok := m.WriteQueueSnapshot()
	if !ok || fwd.OldestAgeNanoseconds != uint64(5*time.Second) {
		t.Fatalf("forward sample=%+v ok=%v", fwd, ok)
	}
}

func TestWriteQueueSnapshotBusyLockOmitsAll(t *testing.T) {
	m, c := queuePair(t, Options{ObserveWriteQueue: true})
	sendText(t, c, "held")
	other := newConn(m, memoryConn(t), nil)
	m.mu.Lock()
	m.conns[other] = struct{}{}
	m.mu.Unlock()
	t.Cleanup(func() {
		if !other.closing.Load() {
			other.mu.Lock()
			if !other.closing.Load() {
				close(other.out)
				other.closing.Store(true)
			}
			other.mu.Unlock()
		}
		for {
			select {
			case f, ok := <-other.out:
				if !ok {
					return
				}
				if f.msg != nil {
					f.msg.Release()
				}
			default:
				return
			}
		}
	})
	if !other.Send(func() *netmsg.OutputMessage {
		msg := netmsg.GetOutputMessage()
		msg.PutString("other")
		return msg
	}()) {
		t.Fatal("second send failed")
	}
	c.mu.Lock()
	got, ok := m.WriteQueueSnapshot()
	c.mu.Unlock()
	if ok || got != (WriteQueueSnapshot{}) {
		t.Fatalf("busy sample=%+v ok=%v", got, ok)
	}
}

func TestWriteQueueRefusedFrameIsNotSampled(t *testing.T) {
	m, c := queuePair(t, Options{ObserveWriteQueue: true, WriteQueue: 1})
	sendText(t, c, "only")
	extra := netmsg.GetOutputMessage()
	extra.PutString("nope")
	if c.Send(extra) {
		t.Fatal("full queue accepted a frame")
	}
	got, ok := m.WriteQueueSnapshot()
	if !ok || got.Frames != 1 {
		t.Fatalf("sample=%+v ok=%v", got, ok)
	}
}

func TestWriteQueueSlotOmitsPointers(t *testing.T) {
	slot := reflect.TypeOf(writeQueueSlot{})
	for i := 0; i < slot.NumField(); i++ {
		field := slot.Field(i)
		switch field.Type.Kind() {
		case reflect.Int64, reflect.Uint16:
		default:
			t.Fatalf("field %s kind %s", field.Name, field.Type.Kind())
		}
	}
}
