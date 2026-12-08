// SPDX-License-Identifier: GPL-3.0-or-later

//go:build tfsdiff

package world

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/persist/persisttest"
)

type accountManagerDiffStore struct {
	persisttest.Stub
	accountName, password, recoveryKey string
	accountNameExists                  func(string) bool
}

func (s *accountManagerDiffStore) AccountNameExists(name string) bool {
	if s.accountNameExists != nil {
		return s.accountNameExists(name)
	}
	return name == "9855976"
}

func (s *accountManagerDiffStore) CreateAccount(name, _ string) uint64 {
	s.accountName = name
	return 1
}

func (*accountManagerDiffStore) ValidRecoveryKey(_ uint32, key string) bool {
	return key == "test-recovery-key"
}

func (s *accountManagerDiffStore) SetPassword(_ uint32, password string) bool {
	s.password = password
	return true
}

func (s *accountManagerDiffStore) SetRecoveryKey(_ uint32, key string) bool {
	s.recoveryKey = key
	return true
}

func TestAccountManagerDiffRNG(t *testing.T) {
	// The shared RNG reads its environment once per process.
	const child = "TFS_TEST_ACCOUNT_MANAGER_RNG"
	mode := os.Getenv(child)
	if mode == "" {
		for _, mode := range []string{"seq:1", "const:0"} {
			t.Run(mode, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestAccountManagerDiffRNG$")
				cmd.Env = append(os.Environ(), child+"="+mode, "TFS_DIFF_RNG="+mode)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("account manager RNG subprocess: %v\n%s", err, out)
				}
			})
		}
		return
	}

	if mode == "const:0" {
		t.Run("generated name collision", func(t *testing.T) {
			checks := 0
			store := &accountManagerDiffStore{accountNameExists: func(name string) bool {
				checks++
				if checks != 1 || name != "2222222" {
					t.Fatalf("lookup %d for %q, want one lookup for 2222222", checks, name)
				}
				return true
			}}
			g := &Game{Accounts: store, Config: testConfig(t, "generateAccountNumber = true")}
			p := barePlayer(g, "Account Manager", 1, 0, 0)
			p.manager.pending, p.manager.state[1], p.manager.state[3] = "test-password", true, true
			if got, created := p.manageNewAccount("yes", "yes"); got != accountCreationFailed || created {
				t.Fatalf("account creation: reply = %q, created = %t", got, created)
			}
			if checks != 1 || store.accountName != "" || p.manager.state[3] {
				t.Fatalf("unexpected collision state: checks = %d, created account = %q, confirming = %t",
					checks, store.accountName, p.manager.state[3])
			}
			if got, created := p.manageNewAccount("account", "account"); got != "What would you like your password to be?" || created {
				t.Fatalf("retry in the same session: reply = %q, created = %t", got, created)
			}
		})

		store := &accountManagerDiffStore{}
		g := &Game{Accounts: store}
		p := barePlayer(g, "Account Manager", 1, 0, 0)
		p.accountRecoveryKey("0")
		if store.recoveryKey != "AAAA-AAAA-AAAA-AAAA" {
			t.Fatalf("recovery key = %q, want AAAA-AAAA-AAAA-AAAA", store.recoveryKey)
		}
		t.Setenv("TFS_DIFF_RNG", "seq:1")
		if key := g.generateAccountRecoveryKey(true); key != "2222-2222-2222-2222" {
			t.Fatalf("mixed-case recovery key = %q, want 2222-2222-2222-2222", key)
		}
		return
	}

	store := &accountManagerDiffStore{}
	g := &Game{
		Accounts: store,
		Config:   testConfig(t, "generateAccountNumber = true\nserverName = 'Test'"),
	}
	p := barePlayer(g, "Account Manager", 1, 0, 0)
	p.manager.pending, p.manager.state[3] = "test-password", true
	if _, created := p.manageNewAccount("yes", "yes"); !created || store.accountName != "6565846" {
		t.Fatalf("account creation: name = %q, created = %t", store.accountName, created)
	}
	p.manager.state[8] = true
	p.manageNewAccount("test-recovery-key", "test-recovery-key")
	if store.password != "Test492" {
		t.Fatalf("recovery password = %q, want Test492", store.password)
	}
	p.accountRecoveryKey("0")
	if store.recoveryKey != "Q72M-HN26-5G68-8384" {
		t.Fatalf("recovery key = %q, want Q72M-HN26-5G68-8384", store.recoveryKey)
	}
	if key := g.generateAccountRecoveryKey(true); key != "9DPb-s263-rQcK-yEk9" {
		t.Fatalf("mixed-case recovery key = %q, want 9DPb-s263-rQcK-yEk9", key)
	}
}
