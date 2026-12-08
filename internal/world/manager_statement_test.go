// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"strconv"
	"testing"

	"github.com/bitebait/otz/internal/enums"
)

func TestStatementRetentionForPlayer(t *testing.T) {
	s, clients := combatScenario(t, "",
		cfx{name: "Alice", at: pos(105, 105, 7)}, cfx{name: "Bob", at: pos(106, 105, 7)})
	s.must(func() {
		g, speaker := s.g, s.pl("Bob")
		client := clients["Alice"]
		for i := range 100 {
			g.RecordStatement(client, g.ReserveStatementID(), StatementEmission{
				AuthorGUID: speaker.guid, Name: speaker.name, Text: "speech " + strconv.Itoa(i),
				Class: enums.SPEAK_SAY, Reportable: true,
			})
		}
		if g.statements != nil {
			t.Errorf("Player speech allocated a statement registry with %d sessions", len(g.statements))
		}
	})
}

func TestStatementRetentionAcrossGroups(t *testing.T) {
	s, clients := combatScenario(t, "",
		cfx{name: "Alice", at: pos(105, 105, 7)}, cfx{name: "Bob", at: pos(106, 105, 7)})
	s.must(func() {
		g, player, speaker := s.g, s.pl("Alice"), s.pl("Bob")
		client := clients["Alice"]
		emission := StatementEmission{AuthorGUID: speaker.guid, Name: speaker.name, Text: "hello", Reportable: true}
		g.RecordStatement(client, 1, emission)
		player.SetGroup(4)
		if g.statements[client] != nil {
			t.Error("promotion retained speech from before authorization")
		}

		g.RecordStatement(client, 2, emission)
		group := *player.group
		group.NameViolationFlags = 1 << enums.ACTION_STATEMENT
		group.StatementViolationFlags = 0
		player.setGroup(&group)
		g.RecordStatement(client, 3, emission)
		for _, id := range []uint16{2, 3} {
			if record := g.statements[client][id]; !record.valid || record.emission != emission {
				t.Errorf("authorized statement %d was lost", id)
			}
		}

		player.setGroupID(1)
		g.RecordStatement(client, 4, emission)
		if _, exists := g.statements[client]; exists {
			t.Error("demotion left a statement registry")
		}
		player.SetGroup(4)
		g.RecordStatement(client, 5, emission)
		if registry := g.statements[client]; len(registry) != 1 || !registry[5].valid {
			t.Errorf("re-promotion should retain only new speech, got %d entries", len(registry))
		}
		emission.Text = "new speech"
		for _, id := range []uint16{1, 2, 4} {
			g.RecordStatement(client, uint32(id), emission)
			if record := g.statements[client][id]; record != (sessionStatement{ambiguous: true}) {
				t.Errorf("recycled statement %d should be ambiguous and hold no text", id)
			}
		}

		player.SetGroup(1)
		if _, exists := g.statements[client]; exists {
			t.Error("SetGroup demotion left a statement registry")
		}
	})
}

func TestStatementReportRejectsRepeatAndRecycledID(t *testing.T) {
	s, clients := combatScenario(t, "",
		cfx{name: "Alice", at: pos(105, 105, 7)}, cfx{name: "Bob", at: pos(106, 105, 7)})
	s.must(func() {
		g, player, speaker := s.g, s.pl("Alice"), s.pl("Bob")
		client := clients["Alice"]
		player.SetGroup(4)
		emission := StatementEmission{AuthorGUID: speaker.guid, Name: speaker.name, Text: "hello", Reportable: true}
		id := g.ReserveStatementID()
		g.RecordStatement(client, id, emission)
		report := RuleViolationRequest{
			Target: speaker.name, Action: uint8(enums.ACTION_STATEMENT), Statement: emission.Text, StatementID: uint16(id),
		}
		g.PlayerViolationWindow(player.id, client, report)
		if record := g.statements[client][report.StatementID]; !record.consumed || record.emission != (StatementEmission{}) {
			t.Error("the first report should consume the statement and release its text")
		}
		g.PlayerViolationWindow(player.id, client, report)
		const rejected = "cancel:Statement has been already reported."
		if got := client.count(rejected); got != 1 {
			t.Errorf("repeated report rejection count = %d, want 1", got)
		}

		g.statementID = 0xffff
		g.RecordStatement(client, g.ReserveStatementID(), emission)
		g.PlayerViolationWindow(player.id, client, report)
		if record := g.statements[client][report.StatementID]; !record.ambiguous || record.emission != (StatementEmission{}) {
			t.Error("recycled statement ID should be ambiguous and hold no text")
		}
		if got := client.count(rejected); got != 2 {
			t.Errorf("recycled report rejection count = %d, want 2", got)
		}
	})
}

func TestStatementSessionAfterReconnect(t *testing.T) {
	s, clients := combatScenario(t, "", cfx{name: "Alice", at: pos(105, 105, 7)})
	s.must(func() {
		g, player := s.g, s.pl("Alice")
		client, replacement := clients["Alice"], &recClient{}
		player.SetGroup(4)
		emission := StatementEmission{AuthorGUID: player.guid, Name: player.name, Text: "hello", Reportable: true}
		g.RecordStatement(client, 1, emission)
		g.ClientDetached(player.id, client)
		g.RecordStatement(client, 2, emission)
		if g.playersByClient[client] != nil || g.statements[client] != nil || player.seenStatementIDs != nil {
			t.Error("detached client retained statement state")
		}
		g.attachLogin(player, LoginRequest{}, replacement)
		g.ClientDetached(player.id, client)
		for _, id := range []uint16{1, 2} {
			g.RecordStatement(replacement, uint32(id), emission)
			if !g.statements[replacement][id].valid {
				t.Errorf("prior session affected statement %d in the replacement session", id)
			}
		}
		player.ReleaseClient(replacement)
		if g.playersByClient[replacement] != nil || g.statements[replacement] != nil || player.seenStatementIDs != nil {
			t.Error("session release retained the client or its statement state")
		}
	})
}
