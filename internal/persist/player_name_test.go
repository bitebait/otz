// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/tools"
)

func TestPlayerNameMySQLPreservesConnectionAndColumnEncoding(t *testing.T) {
	type selectorCheck struct {
		wire   string
		status tools.NameStatus
		guid   uint32
		stored string
	}
	for _, profile := range []struct {
		charset, collation string
		names              [2]string
		selectors          []selectorCheck
	}{
		{
			charset: "latin1", collation: "latin1_swedish_ci",
			names:     [2]string{"\xc9loi Teste", "\xc3\x89loi Teste"},
			selectors: []selectorCheck{{wire: "\xc9loi Teste", status: tools.NameAmbiguous}},
		},
		{
			charset: "utf8mb4", collation: "utf8mb4_unicode_ci",
			names: [2]string{"\xc3\xa9loi Teste", "\xc3\x83\xc2\xa9loi Teste"},
			selectors: []selectorCheck{
				{wire: "\xe9loi Teste", status: tools.NameFound, guid: 100, stored: "\xc3\xa9loi Teste"},
				{wire: "\xc3\xa9loi Teste", status: tools.NameFound, guid: 101, stored: "\xc3\x83\xc2\xa9loi Teste"},
			},
		},
	} {
		t.Run(profile.charset, func(t *testing.T) {
			d := newMySQLFixtureWithCollation(t, profile.collation)
			mustExec(t, d, "ALTER TABLE players MODIFY name VARCHAR(255) CHARACTER SET "+profile.charset+" COLLATE "+profile.collation+" NOT NULL")
			const query = `SELECT CONCAT(CHARACTER_SET_NAME, '/', COLLATION_NAME, '/', @@character_set_client, '/', @@character_set_connection, '/', @@character_set_results) AS profile
				FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'players' AND COLUMN_NAME = 'name'`
			want := profile.charset + "/" + profile.collation + strings.Repeat("/"+profile.charset, 3)
			if got := rowsOf(t, d, query, "profile"); !reflect.DeepEqual(got, []string{want}) {
				t.Fatalf("SQL profile = %v, want %q", got, want)
			}
			t.Logf("SQL profile: %s", want)
			dbtest.AddPlayer(t, d, dbtest.Player{ID: 100, AccountID: 1, Name: "Placeholder"})
			s := New(d, testConfig())
			for _, name := range profile.names {
				mustExec(t, d, "UPDATE players SET name = ? WHERE id = 100", name)
				wantHex := strings.ToUpper(hex.EncodeToString([]byte(name)))
				if got := rowsOf(t, d, "SELECT HEX(name) AS bytes FROM players WHERE id = 100", "bytes"); !reflect.DeepEqual(got, []string{wantHex}) {
					t.Fatalf("stored bytes = %v, want %s", got, wantHex)
				}
				t.Logf("stored name bytes: %s", wantHex)
				wire, ok := tools.ProjectClientName(name)
				if !ok {
					t.Fatalf("name %q cannot be projected", name)
				}
				for _, lookup := range []struct {
					source tools.NameSource
					name   string
				}{{tools.NameSourceLatin1, wire}, {tools.NameSourceRaw, name}} {
					hit, status, err := s.ResolvePlayerName(lookup.name, lookup.source, false)
					if err != nil || status != tools.NameFound || hit.GUID != 100 || hit.Canonical != name {
						t.Errorf("lookup %q = %+v, %v, %v", lookup.name, hit, status, err)
					}
				}
				if hit, status, err := s.ResolvePlayerName("Eloi Teste", tools.NameSourceRaw, false); err != nil || status != tools.NameAbsent || hit.GUID != 0 {
					t.Errorf("accent-free lookup = %+v, %v, %v", hit, status, err)
				}
			}

			mustExec(t, d, "UPDATE players SET name = ? WHERE id = 100", profile.names[0])
			dbtest.AddPlayer(t, d, dbtest.Player{ID: 101, AccountID: 1, Name: profile.names[1]})
			stored := rowsOf(t, d, "SELECT HEX(name) AS bytes FROM players WHERE id IN (100, 101) ORDER BY id", "bytes")
			for i, name := range profile.names {
				wantHex := strings.ToUpper(hex.EncodeToString([]byte(name)))
				if len(stored) != len(profile.names) || stored[i] != wantHex {
					t.Fatalf("paired stored bytes = %v; row %d must contain %s", stored, i, wantHex)
				}
				guid := 100 + uint32(i)
				if hit, status, err := s.ResolvePlayerName(name, tools.NameSourceRaw, false); err != nil || status != tools.NameFound || hit.GUID != guid || hit.Canonical != name {
					t.Errorf("raw lookup %q with both rows = %+v, %v, %v; want GUID %d", name, hit, status, err, guid)
				}
			}
			for _, lookup := range profile.selectors {
				hit, status, err := s.ResolvePlayerName(lookup.wire, tools.NameSourceLatin1, false)
				if err != nil || status != lookup.status || hit.GUID != lookup.guid || hit.Canonical != lookup.stored {
					t.Errorf("Latin-1 lookup %q with both rows = %+v, %v, %v; want GUID %d, name %q, status %v", lookup.wire, hit, status, err, lookup.guid, lookup.stored, lookup.status)
				}
			}
		})
	}
}

func TestPlayerNameResolutionUsesStoredBytes(t *testing.T) {
	s, d := env(t)
	const canonical = "Éloi Teste"
	const legacy = "\xc9loi Teste"
	const doubleEncoded = "Ã‰loi Teste"
	for _, row := range []dbtest.Player{
		{ID: 100, AccountID: 1, Name: canonical, GroupID: 3},
		{ID: 101, AccountID: 1, Name: legacy},
		{ID: 102, AccountID: 1, Name: "Eloi Teste"},
		{ID: 103, AccountID: 1, Name: "\xff\xff"},
		{ID: 104, AccountID: 1, Name: "Lucía"},
		{ID: 105, AccountID: 1, Name: "\xc9LOI TESTE", WorldID: 1},
		{ID: 106, AccountID: 1, Name: "éloi Teste", Deleted: 1},
		{ID: 107, AccountID: 1, Name: "A\x00B"},
		{ID: 108, AccountID: 1, Name: "aDa"},
		{ID: 109, AccountID: 1, Name: "Ada"},
		{ID: 110, AccountID: 1, Name: "Ã\u0089loi Teste"},
	} {
		dbtest.AddPlayer(t, d, row)
	}
	for _, tc := range []struct {
		label, name string
		source      tools.NameSource
		multiworld  bool
		status      tools.NameStatus
		guid        uint32
		canonical   string
	}{
		{label: "canonical first", name: canonical, source: tools.NameSourceRaw, status: tools.NameFound, guid: 100, canonical: canonical},
		{label: "legacy first", name: legacy, source: tools.NameSourceInternal, status: tools.NameFound, guid: 101, canonical: legacy},
		{label: "scoped literal before case", name: legacy, source: tools.NameSourceRaw, multiworld: true, status: tools.NameFound, guid: 101, canonical: legacy},
		{label: "latin1 selector collision", name: legacy, source: tools.NameSourceLatin1, status: tools.NameAmbiguous},
		{label: "latin1 matches the emitted selector", name: canonical, source: tools.NameSourceLatin1, status: tools.NameFound, guid: 110, canonical: "Ã\u0089loi Teste"},
		{label: "unicode lookalike is absent", name: doubleEncoded, source: tools.NameSourceRaw, status: tools.NameAbsent},
		{label: "accent free", name: "eloi teste", source: tools.NameSourceInternal, status: tools.NameFound, guid: 102, canonical: "Eloi Teste"},
		{label: "legacy alternative", name: "Luc\xeda", source: tools.NameSourceRaw, status: tools.NameFound, guid: 104, canonical: "Lucía"},
		{label: "highest bytes", name: "\xff\xff", source: tools.NameSourceRaw, status: tools.NameFound, guid: 103, canonical: "\xff\xff"},
		{label: "deleted", name: "éloi Teste", source: tools.NameSourceRaw, status: tools.NameAbsent},
		{label: "case ambiguity", name: "ADA", source: tools.NameSourceInternal, status: tools.NameAmbiguous},
		{label: "invalid stored name", name: "A", source: tools.NameSourceRaw, status: tools.NameAbsent},
	} {
		t.Run(tc.label, func(t *testing.T) {
			hit, status, err := s.ResolvePlayerName(tc.name, tc.source, tc.multiworld)
			if err != nil || status != tc.status || hit.GUID != tc.guid || hit.Canonical != tc.canonical {
				t.Fatalf("read = %+v, %v, %v", hit, status, err)
			}
		})
	}
	if got := rowsOf(t, d, "SELECT hex(name) AS bytes FROM players WHERE id IN (100, 101) ORDER BY id", "bytes"); !reflect.DeepEqual(got, []string{"C3896C6F69205465737465", "C96C6F69205465737465"}) {
		t.Fatalf("persisted bytes = %v", got)
	}
}

func TestPlayerNameResolutionReportsReadFailure(t *testing.T) {
	fault := errors.New("read failed")
	d := &nameMissQueryFault{Source: dbtest.New(t)}
	s := New(d, testConfig())
	d.err = fault
	if hit, status, err := s.ResolvePlayerName("Luc\xeda", tools.NameSourceRaw, false); hit.GUID != 0 || status != tools.NameReadError || !errors.Is(err, fault) {
		t.Fatalf("read = %+v, %v, %v", hit, status, err)
	}
}

func TestPlayerNameBatchUsesOneScopedQuery(t *testing.T) {
	d := dbtest.New(t)
	for _, row := range []dbtest.Player{
		{ID: 100, AccountID: 1, Name: "\u00c9loi"},
		{ID: 101, AccountID: 1, Name: "\xC9loi"},
		{ID: 102, AccountID: 1, Name: "Luc\u00eda"},
		{ID: 103, AccountID: 1, Name: "Luc\xEDa", WorldID: 1},
		{ID: 104, AccountID: 1, Name: "Gone", Deleted: 1},
	} {
		dbtest.AddPlayer(t, d, row)
	}
	spy := dbtest.NewSpy(d)
	s := New(spy, testConfig())
	spy.Reset()
	names := []string{"\xC9loi", "Luc\xEDa", "Gone"}
	for i := range 97 {
		names = append(names, fmt.Sprintf("%c%c\xC9", 'A'+i/26, 'A'+i%26))
	}
	hits, err := s.ResolvePlayerNames(names, tools.NameSourceLatin1, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(spy.Statements()); got != 1 {
		t.Fatalf("read used %d statements, want 1", got)
	}
	if len(hits) != len(names) ||
		hits["\xC9loi"].Status != tools.NameAmbiguous ||
		hits["Luc\xEDa"] != (PlayerNameMatch{tools.NameHit{GUID: 102, Canonical: "Luc\u00eda"}, tools.NameFound}) ||
		hits["Gone"].Status != tools.NameAbsent {
		t.Fatalf("unexpected results: collision=%+v, local=%+v, deleted=%+v", hits["\xC9loi"], hits["Luc\xEDa"], hits["Gone"])
	}
}

func TestPlayerNameHouseListsPreserveBytes(t *testing.T) {
	s, d := env(t)
	houseWorld(t, d)
	mustExec(t, d, "UPDATE players SET name = ? WHERE id = 100", "Éloi Teste")
	mustExec(t, d, "UPDATE players SET name = ? WHERE id = 101", "\xc9loi Legacy")
	lists := []HouseAccessList{
		{ListID: 0x100, Text: "# guest\r\nÉloi Teste\r\n!visitor*\r\n"},
		{ListID: 0x101, Text: "\xc9loi Legacy\n@Guild"},
		{ListID: 1, Text: "Éloi Teste\n\xc9loi Legacy"},
	}
	if !s.SaveHouse(HouseRecord{ID: 1, Owner: 100, Lists: lists}) {
		t.Fatal("save house lists")
	}
	reopened := New(d, testConfig())
	loaded, err := reopened.ReadAllHouseLists(0)
	if err != nil || len(loaded[1]) != len(lists) {
		t.Fatalf("read house lists = %v, %v", loaded, err)
	}
	savedByID := make(map[uint32]string, len(loaded[1]))
	for _, saved := range loaded[1] {
		savedByID[saved.ListID] = saved.Text
	}
	for _, list := range lists {
		if saved, found := savedByID[list.ListID]; !found || saved != list.Text {
			t.Errorf("list %d bytes = %x, want %x", list.ListID, saved, list.Text)
		}
		for _, name := range []string{"Éloi Teste", "\xc9loi Legacy"} {
			if strings.Contains(list.Text, name) {
				if _, canonical, ok := reopened.GetGUIDByName(name, false); !ok || canonical != name {
					t.Errorf("offline identity = %q, %t", canonical, ok)
				}
			}
		}
	}
}
