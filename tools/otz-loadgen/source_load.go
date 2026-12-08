// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"errors"
	"net"
	"sort"
	"sync"
	"time"
)

// errSourceRange is a block that would use 127.0.0.1 or leave 127.0.0.0/8.
var errSourceRange = errors.New("source range includes 127.0.0.1 or passes 127.0.0.254")

// sourceRangeOK accepts the unbound pair (0, 0) or a block inside .2 through .254.
func sourceRangeOK(first, count int) error {
	if first == 0 && count == 0 {
		return nil
	}
	if count < 1 || first < 2 || first > 254 || count > 253 || first+count-1 > 254 {
		return errSourceRange
	}
	return nil
}

// sourceIPReport is one origin address in the realistic bot report.
type sourceIPReport struct {
	IP                string `json:"ip"`
	Connections       int64  `json:"connections"`
	MaxConnections10s int64  `json:"max_connections_10s"`
}

type sourceTrack struct {
	total  int64
	max10  int64
	stamps []time.Time
}

// sourceLoad counts dials per source address.
// now and wait are injected in tests so the cap does not sleep.
type sourceLoad struct {
	mu   sync.Mutex
	now  func() time.Time
	wait func(time.Duration) (<-chan time.Time, func())
	by   map[string]*sourceTrack
}

func newSourceLoad() *sourceLoad {
	return &sourceLoad{by: map[string]*sourceTrack{}}
}

func (s *sourceLoad) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *sourceLoad) pace(d time.Duration) (<-chan time.Time, func()) {
	if s.wait != nil {
		return s.wait(d)
	}
	t := time.NewTimer(d)
	return t.C, func() { t.Stop() }
}

// reserve records one dial, waiting when this address already has ten in the window.
// Ten is the block threshold. The next dial waits until the oldest stamp leaves it.
func (s *sourceLoad) reserve(ctx context.Context, ip net.IP) error {
	if s == nil || ip == nil {
		return nil
	}
	for {
		delay := s.tryNote(ip)
		if delay <= 0 {
			return nil
		}
		ch, stop := s.pace(delay)
		select {
		case <-ctx.Done():
			if stop != nil {
				stop()
			}
			return ctx.Err()
		case <-ch:
			if stop != nil {
				stop()
			}
		}
	}
}

// note records one dial without waiting. A stamp exactly ten seconds old still counts.
func (s *sourceLoad) note(ip net.IP) {
	if s == nil || ip == nil {
		return
	}
	s.record(ip, true)
}

// tryNote records the dial when the window has room.
// Otherwise it returns how long until the oldest stamp falls out and leaves the count unchanged.
func (s *sourceLoad) tryNote(ip net.IP) time.Duration {
	if s == nil || ip == nil {
		return 0
	}
	return s.record(ip, false)
}

// record keeps a fresh slice so the scan does not alias the buffer it reads.
// force writes the stamp even when the window is already full.
func (s *sourceLoad) record(ip net.IP, force bool) time.Duration {
	at := s.clock()
	key := ip.String()
	cut := at.Add(-10 * time.Second)
	s.mu.Lock()
	defer s.mu.Unlock()
	tr := s.by[key]
	if tr == nil {
		tr = &sourceTrack{}
		s.by[key] = tr
	}
	kept := make([]time.Time, 0, len(tr.stamps)+1)
	for _, ts := range tr.stamps {
		if !ts.Before(cut) {
			kept = append(kept, ts)
		}
	}
	if !force && len(kept) >= 10 {
		tr.stamps = kept
		wait := kept[0].Add(10*time.Second).Sub(at) + time.Nanosecond
		if wait < time.Nanosecond {
			wait = time.Nanosecond
		}
		return wait
	}
	kept = append(kept, at)
	tr.stamps = kept
	tr.total++
	if int64(len(kept)) > tr.max10 {
		tr.max10 = int64(len(kept))
	}
	return 0
}

func (s *sourceLoad) snapshot() []sourceIPReport {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]sourceIPReport, 0, len(s.by))
	for ip, tr := range s.by {
		out = append(out, sourceIPReport{IP: ip, Connections: tr.total, MaxConnections10s: tr.max10})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].IP < out[j].IP })
	return out
}
