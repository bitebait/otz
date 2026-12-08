// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

type admissionTestStore struct {
	image   func(context.Context, persist.AdmissionRequest, bool) (persist.PlayerRecord, bool, error)
	policy  func(context.Context, persist.AdmissionPolicyQuery) (persist.AdmissionPolicy, error)
	resolve func(context.Context, uint32, string) (persist.AdmissionRequest, bool, error)
}

func (s admissionTestStore) PreloadAdmission(ctx context.Context, req persist.AdmissionRequest) (persist.PlayerRecord, bool, error) {
	return s.image(ctx, req, true)
}

func (s admissionTestStore) LoadAdmission(ctx context.Context, req persist.AdmissionRequest) (persist.PlayerRecord, bool, error) {
	return s.image(ctx, req, false)
}

func (s admissionTestStore) ReadAdmissionPolicy(ctx context.Context, q persist.AdmissionPolicyQuery) (persist.AdmissionPolicy, error) {
	if s.policy == nil {
		return persist.AdmissionPolicy{}, nil
	}
	return s.policy(ctx, q)
}

func (s admissionTestStore) ResolveAdmission(ctx context.Context, account uint32, name string) (persist.AdmissionRequest, bool, error) {
	if s.resolve != nil {
		return s.resolve(ctx, account, name)
	}
	var guid uint32
	switch name {
	case "Alice", "Account Manager":
		guid = 1
	case "Bob":
		guid = 2
	}
	return persist.AdmissionRequest{GUID: guid, AccountID: account, Name: name}, guid != 0, nil
}

type admissionTestClient struct {
	*recClient
	closing atomic.Bool
}

func (c *admissionTestClient) Closing() bool { return c.closing.Load() }
func (c *admissionTestClient) SendWaitingList(slot uint32, retry uint8) {
	c.rec("wait:%d:%d", slot, retry)
}

func enableTestAdmission(s *scenario, store admissionTestStore, workers, pending int, epoch func() uint64) {
	s.t.Helper()
	s.must(func() {
		s.g.SetAdmission(AdmissionConfig{Reader: store, Resolve: store, Policy: store, Workers: workers, Pending: pending, LuaEpoch: epoch})
	})
	s.t.Cleanup(func() {
		s.must(s.g.StopAdmissions)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := s.g.DrainAdmissions(ctx); err != nil {
			s.t.Error(err)
		}
	})
}

func enqueueTestLogin(s *scenario, ctx context.Context, id persist.AdmissionRequest, name string) *admissionTestClient {
	s.t.Helper()
	client := &admissionTestClient{recClient: &recClient{name: name}}
	s.must(func() {
		s.g.Login(LoginRequest{Name: name, AccountID: id.AccountID, Identity: id, Ctx: ctx, IP: 0x0100007f}, client)
	})
	return client
}

// manualDeadline stays open until trip, then reports DeadlineExceeded.
// The test chooses the moment, so the case does not wait on a wall clock.
type manualDeadline struct {
	context.Context
	done chan struct{}
	once sync.Once
}

func (d *manualDeadline) Done() <-chan struct{} { return d.done }

func (d *manualDeadline) Err() error {
	select {
	case <-d.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

func (d *manualDeadline) Deadline() (time.Time, bool) { return time.Time{}, false }

func newManualDeadline() (context.Context, context.CancelFunc) {
	d := &manualDeadline{Context: context.Background(), done: make(chan struct{})}
	return d, func() { d.once.Do(func() { close(d.done) }) }
}

func waitAdmissionTestSignal(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatal("admission phase did not finish")
	}
}

func TestAdmissionCancelDuringIdentityRead(t *testing.T) {
	s := newScenario(t, "")
	entered, released := make(chan struct{}), make(chan struct{})
	enableTestAdmission(s, admissionTestStore{
		resolve: func(ctx context.Context, _ uint32, _ string) (persist.AdmissionRequest, bool, error) {
			close(entered)
			<-ctx.Done()
			close(released)
			return persist.AdmissionRequest{}, false, ctx.Err()
		},
		image: func(context.Context, persist.AdmissionRequest, bool) (persist.PlayerRecord, bool, error) {
			t.Error("canceled identity read entered preload")
			return persist.PlayerRecord{}, false, nil
		},
	}, 1, 1, nil)
	client := enqueueTestLogin(s, nil, persist.AdmissionRequest{AccountID: 10}, "Alice")
	waitAdmissionTestSignal(t, entered)
	s.must(func() { s.g.CancelLogin(client) })
	waitAdmissionTestSignal(t, released)
	s.waitFor("identity worker released", 3*time.Second, func() bool {
		var idle bool
		s.must(func() {
			q := s.g.admissions
			idle = q.occupied == 0 && q.free == 1 && len(q.pending) == 0 && q.slots == 0
		})
		return idle
	})
	mustEq(t, "no transport events", len(client.events()), 0)
	s.must(func() {
		mustEq(t, "no Lua login", len(s.scripts.logins), 0)
		mustEq(t, "no online player", len(s.g.playerOrder), 0)
	})
}

func TestAdmissionResolvesAliasesInOrder(t *testing.T) {
	for _, firstResolvesFirst := range []bool{false, true} {
		name := "later identity returns first"
		if firstResolvesFirst {
			name = "earlier login publishes first"
		}
		t.Run(name, func(t *testing.T) {
			s := newScenario(t, "allowClones = 1\nreplaceKickOnLogin = true\n")
			id := persist.AdmissionRequest{GUID: 1, AccountID: 10, Name: "Alice"}
			firstEntered, secondEntered := make(chan struct{}), make(chan struct{})
			release := make(chan struct{})
			var preloads, loads atomic.Int32
			enableTestAdmission(s, admissionTestStore{
				resolve: func(ctx context.Context, _ uint32, name string) (persist.AdmissionRequest, bool, error) {
					switch name {
					case "aLiCe":
						close(firstEntered)
					case "ALICE":
						close(secondEntered)
					}
					if name == "aLiCe" && !firstResolvesFirst || name == "ALICE" && firstResolvesFirst {
						select {
						case <-release:
						case <-ctx.Done():
							return persist.AdmissionRequest{}, false, ctx.Err()
						}
					}
					return id, true, nil
				},
				image: func(_ context.Context, req persist.AdmissionRequest, preload bool) (persist.PlayerRecord, bool, error) {
					if preload {
						preloads.Add(1)
					} else {
						loads.Add(1)
					}
					rec := s.record(req.GUID, position.New(110, 105, 7))
					rec.SaveDisabled = true
					return rec, true, nil
				},
			}, 2, 128, nil)
			req := persist.AdmissionRequest{AccountID: id.AccountID}
			first := enqueueTestLogin(s, nil, req, "aLiCe")
			waitAdmissionTestSignal(t, firstEntered)
			second := enqueueTestLogin(s, nil, req, "ALICE")
			waitAdmissionTestSignal(t, secondEntered)
			if firstResolvesFirst {
				s.waitFor("earlier login accepted", 3*time.Second, func() bool { return first.has("accept:") })
			} else {
				waitAdmissionResult(s, second)
			}
			close(release)
			s.waitFor("duplicate resolved", 3*time.Second, func() bool { return second.has(loginDuplicate) })
			s.waitFor("earlier login accepted", 3*time.Second, func() bool { return first.has("accept:") })
			mustEq(t, "duplicate refusal", second.events(), []string{"disconnectClient:0x14:" + loginDuplicate})
			mustEq(t, "parallel preloads", preloads.Load(), 2)
			mustEq(t, "single load", loads.Load(), 1)
			s.must(func() { mustEq(t, "only original login ran Lua", s.scripts.logins, []string{"Alice"}) })
		})
	}
}

func waitAdmissionResult(s *scenario, client *admissionTestClient) {
	s.t.Helper()
	s.waitFor("read reached dispatcher", 3*time.Second, func() bool {
		var ready bool
		s.must(func() {
			a := s.g.admissions.pending[client]
			ready = a != nil && a.result != nil
		})
		return ready
	})
}

func TestAdmissionFusedPreloadInvalidatesOnGUIDWrite(t *testing.T) {
	s := newScenario(t, "")
	id := persist.AdmissionRequest{GUID: 1, AccountID: 10, Name: "Alice"}
	entered, release := make(chan struct{}), make(chan struct{})
	var resolves, preloads, loads atomic.Int32
	store := admissionTestStore{
		resolve: func(context.Context, uint32, string) (persist.AdmissionRequest, bool, error) {
			resolves.Add(1)
			return id, true, nil
		},
		image: func(ctx context.Context, req persist.AdmissionRequest, preload bool) (persist.PlayerRecord, bool, error) {
			if !preload {
				loads.Add(1)
			} else if preloads.Add(1) == 1 {
				close(entered)
				select {
				case <-release:
				case <-ctx.Done():
					return persist.PlayerRecord{}, false, ctx.Err()
				}
			}
			return s.record(req.GUID, position.New(110, 105, 7)), true, nil
		},
	}
	enableTestAdmission(s, store, 1, 128, nil)
	client := enqueueTestLogin(s, nil, persist.AdmissionRequest{AccountID: id.AccountID}, id.Name)
	waitAdmissionTestSignal(t, entered)
	s.must(func() {
		a := s.g.admissions.pending[client]
		mustEq(t, "queue has not resolved the GUID yet", a.req.Identity.GUID, 0)
		s.g.admissionWrote(id.GUID)
	})
	close(release)
	s.waitFor("fresh login", 3*time.Second, func() bool { return client.has("accept:") })
	mustEq(t, "resolve count", resolves.Load(), 2)
	mustEq(t, "preload count", preloads.Load(), 2)
	mustEq(t, "load count", loads.Load(), 1)
	s.must(func() { mustEq(t, "pruned GUID writes", len(s.g.admissions.guidWrites), 0) })
}

func TestAdmissionKnownAliasPreloadsBehindUnresolvedGUID(t *testing.T) {
	s := newScenario(t, "allowClones = 1\nreplaceKickOnLogin = true\n")
	id := persist.AdmissionRequest{GUID: 1, AccountID: 10, Name: "Alice"}
	entered, release, laterPreload := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var preloads, loads atomic.Int32
	store := admissionTestStore{
		resolve: func(ctx context.Context, _ uint32, _ string) (persist.AdmissionRequest, bool, error) {
			close(entered)
			select {
			case <-release:
				return id, true, nil
			case <-ctx.Done():
				return persist.AdmissionRequest{}, false, ctx.Err()
			}
		},
		image: func(_ context.Context, req persist.AdmissionRequest, preload bool) (persist.PlayerRecord, bool, error) {
			if !preload {
				loads.Add(1)
			} else if preloads.Add(1) == 1 {
				close(laterPreload)
			}
			return s.record(req.GUID, position.New(110, 105, 7)), true, nil
		},
	}
	enableTestAdmission(s, store, 2, 128, nil)
	first := enqueueTestLogin(s, nil, persist.AdmissionRequest{AccountID: id.AccountID}, "aLiCe")
	waitAdmissionTestSignal(t, entered)
	second := enqueueTestLogin(s, nil, id, "ALICE")
	waitAdmissionTestSignal(t, laterPreload)
	waitAdmissionResult(s, second)
	mustEq(t, "no acceptance ahead of unresolved attempt", len(second.events()), 0)
	close(release)
	s.waitFor("later alias rejected", 3*time.Second, func() bool { return second.has(loginDuplicate) })
	s.waitFor("first alias admitted", 3*time.Second, func() bool { return first.has("accept:") })
	mustEq(t, "full loads", loads.Load(), 1)
	s.must(func() { mustEq(t, "only first login ran Lua", s.scripts.logins, []string{id.Name}) })
}

func TestAdmissionDispatcherWaitlistAndGUID(t *testing.T) {
	s := newScenario(t, "maxPlayers = 1\nallowClones = 1\n")
	alice := persist.AdmissionRequest{GUID: 1, AccountID: 10, Name: "Alice"}
	bob := persist.AdmissionRequest{GUID: 2, AccountID: 20, Name: "Bob"}
	entered, release := make(chan struct{}), make(chan struct{})
	store := admissionTestStore{image: func(ctx context.Context, id persist.AdmissionRequest, preload bool) (persist.PlayerRecord, bool, error) {
		if !preload && id == alice {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
				return persist.PlayerRecord{}, false, ctx.Err()
			}
		}
		if !preload && id == bob {
			t.Error("waitlisted character reached full load")
		}
		rec := s.record(id.GUID, position.New(110, 105, 7))
		rec.SaveDisabled = true
		return rec, true, nil
	}}
	enableTestAdmission(s, store, 2, 128, nil)
	first := enqueueTestLogin(s, nil, alice, "Alice")
	waitAdmissionTestSignal(t, entered)
	s.must(func() {
		if len(s.g.playerOrder) != 0 || s.g.admissions.slots != 1 || len(s.scripts.logins) != 0 {
			t.Error("full load blocked after player creation or without a reserved slot")
		}
	})
	duplicate := enqueueTestLogin(s, nil, alice, "aLiCe")
	mustEq(t, "duplicate refusal", duplicate.events(), []string{"disconnectClient:0x14:" + loginDuplicate})
	waiting := enqueueTestLogin(s, nil, bob, "Bob")
	s.waitFor("waitlist", 3*time.Second, func() bool { return waiting.has("wait:1:5") })
	close(release)
	s.waitFor("placement", 3*time.Second, func() bool { return first.has("accept:false") })
	s.must(func() {
		mustEq(t, "online", len(s.g.playerOrder), 1)
		mustEq(t, "reserved slots", s.g.admissions.slots, 0)
		mustEq(t, "Lua logins", s.scripts.logins, []string{"Alice"})
	})
}

func TestAdmissionWriterInvalidatesBeforePlacement(t *testing.T) {
	for _, key := range []string{"guid", "account", "lua"} {
		t.Run(key, func(t *testing.T) {
			s := newScenario(t, "")
			id := persist.AdmissionRequest{GUID: 1, AccountID: 10, Name: "Alice"}
			entered, release := make(chan struct{}), make(chan struct{})
			var loads, preloads atomic.Int32
			var epoch atomic.Uint64
			store := admissionTestStore{image: func(ctx context.Context, id persist.AdmissionRequest, preload bool) (persist.PlayerRecord, bool, error) {
				rec := s.record(id.GUID, position.New(110, 105, 7))
				switch {
				case preload:
					preloads.Add(1)
				case loads.Add(1) == 1:
					rec.Balance = 999
					close(entered)
					select {
					case <-release:
					case <-ctx.Done():
						return persist.PlayerRecord{}, false, ctx.Err()
					}
				default:
					rec.Balance = 100
				}
				return rec, true, nil
			}}
			enableTestAdmission(s, store, 1, 128, epoch.Load)
			client := enqueueTestLogin(s, nil, id, id.Name)
			waitAdmissionTestSignal(t, entered)
			s.must(func() {
				switch key {
				case "guid":
					s.g.admissionWrote(id.GUID)
				case "account":
					s.g.admissionWroteAccount(id.AccountID)
				case "lua":
					epoch.Add(1)
				}
			})
			close(release)
			s.waitFor("fresh placement", 3*time.Second, func() bool { return client.has("accept:false") })
			s.must(func() {
				mustEq(t, "balance from fresh load", s.g.playerByGUID(id.GUID).rec.Balance, 100)
				mustEq(t, "Lua logins", s.scripts.logins, []string{id.Name})
			})
			mustEq(t, "preload count", preloads.Load(), 2)
			mustEq(t, "load count", loads.Load(), 2)
		})
	}
}

func TestAdmissionCancelDeadlineMaintenanceAndDrain(t *testing.T) {
	for _, reason := range []string{"cancel", "close", "deadline", "maintenance", "shutdown"} {
		t.Run(reason, func(t *testing.T) {
			s := newScenario(t, "")
			id := persist.AdmissionRequest{GUID: 1, AccountID: 10, Name: "Alice"}
			entered, resourceReleased := make(chan struct{}), make(chan struct{})
			store := admissionTestStore{image: func(ctx context.Context, _ persist.AdmissionRequest, _ bool) (persist.PlayerRecord, bool, error) {
				close(entered)
				<-ctx.Done()
				close(resourceReleased)
				return persist.PlayerRecord{}, false, ctx.Err()
			}}
			enableTestAdmission(s, store, 1, 1, nil)
			ctx, cancel := context.WithCancel(context.Background())
			if reason == "deadline" {
				cancel()
				ctx, cancel = newManualDeadline()
			}
			defer cancel()
			client := enqueueTestLogin(s, ctx, id, id.Name)
			waitAdmissionTestSignal(t, entered)
			duplicate := enqueueTestLogin(s, nil, id, "ALICE")
			mustEq(t, "duplicate at pending limit", duplicate.events(), []string{"disconnectClient:0x14:" + loginDuplicate})
			saturated := enqueueTestLogin(s, nil, persist.AdmissionRequest{GUID: 2, AccountID: 11, Name: "Bob"}, "Bob")
			mustEq(t, "queue saturation", saturated.events(), []string{"disconnectClient:0x14:" + loginNotLoaded})
			s.must(func() {
				switch reason {
				case "cancel":
					s.g.CancelLogin(client)
				case "deadline":
					cancel()
				case "close":
					client.closing.Store(true)
					cancel()
				case "maintenance":
					s.g.putState(GAMESTATE_MAINTAIN)
					s.g.putState(GAMESTATE_NORMAL)
				case "shutdown":
					s.g.StopAdmissions()
				}
			})
			waitAdmissionTestSignal(t, resourceReleased)
			s.waitFor("released admission", 3*time.Second, func() bool {
				var empty bool
				s.must(func() { empty = s.g.admissions.occupied == 0 })
				return empty
			})
			var want []string
			switch reason {
			case "deadline":
				want = []string{"disconnectClient:0x14:" + loginNotLoaded}
			case "maintenance":
				want = []string{"disconnectClient:0x14:" + loginMaintenance}
			case "shutdown":
				want = []string{"disconnect"}
			}
			mustEq(t, "transport events", client.events(), want)
			s.must(func() {
				q := s.g.admissions
				if len(q.pending) != 0 || q.slots != 0 || len(s.g.playerOrder) != 0 || len(s.scripts.logins) != 0 || s.scripts.uniqueAdds != 0 {
					t.Error("canceled admission retained state or entered placement")
				}
			})
		})
	}
}

func TestAdmissionReconnectRevalidatesAfterReplacementDelay(t *testing.T) {
	s := newScenario(t, "replaceKickOnLogin = true\n")
	id := persist.AdmissionRequest{GUID: 1, AccountID: 10, Name: "Alice"}
	rec := s.record(id.GUID, position.New(110, 105, 7))
	s.store.add(id.Name, rec)
	old := s.login(id.Name, id.AccountID)
	var blocked atomic.Bool
	store := admissionTestStore{
		image: func(context.Context, persist.AdmissionRequest, bool) (persist.PlayerRecord, bool, error) {
			t.Error("reconnect loaded an image from disk")
			return persist.PlayerRecord{}, false, errors.ErrUnsupported
		},
		resolve: func(context.Context, uint32, string) (persist.AdmissionRequest, bool, error) { return id, true, nil },
		policy: func(_ context.Context, query persist.AdmissionPolicyQuery) (persist.AdmissionPolicy, error) {
			if query.Character != id || query.AuthAccountID != id.AccountID || query.IP != 0x0100007f || query.IPMask != persist.MaskAll {
				t.Errorf("policy query = %+v", query)
			}
			return persist.AdmissionPolicy{IPBanned: blocked.Load()}, nil
		},
	}
	enableTestAdmission(s, store, 1, 128, nil)
	replacement := enqueueTestLogin(s, nil, id, "ALICE")
	s.waitFor("old connection disconnect", 3*time.Second, func() bool { return old.has("disconnect") })
	s.must(func() {
		s.g.ClientDetached(old.accepted, old)
		blocked.Store(true)
	})
	duplicate := enqueueTestLogin(s, nil, id, "Alice")
	mustEq(t, "second replacement", duplicate.events(), []string{"disconnectClient:0x14:" + loginDuplicate})
	s.waitFor("IP ban after reconnect delay", 3*time.Second, func() bool { return replacement.has(loginIPBan) })
	blocked.Store(false)
	reattach := enqueueTestLogin(s, nil, id, "Alice")
	s.waitFor("reattach without reload", 3*time.Second, func() bool { return reattach.has("accept:false") })
	s.must(func() {
		s.g.ClientDetached(old.accepted, old)
		p := s.g.playerByGUID(id.GUID)
		if p.client != reattach || p.id != old.accepted || p.pendingReconnects != 0 || p.isConnecting {
			t.Error("reattach replaced the player or an old detach cleared the new session")
		}
		mustEq(t, "Lua logins", s.scripts.logins, []string{id.Name})
	})
}

func TestAdmissionAccountAndManagerProfiles(t *testing.T) {
	for _, mode := range []string{"one per account", "multiple allowed by flag", "multiple allowed by config", "shared manager template", "manager template with assets"} {
		t.Run(mode, func(t *testing.T) {
			config := "onePlayerOnlinePerAccount = true\naccountManager = true\n"
			if mode == "multiple allowed by config" {
				config = "onePlayerOnlinePerAccount = false\n"
			}
			withAssets := mode == "manager template with assets"
			if withAssets {
				config += "maxPlayers = 2\n"
			}
			s := newScenario(t, config)
			first := persist.AdmissionRequest{GUID: 1, AccountID: 10, Name: "Alice"}
			second := persist.AdmissionRequest{GUID: 2, AccountID: 10, Name: "Bob"}
			manager := strings.Contains(mode, "manager")
			if manager {
				first = persist.AdmissionRequest{GUID: 1, AccountID: 70, Name: "Account Manager"}
				second = first
			}
			entered, release := make(chan struct{}), make(chan struct{})
			var firstLoad atomic.Bool
			store := admissionTestStore{
				resolve: func(_ context.Context, account uint32, name string) (persist.AdmissionRequest, bool, error) {
					if account != persist.AnyAccount {
						t.Errorf("template resolver account = %d, want %d", account, persist.AnyAccount)
					}
					return first, name == first.Name, nil
				},
				image: func(ctx context.Context, id persist.AdmissionRequest, preload bool) (persist.PlayerRecord, bool, error) {
					if withAssets && id == first && !preload && firstLoad.CompareAndSwap(false, true) {
						close(entered)
						select {
						case <-release:
						case <-ctx.Done():
							return persist.PlayerRecord{}, false, ctx.Err()
						}
					}
					rec := s.record(id.GUID, position.New(110+uint16(id.GUID), 105, 7))
					rec.AccountID, rec.SaveDisabled = id.AccountID, id.Name == "Account Manager"
					if withAssets && id == first {
						rec.Balance = 100
					}
					return rec, true, nil
				},
				policy: func(_ context.Context, q persist.AdmissionPolicyQuery) (persist.AdmissionPolicy, error) {
					if q.Character.Name == "Account Manager" && (q.Character.AccountID != 70 || q.AuthAccountID == 70) {
						t.Errorf("template policy used the wrong account: %+v", q)
					}
					return persist.AdmissionPolicy{CanLoginMulti: mode == "multiple allowed by flag"}, nil
				},
			}
			enableTestAdmission(s, store, 2, 128, nil)
			clients := []*admissionTestClient{{recClient: &recClient{}}, {recClient: &recClient{}}}
			for i, id := range []persist.AdmissionRequest{first, second} {
				req := LoginRequest{Name: id.Name, Identity: id, AccountID: id.AccountID}
				if manager {
					req.Mode, req.AccountID = LoginManager, uint32(20+i)
					if withAssets {
						req.Identity = persist.AdmissionRequest{}
					}
				}
				s.must(func() { s.g.Login(req, clients[i]) })
				if withAssets && i == 0 {
					waitAdmissionTestSignal(t, entered)
				}
			}
			if withAssets {
				s.waitFor("second preload reached dispatcher", 3*time.Second, func() bool {
					var ready bool
					s.must(func() {
						a := s.g.admissions.pending[clients[1]]
						ready = a != nil && (a.result != nil || a.admitted)
					})
					return ready
				})
				bob := persist.AdmissionRequest{GUID: 2, AccountID: 30, Name: "Bob"}
				third := enqueueTestLogin(s, nil, bob, bob.Name)
				s.waitFor("third preload reached dispatcher", 3*time.Second, func() bool {
					var ready bool
					s.must(func() {
						a := s.g.admissions.pending[third]
						ready = a == nil || a.result != nil
					})
					return ready
				})
				close(release)
				s.waitFor("third placement or refusal", 3*time.Second, func() bool {
					return third.has("accept:") || third.has("wait:") || third.has("disconnect")
				})
				if !third.has("accept:") || third.has("wait:") {
					t.Errorf("third login events = %v, want acceptance without a waiting list", third.events())
				}
			}
			s.waitFor("first placement", 3*time.Second, func() bool { return clients[0].has("accept:") })
			terminal := "accept:"
			if mode == "one per account" {
				terminal = loginSameAccount
			} else if withAssets {
				terminal = loginDuplicate
			}
			s.waitFor(terminal, 3*time.Second, func() bool { return clients[1].has(terminal) })
			if withAssets {
				mustEq(t, "duplicate refusal", clients[1].events(), []string{"disconnectClient:0x14:" + loginDuplicate})
			}
		})
	}
}

func TestAdmissionWaitsForRentPublicationAndLuaTransaction(t *testing.T) {
	s := newScenario(t, "")
	id := persist.AdmissionRequest{GUID: 1, AccountID: 10, Name: "Alice"}
	var luaBusy atomic.Bool
	luaBusy.Store(true)
	var published atomic.Bool
	store := admissionTestStore{image: func(_ context.Context, _ persist.AdmissionRequest, _ bool) (persist.PlayerRecord, bool, error) {
		if luaBusy.Load() || !published.Load() {
			t.Error("SQL started before the preceding writer released its turn")
		}
		return s.record(id.GUID, position.New(110, 105, 7)), true, nil
	}}
	enableTestAdmission(s, store, 1, 128, nil)
	job := &saveJob{done: make(chan struct{}), result: persist.WorldSaveResult{Outcome: persist.WorldSaveCommitted}}
	round := &rentRound{commit: &rentCommit{
		job: job, players: map[uint32]string{id.GUID: id.Name},
		publish: func() error { published.Store(true); return nil }, finish: func(error) {},
	}}
	s.must(func() {
		s.g.saves.rentRound = round
		s.g.saves.active.Store(job)
		s.g.saves.luaBusy = luaBusy.Load
	})
	client := enqueueTestLogin(s, nil, id, "ALICE")
	s.must(func() {
		mustEq(t, "free workers during rent", s.g.admissions.free, 1)
		close(job.done)
		s.g.finishRentCommit(round)
		s.g.saves.rentRound = nil
	})
	s.must(func() {
		mustEq(t, "free workers during Lua transaction", s.g.admissions.free, 1)
		luaBusy.Store(false)
		s.g.LuaPersistenceReleased()
	})
	s.waitFor("placement after writers", 3*time.Second, func() bool { return client.has("accept:false") })
}

func TestAdmissionRevalidatesPolicyAfterFullRead(t *testing.T) {
	for _, rejection := range []struct{ mode, want string }{
		{"IP ban", loginIPBan}, {"name lock", "Your character has been namelocked."},
		{"SQL error", loginNotLoaded}, {"identity changed", loginNotLoaded},
		{"closed state", "Gameworld is currently closed, please come back later."},
	} {
		t.Run(rejection.mode, func(t *testing.T) {
			s := newScenario(t, "namelockManager = false\n")
			id := persist.AdmissionRequest{GUID: 1, AccountID: 10, Name: "Alice"}
			entered, release := make(chan struct{}), make(chan struct{})
			var fullRead atomic.Bool
			store := admissionTestStore{
				image: func(ctx context.Context, _ persist.AdmissionRequest, preload bool) (persist.PlayerRecord, bool, error) {
					if !preload {
						close(entered)
						select {
						case <-release:
						case <-ctx.Done():
							return persist.PlayerRecord{}, false, ctx.Err()
						}
						fullRead.Store(true)
						if rejection.mode == "identity changed" {
							return persist.PlayerRecord{}, false, nil
						}
					}
					return s.record(id.GUID, position.New(110, 105, 7)), true, nil
				},
				policy: func(context.Context, persist.AdmissionPolicyQuery) (persist.AdmissionPolicy, error) {
					if !fullRead.Load() {
						return persist.AdmissionPolicy{}, nil
					}
					if rejection.mode == "SQL error" {
						return persist.AdmissionPolicy{}, errors.New("policy query failed")
					}
					return persist.AdmissionPolicy{IPBanned: rejection.mode == "IP ban", NameLocked: rejection.mode == "name lock"}, nil
				},
			}
			enableTestAdmission(s, store, 1, 128, nil)
			client := enqueueTestLogin(s, nil, id, id.Name)
			waitAdmissionTestSignal(t, entered)
			if rejection.mode == "closed state" {
				s.must(func() { s.g.putState(GAMESTATE_CLOSED) })
			}
			close(release)
			s.waitFor(rejection.mode, 3*time.Second, func() bool { return client.has(rejection.want) })
			s.must(func() {
				if len(s.g.playerOrder) != 0 || len(s.scripts.logins) != 0 || s.g.admissions.slots != 0 {
					t.Error("refused login reached placement or retained capacity")
				}
			})
		})
	}
}

func TestAdmissionRejectsCharacterChangedAfterFullRead(t *testing.T) {
	for _, change := range []struct{ name, sql string }{
		{"renamed", "UPDATE players SET name = 'Alicia' WHERE id = ?"},
		{"deleted", "UPDATE players SET deleted = 1 WHERE id = ?"},
	} {
		t.Run(change.name, func(t *testing.T) {
			db := dbtest.NewPureSchema(t)
			id := persist.AdmissionRequest{GUID: 1, AccountID: 10, Name: "Alice"}
			dbtest.AddAccount(t, db, dbtest.Account{ID: id.AccountID, Name: "alice-account"})
			dbtest.AddPlayer(t, db, dbtest.Player{ID: id.GUID, AccountID: id.AccountID, Name: id.Name,
				Level: 20, Vocation: 4, PosX: 110, PosY: 105, PosZ: 7})
			store := persist.New(db, persist.Config{})
			s := newScenario(t, "")
			var policyReads atomic.Int32
			enableTestAdmission(s, admissionTestStore{
				image: func(ctx context.Context, req persist.AdmissionRequest, preload bool) (persist.PlayerRecord, bool, error) {
					if preload {
						return store.PreloadAdmission(ctx, req)
					}
					rec, found, err := store.LoadAdmission(ctx, req)
					if err == nil && found {
						_, err = db.Exec(change.sql, id.GUID)
					}
					return rec, found, err
				},
				policy: func(ctx context.Context, q persist.AdmissionPolicyQuery) (persist.AdmissionPolicy, error) {
					p, err := store.ReadAdmissionPolicy(ctx, q)
					if read := policyReads.Add(1); err != nil || p.CharacterMissing != (read == 2) {
						t.Errorf("policy read %d: missing = %v, error = %v", read, p.CharacterMissing, err)
					}
					return p, err
				},
			}, 1, 128, nil)
			client := enqueueTestLogin(s, nil, id, id.Name)
			s.waitFor("admission response", 3*time.Second, func() bool {
				return client.has("disconnectClient:") || client.has("accept:")
			})
			mustEq(t, "client events", client.events(), []string{"disconnectClient:0x14:" + loginNotLoaded})
			mustEq(t, "policy reads", policyReads.Load(), 2)
			s.must(func() {
				if len(s.g.playerOrder) != 0 || len(s.scripts.logins) != 0 || s.g.admissions.slots != 0 {
					t.Error("refused login reached placement or retained capacity")
				}
			})
		})
	}
}

const (
	fuzzAdmissionCancelFirst = 1 << iota
	fuzzAdmissionCloseSecond
	fuzzAdmissionRefreshFirst
	fuzzAdmissionRefreshSecond
	fuzzAdmissionResolveFirst
	fuzzAdmissionResolveSecond
	fuzzAdmissionOverflow
	fuzzAdmissionBlockLoad
)

func FuzzAdmissionAcrossSlotAndLoadOrders(f *testing.F) {
	f.Add(byte(0), byte(0))
	f.Add(byte(fuzzAdmissionCancelFirst|fuzzAdmissionResolveSecond|fuzzAdmissionOverflow), byte(0))
	f.Add(byte(fuzzAdmissionRefreshFirst|fuzzAdmissionRefreshSecond|fuzzAdmissionResolveFirst), byte(0))
	f.Add(byte(fuzzAdmissionBlockLoad|fuzzAdmissionRefreshFirst|fuzzAdmissionRefreshSecond), byte(0))
	f.Add(byte(fuzzAdmissionCloseSecond), byte(1))
	f.Add(byte(0), byte(2|3<<2))
	f.Fuzz(func(t *testing.T, flags, modes byte) {
		g := worldBenchGame()
		g.log = slog.New(slog.NewTextHandler(io.Discard, nil))
		s := &scenario{t: t, g: g, q: dispatch.New(dispatch.Options{}), scripts: &recScripts{loginOK: true}}
		g.Scripts = s.scripts
		spawns := [2]position.Position{position.New(100, 100, 7), position.New(101, 100, 7)}
		for _, at := range spawns {
			worldBenchTile(g, at)
		}
		g.AddTown(1, "Test", spawns[0])
		g.Attach(s.q)
		stopped := make(chan struct{})
		go func() {
			defer close(stopped)
			s.q.Run()
		}()
		t.Cleanup(func() {
			s.q.Shutdown()
			<-stopped
		})

		firstEntered, releaseFirst := make(chan struct{}), make(chan struct{})
		var preloads [2]atomic.Int32
		var revisions [2]atomic.Uint64
		var firstBlocked atomic.Bool
		readMode := [2]byte{modes & 3, modes >> 2 & 3}
		blockLoad := flags&fuzzAdmissionBlockLoad != 0 && readMode == [2]byte{}
		enableTestAdmission(s, admissionTestStore{
			image: func(ctx context.Context, req persist.AdmissionRequest, preload bool) (persist.PlayerRecord, bool, error) {
				i := req.GUID - 1
				rec := s.record(req.GUID, spawns[i])
				rec.Balance = revisions[i].Load()
				rec.SaveDisabled = true
				if preload {
					preloads[i].Add(1)
				}
				if i == 0 && preload != blockLoad && firstBlocked.CompareAndSwap(false, true) {
					close(firstEntered)
					select {
					case <-releaseFirst:
					case <-ctx.Done():
						return persist.PlayerRecord{}, false, ctx.Err()
					}
				}
				switch readMode[i] {
				case 2:
					return rec, preload, nil
				case 3:
					return rec, false, errors.New("admission read failed")
				default:
					return rec, true, nil
				}
			},
			policy: func(_ context.Context, req persist.AdmissionPolicyQuery) (persist.AdmissionPolicy, error) {
				return persist.AdmissionPolicy{IPBanned: readMode[req.Character.GUID-1] == 1}, nil
			},
		}, 2, 2, nil)

		names := [2]string{"Alice", "Bob"}
		var clients [2]*admissionTestClient
		for i, name := range names {
			id := persist.AdmissionRequest{GUID: uint32(i + 1), AccountID: uint32(i+1) * 10, Name: name}
			if flags&(fuzzAdmissionResolveFirst<<i) != 0 {
				id.GUID = 0
			}
			clients[i] = enqueueTestLogin(s, nil, id, name)
			if i == 0 {
				waitAdmissionTestSignal(t, firstEntered)
			}
		}
		waitAdmissionResult(s, clients[1])
		for _, client := range clients {
			if len(client.events()) != 0 {
				t.Fatalf("client %s received events while the first admission was blocked: %v", client.name, client.events())
			}
		}
		if flags&fuzzAdmissionOverflow != 0 {
			id := persist.AdmissionRequest{GUID: 3, AccountID: 30, Name: "Carol"}
			overLimit := enqueueTestLogin(s, nil, id, id.Name)
			if !overLimit.has("disconnectClient:0x14:"+loginNotLoaded) || overLimit.has("accept:") {
				t.Fatalf("the full admission queue produced events %v", overLimit.events())
			}
		}
		s.must(func() {
			for i := range clients {
				if flags&(fuzzAdmissionRefreshFirst<<i) != 0 {
					revisions[i].Store(100)
					g.admissionWrote(uint32(i + 1))
				}
			}
			if flags&fuzzAdmissionCloseSecond != 0 {
				clients[1].closing.Store(true)
			}
			if flags&fuzzAdmissionCancelFirst != 0 {
				g.CancelLogin(clients[0])
			}
		})
		close(releaseFirst)

		s.waitFor("admission queue to become idle", 3*time.Second, func() bool {
			var idle bool
			s.must(func() {
				q := g.admissions
				idle = q.occupied == 0 && len(q.pending) == 0 && len(q.order) == 0 && len(q.active) == 0
			})
			return idle
		})

		var wantLogins []string
		var online [2]bool
		var balances [2]uint64
		var loginOrder []string
		var free int
		var slots uint32
		var onlineCount int
		s.must(func() {
			free, slots = g.admissions.free, g.admissions.slots
			onlineCount = len(g.playerOrder)
			loginOrder = slices.Clone(s.scripts.logins)
			for i := range online {
				if p := g.playerByGUID(uint32(i + 1)); p != nil {
					online[i], balances[i] = true, p.Balance()
				}
			}
		})
		for i, client := range clients {
			canceled := flags&(fuzzAdmissionCancelFirst<<i) != 0
			accepted := !canceled && readMode[i] == 0
			refused := !canceled && readMode[i] != 0
			if client.has("accept:") != accepted || client.has("disconnectClient:") != refused || online[i] != accepted {
				t.Errorf("%s: events %v, online %t, want accepted %t and refused %t", names[i], client.events(), online[i], accepted, refused)
			}
			if refused {
				message := loginNotLoaded
				if readMode[i] == 1 {
					message = loginIPBan
				}
				if !client.has("disconnectClient:0x14:" + message) {
					t.Errorf("%s: events %v, want refusal %q", names[i], client.events(), message)
				}
			}
			if accepted {
				wantLogins = append(wantLogins, names[i])
				if online[i] && balances[i] != revisions[i].Load() {
					t.Errorf("%s published balance %d, want revision balance %d", names[i], balances[i], revisions[i].Load())
				}
			}
			if !canceled && flags&(fuzzAdmissionRefreshFirst<<i) != 0 && preloads[i].Load() < 2 {
				t.Errorf("%s used a stale preload", names[i])
			}
			if canceled && len(client.events()) != 0 {
				t.Errorf("canceled %s received events %v", names[i], client.events())
			}
		}
		if !slices.Equal(loginOrder, wantLogins) || onlineCount != len(wantLogins) || free != 2 || slots != 0 {
			t.Errorf("login order %v and %d online, want %v; worker slots free=%d reserved=%d, want 2 and 0",
				loginOrder, onlineCount, wantLogins, free, slots)
		}
	})
}
