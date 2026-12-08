// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"maps"
	"strconv"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
)

func TestStatementSessionAndLowWordCollision(t *testing.T) {
	s, clients := combatScenario(t, "",
		cfx{name: "Alice", at: pos(105, 105, 7)}, cfx{name: "Bob", at: pos(106, 105, 7)})
	s.must(func() {
		g, a, b := s.g, clients["Alice"], clients["Bob"]
		s.pl("Alice").SetGroup(4)
		s.pl("Bob").SetGroup(4)
		emission := StatementEmission{AuthorGUID: 2, Name: "Bob", Text: "oi", Class: enums.SPEAK_SAY, Reportable: true}
		g.RecordStatement(a, 1, emission)
		g.RecordStatement(b, 2, emission)
		g.RecordStatement(a, 1<<16|1, emission)
		if !g.statements[a][1].ambiguous || g.statements[a][1].valid ||
			g.statements[b][1].valid || !g.statements[b][2].valid {
			t.Errorf("separate record and collision: %v", g.statements)
		}
		g.ClientDetached(s.pl("Bob").id, b)
		if g.statements[b] != nil || !g.statements[a][1].ambiguous {
			t.Error("detach affected the wrong session")
		}
	})
}

func TestStatementReportAfterIDWrap(t *testing.T) {
	s, clients := combatScenario(t, "",
		cfx{name: "Alice", at: pos(105, 105, 7)}, cfx{name: "Bob", at: pos(106, 105, 7)})
	s.must(func() {
		g, admin, speaker := s.g, s.pl("Alice"), s.pl("Bob")
		group := *admin.group
		group.StatementViolationFlags = 1 << enums.ACTION_STATEMENT
		admin.group = &group
		client := clients["Alice"]
		g.statementID = 0xfffe
		if got := g.ReserveStatementID(); got != 0xffff {
			t.Fatalf("last statement ID = %d", got)
		}
		id := g.ReserveStatementID()
		if id != 1 {
			t.Fatalf("first statement ID after wrap = %d", id)
		}
		emission := StatementEmission{AuthorGUID: speaker.guid, Name: speaker.name, Text: "hello", Reportable: true}
		g.RecordStatement(client, id, emission)
		g.PlayerViolationWindow(admin.id, client, RuleViolationRequest{
			Target: speaker.name, Action: uint8(enums.ACTION_STATEMENT), Statement: emission.Text, StatementID: uint16(id),
		})
		if !g.statements[client][uint16(id)].consumed {
			t.Error("the report did not consume the statement")
		}
	})
}

func TestStatementDropsUnusablePayload(t *testing.T) {
	s, clients := combatScenario(t, "",
		cfx{name: "Alice", at: pos(105, 105, 7)}, cfx{name: "Bob", at: pos(106, 105, 7)})
	s.must(func() {
		g, admin, speaker := s.g, s.pl("Alice"), s.pl("Bob")
		group := *admin.group
		group.StatementViolationFlags = 1 << enums.ACTION_STATEMENT
		admin.group = &group
		client := clients["Alice"]
		emission := StatementEmission{AuthorGUID: speaker.guid, Name: speaker.name, Text: "hello", Class: enums.SPEAK_SAY}
		g.RecordStatement(client, 1, emission)
		emission.Reportable = true
		g.RecordStatement(client, 1<<16|2, emission)
		g.RecordStatement(client, 3, emission)
		g.PlayerViolationWindow(admin.id, client, RuleViolationRequest{
			Target: speaker.name, Action: uint8(enums.ACTION_STATEMENT), Statement: emission.Text, StatementID: 3,
		})
		registry := g.statements[client]
		if !registry[3].consumed {
			t.Error("valid report did not consume its statement")
		}
		for _, id := range []uint16{1, 2, 3} {
			if record, exists := registry[id]; !exists || record.emission != (StatementEmission{}) {
				t.Errorf("statement %d did not retain only its marker", id)
			}
			g.RecordStatement(client, uint32(id), emission)
			if !registry[id].ambiguous {
				t.Errorf("statement %d became reportable after reuse", id)
			}
		}
	})
}

type statementHistoryOperation uint8

const (
	recordNext statementHistoryOperation = iota
	recordLast
	recordLastWithHighWord
	reconnect
	toggleReportPermission
	recordZero
	recordNextUnreportable
)

func TestStatementSessionRing(t *testing.T) {
	for _, tc := range []struct {
		name       string
		start      uint16
		operations []statementHistoryOperation
	}{
		{"wrap_and_detach", 65534, []statementHistoryOperation{recordNext, recordNext, recordLast, recordLastWithHighWord, reconnect, recordLast}},
		{"wrap_after_permission_changes", 65535, []statementHistoryOperation{toggleReportPermission, recordNext, toggleReportPermission, recordLast, reconnect, recordLast}},
		{"unreportable_and_zero", 0, []statementHistoryOperation{recordNextUnreportable, recordLast, recordZero, recordLastWithHighWord, recordLast, reconnect, recordNext}},
		{"word_boundary", 62, []statementHistoryOperation{recordNext, recordNext, recordZero, recordLast, reconnect, recordLastWithHighWord}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkStatementSessionHistory(t, tc.start, tc.operations)
		})
	}
	t.Run("full_ring", checkFullStatementSession)
}

func checkFullStatementSession(t *testing.T) {
	const capacity = 65535
	g := NewGame(nil, nil)
	g.Now = func() int64 { return 0 }
	client := &recClient{}
	admin := g.newPlayer("Moderator", client)
	admin.indexClient()
	admin.setGroup(&datapack.Group{StatementViolationFlags: 1 << enums.ACTION_STATEMENT})
	emission := StatementEmission{AuthorGUID: 1, Name: "Speaker", Text: "original", Reportable: true}
	for want := uint32(1); want <= capacity; want++ {
		id := g.ReserveStatementID()
		if id != want {
			t.Fatalf("reserved statement ID %d, want %d", id, want)
		}
		g.RecordStatement(client, id, emission)
	}
	g.RecordStatement(client, 0, emission)
	registry := g.statements[client]
	if len(registry) != capacity {
		t.Fatalf("full ring contains %d statements, want %d", len(registry), capacity)
	}
	action := violationWindowAction{
		admin: admin, store: newFakeStore(), action: enums.ACTION_STATEMENT,
		guid: emission.AuthorGUID, name: "speaker",
	}
	report := func(id uint16, statement string) string {
		return g.recordViolation(&action, client, RuleViolationRequest{StatementID: id, Statement: statement})
	}
	const rejected = "Statement has been already reported."
	if msg := report(0, emission.Text); msg != rejected {
		t.Errorf("statement zero returned %q, want %q", msg, rejected)
	}
	for _, id := range []uint16{1, 63, 64, capacity} {
		if got := registry[id]; got != (sessionStatement{emission: emission, valid: true}) {
			t.Fatalf("statement %d before rotation = %+v", id, got)
		}
	}
	id := g.ReserveStatementID()
	if id != 1 {
		t.Fatalf("first statement ID after rotation = %d, want 1", id)
	}
	replacement := emission
	replacement.Text = "replacement"
	g.RecordStatement(client, id, replacement)
	if got := registry[1]; len(registry) != capacity || got != (sessionStatement{ambiguous: true}) {
		t.Fatalf("rotation left %d statements and record 1 = %+v", len(registry), got)
	}
	for _, statement := range []string{emission.Text, replacement.Text} {
		if msg := report(1, statement); msg != rejected {
			t.Errorf("rotated statement %q returned %q, want %q", statement, msg, rejected)
		}
	}
	for _, id := range []uint16{63, 64, capacity} {
		if msg := report(id, emission.Text); msg != "" || registry[id] != (sessionStatement{consumed: true}) {
			t.Fatalf("statement %d returned %q and left record %+v", id, msg, registry[id])
		}
		if msg := report(id, emission.Text); msg != rejected {
			t.Errorf("consumed statement %d returned %q, want %q", id, msg, rejected)
		}
	}
}

func checkStatementSessionHistory(t *testing.T, start uint16, operations []statementHistoryOperation) {
	t.Helper()
	g := NewGame(nil, nil)
	g.Now = func() int64 { return 0 }
	g.statementID = uint32(start)
	client, replacement := &recClient{}, &recClient{}
	player := g.newPlayer("Moderator", client)
	player.listed = true
	player.indexClient()
	staff := &datapack.Group{StatementViolationFlags: 1 << enums.ACTION_STATEMENT}
	ordinary := &datapack.Group{}
	player.setGroup(staff)
	permitted := true
	var last uint32
	next := uint32(start)
	seen := make(map[uint16]bool)
	want := make(map[uint16]sessionStatement)

	for index, op := range operations {
		id := last
		switch op {
		case recordNext, recordNextUnreportable:
			next++
			if next > 65535 {
				next = 1
			}
			id = g.ReserveStatementID()
			if id != next {
				t.Fatalf("reservation %d = %d, want %d", index, id, next)
			}
			last = id
		case recordLastWithHighWord:
			id += 1 << 16
		case reconnect:
			g.RecordStatement(replacement, last, StatementEmission{Reportable: true})
			player.ReleaseClient(client)
			if g.playersByClient[client] != nil || g.statements[client] != nil || player.seenStatementIDs != nil {
				t.Fatal("departed session retained statement state")
			}
			player.setClient(replacement)
			client, replacement = replacement, client
			clear(seen)
			clear(want)
			continue
		case toggleReportPermission:
			permitted = !permitted
			if permitted {
				player.setGroup(staff)
			} else {
				player.setGroup(ordinary)
				clear(want)
			}
			if len(g.statements[client]) != 0 {
				t.Fatal("changing reporting access restored prior statements")
			}
			continue
		case recordZero:
			id = 0
		}

		emission := StatementEmission{AuthorGUID: 1, Name: "Speaker", Text: strconv.Itoa(index), Reportable: op != recordNextUnreportable}
		g.RecordStatement(client, id, emission)
		key := uint16(id)
		if id != 0 {
			if permitted {
				record := sessionStatement{}
				if seen[key] {
					record.ambiguous = true
				} else if id < 1<<16 && emission.Reportable {
					record = sessionStatement{emission: emission, valid: true}
				}
				want[key] = record
			}
			seen[key] = true
		}
		registry := g.statements[client]
		got, exists := registry[key]
		expected, expectedExists := want[key]
		if len(registry) != len(want) || exists != expectedExists || got != expected || g.statements[replacement] != nil {
			t.Fatalf("operation %d: statement %d = %+v, want %+v, registry size %d, want %d",
				index, id, got, expected, len(registry), len(want))
		}
	}
	if !maps.Equal(g.statements[client], want) {
		t.Fatal("statement registry differs from the session history")
	}
}
