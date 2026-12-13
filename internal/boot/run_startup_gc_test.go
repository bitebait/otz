// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"context"
	"os"
	"path/filepath"
	"runtime/metrics"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
)

// newRepoEnv boots from the tracked files of the repository (data/, schemas/ and
// config.lua.dist), so it runs on a clean clone without the reference datapack. It
// creates the SQLite file with --init-sqlite, which accepts the tracked schema as it is.
func newRepoEnv(t *testing.T) *testEnv {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	dir := t.TempDir()
	dbFile := filepath.Join(dir, "test.s3db")
	if err := initSQLite(t.Context(), dbFile); err != nil {
		t.Fatalf("init SQLite: %v", err)
	}
	ports, listen := reserveTestPorts(t, testLoopback)
	dist, err := os.ReadFile(filepath.Join(root, "config.lua.dist"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := string(dist) + "\n" +
		"ip = \"127.0.0.1\"\n" +
		"sqlType = \"sqlite\"\n" +
		"sqlFile = " + strconv.Quote(dbFile) + "\n" +
		"logsDirectory = " + strconv.Quote(filepath.Join(dir, "logs")+"/") + "\n" +
		"loginPort = " + strconv.Itoa(ports[0]) + "\n" +
		"gamePort = " + strconv.Itoa(ports[1]) + "\n" +
		"statusPort = " + strconv.Itoa(ports[2]) + "\n" +
		"managerPort = " + strconv.Itoa(ports[3]) + "\n" +
		"adminPort = 0\n"
	cfgFile := filepath.Join(dir, "config.lua")
	if err := os.WriteFile(cfgFile, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	out := &syncBuf{}
	checkDatapackConsoleDiagnostics(t, out)
	return &testEnv{
		opts: Options{
			Overrides:     config.Overrides{ConfigFile: cfgFile},
			Stdout:        out,
			ForceLoopback: true,
			listen:        listen,
		},
		out: out, ports: ports, dir: dir, dbFile: dbFile,
	}
}

// The hook runs once, before the game queue starts and before the startup task is posted.
// That task calls StartAccepting and then prints "server Online!". A task posted by the
// hook runs ahead of it, so it must not see the console line, and the queue must still
// accept Initialize, which panics once Run has started.
func TestRunWithAfterStartupGCCallsHookOnceBeforeAccepting(t *testing.T) {
	env := newRepoEnv(t)
	s, err := Boot(env.opts)
	if err != nil {
		t.Fatalf("Boot: %v\n%s", err, env.out.String())
	}
	t.Cleanup(s.Close)

	var (
		mu     sync.Mutex
		events []string
		calls  atomic.Int32
	)
	record := func(event string) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, event)
	}
	hook := func() {
		calls.Add(1)
		record("hook")
		func() {
			defer func() {
				if recover() != nil {
					record("queue already running")
				}
			}()
			s.Queue.Initialize(func() {})
		}()
		s.Queue.Post(func() {
			if strings.Contains(env.out.String(), "server Online!") {
				record("probe after startup task")
				return
			}
			record("probe")
		})
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	finished := make(chan error, 1)
	go func() { finished <- s.runWithAfterStartupGC(ctx, hook) }()
	env.out.waitFor(t, 0, "server Online!", 30*time.Second)
	cancel()
	select {
	case err := <-finished:
		if err != nil {
			t.Fatalf("run: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("run did not return after cancellation")
	}

	if got := calls.Load(); got != 1 {
		t.Fatalf("hook ran %d times, want 1", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if got, want := strings.Join(events, ","), "hook,probe"; got != want {
		t.Fatalf("events = %q, want %q", got, want)
	}
}

// Server.Run takes no hook, so tests that run the server never change the process GC settings.
// This test is not parallel: it compares a process-wide setting.
func TestServerRunLeavesGCPercentUnchanged(t *testing.T) {
	env := newRepoEnv(t)
	before := gcPercentMetric(t)
	s, done := startRun(t, env)
	if got := gcPercentMetric(t); got != before {
		t.Errorf("/gc/gogc:percent changed from %d to %d while running", before, got)
	}
	s.Shutdown()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Run: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("Run did not return after Shutdown")
	}
	if got := gcPercentMetric(t); got != before {
		t.Errorf("/gc/gogc:percent changed from %d to %d after Run", before, got)
	}
}

func gcPercentMetric(t *testing.T) uint64 {
	t.Helper()
	sample := []metrics.Sample{{Name: "/gc/gogc:percent"}}
	metrics.Read(sample)
	if sample[0].Value.Kind() != metrics.KindUint64 {
		t.Fatalf("/gc/gogc:percent has kind %v", sample[0].Value.Kind())
	}
	return sample[0].Value.Uint64()
}

// Commands that return before the server starts never call the hook, and each keeps its own result.
func TestMainWithAfterStartupGCSkipsHookWithoutServer(t *testing.T) {
	dir := t.TempDir()
	invalid := filepath.Join(dir, "invalid.lua")
	if err := os.WriteFile(invalid, []byte("sqlType =\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Join("..", ".."))
	for _, tc := range []struct {
		name string
		args []string
		code int
		out  string
	}{
		{"help", []string{"--help"}, 0, "Usage:"},
		{"version", []string{"--version"}, 0, "OTZ " + enums.Version()},
		{"check", []string{"--config=" + invalid, "--check"}, 1, "ERROR"},
		{"check fix-case", []string{"--check", "--fix-case"}, 1, "--check --fix-case requires an interactive Linux terminal."},
		{"check init-sqlite", []string{"--check", "--init-sqlite"}, 1, "--check and --init-sqlite must be run separately."},
		{"fix-case init-sqlite", []string{"--fix-case", "--init-sqlite"}, 1, "--fix-case requires --check and cannot be used with --init-sqlite."},
		{"init-sqlite", []string{"--init-sqlite", filepath.Join(dir, "new.s3db")}, 0, "Created SQLite database"},
		{"boot error", []string{"--config=" + invalid}, 1, "Unable to load " + invalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			var out strings.Builder
			code := MainWithAfterStartupGC(tc.args, nil, &out, func() { calls++ })
			if calls != 0 {
				t.Fatalf("hook ran %d times for %v:\n%s", calls, tc.args, out.String())
			}
			if code != tc.code {
				t.Fatalf("exit code = %d, want %d:\n%s", code, tc.code, out.String())
			}
			if !strings.Contains(out.String(), tc.out) {
				t.Fatalf("output lacks %q:\n%s", tc.out, out.String())
			}
		})
	}
}

// Without an explicit path, --init-sqlite falls back to the default file in the working
// directory and still never reaches the hook.
func TestMainWithAfterStartupGCSkipsHookForInitSQLiteWithoutPath(t *testing.T) {
	schema, err := os.ReadFile(filepath.Join("..", "..", initSQLiteSchema))
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	if err := os.Mkdir(filepath.Dir(initSQLiteSchema), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(initSQLiteSchema, schema, 0o600); err != nil {
		t.Fatal(err)
	}
	calls := 0
	var out strings.Builder
	code := MainWithAfterStartupGC([]string{"--init-sqlite"}, nil, &out, func() { calls++ })
	if calls != 0 {
		t.Fatalf("hook ran %d times:\n%s", calls, out.String())
	}
	want := "Created SQLite database " + strconv.Quote(defaultSQLiteFile)
	if code != 0 || !strings.Contains(out.String(), want) {
		t.Fatalf("exit code = %d, output lacks %q:\n%s", code, want, out.String())
	}
	if _, err := os.Stat(defaultSQLiteFile); err != nil {
		t.Fatalf("default database was not created: %v", err)
	}
}
