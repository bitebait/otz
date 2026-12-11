// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"context"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/tools"
)

func TestAdmissionRevalidatesAccountFlagsAfterGroupReload(t *testing.T) {
	for _, tc := range []struct {
		name, refusal string
		online        bool
	}{
		{"multiple logins", loginSameAccount, true},
		{"ban immunity", "Your account has been banished", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newScenario(t, "onePlayerOnlinePerAccount = true\n")
			alice := persist.AdmissionRequest{GUID: 1, AccountID: 10, Name: "Alice"}
			rec := s.record(alice.GUID, pos(110, 105, 7))
			if tc.online {
				bob := s.record(2, pos(111, 105, 7))
				bob.AccountID = alice.AccountID
				s.store.add("Bob", bob)
				s.login("Bob", bob.AccountID)
			}
			var catalog atomic.Pointer[datapack.Groups]
			setFlags := func(flags, custom uint64) {
				s.must(func() {
					groups, warnings := s.g.Groups.WithModGroup(&tools.XMLNode{Type: tools.ElementNode, Name: "group", Attrs: []tools.XMLAttr{
						{Name: "id", Value: "10"},
						{Name: "flags", Value: strconv.FormatUint(flags, 10)},
						{Name: "customFlags", Value: strconv.FormatUint(custom, 10)},
					}})
					mustEq(t, "group reload warnings", len(warnings), 0)
					s.g.Groups = groups
					catalog.Store(groups)
				})
			}
			setFlags(1<<enums.PlayerFlag_CannotBeBanned, 1<<enums.PlayerCustomFlag_CanLoginMultipleCharacters)
			policyRead, release := make(chan struct{}), make(chan struct{})
			var reads atomic.Int32
			store := admissionTestStore{
				image: func(context.Context, persist.AdmissionRequest, bool) (persist.PlayerRecord, bool, error) {
					return rec, true, nil
				},
				policy: func(ctx context.Context, _ persist.AdmissionPolicyQuery) (persist.AdmissionPolicy, error) {
					group := catalog.Load().Get(10)
					policy := persist.AdmissionPolicy{
						CanLoginMulti:  group.HasCustomFlag(uint64(enums.PlayerCustomFlag_CanLoginMultipleCharacters)),
						CannotBeBanned: group.HasFlag(uint64(enums.PlayerFlag_CannotBeBanned)),
						AccountBanned:  !tc.online,
						AccountBan:     persist.BanRecord{Expires: 2000000000},
					}
					if reads.Add(1) == 2 {
						close(policyRead)
						select {
						case <-release:
						case <-ctx.Done():
							return persist.AdmissionPolicy{}, ctx.Err()
						}
					}
					return policy, nil
				},
			}
			enableTestAdmission(s, store, 1, 128, nil)
			client := enqueueTestLogin(s, nil, alice, alice.Name)
			waitAdmissionTestSignal(t, policyRead)
			setFlags(0, 0)
			close(release)
			s.waitFor("updated account flags", 3*time.Second, func() bool { return client.has(tc.refusal) })
			s.must(func() {
				if s.g.playerByGUID(alice.GUID) != nil || client.has("accept:") {
					t.Error("stale account flags allowed placement")
				}
			})
			mustEq(t, "policy reads", reads.Load(), 3)
		})
	}
}

func TestAdmissionStopsOnIndeterminateRentBeforePublication(t *testing.T) {
	for _, reconnect := range []bool{false, true} {
		t.Run(strconv.FormatBool(reconnect), func(t *testing.T) {
			s := newScenario(t, "")
			id := persist.AdmissionRequest{GUID: 1, AccountID: 10, Name: "Alice"}
			rec := s.record(id.GUID, pos(110, 105, 7))
			var live *Player
			if reconnect {
				s.store.add(id.Name, rec)
				first := s.login(id.Name, id.AccountID)
				s.must(func() {
					live = s.g.playerByGUID(id.GUID)
					s.g.ClientDetached(live.id, first)
				})
			}
			policyRead, release := make(chan struct{}), make(chan struct{})
			var reads atomic.Int32
			store := admissionTestStore{
				image: func(context.Context, persist.AdmissionRequest, bool) (persist.PlayerRecord, bool, error) {
					return rec, true, nil
				},
				policy: func(ctx context.Context, _ persist.AdmissionPolicyQuery) (persist.AdmissionPolicy, error) {
					if n := reads.Add(1); reconnect || n == 2 {
						close(policyRead)
						select {
						case <-release:
						case <-ctx.Done():
							return persist.AdmissionPolicy{}, ctx.Err()
						}
					}
					return persist.AdmissionPolicy{}, nil
				},
			}
			enableTestAdmission(s, store, 1, 128, nil)
			attempt := enqueueTestLogin(s, nil, id, id.Name)
			waitAdmissionTestSignal(t, policyRead)
			job := &saveJob{done: make(chan struct{}), result: persist.WorldSaveResult{Outcome: persist.WorldSaveIndeterminate}}
			round := &rentRound{commit: &rentCommit{job: job, players: map[uint32]string{2: "Bob"}, finish: func(error) {}}}
			s.must(func() {
				s.g.saves.rentRound = round
				s.g.saves.active.Store(job)
			})
			close(release)
			s.waitFor("admission processed while rent is pending", 3*time.Second, func() bool {
				var processed bool
				s.must(func() {
					a := s.g.admissions.pending[attempt]
					processed = a == nil || a.result != nil
				})
				return processed
			})
			s.must(func() {
				mustEq(t, "pending admissions during rent", len(s.g.admissions.order), 1)
				if attempt.has("accept:") || s.g.playerByGUID(id.GUID) != live || live != nil && live.client != nil {
					t.Error("admission published while the unrelated rent commit was still in flight")
				}
				close(job.done)
				s.g.finishRentCommit(round)
			})
			s.waitFor("disconnect after indeterminate rent", 3*time.Second, func() bool { return attempt.has("disconnect") })
			s.must(func() {
				if s.g.saves.failure == nil || s.g.playerByGUID(id.GUID) != live || live != nil && live.client != nil {
					t.Error("admission changed the live player after indeterminate rent")
				}
				wantLogins := 0
				if reconnect {
					wantLogins = 1
				}
				mustEq(t, "OnLogin calls", len(s.scripts.logins), wantLogins)
				mustEq(t, "pending admissions", len(s.g.admissions.order), 0)
			})
			mustEq(t, "rejected session events", attempt.events(), []string{"disconnect"})
		})
	}
}

func TestAdmissionReservationSurvivesLaterBypass(t *testing.T) {
	s := newScenario(t, "maxPlayers = 1\npremiumPlayerSkipWaitList = true\nfreePremium = false\n")
	alice := persist.AdmissionRequest{GUID: 1, AccountID: 10, Name: "Alice"}
	bob := persist.AdmissionRequest{GUID: 2, AccountID: 20, Name: "Bob"}
	regularLoad, bypassLoad, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	store := admissionTestStore{image: func(ctx context.Context, id persist.AdmissionRequest, preload bool) (persist.PlayerRecord, bool, error) {
		rec := s.record(id.GUID, pos(110, 105, 7))
		if id == alice {
			rec.PremiumDays = 0
			if !preload {
				close(regularLoad)
				select {
				case <-release:
				case <-ctx.Done():
					return persist.PlayerRecord{}, false, ctx.Err()
				}
			}
		} else if !preload {
			close(bypassLoad)
		}
		return rec, true, nil
	}}
	enableTestAdmission(s, store, 2, 128, nil)
	first := enqueueTestLogin(s, nil, alice, alice.Name)
	waitAdmissionTestSignal(t, regularLoad)
	second := enqueueTestLogin(s, nil, bob, bob.Name)
	waitAdmissionTestSignal(t, bypassLoad)
	close(release)
	s.waitFor("both placements", 3*time.Second, func() bool { return first.has("accept:false") && second.has("accept:false") })
	s.must(func() {
		mustEq(t, "placement order", s.scripts.logins, []string{alice.Name, bob.Name})
		mustEq(t, "reserved slots", s.g.admissions.slots, 0)
		mustEq(t, "waitlist", len(s.g.waitingList), 0)
	})
}

func TestAdmissionRelogsAfterNamelockRename(t *testing.T) {
	s := newScenario(t, "namelockManager = true\n")
	id := persist.AdmissionRequest{GUID: 1, AccountID: 10, Name: "Old Name"}
	rec := s.record(id.GUID, pos(110, 105, 7))
	rec.GroupID = 4
	rec.Description = " the knight"
	s.store.add(id.Name, rec)
	s.store.locked[id.GUID] = true
	directory := &accountManagerFixtureStore{fakeStore: s.store}
	presence := make(admissionPresence)
	s.must(func() {
		s.g.SetPersistence(directory)
		s.g.SetPresenceObserver(presence)
	})
	var renamed atomic.Bool
	store := admissionTestStore{
		image: func(context.Context, persist.AdmissionRequest, bool) (persist.PlayerRecord, bool, error) {
			return rec, true, nil
		},
		resolve: func(_ context.Context, account uint32, name string) (persist.AdmissionRequest, bool, error) {
			current := id
			if renamed.Load() {
				current.Name = "New Name"
			}
			return current, name == current.Name && account == current.AccountID, nil
		},
		policy: func(context.Context, persist.AdmissionPolicyQuery) (persist.AdmissionPolicy, error) {
			return persist.AdmissionPolicy{NameLocked: !renamed.Load()}, nil
		},
	}
	enableTestAdmission(s, store, 1, 128, nil)
	first := enqueueTestLogin(s, nil, id, id.Name)
	s.waitFor("namelock manager", 3*time.Second, func() bool { return first.has("accept:true") })
	emission := StatementEmission{
		AuthorGUID: 2, Name: "Witness", Text: "hello", Class: enums.SPEAK_SAY, Reportable: true,
	}
	var live *Player
	s.must(func() {
		live = s.g.playerByGUID(id.GUID)
		mustEq(t, "manager presence", presence[live.id], "Account Manager")
		s.g.RecordStatement(first, 1, emission)
		if s.g.statements[first] != nil {
			t.Error("account manager retained a statement registry")
		}
		s.g.PlayerSay(live.id, 0, enums.SPEAK_SAY, "", "New Name")
		s.g.PlayerSay(live.id, 0, enums.SPEAK_SAY, "", "yes")
		mustEq(t, "persisted rename", directory.renamed, []string{"Old Name", "New Name"})
		if !first.has("successfully renamed") || s.store.locked[id.GUID] {
			t.Error("namelock rename did not complete")
		}
		renamed.Store(true)
		newIdentity := id
		newIdentity.Name = "New Name"
		if admissionMatches(live, LoginRequest{Name: newIdentity.Name, AccountID: 20, Identity: newIdentity}) {
			t.Error("namelock reassociation allowed a different authenticated account")
		}
		s.g.ClientDetached(live.id, first)
	})
	request := &admissionTestClient{recClient: &recClient{name: "New Name"}}
	s.must(func() { s.g.Login(LoginRequest{Name: "New Name", AccountID: id.AccountID}, request) })
	s.waitFor("reconnect with new name", 3*time.Second, func() bool { return request.has("accept:false") })
	s.must(func() {
		mustEq(t, "gameplay instances", len(s.g.playerOrder), 1)
		mustEq(t, "GUID instance", s.g.playerByGUID(id.GUID), live)
		mustEq(t, "live name", live.Name(), "New Name")
		mustEq(t, "renamed presence", presence[live.id], "New Name")
		users := s.g.ManagerUsers()
		if len(users) != 1 || users[0].ID != live.id || users[0].Name != presence[live.id] {
			t.Errorf("manager snapshot differs from presence events: %+v", users)
		}
		mustEq(t, "live description", live.nameDesc, "New Name the knight")
		mustEq(t, "login events", s.scripts.logins, []string{"Account Manager", "New Name"})
		if live.IsAccountManager() || live.client != request {
			t.Error("renamed player did not return to gameplay")
		}
		s.g.RecordStatement(request, 1, emission)
		if record := s.g.statements[request][1]; !record.valid || record.emission != emission {
			t.Error("renamed player did not retain reportable speech")
		}
	})
}

type admissionPresence map[uint32]string

func (p admissionPresence) PlayerAdded(id uint32, name string) { p[id] = name }
func (p admissionPresence) PlayerRemoved(id uint32)            { delete(p, id) }

type admissionVetoHooks struct {
	*loginUIDHooks
	onLogin func(*Player)
}

func (h *admissionVetoHooks) OnLogin(p *Player) bool {
	if h.onLogin != nil {
		h.onLogin(p)
	}
	return h.recScripts.OnLogin(p)
}

func TestAdmissionVetoReleasesDiscardedUIDs(t *testing.T) {
	s := newScenario(t, "")
	const bagUID, depotUID, movedUID, existingUID, createdUID = 5000, 5001, 5002, 5003, 5004
	item := func(id uint16, slot int32, uid uint16) persist.ItemRecord {
		return persist.ItemRecord{ID: id, Slot: slot, Count: 1, Attrs: []byte{byte(ATTR_UNIQUE_ID), byte(uid), byte(uid >> 8), byte(ATTR_END)}}
	}
	id := persist.AdmissionRequest{GUID: 1, AccountID: 10, Name: "Alice"}
	rec := s.record(id.GUID, pos(110, 105, 7))
	rec.Inventory = []persist.ItemRecord{
		item(s.ids.container, int32(SLOT_BACKPACK), bagUID),
		item(s.ids.plain, int32(SLOT_LEFT), movedUID),
		item(s.ids.plain, int32(SLOT_RIGHT), existingUID),
	}
	rec.Depots = []persist.ItemRecord{{ID: s.ids.depot, Slot: 1, Items: []persist.ItemRecord{item(s.ids.plain, 0, depotUID)}}}
	hooks := &admissionVetoHooks{loginUIDHooks: &loginUIDHooks{recScripts: s.scripts, items: make(map[int32]*Item)}}
	var oldBag, oldDepot, moved, existing *Item
	s.must(func() {
		g := s.g
		g.Scripts, s.scripts.loginOK = hooks, false
		existing = mustItem(t, g, s.ids.plain, 1)
		existing.SetUniqueID(existingUID)
		hooks.onLogin = func(p *Player) {
			oldBag, oldDepot = p.InventoryItem(SLOT_BACKPACK), p.depots[1].locker.Contents()[0]
			moved = p.InventoryItem(SLOT_LEFT)
			g.removeThing(cyl{p: p}, moved, 1)
			if !g.addThing(nil, cyl{t: p.tile}, 0, moved) {
				t.Error("could not move the surviving item onto the map")
			}
			created := mustItem(t, g, s.ids.plain, 1)
			created.SetUniqueID(createdUID)
			if !g.addThing(nil, cyl{p: p}, int32(SLOT_HEAD), created) {
				t.Error("could not add an item during OnLogin")
			}
		}
	})
	store := admissionTestStore{image: func(context.Context, persist.AdmissionRequest, bool) (persist.PlayerRecord, bool, error) {
		return rec, true, nil
	}}
	enableTestAdmission(s, store, 1, 128, nil)
	first := enqueueTestLogin(s, nil, id, id.Name)
	s.waitFor("login veto", 3*time.Second, func() bool { return first.has("disconnect") })
	s.must(func() {
		if first.has("accept:") || s.g.playerByGUID(id.GUID) != nil ||
			hooks.items[bagUID] != nil || hooks.items[depotUID] != nil || hooks.items[createdUID] != nil ||
			hooks.items[existingUID] != existing || hooks.items[movedUID] != moved || moved.IsRemoved() {
			t.Error("login veto retained a discarded UID or removed a live UID")
		}
		hooks.onLogin, s.scripts.loginOK = nil, true
	})
	second := enqueueTestLogin(s, nil, id, id.Name)
	s.waitFor("login after veto", 3*time.Second, func() bool { return second.has("accept:false") })
	s.must(func() {
		p := s.g.playerByGUID(id.GUID)
		bag, depot := p.InventoryItem(SLOT_BACKPACK), p.depots[1].locker.Contents()[0]
		if bag == oldBag || depot == oldDepot || hooks.items[bagUID] != bag || hooks.items[depotUID] != depot {
			t.Error("new login did not register the replacement items")
		}
	})
}

func TestAdmissionManagerOccupiesAuthenticatedAccount(t *testing.T) {
	for _, managerOnline := range []bool{false, true} {
		for _, account := range []uint32{20, 70} {
			t.Run(strconv.FormatBool(managerOnline)+"/"+strconv.FormatUint(uint64(account), 10), func(t *testing.T) {
				s := newScenario(t, "onePlayerOnlinePerAccount = true\naccountManager = true\n")
				manager := persist.AdmissionRequest{GUID: 1, AccountID: 70, Name: "Account Manager"}
				bob := persist.AdmissionRequest{GUID: 2, AccountID: account, Name: "Bob"}
				managerLoad, release := make(chan struct{}), make(chan struct{})
				store := admissionTestStore{image: func(ctx context.Context, id persist.AdmissionRequest, preload bool) (persist.PlayerRecord, bool, error) {
					rec := s.record(id.GUID, pos(110, 105, 7))
					rec.AccountID = id.AccountID
					if id == manager {
						rec.SaveDisabled = true
						if !preload && !managerOnline {
							close(managerLoad)
							select {
							case <-release:
							case <-ctx.Done():
								return persist.PlayerRecord{}, false, ctx.Err()
							}
						}
					}
					return rec, true, nil
				}}
				enableTestAdmission(s, store, 2, 128, nil)
				first := &admissionTestClient{recClient: &recClient{name: manager.Name}}
				s.must(func() {
					s.g.Login(LoginRequest{Name: manager.Name, Mode: LoginManager, AccountID: 20, Identity: manager}, first)
				})
				if managerOnline {
					s.waitFor("manager online", 3*time.Second, func() bool { return first.has("accept:true") })
				} else {
					waitAdmissionTestSignal(t, managerLoad)
				}
				second := enqueueTestLogin(s, nil, bob, bob.Name)
				if account == 20 {
					s.waitFor("authenticated account limit", 3*time.Second, func() bool { return second.has(loginSameAccount) })
				}
				close(release)
				if account == 70 {
					s.waitFor("template account placement", 3*time.Second, func() bool { return second.has("accept:false") })
				}
			})
		}
	}
}

func TestAdmissionManagerKeepsAuthenticatedAccountAfterRegistration(t *testing.T) {
	s := newScenario(t, "onePlayerOnlinePerAccount = true\naccountManager = true\ngenerateAccountNumber = false\n")
	accounts := &accountCreationStore{fakeStore: s.store, calls: 19}
	s.must(func() { s.g.SetPersistence(accounts) })
	manager := persist.AdmissionRequest{GUID: 1, AccountID: 1, Name: "Account Manager"}
	enableTestAdmission(s, admissionTestStore{
		image: func(_ context.Context, id persist.AdmissionRequest, _ bool) (persist.PlayerRecord, bool, error) {
			rec := s.record(id.GUID, pos(110+uint16(id.GUID), 105, 7))
			rec.AccountID, rec.SaveDisabled = id.AccountID, id == manager
			return rec, true, nil
		},
	}, 1, 128, nil)
	client := &admissionTestClient{recClient: &recClient{name: manager.Name}}
	s.must(func() {
		s.g.Login(LoginRequest{Name: manager.Name, Mode: LoginManager, AccountID: 1, Identity: manager}, client)
	})
	s.waitFor("registration manager online", 3*time.Second, func() bool { return client.has("accept:true") })
	s.must(func() {
		p := s.g.playerByGUID(manager.GUID)
		mustEq(t, "registration mode", p.acctManager, managerNew)
		for _, text := range []string{"account", "ExamplePassword", "yes", "ExampleAccount", "yes"} {
			s.g.PlayerSay(p.id, 0, enums.SPEAK_SAY, "", text)
		}
		mustEq(t, "management mode", p.acctManager, managerAccount)
		mustEq(t, "dialogue account", p.manager.accountID, uint32(20))
		mustEq(t, "authenticated account", p.authAccountID, uint32(1))
	})
	bob := persist.AdmissionRequest{GUID: 2, AccountID: 20, Name: "Bob"}
	newAccount := enqueueTestLogin(s, nil, bob, bob.Name)
	s.waitFor("new account placement", 3*time.Second, func() bool { return newAccount.has("accept:false") })
	alice := persist.AdmissionRequest{GUID: 3, AccountID: 1, Name: "Alice"}
	originalAccount := enqueueTestLogin(s, nil, alice, alice.Name)
	s.waitFor("authenticated account remains occupied", 3*time.Second, func() bool { return originalAccount.has(loginSameAccount) })
}

func TestAdmissionRejectsManagerAfterConfigReload(t *testing.T) {
	for _, account := range []uint32{20, 70} {
		t.Run(strconv.FormatUint(uint64(account), 10), func(t *testing.T) {
			s := newScenario(t, "accountManager = true\n")
			id := persist.AdmissionRequest{GUID: 1, AccountID: 70, Name: "Account Manager"}
			rec := s.record(id.GUID, pos(110, 105, 7))
			rec.AccountID, rec.SaveDisabled = id.AccountID, true
			policyRead, release := make(chan struct{}), make(chan struct{})
			var reads atomic.Int32
			store := admissionTestStore{
				image: func(context.Context, persist.AdmissionRequest, bool) (persist.PlayerRecord, bool, error) {
					return rec, true, nil
				},
				policy: func(ctx context.Context, _ persist.AdmissionPolicyQuery) (persist.AdmissionPolicy, error) {
					if reads.Add(1) == 2 {
						close(policyRead)
						select {
						case <-release:
						case <-ctx.Done():
							return persist.AdmissionPolicy{}, ctx.Err()
						}
					}
					return persist.AdmissionPolicy{}, nil
				},
			}
			enableTestAdmission(s, store, 1, 128, nil)
			client := &admissionTestClient{recClient: &recClient{name: id.Name}}
			s.must(func() {
				s.g.Login(LoginRequest{Name: id.Name, AccountID: account, Mode: LoginManager, Identity: id}, client)
			})
			waitAdmissionTestSignal(t, policyRead)
			cfg := testConfig(t, "accountManager = false\n")
			s.must(func() { s.g.Config = cfg })
			close(release)
			s.waitFor("manager authorization revoked", 3*time.Second, func() bool { return client.has(loginNotLoaded) })
			mustEq(t, "refusal", client.events(), []string{"disconnectClient:0x14:" + loginNotLoaded})
			s.must(func() {
				mustEq(t, "placed players", len(s.g.playerOrder), 0)
				mustEq(t, "OnLogin calls", len(s.scripts.logins), 0)
				mustEq(t, "reserved slots", s.g.admissions.slots, 0)
			})
		})
	}
}

func TestAdmissionManagerSessionStaysWithAuthenticatedAccount(t *testing.T) {
	s := newScenario(t, "accountManager = true\n")
	id := persist.AdmissionRequest{GUID: 1, AccountID: 70, Name: "Account Manager"}
	rec := s.record(id.GUID, pos(110, 105, 7))
	rec.AccountID, rec.SaveDisabled = id.AccountID, true
	enableTestAdmission(s, admissionTestStore{
		image: func(context.Context, persist.AdmissionRequest, bool) (persist.PlayerRecord, bool, error) {
			return rec, true, nil
		},
	}, 1, 128, nil)
	loginManager := func(account uint32) *admissionTestClient {
		client := &admissionTestClient{recClient: &recClient{name: id.Name}}
		s.must(func() {
			s.g.Login(LoginRequest{Name: id.Name, AccountID: account, Mode: LoginManager, Identity: id}, client)
		})
		s.waitFor("isolated manager login", 3*time.Second, func() bool { return client.has("accept:true") })
		return client
	}
	first := loginManager(20)
	var live *Player
	s.must(func() {
		live = s.g.playerByGUID(id.GUID)
		s.g.ClientDetached(live.id, first)
	})

	other := enqueueTestLogin(s, nil, id, "account manager")
	s.waitFor("cross-account reassociation refused", 3*time.Second, func() bool { return other.has(loginDuplicate) })
	mustEq(t, "reassociation refusal", other.events(), []string{"disconnectClient:0x14:" + loginDuplicate})

	second := loginManager(id.AccountID)
	s.must(func() {
		mustEq(t, "isolated sessions", len(s.g.playerOrder), 2)
		p := s.g.livePlayer(second.accepted)
		if p == nil || p == live || live.client != nil {
			t.Error("the other account did not receive its own manager session")
			return
		}
		mustEq(t, "first session account", live.authAccountID, uint32(20))
		mustEq(t, "second session account", p.authAccountID, id.AccountID)
		mustEq(t, "second dialogue account", p.manager.accountID, id.AccountID)
	})
}

func TestAdmissionRejectsDuplicateManagerWithTextStorage(t *testing.T) {
	id := persist.AdmissionRequest{GUID: 1, AccountID: 70, Name: "Account Manager"}
	live := &Player{guid: id.GUID, acctManager: managerAccount, rec: &persist.PlayerRecord{SaveDisabled: true}}
	g := &Game{Config: testConfig(t, "accountManager = true\n"), playerOrder: []*Player{live}}
	client := &admissionTestClient{recClient: &recClient{}}
	attempt := &admissionAttempt{
		req:    LoginRequest{Name: id.Name, AccountID: 21, Mode: LoginManager, Identity: id},
		client: client,
	}
	if !g.routeAdmission(attempt) {
		t.Fatalf("empty manager template refused another login: %v", client.events())
	}
	if !live.SetStorageByKey("quest", "1") {
		t.Fatal("could not set a literal key on the live manager")
	}
	if g.routeAdmission(attempt) {
		t.Fatal("manager with a literal storage key allowed another login")
	}
	mustEq(t, "second manager login", client.events(), []string{"disconnectClient:0x14:" + loginDuplicate})
}

func TestAdmissionResolvesOnlyLiteralAccountManagerAcrossAccounts(t *testing.T) {
	store := admissionTestStore{
		resolve: func(_ context.Context, account uint32, name string) (persist.AdmissionRequest, bool, error) {
			return persist.AdmissionRequest{AccountID: account, Name: name, GUID: 1}, true, nil
		},
	}
	q := admissionQueue{cfg: AdmissionConfig{Resolve: store}}
	for _, tc := range []struct {
		name        string
		wantAccount uint32
	}{
		{"Account Manager", persist.AnyAccount},
		{"account manager", 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := LoginRequest{Name: tc.name, AccountID: 20, Mode: LoginManager, Ctx: context.Background()}
			identity, found, err := q.resolveAdmission(req)
			mustEq(t, "resolve found", found && err == nil, true)
			mustEq(t, "resolve account", identity.AccountID, tc.wantAccount)
			mustEq(t, "resolve name", identity.Name, tc.name)
		})
	}
}
