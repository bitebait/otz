// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/tools"
)

func TestAuthenticateWorldCharacterWithSaltedClassicPassword(t *testing.T) {
	const salt, password = "salty", "Password"
	const ownerID, otherID = 10, 11
	const ownerName, otherName = "Éloi Teste", "Éloi Other"
	for _, mode := range []struct {
		name, storedPassword string
	}{
		{name: "plain", storedPassword: salt + password},
		{name: "sha1", storedPassword: "6b62d0b478fd9d9336e8bd66b2c37f103591910f"},
	} {
		t.Run(mode.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.lua")
			if err := os.WriteFile(path, []byte("encryptionType = \""+mode.name+"\"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			d := dbtest.New(t)
			mustExec(t, d, "ALTER TABLE accounts ADD salt VARCHAR(40) NOT NULL DEFAULT ''")
			dbtest.AddAccount(t, d, dbtest.Account{ID: ownerID, Name: "owner", Password: mode.storedPassword})
			dbtest.AddAccount(t, d, dbtest.Account{ID: otherID, Name: "other"})
			mustExec(t, d, "UPDATE accounts SET salt = ? WHERE id = ?", salt, ownerID)
			dbtest.AddPlayer(t, d, dbtest.Player{ID: 100, AccountID: ownerID, Name: ownerName})
			dbtest.AddPlayer(t, d, dbtest.Player{ID: 101, AccountID: otherID, Name: otherName})
			s := New(d, testConfig())

			for _, tc := range []struct {
				label, name, password string
				want                  AdmissionRequest
			}{
				{label: "owner", name: "\xc9loi Teste", password: password, want: AdmissionRequest{AccountID: ownerID, GUID: 100, Name: ownerName}},
				{label: "wrong password", name: "\xc9loi Teste", password: "wrong"},
				{label: "other owner", name: "\xc9loi Other", password: password},
			} {
				t.Run(tc.label, func(t *testing.T) {
					got, ok, err := s.AuthenticateWorldCharacter(t.Context(), ownerID, tc.name, tc.password, tools.NameSourceLatin1, cfg)
					if err != nil || got != tc.want || ok != (tc.want.GUID != 0) {
						t.Fatalf("authenticate = %+v, %t, %v; want %+v, %t, nil", got, ok, err, tc.want, tc.want.GUID != 0)
					}
				})
			}
		})
	}
}

func TestAuthenticateWorldCharacterPinsAdmissionIdentity(t *testing.T) {
	d := dbtest.New(t)
	mustExec(t, d, "ALTER TABLE accounts ADD salt VARCHAR(40) NOT NULL DEFAULT ''")
	s := New(d, testConfig())
	cfg := modernConfig(t, "plain", false)
	const canonical = "Éloi Teste"
	const legacy = "\xc9loi Teste"
	dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "owner", Password: "saltyPassword"})
	dbtest.AddAccount(t, d, dbtest.Account{ID: 11, Name: "other", Password: modernFixture})
	mustExec(t, d, "UPDATE accounts SET salt = 'salty' WHERE id = 10")
	for _, row := range []dbtest.Player{
		{ID: 100, AccountID: 10, Name: canonical},
		{ID: 101, AccountID: 11, Name: legacy},
		{ID: 102, AccountID: 10, Name: "Éloi Remote", WorldID: 1},
		{ID: 103, AccountID: 10, Name: "Éloi Deleted", Deleted: 1},
		{ID: 105, AccountID: 11, Name: "Éloi Other"},
	} {
		dbtest.AddPlayer(t, d, row)
	}
	const password = "Password"
	for _, tc := range []struct {
		label, name, password string
		account               uint32
		want                  AdmissionRequest
	}{
		{label: "salted owner", account: 10, name: legacy, password: password, want: AdmissionRequest{10, 100, canonical}},
		{label: "different eligible account", account: 11, name: legacy, password: "CaseSensitive", want: AdmissionRequest{11, 101, legacy}},
		{label: "wrong password", account: 10, name: legacy, password: "CaseSensitive"},
		{label: "other world", account: 10, name: "\xc9loi Remote", password: password},
		{label: "deleted", account: 10, name: "\xc9loi Deleted", password: password},
		{label: "other owner", account: 10, name: "\xc9loi Other", password: password},
		{label: "manager template", account: 10, name: "Account Manager", password: password, want: AdmissionRequest{1, 1, "Account Manager"}},
	} {
		t.Run(tc.label, func(t *testing.T) {
			got, ok, err := s.AuthenticateWorldCharacter(t.Context(), tc.account, tc.name, tc.password, tools.NameSourceLatin1, cfg)
			if err != nil || got != tc.want || ok != (tc.want.GUID != 0) {
				t.Fatalf("authenticate = %+v, %t, %v", got, ok, err)
			}
		})
	}
	req, ok, err := s.AuthenticateWorldCharacter(t.Context(), 10, legacy, password, tools.NameSourceLatin1, cfg)
	if err != nil || !ok {
		t.Fatalf("authenticate = %+v, %t, %v", req, ok, err)
	}
	for _, read := range []func(context.Context, AdmissionRequest) (PlayerRecord, bool, error){s.PreloadAdmission, s.LoadAdmission} {
		if got, found, err := read(t.Context(), req); err != nil || !found || got.GUID != req.GUID || got.Name != canonical {
			t.Fatalf("admission read = %d, %q, %t, %v", got.GUID, got.Name, found, err)
		}
	}
	mustExec(t, d, "UPDATE players SET account_id = 10 WHERE id = 101")
	if got, ok, err := s.AuthenticateWorldCharacter(t.Context(), 10, legacy, password, tools.NameSourceLatin1, cfg); err != nil || ok || got.GUID != 0 {
		t.Fatalf("ambiguous authentication = %+v, %t, %v", got, ok, err)
	}
	mustExec(t, d, "UPDATE players SET name = 'Renamed' WHERE id = 100")
	for _, read := range []func(context.Context, AdmissionRequest) (PlayerRecord, bool, error){s.PreloadAdmission, s.LoadAdmission} {
		if got, found, err := read(t.Context(), req); err != nil || found || got.GUID != 0 {
			t.Fatalf("stale admission read = %d, %t, %v", got.GUID, found, err)
		}
	}
	policy, err := s.ReadAdmissionPolicy(t.Context(), AdmissionPolicyQuery{Character: req, AuthAccountID: 10})
	if err != nil || !policy.CharacterMissing {
		t.Fatalf("stale admission policy = %+v, %v", policy, err)
	}
}
