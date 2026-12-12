// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
)

func TestAccountCreationNamePolicy(t *testing.T) {
	s := newScenario(t, `forbiddenNames = "Staff, BaNnEd"
deletePlayersWithMonsterName = true
namelockManager = true`)
	s.store.add("Account Manager", s.record(10, pos(105, 105, 7)))
	s.store.add("Old Name", s.record(11, pos(106, 105, 7)))
	s.store.locked[11] = true
	store := &accountManagerFixtureStore{fakeStore: s.store}
	dir := t.TempDir()
	for name, xml := range map[string]string{
		"monsters.xml": `<monsters><monster name="AN ALIAS" file="rat.xml"/></monsters>`,
		"rat.xml":      `<monster name="Giant Rat"><health now="20" max="20"/></monster>`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(xml), 0600); err != nil {
			t.Fatal(err)
		}
	}
	monsters, _, err := datapack.LoadMonsters(filepath.Join(dir, "monsters.xml"), s.g.Items)
	if err != nil {
		t.Fatal(err)
	}
	s.must(func() { s.g.SetPersistence(store) })
	cl := s.login("Account Manager", 2)
	s.login("Old Name", 3)
	s.must(func() {
		g := s.g
		p := g.playerByGUID(10)
		n := g.playerByGUID(11)
		say := func(p *Player, texts ...string) {
			for _, text := range texts {
				g.PlayerSay(p.id, 0, enums.SPEAK_SAY, "", text)
			}
		}
		say(p, "account", "character", "Grand Banned Hero")
		if !cl.has(accountChooseAnotherName) || len(store.created) != 0 {
			t.Error("forbidden substring reached creation")
		}
		say(p, "An Alias", "yes", "female")
		g.Monsters = monsters
		say(p, "yes", "An Alias", "Giant Rat")
		if got := strings.Count(strings.Join(cl.events(), "\n"), accountChooseAnotherName); got != 4 || len(store.created) != 0 {
			t.Errorf("expected rejections for forbidden substring, alias confirmation and proposal, and display name: events=%v created=%d", cl.events(), len(store.created))
		}
		say(n, "Giant Rat", "yes")
		say(p, "Giant Rats", "yes", "female", "yes")
		if len(store.created) != 1 || store.created[0].Name != "Giant Rats" ||
			!slices.Equal(store.renamed, []string{"Old Name", "Giant Rat"}) {
			t.Errorf("creation or namelock changed: %+v %v", store.created, store.renamed)
		}
	})
}

func TestAccountManagerSessionAndNamelock(t *testing.T) {
	s := newScenario(t, "namelockManager = true\n")
	s.store.add("Account Manager", s.record(10, pos(105, 105, 7)))
	s.store.add("Old Name", s.record(11, pos(106, 105, 7)))
	s.store.locked[11] = true
	store := &accountManagerFixtureStore{fakeStore: s.store}
	s.must(func() { s.g.SetPersistence(store) })
	account := s.login("Account Manager", 2)
	locked := s.login("Old Name", 3)
	s.must(func() {
		g := s.g
		p, n := g.playerByGUID(10), g.playerByGUID(11)
		if p == nil || n == nil || p.acctManager != managerAccount || n.acctManager != managerNamelock {
			t.Fatal("management sessions")
		}
		say := func(p *Player, texts ...string) {
			for _, text := range texts {
				g.PlayerSay(p.id, 0, enums.SPEAK_SAY, "", text)
			}
		}
		say(p, "account", "character", "New Character", "yes")
		say(n, "New Name", "yes")
		say(p, "female", "yes")
		if len(store.renamed) != 2 || store.renamed[0] != "Old Name" || store.renamed[1] != "New Name" || store.locked[11] {
			t.Fatalf("rename: %v", store.renamed)
		}
		if len(store.created) != 1 || store.created[0].AccountID != 2 || store.created[0].Name != "New Character" ||
			store.created[0].Sex != 0 || store.created[0].TownID != 1 || store.created[0].Position != pos(105, 105, 7) {
			t.Fatalf("character: %+v", store.created)
		}
		if !locked.has("Your character has been successfully renamed") || !account.has("Your character has been created.") ||
			strings.Contains(strings.Join(account.events(), "\n"), "New Name, are you sure?") {
			t.Fatal("answer in incorrect session")
		}
	})
}

type accountCreationStore struct {
	*fakeStore
	calls int
	fail  bool
}

func (s *accountCreationStore) CreateAccount(_, _ string) uint64 {
	s.calls++
	if s.fail {
		return 0
	}
	return uint64(s.calls)
}

func TestAccountManagerRetriesFailedAccountCreation(t *testing.T) {
	for _, tc := range []struct {
		name, lua string
		commands  []string
	}{
		{"automatic", "generateAccountNumber = true", []string{"Password", "yes"}},
		{"manual", "generateAccountNumber = false", []string{"Password", "yes", "123456", "yes"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := NewGame(nil, nil)
			g.Config = testConfig(t, tc.lua)
			store := &accountCreationStore{fakeStore: newFakeStore(), fail: true}
			g.SetPersistence(store)
			p := barePlayer(g, "Account Manager", 1, 0, 0)
			attempt := func() (string, bool) {
				t.Helper()
				msg, created := p.manageNewAccount("account", "account")
				if msg != "What would you like your password to be?" || created {
					t.Fatalf("opening account dialog: reply = %q, created = %t", msg, created)
				}
				for _, text := range tc.commands {
					msg, created = p.manageNewAccount(text, text)
				}
				return msg, created
			}
			if msg, created := attempt(); msg != accountCreationFailed || created || store.calls != 1 {
				t.Fatalf("first attempt: reply = %q, created = %t, calls = %d", msg, created, store.calls)
			}
			store.fail = false
			if msg, created := attempt(); !created || store.calls != 2 || p.manager.accountID != 2 {
				t.Fatalf("retry: reply = %q, created = %t, calls = %d, account ID = %d", msg, created, store.calls, p.manager.accountID)
			}
		})
	}
}

func TestShieldAccountCreationLimit(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		name, lua := "default", ""
		if enabled {
			name = "active"
			lua = "accountManagerMaxAccountsPerIP = 2\naccountManagerWindowSeconds = 5\n"
		}
		t.Run(name, func(t *testing.T) {
			g, _ := newTestGame(t)
			g.Config = testConfig(t, "")
			g.ConfigHolder = config.NewHolder(g.Config)
			g.ConfigHolder.Store(testConfig(t, lua))
			store := &accountCreationStore{fakeStore: newFakeStore()}
			g.SetPersistence(store)
			now := clockAt(g, 10000)
			create := func(ip uint32, generated, want bool, wantCalls int) string {
				t.Helper()
				p := &Player{ip: ip}
				p.g = g
				p.manager.accountName, p.manager.pending = "Account", "Password"
				p.manager.state[1] = true
				msg, ok := p.accountCreateAccount(generated)
				if ok != want || store.calls != wantCalls {
					t.Fatalf("create from %d = (%q, %t), calls %d, want success %t and %d calls", ip, msg, ok, store.calls, want, wantCalls)
				}
				if strings.Contains(msg, "from your IP address") && p.manager.state[1] {
					t.Fatal("account dialog cannot restart after the limit is reached")
				}
				return msg
			}

			store.fail = true
			create(1, false, false, 1)
			store.fail = false
			create(1, false, true, 2)
			*now = 11000
			create(1, true, true, 3)
			if !enabled {
				create(1, false, true, 4)
				return
			}
			if msg := create(1, false, false, 3); !strings.Contains(msg, "from your IP address") {
				t.Fatalf("account limit message = %q", msg)
			}
			create(2, false, true, 4)
			*now = 14999
			create(1, false, false, 4)
			*now = 15000
			create(1, false, true, 5)
			create(1, false, false, 5)
		})
	}
}

type accountCreationFixture struct {
	g     *Game
	logs  *logBuf
	store *accountCreationStore
	now   *int64
}

const accountCreationTestWindowMS = 5000

func newAccountCreationFixture(t *testing.T, lua string) *accountCreationFixture {
	t.Helper()
	g, logs := newTestGame(t)
	g.Config = testConfig(t, "")
	g.ConfigHolder = config.NewHolder(g.Config)
	g.ConfigHolder.Store(testConfig(t, lua))
	store := &accountCreationStore{fakeStore: newFakeStore()}
	g.SetPersistence(store)
	return &accountCreationFixture{g: g, logs: logs, store: store, now: clockAt(g, 10000)}
}

// fill tracks n distinct addresses (1..n) as created at the current instant.
func (f *accountCreationFixture) fill(n int) {
	l := &f.g.accountCreations
	for ip := uint32(1); ip <= uint32(n); ip++ {
		recent, _ := l.recent(ip, *f.now, accountCreationTestWindowMS)
		l.record(ip, recent, *f.now, accountCreationTestWindowMS)
	}
}

func (f *accountCreationFixture) create(ip uint32) (string, bool) {
	p := &Player{ip: ip}
	p.g = f.g
	p.manager.accountName, p.manager.pending = "Account", "Password"
	p.manager.state[1] = true
	return p.accountCreateAccount(false)
}

const accountCreationRefused = "Too many accounts have been created from your IP address. Please try again later."

func TestAccountCreationLimitCapsTrackedAddresses(t *testing.T) {
	for _, tc := range []struct {
		name          string
		tracked       int
		ip            uint32
		wantCreated   bool
		wantSaturated uint64
		wantTracked   int
	}{
		{"one slot left", maxAccountCreationIPs - 1, maxAccountCreationIPs + 1, true, 0, maxAccountCreationIPs},
		{"table full, new address", maxAccountCreationIPs, maxAccountCreationIPs + 1, false, 1, maxAccountCreationIPs},
		{"table full, known address", maxAccountCreationIPs, 1, true, 0, maxAccountCreationIPs},
		{"table full, known address at its limit", maxAccountCreationIPs, 2, false, 0, maxAccountCreationIPs},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAccountCreationFixture(t, "accountManagerMaxAccountsPerIP = 2\naccountManagerWindowSeconds = 5\n")
			f.fill(tc.tracked)
			if tc.ip == 2 {
				f.g.accountCreations.byIP[2] = append(f.g.accountCreations.byIP[2], *f.now)
			}
			calls := f.store.calls
			msg, created := f.create(tc.ip)
			if created != tc.wantCreated || f.g.accountCreations.saturated != tc.wantSaturated {
				t.Fatalf("create = (%q, %t), saturated = %d, want created %t and saturated %d",
					msg, created, f.g.accountCreations.saturated, tc.wantCreated, tc.wantSaturated)
			}
			if !created && msg != accountCreationRefused {
				t.Fatalf("refusal message = %q", msg)
			}
			if wantCalls := calls + btoi(created); f.store.calls != wantCalls {
				t.Fatalf("CreateAccount calls = %d, want %d", f.store.calls, wantCalls)
			}
			if got := len(f.g.accountCreations.byIP); got != tc.wantTracked {
				t.Fatalf("tracked addresses = %d, want %d", got, tc.wantTracked)
			}
		})
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

func TestAccountCreationLimitNeverEvictsActiveHistory(t *testing.T) {
	f := newAccountCreationFixture(t, "accountManagerMaxAccountsPerIP = 1\naccountManagerWindowSeconds = 5\n")
	f.fill(maxAccountCreationIPs)
	for ip := uint32(maxAccountCreationIPs + 1); ip < maxAccountCreationIPs+50; ip++ {
		if _, created := f.create(ip); created {
			t.Fatalf("new address %d created while the table was full", ip)
		}
	}
	if _, created := f.create(1); created {
		t.Fatal("an address inside its window must keep its recorded creation")
	}
	if got := len(f.g.accountCreations.byIP[1]); got != 1 {
		t.Fatalf("history of the first address = %d entries, want 1", got)
	}
}

func TestAccountCreationLimitReleasesExpiredSlots(t *testing.T) {
	for _, tc := range []struct {
		name        string
		at          int64
		wantCreated bool
	}{
		{"clock before expiry", 14999, false},
		{"clock at expiry boundary", 15000, true},
		{"clock after expiry", 20000, true},
		{"clock running backwards", 5000, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAccountCreationFixture(t, "accountManagerMaxAccountsPerIP = 2\naccountManagerWindowSeconds = 5\n")
			f.fill(maxAccountCreationIPs)
			// The periodic sweep must not be what frees the slots.
			f.g.accountCreations.nextSweep = math.MaxInt64
			*f.now = tc.at
			if _, created := f.create(maxAccountCreationIPs + 1); created != tc.wantCreated {
				t.Fatalf("created = %t, want %t", created, tc.wantCreated)
			}
			wantTracked := maxAccountCreationIPs
			if tc.wantCreated {
				wantTracked = 1
			}
			if got := len(f.g.accountCreations.byIP); got != wantTracked {
				t.Fatalf("tracked addresses = %d, want %d", got, wantTracked)
			}
		})
	}
}

func TestAccountCreationLimitFollowsReloadedWindow(t *testing.T) {
	const limit = "accountManagerMaxAccountsPerIP = 2\n"
	for _, tc := range []struct {
		name        string
		reload      string
		at          int64
		wantCreated bool
		wantTracked int
	}{
		{"shorter window, elapsed under the new one", "accountManagerWindowSeconds = 1\n", 11000, true, 1},
		{"shorter window, not yet elapsed", "accountManagerWindowSeconds = 1\n", 10999, false, maxAccountCreationIPs},
		{"longer window, old one elapsed", "accountManagerWindowSeconds = 3600\n", 15000, false, maxAccountCreationIPs},
		{"same window, elapsed", "accountManagerWindowSeconds = 5\n", 15000, true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAccountCreationFixture(t, limit+"accountManagerWindowSeconds = 5\n")
			f.fill(maxAccountCreationIPs)
			f.g.accountCreations.nextSweep = math.MaxInt64
			f.g.ConfigHolder.Store(testConfig(t, limit+tc.reload))
			*f.now = tc.at
			if _, created := f.create(maxAccountCreationIPs + 1); created != tc.wantCreated {
				t.Fatalf("created = %t, want %t", created, tc.wantCreated)
			}
			if got := len(f.g.accountCreations.byIP); got != tc.wantTracked {
				t.Fatalf("tracked addresses = %d, want %d", got, tc.wantTracked)
			}
		})
	}
}

func TestAccountCreationLimitRefusalSkipsRepeatedSweeps(t *testing.T) {
	f := newAccountCreationFixture(t, "accountManagerMaxAccountsPerIP = 2\naccountManagerWindowSeconds = 5\n")
	f.fill(maxAccountCreationIPs)
	f.g.accountCreations.nextSweep = math.MaxInt64
	*f.now = 12000
	f.create(maxAccountCreationIPs + 1)
	if got := f.g.accountCreations.oldestLast; got != 10000 {
		t.Fatalf("oldest creation after a refused sweep = %d, want 10000", got)
	}
	f.g.accountCreations.byIP[1] = []int64{1}
	f.create(maxAccountCreationIPs + 1)
	if _, kept := f.g.accountCreations.byIP[1]; !kept {
		t.Fatal("a refusal before the earliest expiry must not sweep the table")
	}
}

func TestAccountCreationLimitPersistenceFailure(t *testing.T) {
	f := newAccountCreationFixture(t, "accountManagerMaxAccountsPerIP = 2\naccountManagerWindowSeconds = 5\n")
	f.fill(maxAccountCreationIPs)
	f.store.fail = true
	if msg, created := f.create(1); created || msg != accountCreationFailed {
		t.Fatalf("known address with a failed insert = (%q, %t)", msg, created)
	}
	if got := len(f.g.accountCreations.byIP[1]); got != 1 {
		t.Fatalf("failed creation changed the history to %d entries", got)
	}
	calls := f.store.calls
	if msg, created := f.create(maxAccountCreationIPs + 1); created || msg != accountCreationRefused || f.store.calls != calls {
		t.Fatalf("new address on a full table = (%q, %t), calls %d -> %d", msg, created, calls, f.store.calls)
	}
}

func TestAccountCreationLimitDisabledKeepsNoState(t *testing.T) {
	f := newAccountCreationFixture(t, "")
	for ip := uint32(1); ip <= 100; ip++ {
		if _, created := f.create(ip); !created {
			t.Fatalf("create from %d refused with the limit disabled", ip)
		}
	}
	if l := &f.g.accountCreations; l.byIP != nil || l.saturated != 0 {
		t.Fatalf("disabled limit kept state: %d entries, %d refusals", len(l.byIP), l.saturated)
	}
}

func TestAccountCreationLimitSaturationNoticeIsRateLimited(t *testing.T) {
	f := newAccountCreationFixture(t, "accountManagerMaxAccountsPerIP = 2\naccountManagerWindowSeconds = 3600\n")
	f.fill(maxAccountCreationIPs)
	notices := func() int {
		n := 0
		for _, line := range f.logs.lines() {
			if strings.Contains(line, "tracking is full") {
				n++
			}
		}
		return n
	}
	for _, tc := range []struct {
		at   int64
		want int
	}{
		{10000, 1},
		{10001, 1},
		{69999, 1},
		{70000, 2},
		{5000, 3},
	} {
		*f.now = tc.at
		f.create(maxAccountCreationIPs + 1)
		if got := notices(); got != tc.want {
			t.Fatalf("at %d: %d notices, want %d", tc.at, got, tc.want)
		}
	}
	if f.g.accountCreations.saturated != 5 {
		t.Fatalf("saturation counter = %d, want 5", f.g.accountCreations.saturated)
	}
}

type accountManagerFixtureStore struct {
	*fakeStore
	created []persist.CharacterCreation
	renamed []string
}

func (f *accountManagerFixtureStore) CreateCharacter(in persist.CharacterCreation) bool {
	f.created = append(f.created, in)
	return true
}
func (f *accountManagerFixtureStore) ChangeName(_ uint32, newName, oldName string) bool {
	f.renamed = append(f.renamed, oldName, newName)
	return true
}
func (f *accountManagerFixtureStore) RemovePlayerBanishment(guid uint32, typ persist.PlayerBan) bool {
	delete(f.locked, guid)
	return typ == persist.PlayerBanLock
}

func TestAccountRecoveryKeyRejectsRepeatsOfPreviousDigit(t *testing.T) {
	if accountDiffRNGConstant() {
		t.Skip("constant draws allow repeated digits")
	}
	g := &Game{}
	for range 256 {
		groups := strings.Split(g.generateAccountRecoveryKey(false), "-")
		if len(groups) != 4 {
			t.Fatalf("recovery key has %d groups, want 4", len(groups))
		}
		for _, group := range groups {
			if len(group) != 4 {
				t.Fatalf("recovery key group length = %d, want 4", len(group))
			}
			var previousDigit rune
			for _, char := range group {
				if char < '2' || char > '9' {
					continue
				}
				if char == previousDigit {
					t.Fatal("recovery key group repeats its previous digit")
				}
				previousDigit = char
			}
		}
	}
}

type rejectingAccountCredentialStore struct {
	*fakeStore
	password, recovery string
}

func (*rejectingAccountCredentialStore) LoadAccount(uint32, bool) persist.Account {
	return persist.Account{RecoveryKey: "0"}
}

func (*rejectingAccountCredentialStore) ValidRecoveryKey(uint32, string) bool { return true }

func (s *rejectingAccountCredentialStore) SetPassword(_ uint32, password string) bool {
	s.password = password
	return false
}

func (s *rejectingAccountCredentialStore) SetRecoveryKey(_ uint32, key string) bool {
	s.recovery = key
	return false
}

func TestAccountWritesPropagatePersistenceFailures(t *testing.T) {
	s := newScenario(t, "")
	s.must(func() {
		g := s.g
		store := &rejectingAccountCredentialStore{fakeStore: s.store}
		g.SetPersistence(store)
		p := barePlayer(g, "Account Manager", 1, 0, 0)
		const newPassword = "test-password"
		p.manager.pending, p.manager.state[5] = newPassword, true
		if got := p.manageExistingAccount("yes", "yes"); store.password != newPassword || !strings.Contains(got, "could not") {
			t.Error("the password exchange must inform the write failure")
		}
		p.manager.state[10] = true
		if got := p.manageExistingAccount("yes", "yes"); store.recovery == "" || !strings.Contains(got, "could not") ||
			strings.Contains(got, store.recovery) {
			t.Error("the unrecorded recovery key must not be presented to the player")
		}
		store.password = ""
		p.manager.state[6], p.manager.state[8] = true, true
		if got, created := p.manageNewAccount("test-recovery-key", "test-recovery-key"); created ||
			store.password == "" || !strings.Contains(got, "could not") || strings.Contains(got, store.password) {
			t.Error("the unsaved recovery password should not be presented to the player")
		}
		if got, _ := p.manageNewAccount("recover", "recover"); got != "What was your account name?" {
			t.Errorf("the player should be able to restart recovery: %q", got)
		}
	})
}

func TestAccountManagerReportsCharacterDeletionFailure(t *testing.T) {
	g := NewGame(nil, nil)
	g.SetPersistence(newFakeStore())
	p := barePlayer(g, "Account Manager", 1, 0, 0)
	for _, step := range []struct{ command, want string }{
		{"account", "Do you want to change your 'password', request a 'recovery key', add a 'character', or 'delete' a character?"},
		{"delete", "Which character would you like to delete?"},
		{"Missing Character", "Do you really want to delete the character named Missing Character?"},
		{"yes", "An error occurred while deleting your character. Either the character does not belong to you or it doesn't exist."},
		{"delete", "Which character would you like to delete?"},
	} {
		if got := p.manageExistingAccount(step.command, strings.ToLower(step.command)); got != step.want {
			t.Errorf("after %q got %q, want %q", step.command, got, step.want)
		}
	}
}
