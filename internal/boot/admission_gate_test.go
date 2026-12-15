// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/server/servertest"
	"github.com/bitebait/otz/internal/world"
)

const gateBoot = "boot-a"

// newGateGame runs a queue whose game has the closed fence on and a fixed clock.
func newGateGame(t *testing.T) (*dispatch.Queue, *world.Game, admissionGate) {
	t.Helper()
	q := dispatch.New(dispatch.Options{})
	g := world.NewGame(nil, nil)
	fixed := time.Unix(1_700_000_000, 0).UTC()
	q.Initialize(func() {
		g.Attach(q)
		if err := g.EnableAdmissionBarrier(gateBoot, func() time.Time { return fixed }); err != nil {
			t.Fatal(err)
		}
	})
	done := make(chan struct{})
	go func() { defer close(done); q.Run() }()
	t.Cleanup(func() { q.Shutdown(); <-done })
	return q, g, admissionGate{queue: q, game: g}
}

// gateOnQueue runs fn on the game queue and waits for it.
func gateOnQueue(t *testing.T, q *dispatch.Queue, fn func()) {
	t.Helper()
	done := make(chan struct{})
	if !q.Post(func() { defer close(done); fn() }) {
		t.Fatal("queue refused the task")
	}
	waitClosed(t, done, "queue task")
}

func waitClosed(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(servertest.FailureWait(t)):
		t.Fatalf("%s did not finish", what)
	}
}

func TestParseArgsAdmissionControlSocket(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		set  bool
		path string
	}{
		{name: "absent", args: []string{"--closed"}},
		{name: "equals", args: []string{"--admission-control-socket=/run/otz/c.sock"}, set: true, path: "/run/otz/c.sock"},
		{name: "separate", args: []string{"--admission-control-socket", "/run/otz/c.sock", "--closed"}, set: true, path: "/run/otz/c.sock"},
		{name: "keeps equals in path", args: []string{"--admission-control-socket=/run/a=b/c.sock"}, set: true, path: "/run/a=b/c.sock"},
		{name: "last wins", args: []string{"--admission-control-socket=/a/x", "--admission-control-socket", "/b/y"}, set: true, path: "/b/y"},
		{name: "empty value", args: []string{"--admission-control-socket="}, set: true},
		{name: "missing value", args: []string{"--admission-control-socket", "--closed"}, set: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cli := parseArgs(tc.args, io.Discard)
			if cli.admissionSet != tc.set || cli.admissionSocket != tc.path || cli.mode != cliServe {
				t.Fatalf("cli = %+v", cli)
			}
			ov, _ := ParseArgs(tc.args, io.Discard)
			if ov.IP != "" || ov.RunFile != "" || ov.OutputLog != "" {
				t.Fatalf("overrides leaked the socket path: %+v", ov)
			}
		})
	}
}

func TestAdmissionFlagProblem(t *testing.T) {
	for _, tc := range []struct {
		name string
		goos string
		cli  cliArgs
		want string
	}{
		{"flag absent", "windows", cliArgs{}, ""},
		{"linux absolute", "linux", cliArgs{admissionSet: true, admissionSocket: "/run/otz/c.sock"}, ""},
		{"linux root socket", "linux", cliArgs{admissionSet: true, admissionSocket: "/c.sock"}, ""},
		{"windows refuses", "windows", cliArgs{admissionSet: true, admissionSocket: "/run/otz/c.sock"}, "only on Linux"},
		{"macos refuses", "darwin", cliArgs{admissionSet: true, admissionSocket: "/run/otz/c.sock"}, "only on Linux"},
		{"linux relative", "linux", cliArgs{admissionSet: true, admissionSocket: "c.sock"}, "absolute path"},
		{"linux relative subdir", "linux", cliArgs{admissionSet: true, admissionSocket: "./run/otz/c.sock"}, "absolute path"},
		{"linux windows drive path", "linux", cliArgs{admissionSet: true, admissionSocket: `C:\run\otz\c.sock`}, "absolute path"},
		{"linux unc path", "linux", cliArgs{admissionSet: true, admissionSocket: `\\server\share\c.sock`}, "absolute path"},
		{"linux empty", "linux", cliArgs{admissionSet: true}, "absolute path"},
		{"check mode", "linux", cliArgs{mode: cliCheck, admissionSet: true, admissionSocket: "/run/otz/c.sock"}, "only when the server runs"},
		{"init sqlite mode", "linux", cliArgs{mode: cliInitSQLite, admissionSet: true, admissionSocket: "/run/otz/c.sock"}, "only when the server runs"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := admissionFlagProblem(tc.goos, tc.cli)
			if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
				t.Fatalf("problem = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestMainRefusesAdmissionSocketBeforeBoot(t *testing.T) {
	for _, args := range [][]string{
		{"--admission-control-socket=relative.sock"},
		{"--check", "--admission-control-socket=/run/otz/c.sock"},
	} {
		var out strings.Builder
		if code := Main(args, strings.NewReader(""), &out); code != 1 || !strings.HasPrefix(out.String(), "ERROR --admission-control-socket") {
			t.Fatalf("%v: code=%d out=%q", args, code, out.String())
		}
	}
}

func TestAdmissionServiceMapping(t *testing.T) {
	for _, tc := range []struct {
		name  string
		class server.AdmissionClass
		want  world.AdmissionService
	}{
		{"unspecified", server.AdmissionUnspecified, world.AdmissionUnclassified},
		{"exempt", server.AdmissionExempt, world.AdmissionList},
		{"login", server.AdmissionLogin, world.AdmissionLogin},
		{"game", server.AdmissionGame, world.AdmissionGame},
		{"manager", server.AdmissionManager, world.AdmissionUnclassified},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := admissionService(tc.class); got != tc.want {
				t.Fatalf("service = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestAdmissionGateFinishOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name    string
		outcome server.AdmissionOutcome
		drain   string
	}{
		{"no effect", server.AdmissionOutcome{}, world.AdmissionDrainDrained},
		{"committed", server.AdmissionOutcome{Committed: true, Persistent: true}, world.AdmissionDrainDrained},
		{"unfinished save", server.AdmissionOutcome{Persistent: true}, world.AdmissionDrainFailed},
		{"indeterminate", server.AdmissionOutcome{Indeterminate: true}, world.AdmissionDrainFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, gate := newGateGame(t)
			id, err := gate.OpenTicket(false)
			if err != nil || id == 0 {
				t.Fatalf("open: %d %v", id, err)
			}
			if st := gate.Apply(server.AdmissionCommand{Op: "state"}); st.PublicDrain != world.AdmissionDrainPending {
				t.Fatalf("open ticket must hold the drain: %+v", st)
			}
			if err := gate.Finish(id, tc.outcome); err != nil {
				t.Fatal(err)
			}
			if st := gate.Apply(server.AdmissionCommand{Op: "state"}); !st.OK || st.PublicDrain != tc.drain {
				t.Fatalf("drain = %+v, want %s", st, tc.drain)
			}
		})
	}
}

func TestAdmissionGateTicketsStayUnboundUntilBind(t *testing.T) {
	_, _, gate := newGateGame(t)
	id, err := gate.OpenTicket(false)
	if err != nil {
		t.Fatal(err)
	}
	if gate.Current(id) || gate.Published(id) {
		t.Fatal("a ticket opened while the fence is closed must not be current or published")
	}
	if gate.Current(id + 1) {
		t.Fatal("an unknown id is current")
	}
	if err := gate.Classify(id, server.AdmissionManager); err != nil {
		t.Fatalf("manager class must not fail a live ticket: %v", err)
	}
	if err := gate.Classify(id+1, server.AdmissionLogin); err == nil {
		t.Fatal("classifying an unknown id succeeded")
	}
}

func TestEnableAdmissionControlOffLeavesFenceOff(t *testing.T) {
	q, g, _ := newGateGame(t)
	// A game with no fence has no gate: the opt-in off path never builds one.
	plain := world.NewGame(nil, nil)
	s := &Server{Queue: q, Game: plain}
	gateOnQueue(t, q, func() {
		if err := s.enableAdmissionControl(nil); err != nil {
			t.Errorf("empty path: %v", err)
		}
		if st := plain.ApplyAdmissionControl(world.AdmissionControl{Op: "state"}); st.Err == nil {
			t.Error("fence is on without the flag")
		}
		if st := g.ApplyAdmissionControl(world.AdmissionControl{Op: "state"}); st.Err != nil {
			t.Errorf("fixture game: %v", st.Err)
		}
	})
}

func TestAdmissionGateAfterShutdownFailsClosed(t *testing.T) {
	q, _, gate := newGateGame(t)
	id, err := gate.OpenTicket(false)
	if err != nil {
		t.Fatal(err)
	}
	q.Shutdown()
	got := make(chan error, 1)
	go func() { got <- gate.Finish(id, server.AdmissionOutcome{}) }()
	select {
	case err := <-got:
		if !errors.Is(err, errAdmissionQueueClosed) {
			t.Fatalf("finish after shutdown: %v", err)
		}
	case <-time.After(servertest.FailureWait(t)):
		t.Fatal("finish waited on a closed queue")
	}
	if gate.Current(id) || gate.Published(id) {
		t.Fatal("a closed queue reported a current ticket")
	}
}
