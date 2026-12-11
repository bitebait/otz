// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/testclient"
)

// An explicit proof run prints one JSON line so a later check can match the
// writer and the client by the same id and seed. An empty id is filled for that run.
var (
	proofRunIDFlag = flag.String("proof-run-id", "", "id shared by the writer record and the client record")
	proofSeedFlag  = flag.Int64("proof-seed", 1, "seed mixed into the clear frame text")
	proofOutFlag   = flag.String("proof-out", "", "optional file that receives the same proof JSON")
)

const (
	proofSchema        = "otz-partial-write-proof/1"
	queueProfileSchema = "otz-queue-profile/1"
	partialWriteName   = "partial_write"
)

var proofIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

var errNotClearFrames = errors.New("burst buffer is not a sequence of clear frames")

var errBurstRemainderDropped = errors.New("burst remainder was not written")

type clearFrame struct {
	op      byte
	text    string
	hasText bool
}

type burstCut struct {
	calls     int
	prefix    int
	total     int
	remainder int
	writes    int
	ends      []int
	failed    bool
}

type proofDocument struct {
	Schema    string        `json:"schema"`
	RunID     string        `json:"run_id"`
	Seed      int64         `json:"seed"`
	Timeout   bool          `json:"timeout"`
	FixtureRC int           `json:"fixture_rc"`
	ClientRC  int           `json:"client_rc"`
	Fixture   fixtureRecord `json:"fixture"`
	Client    clientRecord  `json:"client"`
}

type fixtureRecord struct {
	RunID          string `json:"run_id"`
	Seed           int64  `json:"seed"`
	PrefixBytes    int    `json:"prefix_bytes"`
	FrameBounds    []int  `json:"frame_bounds"`
	ExpectedTotal  int    `json:"expected_total"`
	RemainderBytes int    `json:"remainder_bytes"`
	WriterResult   string `json:"writer_result"`
	Order          []int  `json:"order"`
	Timeout        bool   `json:"timeout"`
	RC             int    `json:"rc"`
}

type clientRecord struct {
	Schema         string `json:"schema"`
	Profile        string `json:"profile"`
	RunID          string `json:"run_id"`
	Seed           int64  `json:"seed"`
	ElapsedMS      int64  `json:"elapsed_ms"`
	Complete       bool   `json:"complete"`
	FramesReceived int    `json:"frames_received"`
	WireBytes      int    `json:"wire_bytes"`
	PacedReads     int    `json:"paced_reads"`
	LargeFrames    int    `json:"large_frames"`
	Mismatches     int    `json:"mismatches"`
	Order          []int  `json:"order"`
	Timeout        bool   `json:"timeout"`
	RC             int    `json:"rc"`
}

type clearRead struct {
	ops        []byte
	texts      []string
	wire       int
	mismatches int
	timedOut   bool
	err        error
}

type readTap struct {
	net.Conn
	n int
}

func (r *readTap) Read(p []byte) (int, error) {
	n, err := r.Conn.Read(p)
	r.n += n
	return n, err
}

type writeTap struct {
	net.Conn
	writes int
	bytes  int
}

func (w *writeTap) Write(p []byte) (int, error) {
	n, err := w.Conn.Write(p)
	w.writes++
	w.bytes += n
	return n, err
}

// An empty id is filled from now. A supplied id does not read the clock.
func normalizeProofID(id string, seed int64, now func() time.Time) (string, int64, int) {
	if seed < 0 {
		return id, seed, 2
	}
	if id == "" {
		if now == nil {
			return id, seed, 2
		}
		id = fmt.Sprintf("pw.%d.%d", seed, now().UnixNano())
	}
	if !proofIDPattern.MatchString(id) {
		return id, seed, 2
	}
	return id, seed, 0
}

func proofTexts(seed int64) (string, string) {
	note := fmt.Sprintf("note-%d", seed)
	body := fmt.Sprintf("body-%d-", seed)
	const width = 48
	if len(body) > width {
		body = body[:width]
	}
	for len(body) < width {
		body += "x"
	}
	return note, body
}

func proofFrames(seed int64) []clearFrame {
	note, body := proofTexts(seed)
	return []clearFrame{
		{op: 0x14, text: note, hasText: true},
		{op: 0x15, text: body, hasText: true},
		{op: 0x28},
	}
}

func frameEnds(buf []byte) []int {
	if len(buf) == 0 {
		return nil
	}
	ends := make([]int, 0, 4)
	i := 0
	for i < len(buf) {
		if len(buf)-i < 2 {
			return nil
		}
		n := int(binary.LittleEndian.Uint16(buf[i:]))
		next := i + 2 + n
		if n <= 0 || next > len(buf) {
			return nil
		}
		i = next
		ends = append(ends, i)
	}
	return ends
}

// prefixInsideFrame picks a cut strictly inside the widest frame.
// A cut on a length boundary is not a partial frame.
func prefixInsideFrame(ends []int) (int, bool) {
	if len(ends) < 2 {
		return 0, false
	}
	prev := 0
	bestAt, bestW := 0, 0
	for _, end := range ends {
		w := end - prev
		if w > bestW {
			cut := prev + w/2
			if cut <= prev {
				cut = prev + 1
			}
			if cut >= end {
				cut = end - 1
			}
			bestAt, bestW = cut, w
		}
		prev = end
	}
	if bestW < 2 || !prefixIsInside(ends, bestAt) {
		return 0, false
	}
	return bestAt, true
}

func prefixIsInside(bounds []int, prefix int) bool {
	if prefix <= 0 || len(bounds) < 2 {
		return false
	}
	prev := 0
	for _, end := range bounds {
		if end <= prev {
			return false
		}
		if prev < prefix && prefix < end {
			return true
		}
		prev = end
	}
	return false
}

func intsFrom(ops []byte) []int {
	out := make([]int, len(ops))
	for i, op := range ops {
		out[i] = int(op)
	}
	return out
}

func sameInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func queueClearFrames(t *testing.T, c *Conn, frames []clearFrame) {
	t.Helper()
	for _, frame := range frames {
		msg := netmsg.GetOutputMessage()
		msg.PutU8(frame.op)
		if frame.hasText {
			msg.PutString(frame.text)
		}
		if !c.Send(msg) {
			t.Fatal("queue rejected a clear frame")
		}
	}
	if !c.markClosed(false) {
		t.Fatal("writer queue was already closed")
	}
}

func readClearSession(conn net.Conn, frames []clearFrame, guard time.Duration) clearRead {
	tap := &readTap{Conn: conn}
	session := testclient.SessionConn(tap, guard)
	var got clearRead
	for len(got.ops) < len(frames) {
		evs, err := session.Recv()
		if err != nil || len(evs) == 0 {
			got.timedOut = errors.Is(err, testclient.ErrReadTimeout)
			got.err = err
			break
		}
		for _, ev := range evs {
			got.ops = append(got.ops, ev.Op)
			got.texts = append(got.texts, ev.Text)
		}
	}
	got.wire = tap.n
	for i, frame := range frames {
		if i >= len(got.ops) || got.ops[i] != frame.op {
			got.mismatches++
			continue
		}
		if i >= len(got.texts) || got.texts[i] != frame.text {
			got.mismatches++
		}
	}
	if len(got.ops) != len(frames) {
		got.mismatches++
	}
	return got
}

func wantOps(frames []clearFrame) []byte {
	ops := make([]byte, len(frames))
	for i, frame := range frames {
		ops[i] = frame.op
	}
	return ops
}

func emptyInts() []int { return []int{} }

func baseProof(id string, seed int64, ops []byte) proofDocument {
	order := intsFrom(ops)
	if ops == nil {
		order = emptyInts()
	}
	return proofDocument{
		Schema: proofSchema,
		RunID:  id,
		Seed:   seed,
		Fixture: fixtureRecord{
			RunID: id, Seed: seed, FrameBounds: emptyInts(), Order: order,
			WriterResult: "incomplete",
		},
		Client: clientRecord{
			Schema: queueProfileSchema, Profile: partialWriteName,
			RunID: id, Seed: seed, Order: emptyInts(),
		},
	}
}

func rejectedProof(id string, seed int64, rc int) proofDocument {
	doc := baseProof(id, seed, nil)
	doc.FixtureRC = rc
	doc.ClientRC = rc
	doc.Fixture.RC = rc
	doc.Client.RC = rc
	doc.Fixture.WriterResult = "rejected"
	doc.Fixture.Order = emptyInts()
	return doc
}

func emitProof(t *testing.T, doc proofDocument) {
	t.Helper()
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("proof json: %v", err)
	}
	if *proofRunIDFlag != "" || *proofOutFlag != "" {
		fmt.Printf("partial-write-proof %s\n", raw)
	}
	if *proofOutFlag == "" {
		return
	}
	if err := os.WriteFile(*proofOutFlag, append(raw, '\n'), 0o644); err != nil {
		t.Fatalf("proof file: %v", err)
	}
}

func runBurstPrefixProof(t *testing.T, id string, seed int64) proofDocument {
	t.Helper()
	frames := proofFrames(seed)
	doc := baseProof(id, seed, wantOps(frames))
	sender, receiver := loopbackTCPPair(t)
	tap := &writeTap{Conn: sender}
	c := newConn(NewManager(Options{}), tap, nil)
	queueClearFrames(t, c, frames)

	var cut burstCut
	started := time.Now()
	c.writeQueued(func(buf []byte) (int, error) {
		cut.calls++
		ends := frameEnds(buf)
		at, ok := prefixInsideFrame(ends)
		if !ok {
			cut.failed = true
			return 0, errNotClearFrames
		}
		// The remainder is the production write. The prefix stays on the raw socket.
		n, err := tap.Conn.Write(buf[:at])
		cut.ends = append([]int(nil), ends...)
		cut.prefix = n
		cut.total = len(buf)
		return n, err
	})
	cut.remainder = tap.bytes
	cut.writes = tap.writes

	got := readClearSession(receiver, frames, 3*time.Second)
	elapsed := time.Since(started).Milliseconds()
	if elapsed < 0 {
		elapsed = 0
	}

	inside := prefixIsInside(cut.ends, cut.prefix)
	remainderOK := cut.writes > 0 && cut.remainder > 0 && cut.prefix+cut.remainder == cut.total
	writerOK := cut.calls == 1 && !cut.failed && inside && remainderOK && !c.aborted.Load() && c.outStaged == 0
	clientOK := !got.timedOut && got.err == nil && got.mismatches == 0 && got.wire == cut.total

	doc.Timeout = got.timedOut
	doc.Fixture.PrefixBytes = cut.prefix
	doc.Fixture.FrameBounds = cut.ends
	if cut.ends == nil {
		doc.Fixture.FrameBounds = emptyInts()
	}
	doc.Fixture.ExpectedTotal = cut.total
	doc.Fixture.RemainderBytes = cut.remainder
	doc.Fixture.Timeout = false
	doc.Client.ElapsedMS = elapsed
	doc.Client.FramesReceived = len(got.ops)
	doc.Client.WireBytes = got.wire
	doc.Client.Mismatches = got.mismatches
	doc.Client.Order = intsFrom(got.ops)
	doc.Client.Timeout = got.timedOut
	doc.Client.Complete = clientOK
	if writerOK {
		doc.Fixture.WriterResult = "complete"
		doc.FixtureRC = 0
	} else {
		doc.FixtureRC = 1
		if c.aborted.Load() {
			doc.Fixture.WriterResult = "aborted"
		}
	}
	if clientOK && sameInts(doc.Fixture.Order, doc.Client.Order) {
		doc.ClientRC = 0
	} else {
		doc.ClientRC = 1
	}
	doc.Fixture.RC = doc.FixtureRC
	doc.Client.RC = doc.ClientRC
	return doc
}

func TestWriteBurstPrefixEndsInsideFrame(t *testing.T) {
	id, seed, rc := normalizeProofID(*proofRunIDFlag, *proofSeedFlag, time.Now)
	if rc != 0 {
		doc := rejectedProof(id, seed, rc)
		emitProof(t, doc)
		t.Fatalf("proof input rejected: fixture_rc=%d client_rc=%d", doc.FixtureRC, doc.ClientRC)
	}
	doc := runBurstPrefixProof(t, id, seed)
	emitProof(t, doc)
	if doc.FixtureRC != 0 || doc.ClientRC != 0 || doc.Timeout {
		t.Fatalf("fixture_rc=%d client_rc=%d timeout=%t writer=%s mismatches=%d",
			doc.FixtureRC, doc.ClientRC, doc.Timeout, doc.Fixture.WriterResult, doc.Client.Mismatches)
	}
	if doc.RunID != doc.Fixture.RunID || doc.RunID != doc.Client.RunID || doc.Seed != doc.Client.Seed {
		t.Fatalf("run_id or seed diverged: %s %s %s seed %d/%d", doc.RunID, doc.Fixture.RunID, doc.Client.RunID, doc.Seed, doc.Client.Seed)
	}
	if !prefixIsInside(doc.Fixture.FrameBounds, doc.Fixture.PrefixBytes) {
		t.Fatalf("prefix %d is not inside %v", doc.Fixture.PrefixBytes, doc.Fixture.FrameBounds)
	}
	if doc.Fixture.ExpectedTotal != doc.Fixture.FrameBounds[len(doc.Fixture.FrameBounds)-1] ||
		doc.Client.WireBytes != doc.Fixture.ExpectedTotal ||
		doc.Fixture.RemainderBytes != doc.Fixture.ExpectedTotal-doc.Fixture.PrefixBytes {
		t.Fatalf("total %d wire %d remainder %d bounds %v",
			doc.Fixture.ExpectedTotal, doc.Client.WireBytes, doc.Fixture.RemainderBytes, doc.Fixture.FrameBounds)
	}
	if doc.Fixture.WriterResult != "complete" || !sameInts(doc.Fixture.Order, doc.Client.Order) {
		t.Fatalf("writer %s order %v vs %v", doc.Fixture.WriterResult, doc.Fixture.Order, doc.Client.Order)
	}
}

func TestWriteQueuedWithoutBurstKeepsFrameOrder(t *testing.T) {
	frames := proofFrames(1)
	sender, receiver := loopbackTCPPair(t)
	tap := &writeTap{Conn: sender}
	c := newConn(NewManager(Options{}), tap, nil)
	queueClearFrames(t, c, frames)
	c.writeQueued(nil)
	got := readClearSession(receiver, frames, 3*time.Second)
	if c.aborted.Load() || got.timedOut || got.err != nil || got.mismatches != 0 {
		t.Fatalf("aborted=%t timeout=%t mismatches=%d err=%v", c.aborted.Load(), got.timedOut, got.mismatches, got.err)
	}
	if tap.writes != len(frames) || tap.bytes != got.wire || got.wire == 0 {
		t.Fatalf("plain writes=%d bytes=%d wire=%d, want one write per frame", tap.writes, tap.bytes, got.wire)
	}
	if !sameInts(intsFrom(wantOps(frames)), intsFrom(got.ops)) {
		t.Fatalf("order %v, want %v", got.ops, wantOps(frames))
	}
}

func TestProofIdentityRejectsBadInput(t *testing.T) {
	cases := []struct {
		label string
		id    string
		seed  int64
		rc    int
	}{
		{label: "accepts a short id and a positive seed", id: "run-1", seed: 1, rc: 0},
		{label: "rejects a negative seed", id: "run-1", seed: -1, rc: 2},
		{label: "rejects an id that contains a space", id: "bad id", seed: 1, rc: 2},
		{label: "rejects an id longer than 64 characters", id: strings.Repeat("a", 65), seed: 1, rc: 2},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			_, _, got := normalizeProofID(tc.id, tc.seed, nil)
			if got != tc.rc {
				t.Fatalf("id %q seed %d: rc %d, want %d", tc.id, tc.seed, got, tc.rc)
			}
		})
	}
	t.Run("fills an empty id for a positive seed", func(t *testing.T) {
		const seed int64 = 7
		ck := &clock{t: time.Unix(1_700_000_000, 42)}
		id, gotSeed, rc := normalizeProofID("", seed, ck.now)
		want := fmt.Sprintf("pw.%d.%d", seed, ck.now().UnixNano())
		if rc != 0 || gotSeed != seed || id != want || !proofIDPattern.MatchString(id) {
			t.Fatalf("generated id %q seed %d rc %d, want %q", id, gotSeed, rc, want)
		}
	})
}

func TestPartialBurstWriteRejectsABadCut(t *testing.T) {
	cases := []struct {
		label         string
		onBoundary    bool
		stopRemainder bool
		wantInside    bool
		wantComplete  bool
		wantAborted   bool
	}{
		{label: "a cut on a frame boundary is not inside the frame", onBoundary: true, wantComplete: true},
		{label: "a dropped remainder is not a complete frame sequence", stopRemainder: true, wantInside: true, wantAborted: true},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			frames := proofFrames(1)
			sender, receiver := loopbackTCPPair(t)
			tap := &writeTap{Conn: sender}
			c := newConn(NewManager(Options{}), tap, nil)
			queueClearFrames(t, c, frames)
			var ends []int
			var prefix, total int
			c.writeQueued(func(buf []byte) (int, error) {
				ends = frameEnds(buf)
				total = len(buf)
				var at int
				var ok bool
				if tc.onBoundary {
					ok = len(ends) >= 2
					if ok {
						at = ends[0]
					}
				} else {
					at, ok = prefixInsideFrame(ends)
				}
				if !ok {
					return 0, errNotClearFrames
				}
				n, err := tap.Conn.Write(buf[:at])
				prefix = n
				if err != nil || tc.stopRemainder {
					if err == nil {
						err = errBurstRemainderDropped
					}
					return n, err
				}
				return n, nil
			})
			inside := prefixIsInside(ends, prefix)
			if inside != tc.wantInside {
				t.Fatalf("prefix %d inside %v = %t, want %t", prefix, ends, inside, tc.wantInside)
			}
			if tc.stopRemainder && (tap.writes != 0 || tap.bytes != 0) {
				t.Fatalf("remainder writes=%d bytes=%d, want none", tap.writes, tap.bytes)
			}
			if tc.onBoundary && (tap.writes == 0 || prefix+tap.bytes != total) {
				t.Fatalf("boundary remainder writes=%d bytes=%d prefix=%d total=%d", tap.writes, tap.bytes, prefix, total)
			}
			got := readClearSession(receiver, frames, 3*time.Second)
			// The cut must close the session. A guard timeout is not that result.
			if got.timedOut || errors.Is(got.err, testclient.ErrReadTimeout) {
				t.Fatalf("session ended by timeout: aborted=%t wire=%d err=%v", c.aborted.Load(), got.wire, got.err)
			}
			if c.aborted.Load() != tc.wantAborted {
				t.Fatalf("aborted=%t, want %t", c.aborted.Load(), tc.wantAborted)
			}
			if tc.wantAborted {
				if !errors.Is(got.err, testclient.ErrTruncatedFrame) || got.wire != prefix || prefix <= 0 || prefix >= total {
					t.Fatalf("cut result err=%v wire=%d prefix=%d total=%d", got.err, got.wire, prefix, total)
				}
			}
			complete := !c.aborted.Load() && !got.timedOut && got.err == nil && got.mismatches == 0 && got.wire == total
			if complete != tc.wantComplete {
				t.Fatalf("complete=%t aborted=%t timeout=%t mismatches=%d wire=%d err=%v",
					complete, c.aborted.Load(), got.timedOut, got.mismatches, got.wire, got.err)
			}
		})
	}
}

func TestPrefixIsInsideOnlyBetweenCompleteFrames(t *testing.T) {
	first := []byte{0x14, 6, 0, 'n', 'o', 't', 'e', '-', '1'}
	second := []byte{0x28}
	buf := append(appendUint16(nil, uint16(len(first))), first...)
	buf = append(buf, appendUint16(nil, uint16(len(second)))...)
	buf = append(buf, second...)
	ends := frameEnds(buf)
	cut, ok := prefixInsideFrame(ends)
	if !ok || !prefixIsInside(ends, cut) {
		t.Fatalf("ends %v cut %d ok %t", ends, cut, ok)
	}
	if frameEnds(buf[:len(buf)-1]) != nil || frameEnds(nil) != nil {
		t.Fatal("truncated or empty buffer reported frames")
	}
	if _, ok := prefixInsideFrame([]int{4}); ok {
		t.Fatal("a single frame was treated as a burst cut")
	}
	if prefixIsInside([]int{3, 6}, 3) || prefixIsInside([]int{3, 6}, 0) {
		t.Fatal("a boundary or an empty prefix counted as inside a frame")
	}
}

func appendUint16(dst []byte, v uint16) []byte {
	return append(dst, byte(v), byte(v>>8))
}
