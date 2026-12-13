// SPDX-License-Identifier: GPL-3.0-or-later

// SIGINT and SIGTERM trigger graceful Game::shutdown.

package boot

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/world"
)

// Run starts the game loop, handles signals, and waits for shutdown.
func (s *Server) Run() error { return s.run(context.Background()) }

func (s *Server) run(ctx context.Context) error { return s.runWithAfterStartupGC(ctx, nil) }

// runWithAfterStartupGC runs the server and calls afterStartupGC once, right after
// the startup memory release and before the game queue starts accepting work.
func (s *Server) runWithAfterStartupGC(ctx context.Context, afterStartupGC func()) error {
	s.lifecycleMu.Lock()
	if s.queueDone != nil {
		s.lifecycleMu.Unlock()
		panic("boot: Run called more than once")
	}
	if s.closing {
		s.lifecycleMu.Unlock()
		return nil
	}
	sigc := make(chan os.Signal, 16)
	stopSignals, err := notifySignals(sigc)
	if err != nil {
		s.lifecycleMu.Unlock()
		s.out.line("> ERROR: Could not start signal handling. " + err.Error())
		s.Close()
		return fmt.Errorf("start signal handling: %w", err)
	}
	qdone := make(chan struct{})
	s.queueDone = qdone
	s.lifecycleMu.Unlock()

	defer s.Close()
	defer stopSignals()

	// Release startup allocations before the game queue starts accepting connections.
	debug.FreeOSMemory()
	if afterStartupGC != nil {
		afterStartupGC()
	}

	go func() { defer close(qdone); s.Queue.Run() }()
	s.Queue.Post(func() {
		s.Game.StartWorldWriter()
		s.Game.Start()
		s.Services.StartAccepting()
		if !s.Services.Running() {
			return
		}
		if s.metrics != nil {
			s.metrics.markReady()
		}
		s.printStartupSummary()
	})

	signalCtx, stopWatching := context.WithCancel(ctx)
	signalsDone := make(chan struct{})
	defer func() {
		stopWatching()
		<-signalsDone
	}()
	go func() {
		defer close(signalsDone)
		for {
			select {
			case sig := <-sigc:
				s.handleSignal(sig)
			case <-signalCtx.Done():
				if ctx.Err() != nil {
					s.Shutdown()
				}
				return
			}
		}
	}()

	name := s.Config.String(config.ServerName)
	if s.Services.Running() {
		s.Services.Run()
	} else {
		s.out.line(">> " + name + " server Offline! No services available...")
		s.out.line("")
		s.Shutdown()
	}
	<-qdone
	return s.shutdownErr
}

func (s *Server) printStartupSummary() {
	var addresses []string
	for _, addr := range s.Services.Addrs() {
		addresses = append(addresses, addr.String())
	}
	slices.Sort(addresses)
	listeners := strings.Join(addresses, ", ")
	if listeners == "" {
		listeners = "none listening"
	}
	cfg := s.Config
	var extras []string
	if cfg.AuthModern().Bcrypt {
		extras = append(extras, "bcrypt")
	}
	if cfg.AutoLootEnabled() {
		extras = append(extras, "AutoLoot")
	}
	if cfg.Bool(config.EnableCast) {
		extras = append(extras, "Cast")
	}
	if s.metrics != nil {
		extras = append(extras, "Metrics")
	}
	shield := cfg.NetworkShield()
	optIn := cfg.NetworkShieldOptIn()
	if shield.MaxPacketsPerSecond > 0 || shield.MaxConnectionsPerIP > 0 || shield.MaxConnections > 0 ||
		optIn.LoginBlockSameProtocol || optIn.EnforceOutfitColorMax {
		extras = append(extras, "Anti-exploit")
	}
	if len(extras) == 0 {
		extras = append(extras, "none")
	}
	heap := [...]metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(heap[:])
	s.out.printf("\nListening: %s\nDatabase: %s | Map: %s\nBoot: %s | Go heap: %.1f MiB\nExtras: %s\n",
		listeners, s.DB.Engine(), cfg.String(config.MapName), time.Since(s.bootStarted).Round(time.Millisecond),
		float64(heap[0].Value.Uint64())/(1024*1024), strings.Join(extras, ", "))
	if s.sqliteAutoInitialized && cfg.Bool(config.AccountManager) {
		s.out.line("First run: Account Manager enabled (account 1, password 1)")
	}
	s.out.printf(">> %s server Online!\n\n", cfg.String(config.ServerName))
}

// Shutdown posts the orderly shutdown operation to the game queue.
func (s *Server) Shutdown() { s.Queue.Post(s.shutdown) }

func (s *Server) shutdown() {
	if s.shuttingDown { // idempotent while draining pending tasks
		return
	}
	s.shuttingDown = true
	s.metrics.markStopping()
	s.Status.SetState(world.GAMESTATE_SHUTDOWN)
	s.out.line("Preparing to shut down the server...")
	s.Game.StopAdmissions()
	s.Queue.Stop()
	s.Queue.PostCompletion(func() {
		s.out.line("Saving players and world data...")
		start := time.Now()
		s.Game.BeginShutdownPersistence(func(err error) {
			s.shutdownComplete(start, err)
		})
	})
}

func (s *Server) shutdownComplete(start time.Time, err error) {
	s.shutdownErr = err
	if err != nil {
		s.out.line("Preparing to shut down the server... failed.")
		s.out.line("> ERROR: " + s.shutdownErr.Error())
	} else {
		s.out.printf("Save completed in %s.\n", time.Since(start).Round(time.Millisecond))
		s.out.line("Preparing to shut down the server... done.")
	}
	if s.manager != nil {
		s.Game.SetPresenceObserver(nil)
		s.Game.SetChatObserver(nil)
		s.Logger.SetOutputHook(nil)
		s.manager.Shutdown()
	}
	if s.admin != nil {
		s.admin.Shutdown()
	}
	s.Services.Stop()
	s.Queue.Shutdown()
}

// Main runs the command line entry point and returns its process status.
func Main(args []string, stdin io.Reader, stdout io.Writer) (exitCode int) {
	return MainWithAfterStartupGC(args, stdin, stdout, nil)
}

// MainWithAfterStartupGC is Main with a hook that runs once, after the startup
// memory release and before the server accepts work. Commands that do not start
// the server never call it.
func MainWithAfterStartupGC(args []string, stdin io.Reader, stdout io.Writer, afterStartupGC func()) (exitCode int) {
	if stdout == nil {
		stdout = os.Stdout
	}
	rawStdout := stdout
	defer func() {
		if exitCode != 0 {
			pauseIfStandaloneConsole(stdin, rawStdout, isStandaloneConsole)
		}
	}()
	stdout, restore := cliOutput(stdout, slices.Contains(args, "--no-color"))
	defer restore()
	cli := parseArgs(args, stdout)
	if msg := admissionFlagProblem(runtime.GOOS, cli); msg != "" && cli.mode != cliExit {
		_, _ = fmt.Fprintln(stdout, "ERROR", msg)
		return 1
	}
	switch cli.mode {
	case cliExit:
		return 0
	case cliInvalid:
		if cli.fixCase {
			_, _ = fmt.Fprintln(stdout, "ERROR --fix-case requires --check and cannot be used with --init-sqlite.")
		} else {
			_, _ = fmt.Fprintln(stdout, "ERROR --check and --init-sqlite must be run separately.")
		}
		return 1
	case cliCheck, cliInitSQLite:
		if cli.fixCase {
			if !caseFixTerminal(stdin, rawStdout) {
				_, _ = fmt.Fprintln(stdout, "ERROR --check --fix-case requires an interactive Linux terminal.")
				return 1
			}
			return preflightFixCase(context.Background(), cli.Overrides, stdin, stdout)
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if cli.mode == cliCheck {
			return PreflightCheck(ctx, cli.Overrides, stdout)
		}
		path, err := sqliteInitPath(cli.sqliteFile, cli.ConfigFile)
		if err != nil {
			_, _ = fmt.Fprintln(stdout, "ERROR", configProblem(err))
			return 1
		}
		if err := initSQLite(ctx, path); err != nil {
			_, _ = fmt.Fprintln(stdout, "ERROR", err)
			return 1
		}
		if _, err := fmt.Fprintf(stdout, "Created SQLite database %q.\n", path); err != nil {
			return 1
		}
		return 0
	}
	s, err := Boot(Options{
		Overrides:     cli.Overrides,
		Stdin:         stdin,
		Stdout:        stdout,
		ForceLoopback: os.Getenv("TFS_FORCE_LOOPBACK") == "1",

		AdmissionControlSocket: cli.admissionSocket,
	})
	if err != nil || s.runWithAfterStartupGC(context.Background(), afterStartupGC) != nil {
		return 1
	}
	return 0
}
