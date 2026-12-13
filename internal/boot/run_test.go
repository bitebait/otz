// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/server"
)

func TestStartupSummaryShowsAccountManagerForNewDefaultDatabase(t *testing.T) {
	t.Chdir(t.TempDir())
	const file = "example.sqlite"
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	h, err := db.Open(db.Options{Type: "sqlite", File: file})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	for _, tc := range []struct {
		name                                  string
		initialized, accountManager, wantHint bool
	}{
		{"new database", true, true, true},
		{"existing database", false, true, false},
		{"Account Manager disabled", true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(config.DefaultFile, []byte(fmt.Sprintf("serverName = 'OTZ'\naccountManager = %t\n", tc.accountManager)), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.Load(config.DefaultFile)
			if err != nil {
				t.Fatal(err)
			}
			var out strings.Builder
			s := &Server{Config: cfg, DB: h, Services: &server.Manager{}, out: newConsole(&out), bootStarted: time.Now(), sqliteAutoInitialized: tc.initialized}
			s.printStartupSummary()
			const hint = "First run: Account Manager enabled (account 1, password 1)\n"
			const online = ">> OTZ server Online!\n\n"
			got := out.String()
			if !strings.HasSuffix(got, online) || strings.Contains(got, hint) != tc.wantHint || tc.wantHint && !strings.HasSuffix(got, hint+online) {
				t.Fatalf("unexpected startup summary:\n%s", got)
			}
		})
	}
}

type unknownSaveWriter struct {
	persist.WorldSaveWriter
	err error
}

func (w unknownSaveWriter) SaveWorld(_ context.Context, batch persist.WorldSaveBatch) persist.WorldSaveResult {
	return persist.WorldSaveResult{ID: batch.ID, Outcome: persist.WorldSaveIndeterminate, Err: w.err}
}

// Run returns an indeterminate save error even when there are no services to stop.
func TestRunWithoutServicesReturnsIndeterminateSave(t *testing.T) {
	root := refRoot(t)
	t.Chdir(root)
	env := newTestEnv(t, root, "statusTimeout = 0\naccountManager = false\n", false)
	s, err := Boot(env.opts)
	if err != nil {
		t.Fatalf("Boot: %v\n%s", err, env.out.String())
	}
	defer s.Close()
	sentinel := errors.New("injected unknown commit")
	s.Game.WrapWorldSaveWriter(func(w persist.WorldSaveWriter) persist.WorldSaveWriter {
		return unknownSaveWriter{WorldSaveWriter: w, err: sentinel}
	})
	s.Queue.Post(func() { s.Game.SaveServer(false) })
	done := make(chan error, 1)
	go func() { done <- s.Run() }()
	select {
	case err := <-done:
		if !errors.Is(err, sentinel) {
			t.Fatalf("Run = %v, want the unknown save error", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("Run did not return")
	}
	out := env.out.String()
	if !strings.Contains(out, "Preparing to shut down the server... failed.") || !strings.Contains(out, "> ERROR: ") {
		t.Errorf("the failed shutdown is not one whole line:\n%s", out)
	}
}

func TestStartupSummaryLinesAndExtras(t *testing.T) {
	t.Chdir(t.TempDir())
	const file = "example.sqlite"
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	h, err := db.Open(db.Options{Type: "sqlite", File: file})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	for _, tc := range []struct {
		name, config, extras string
		metrics              *metricsServer
	}{
		{name: "no extras", config: "enableCast = false", extras: "none"},
		{
			name: "extras enabled", config: "enableCast = true; autoLootEnabled = true; loginBlockSameProtocol = true",
			extras: "AutoLoot, Cast, Metrics, Anti-exploit", metrics: &metricsServer{},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(config.DefaultFile, []byte(tc.config), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.Load(config.DefaultFile)
			if err != nil {
				t.Fatal(err)
			}
			var out strings.Builder
			s := &Server{Config: cfg, DB: h, Services: &server.Manager{}, out: newConsole(&out), bootStarted: time.Now(), metrics: tc.metrics}
			s.printStartupSummary()
			requireInOrder(t, out.String(), "\nListening: none listening\nDatabase: sqlite | Map: ",
				"\nBoot: ", " | Go heap: ", " MiB\nExtras: "+tc.extras+"\n")
		})
	}
}
