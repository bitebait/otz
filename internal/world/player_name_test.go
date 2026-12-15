// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/persist/persisttest"
	"github.com/bitebait/otz/internal/tools"
)

type nameTestDirectory struct {
	persisttest.Stub
	candidates []tools.NameCandidate
	calls      int
	batches    int
}

func (d *nameTestDirectory) ResolvePlayerName(name string, source tools.NameSource, _ bool) (persist.PlayerNameIdentity, tools.NameStatus, error) {
	d.calls++
	hit, status, err := tools.ResolveName(source, name, d.candidates)
	return persist.PlayerNameIdentity{NameHit: hit}, status, err
}

func (d *nameTestDirectory) ResolvePlayerNames(names []string, source tools.NameSource, _ bool) (map[string]persist.PlayerNameMatch, error) {
	d.batches++
	matches := make(map[string]persist.PlayerNameMatch, len(names))
	for _, name := range names {
		hit, status, err := tools.ResolveName(source, name, d.candidates)
		if err != nil {
			return nil, err
		}
		matches[name] = persist.PlayerNameMatch{NameHit: hit, Status: status}
	}
	return matches, nil
}

func nameTestPlayer(g *Game, name string, guid uint32, client GameClient) *Player {
	p := g.newPlayer(name, client)
	p.guid = guid
	p.setID()
	g.creatures[p.id] = &p.Creature
	g.playerOrder = append(g.playerOrder, p)
	return p
}

func nameTestConfig(t *testing.T, source string) *config.Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.lua")
	if err := os.WriteFile(path, []byte("clientEncoding = '"+source+"'\nenableCast = true\nvipListDefaultLimit = 20\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestOnlineNameSelectors(t *testing.T) {
	g := NewGame(nil, nil)
	utf := nameTestPlayer(g, "\u00c9loi Teste", 1, nil)
	legacy := nameTestPlayer(g, "\xC9loi Teste", 2, nil)
	ascii := nameTestPlayer(g, "Eloi Teste", 3, nil)
	second := nameTestPlayer(g, "\u00c9loi Outra", 4, nil)
	nameTestPlayer(g, "Bob", 7, nil)
	nameTestPlayer(g, "bobby", 8, nil)
	for _, tc := range []struct {
		label, selector string
		source          tools.NameSource
		want            *Player
		ret             enums.ReturnValue
	}{
		{"raw bytes match UTF-8 spelling", "\u00c9loi Teste", tools.NameSourceRaw, utf, enums.RET_NOERROR},
		{"internal lookup prefers literal spelling", "\xC9loi Teste", tools.NameSourceInternal, legacy, enums.RET_NOERROR},
		{"ASCII name matches in Latin-1", "Eloi Teste", tools.NameSourceLatin1, ascii, enums.RET_NOERROR},
		{"Latin-1 selector collides", "\xC9loi Teste", tools.NameSourceLatin1, nil, enums.RET_NAMEISTOOAMBIGUOUS},
		{"raw tilde prefix matches two names", "\u00c9loi~", tools.NameSourceRaw, nil, enums.RET_NAMEISTOOAMBIGUOUS},
		{"Latin-1 asterisk prefix matches one name", "\xC9loi O*", tools.NameSourceLatin1, second, enums.RET_NOERROR},
		{"internal tilde prefix matches two names", "Bo~", tools.NameSourceInternal, nil, enums.RET_NAMEISTOOAMBIGUOUS},
		{"Latin-1 asterisk prefix matches two names", "Bo*", tools.NameSourceLatin1, nil, enums.RET_NAMEISTOOAMBIGUOUS},
	} {
		t.Run(tc.label, func(t *testing.T) {
			got, ret := g.PlayerByNameWildcardFrom(tc.selector, tc.source)
			if got != tc.want || ret != tc.ret {
				t.Errorf("selector %q with source %d returned (%p, %v), want (%p, %v)", tc.selector, tc.source, got, ret, tc.want, tc.ret)
			}
		})
	}
	legacy.removed = true
	if got := g.PlayerByName("\xC9loi Teste"); got != utf {
		t.Fatal("legacy bytes did not select the remaining UTF-8 identity")
	}
	utf.removed, legacy.removed = true, false
	if got := g.CreatureByName("\u00c9loi Teste"); got != &legacy.Creature {
		t.Fatal("UTF-8 selector did not select the remaining legacy identity")
	}
	plain := nameTestPlayer(g, "\u00e9", 5, nil)
	projected := nameTestPlayer(g, "\u00c3\u00a9", 6, nil)
	if got, _ := g.PlayerByNameWildcardFrom(plain.name, tools.NameSourceLatin1); got != projected {
		t.Fatal("a name with a different wire selector participated in the lookup")
	}
}

func TestPlayerGUIDByNamePrefersUnambiguousOnlineMatch(t *testing.T) {
	g := NewGame(nil, nil)
	nameTestPlayer(g, "Bob", 1, nil)
	nameTestPlayer(g, "\u00c9loi", 3, nil)
	directory := &nameTestDirectory{candidates: []tools.NameCandidate{
		{GUID: 1, Name: "Bob"}, {GUID: 2, Name: "BOB"},
		{GUID: 3, Name: "\u00c9loi"}, {GUID: 4, Name: "\xC9loi"},
	}}
	g.Directory = directory
	for _, tc := range []struct {
		label, selector string
		source          tools.NameSource
		guid            uint32
		calls           int
	}{
		{"exact ASCII", "Bob", tools.NameSourceLatin1, 1, 0},
		{"exact internal name", "\u00c9loi", tools.NameSourceInternal, 3, 0},
		{"exact offline name before online case fold", "BOB", tools.NameSourceRaw, 2, 1},
		{"offline encoding collision", "\xC9loi", tools.NameSourceLatin1, 0, 1},
	} {
		t.Run(tc.label, func(t *testing.T) {
			directory.calls = 0
			got, ok := g.PlayerGUIDByNameFrom(tc.selector, false, tc.source)
			if got != tc.guid || ok != (tc.guid != 0) || directory.calls != tc.calls {
				t.Fatalf("lookup = %d, %t with %d directory calls; want GUID %d and %d calls", got, ok, directory.calls, tc.guid, tc.calls)
			}
		})
	}
}

func TestCreatureByNamePrefersLowestAutoID(t *testing.T) {
	g := NewGame(nil, nil)
	player := nameTestPlayer(g, "\xC9loi", 1, nil)
	monster := g.newMonster(&datapack.MonsterType{Name: "\u00c9loi"})
	monster.setID()
	g.creatures[monster.id] = monster
	if got := g.CreatureByName("\u00c9loi"); got != &player.Creature {
		t.Fatalf("lookup = %p, want player %p", got, &player.Creature)
	}
}

func TestOnlineASCIINameLookupDoesNotAllocate(t *testing.T) {
	g := NewGame(nil, nil)
	player := nameTestPlayer(g, "Bob", 1, nil)
	if allocs := testing.AllocsPerRun(100, func() {
		if got := g.PlayerByName("BOB"); got != player {
			t.Fatalf("lookup = %p, want player %p", got, player)
		}
	}); allocs != 0 {
		t.Fatalf("lookup allocated %.1f times", allocs)
	}
}

func BenchmarkOnlineNameLookup(b *testing.B) {
	g := NewGame(nil, nil)
	nameTestPlayer(g, "Bob", 1, nil)
	for _, tc := range []struct {
		name   string
		lookup func()
	}{
		{"player", func() { g.PlayerByName("BOB") }},
		{"creature", func() { g.CreatureByName("BOB") }},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				tc.lookup()
			}
		})
	}
}

func TestCastSelectionPreservesCredentials(t *testing.T) {
	g := NewGame(nil, nil)
	g.Config = nameTestConfig(t, "latin1")
	client := &recClient{}
	owner := nameTestPlayer(g, "\u00c9loi Teste", 1, client)
	other := nameTestPlayer(g, "\xC9loi Teste", 2, client)
	owner.cast.active, owner.cast.password = true, "\xE9"
	for _, tc := range []struct {
		label, selector, password, failure string
	}{
		{"selector matches active cast", "\xC9loi Teste", "\xE9", ""},
		{"password requires literal bytes", "\xC9loi Teste", "\u00e9", castPasswordWrong},
		{"cast selector preserves case", "\xC9LOI TESTE", "\xE9", castMissing},
	} {
		t.Run(tc.label, func(t *testing.T) {
			ticket, failure := g.AuthenticateCastFrom(tc.selector, tc.password, tools.NameSourceLatin1)
			if failure != tc.failure || failure == "" && ticket.ownerID != owner.id {
				t.Errorf("cast %q returned owner %d, failure %q", tc.selector, ticket.ownerID, failure)
			}
		})
	}
	other.cast.active = true
	if _, failure := g.AuthenticateCastFrom(other.name, owner.cast.password, tools.NameSourceLatin1); failure != castMissing {
		t.Errorf("ambiguous cast returned %q", failure)
	}
}

func TestNameSelectorsPreserveChatPermissions(t *testing.T) {
	g := NewGame(nil, nil)
	g.Config = nameTestConfig(t, "latin1")
	senderClient, receiverClient := &recClient{}, &recClient{}
	sender := nameTestPlayer(g, "Alice", 1, senderClient)
	sender.premiumDays = 1
	receiver := nameTestPlayer(g, "\u00c9loi Teste", 2, receiverClient)
	g.Directory = &nameTestDirectory{candidates: []tools.NameCandidate{
		{GUID: 2, Name: receiver.name}, {GUID: 3, Name: "\u00c9loi Offline"},
	}}
	const wireName, body = "\xC9loi Teste", "Texto \xE9"
	g.PlayerSayFrom(sender.id, 0, enums.SPEAK_PRIVATE_RED, wireName, body, tools.NameSourceLatin1)
	if !receiverClient.has("say:Alice:6:" + body + "@nil") {
		t.Fatalf("private speech class or body changed: %q", receiverClient.events())
	}

	g.PlayerOpenPrivateChannelFrom(sender.id, "\xC9loi Offline", tools.NameSourceLatin1)
	if !senderClient.has("openpriv:\u00c9loi Offline") {
		t.Fatal("offline private conversation did not use the canonical name")
	}
	g.PlayerAddVIPFrom(sender.id, "\xC9loi Offline", tools.NameSourceLatin1)
	g.PlayerAddVIPFrom(sender.id, "\u00c9loi Offline", tools.NameSourceRaw)
	if !slices.Equal(sender.vipList, []uint32{3}) || !senderClient.has("This player is already in your list.") {
		t.Fatal("VIP duplicate detection did not use the persistent identity")
	}

	g.PlayerChannelInviteFrom(sender.id, wireName, tools.NameSourceLatin1)
	if receiverClient.has("invited you") {
		t.Fatal("invited a player without owning a channel")
	}
	channel := g.chatCreateChannel(sender, channelPrivateID)
	if channel == nil {
		t.Fatal("premium player could not create a private channel")
	}
	g.PlayerChannelInviteFrom(sender.id, wireName, tools.NameSourceLatin1)
	if !channel.isInvited(receiver) {
		t.Fatal("the channel owner did not invite the selected player")
	}
	g.PlayerChannelExcludeFrom(sender.id, wireName, tools.NameSourceLatin1)
	if channel.isInvited(receiver) {
		t.Fatal("the channel did not exclude the selected player")
	}

	g.playerReportRuleViolation(receiver, body)
	report := g.cs().reports[receiver.id]
	g.PlayerProcessRuleViolationFrom(sender.id, wireName, tools.NameSourceLatin1)
	if report == nil || !report.isOpen || report.text != body {
		t.Fatal("report permission or stored report bytes changed")
	}
	sender.group = &datapack.Group{Flags: 1 << enums.PlayerFlag_CanAnswerRuleViolations}
	g.PlayerProcessRuleViolationFrom(sender.id, wireName, tools.NameSourceLatin1)
	if report.isOpen || report.gamemaster != sender {
		t.Fatal("authorized moderator did not pick up the selected report")
	}
	g.PlayerCloseRuleViolationFrom(sender.id, wireName, tools.NameSourceLatin1)
	if g.cs().reports[receiver.id] != nil {
		t.Fatal("authorized moderator did not close the selected report")
	}
}

type admissionNameTestStore struct {
	admissionTestStore
	resolveName func(context.Context, uint32, string, tools.NameSource) (persist.AdmissionRequest, tools.NameStatus, error)
}

func (s admissionNameTestStore) ResolveAdmissionName(ctx context.Context, account uint32, name string, source tools.NameSource) (persist.AdmissionRequest, tools.NameStatus, error) {
	return s.resolveName(ctx, account, name, source)
}

func TestAdmissionRechecksAuthenticatedName(t *testing.T) {
	const wireName = "\xC9loi Teste"
	source := tools.NameSourceLatin1
	id := persist.AdmissionRequest{GUID: 9, AccountID: 7, Name: "\u00c9loi Teste"}
	req := LoginRequest{Name: wireName, NameSource: &source, AccountID: id.AccountID, Identity: id, Ctx: context.Background()}
	if !admissionNameMatches(req) {
		t.Fatal("wire selector did not match the authenticated canonical name")
	}
	other := id
	other.GUID++
	readErr := errors.New("directory unavailable")
	for _, tc := range []struct {
		name   string
		hit    persist.AdmissionRequest
		status tools.NameStatus
		err    error
	}{
		{"same identity", id, tools.NameFound, nil},
		{"changed identity", other, tools.NameFound, nil},
		{"ambiguous identity", persist.AdmissionRequest{}, tools.NameAmbiguous, nil},
		{"read error", persist.AdmissionRequest{}, tools.NameReadError, readErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := admissionNameTestStore{
				admissionTestStore: admissionTestStore{
					image: func(_ context.Context, got persist.AdmissionRequest, _ bool) (persist.PlayerRecord, bool, error) {
						if got != id || tc.hit != id {
							t.Fatalf("loaded identity %v after resolving %v", got, tc.hit)
						}
						return persist.PlayerRecord{Name: id.Name, GUID: id.GUID, AccountID: id.AccountID}, true, nil
					},
				},
				resolveName: func(_ context.Context, account uint32, name string, got tools.NameSource) (persist.AdmissionRequest, tools.NameStatus, error) {
					if account != id.AccountID || name != wireName || got != source {
						t.Fatalf("recheck changed admission scope or selector: %d, %q, %d", account, name, got)
					}
					return tc.hit, tc.status, tc.err
				},
			}
			q := admissionQueue{cfg: AdmissionConfig{Resolve: store, Reader: store, Policy: store}}
			for _, phase := range []admissionPhase{admissionPreload, admissionLoad, admissionReconnect} {
				got := q.read(req, phase)
				if got.found != (tc.hit == id) || !errors.Is(got.err, tc.err) {
					t.Errorf("phase %d returned found=%t and error %v", phase, got.found, got.err)
				}
			}
			noIdentity := req
			noIdentity.Identity = persist.AdmissionRequest{}
			if got := q.read(noIdentity, admissionPreload); got.found || got.identity.GUID != 0 {
				t.Fatal("preloaded a wire request without an authenticated identity")
			}
		})
	}
}

func exactOnlineFixture(t *testing.T, online string, guid uint32, manager uint8, removed bool, candidates []tools.NameCandidate) (*Game, *Player, *recClient, *nameTestDirectory) {
	t.Helper()
	g := NewGame(nil, nil)
	clockAt(g, 0)
	client := &recClient{}
	sender := nameTestPlayer(g, "Alice", 1, client)
	target := nameTestPlayer(g, online, guid, nil)
	target.acctManager = manager
	target.removed = removed
	directory := &nameTestDirectory{candidates: candidates}
	g.Directory = directory
	return g, sender, client, directory
}

func TestPlayerOpenPrivateChannelFromExactOnlineName(t *testing.T) {
	const missing = "A player with this name does not exist."
	bob := []tools.NameCandidate{{GUID: 2, Name: "Bob"}}
	eloi := []tools.NameCandidate{{GUID: 3, Name: "\u00c9loi"}, {GUID: 4, Name: "\xC9loi"}}
	for _, row := range []struct {
		label      string
		online     string
		guid       uint32
		manager    uint8
		removed    bool
		selector   string
		source     tools.NameSource
		directory  []tools.NameCandidate
		wantOpen   string
		wantCancel string
		wantCalls  int
		burn       bool
	}{
		{label: "exact ASCII from Latin-1", online: "Bob", guid: 2, selector: "Bob", source: tools.NameSourceLatin1, directory: bob, wantOpen: "openpriv:Bob", burn: true},
		{label: "exact ASCII from internal", online: "Bob", guid: 2, selector: "Bob", source: tools.NameSourceInternal, directory: bob, wantOpen: "openpriv:Bob", burn: true},
		{label: "exact UTF-8 from raw", online: "\u00c9loi", guid: 3, selector: "\u00c9loi", source: tools.NameSourceRaw, directory: eloi, wantOpen: "openpriv:\u00c9loi"},
		{label: "exact UTF-8 from internal", online: "\u00c9loi", guid: 3, selector: "\u00c9loi", source: tools.NameSourceInternal, directory: eloi, wantOpen: "openpriv:\u00c9loi"},
		{label: "offline exact spelling wins over online case", online: "Bob", guid: 2, selector: "BOB", source: tools.NameSourceRaw, directory: []tools.NameCandidate{{GUID: 2, Name: "Bob"}, {GUID: 8, Name: "BOB"}}, wantOpen: "openpriv:BOB", wantCalls: 1},
		{label: "Latin-1 non-ASCII selector collides", online: "\u00c9loi", guid: 3, selector: "\xC9loi", source: tools.NameSourceLatin1, directory: eloi, wantCancel: missing, wantCalls: 1},
		{label: "offline name", online: "Bob", guid: 2, selector: "\xC9loi Offline", source: tools.NameSourceLatin1, directory: []tools.NameCandidate{{GUID: 2, Name: "Bob"}, {GUID: 5, Name: "\u00c9loi Offline"}}, wantOpen: "openpriv:\u00c9loi Offline", wantCalls: 1},
		{label: "unknown name", online: "Bob", guid: 2, selector: "Fantasma", source: tools.NameSourceInternal, directory: bob, wantCancel: missing, wantCalls: 1},
		{label: "name longer than 32 bytes", online: "Bob", guid: 2, selector: strings.Repeat("a", 33), source: tools.NameSourceInternal, directory: bob, wantCancel: missing},
		{label: "account manager", online: "Account Manager", guid: 6, manager: managerNamelock, selector: "Account Manager", source: tools.NameSourceInternal, directory: []tools.NameCandidate{{GUID: 6, Name: "Account Manager"}}, wantOpen: "openpriv:Account Manager", wantCalls: 1},
		{label: "no persistent id", online: "Bob", guid: 0, selector: "Bob", source: tools.NameSourceInternal, directory: []tools.NameCandidate{{GUID: 7, Name: "Bob"}}, wantOpen: "openpriv:Bob", wantCalls: 1},
		{label: "removed player", online: "Bob", guid: 2, removed: true, selector: "Bob", source: tools.NameSourceInternal, directory: bob, wantOpen: "openpriv:Bob", wantCalls: 1},
	} {
		t.Run(row.label, func(t *testing.T) {
			g, sender, client, directory := exactOnlineFixture(t, row.online, row.guid, row.manager, row.removed, row.directory)
			attempts := 1
			if row.burn {
				attempts = nameLookupCapacity
			}
			for range attempts {
				g.PlayerOpenPrivateChannelFrom(sender.id, row.selector, row.source)
			}
			if directory.calls != row.wantCalls || row.wantOpen != "" && client.count(row.wantOpen) != attempts || row.wantCancel != "" && client.count("cancel:"+row.wantCancel) != 1 {
				t.Fatalf("open %q = %d calls, events %q; want %d calls", row.selector, directory.calls, client.events(), row.wantCalls)
			}
			if row.wantOpen != "" && client.has("cancel:") {
				t.Fatalf("open %q also cancelled: %q", row.selector, client.events())
			}
			if !row.burn {
				return
			}
			g.PlayerOpenPrivateChannelFrom(sender.id, row.selector, row.source)
			if directory.calls != 0 || client.count(row.wantOpen) != nameLookupCapacity || !client.has("cancel:You are exhausted.") {
				t.Fatalf("budget after exact online opens = %d calls, events %q", directory.calls, client.events())
			}
		})
	}
}

func TestPlayerAddVIPFromExactOnlineStillUsesDirectory(t *testing.T) {
	bob := []tools.NameCandidate{{GUID: 2, Name: "Bob"}}
	for _, row := range []struct {
		label     string
		online    string
		guid      uint32
		selector  string
		source    tools.NameSource
		directory []tools.NameCandidate
		wantGUID  uint32
		wantCalls int
		wantText  string
	}{
		{label: "exact ASCII from Latin-1", online: "Bob", guid: 2, selector: "Bob", source: tools.NameSourceLatin1, directory: bob, wantGUID: 2, wantCalls: 1},
		{label: "exact ASCII from internal", online: "Bob", guid: 2, selector: "Bob", source: tools.NameSourceInternal, directory: bob, wantGUID: 2, wantCalls: 1},
		{label: "different case still reads the directory", online: "Bob", guid: 2, selector: "BOB", source: tools.NameSourceRaw, directory: []tools.NameCandidate{{GUID: 2, Name: "Bob"}, {GUID: 8, Name: "BOB"}}, wantGUID: 8, wantCalls: 1},
		{label: "Latin-1 non-ASCII selector still reads the directory", online: "\u00c9loi", guid: 3, selector: "\xC9loi", source: tools.NameSourceLatin1, directory: []tools.NameCandidate{{GUID: 3, Name: "\u00c9loi"}, {GUID: 4, Name: "\xC9loi"}}, wantCalls: 1, wantText: "A player with that name does not exist."},
	} {
		t.Run(row.label, func(t *testing.T) {
			g, sender, client, directory := exactOnlineFixture(t, row.online, row.guid, 0, false, row.directory)
			g.Config = nameTestConfig(t, "latin1")
			g.PlayerAddVIPFrom(sender.id, row.selector, row.source)
			var want []uint32
			if row.wantGUID != 0 {
				want = []uint32{row.wantGUID}
			}
			if directory.calls != row.wantCalls || !slices.Equal(sender.vipList, want) || row.wantText != "" && !client.has(row.wantText) {
				t.Fatalf("VIP %q = %d calls, list %v, events %q; want %d calls and list %v", row.selector, directory.calls, sender.vipList, client.events(), row.wantCalls, want)
			}
		})
	}
}
