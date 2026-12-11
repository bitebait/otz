// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
)

// Finite deadlines can be negative before the Unix epoch. A deadline of zero denotes permanence.
func TestStatusAndWorldAgreeOnNegativeGhostDeadline(t *testing.T) {
	timed := func(id enums.ConditionId, ticks int32) ConditionSpec {
		return ConditionSpec{Type: conditionGamemaster, ID: id, Ticks: ticks}
	}
	t.Run("negative end time", func(t *testing.T) {
		e := stateScenario(t, "", time.Unix(10, 0))
		e.s.must(func() {
			g, alice := e.s.g, e.s.pl("Alice")
			entry := func() PlayerInfo {
				for _, v := range g.Status.Players() {
					if v.Name == "Alice" {
						return v
					}
				}
				t.Fatal("Alice absent status")
				return PlayerInfo{}
			}
			e.vs.now = -100
			alice.addCondition(timed(enums.CONDITIONID_DEFAULT, 10))
			if got := entry(); got.Ghost || got.GhostUntil != -90 {
				t.Fatalf("The negative end goes to the vision: %+v, expected Ghost=false GhostUntil=-90", got)
			}
			for _, step := range []struct {
				at   int64
				want bool
			}{{-100, true}, {-91, true}, {-90, true}, {-89, false}} {
				e.vs.now = step.at
				if got := entry().IsGhostAt(g.now()); got != step.want || alice.IsGhost() != step.want {
					t.Errorf("in %d: hidden status=%t, hidden world=%t, expected %t", step.at, got, alice.IsGhost(), step.want)
				}
			}
			e.vs.now = -100
			alice.addCondition(timed(enums.ConditionId(1), 30))
			if got := entry().GhostUntil; got != -70 {
				t.Errorf("greatest end between two negatives: %d, expected -70", got)
			}
			alice.addCondition(timed(enums.ConditionId(2), 20))
			if got := entry().GhostUntil; got != -70 {
				t.Errorf("a lower negative end after does not lower the largest: %d, expected -70", got)
			}
			alice.addCondition(timed(enums.ConditionId(3), 300))
			if got := entry().GhostUntil; got != 200 {
				t.Errorf("higher end between negative and positive: %d, expected 200", got)
			}
		})
	})
	t.Run("an end of exactly 0 means no end", func(t *testing.T) {
		e := stateScenario(t, "", time.Unix(10, 0))
		e.s.must(func() {
			g, alice := e.s.g, e.s.pl("Alice")
			e.vs.now = -10
			alice.addCondition(timed(enums.CONDITIONID_DEFAULT, 10))
			var got PlayerInfo
			for _, v := range g.Status.Players() {
				if v.Name == "Alice" {
					got = v
				}
			}
			e.vs.now = 1000
			if !got.Ghost || !got.IsGhostAt(g.now()) || !alice.IsGhost() {
				t.Errorf("End 0 valley endless, in the world and status: %+v vision, isGhost=%t", got, alice.IsGhost())
			}
		})
	})
}

// Status replies must reflect changes made after login publishes the player.
func TestStatusSnapshotFollowsLevelVocationAndGhost(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, alice := e.s.g, e.s.pl("Alice")
		entry := func() PlayerInfo {
			for _, pl := range g.Status.Players() {
				if pl.Name == "Alice" {
					return pl
				}
			}
			t.Fatal("Alice absent status")
			return PlayerInfo{}
		}
		first := entry()

		alice.addExperience(expForLevel(alice.level+2) - alice.experience)
		if got := entry(); got.Level != alice.level || got.Level <= first.Level {
			t.Errorf("status publishes current level: %d (%d player, before %d)", got.Level, alice.level, first.Level)
		}
		alice.removeExperience(alice.experience-expForLevel(alice.level-1), true)
		if got := entry(); got.Level != alice.level {
			t.Errorf("After losing level: %d (%d player)", got.Level, alice.level)
		}

		other := uint32(1)
		if alice.vocationID == other {
			other = 2
		}
		alice.setVocation(other)
		if got := entry(); got.Vocation != other {
			t.Errorf("status publishes the current vocation: %d, expected %d", got.Vocation, other)
		}

		grp := *alice.group
		grp.GhostAccess = 5
		alice.group = &grp
		if !g.TalkFunction("ghost", &alice.Creature, "/ghost", "") || !entry().Ghost {
			t.Error("get in ghost: status marks the player as ghost")
		}
		if !g.TalkFunction("ghost", &alice.Creature, "/ghost", "") || entry().Ghost {
			t.Error("quit ghost: status shows player again")
		}
		cannot := *alice.group
		cannot.Flags |= 1 << uint(enums.PlayerFlag_CannotBeSeen)
		alice.setGroup(&cannot)
		if !entry().Ghost {
			t.Error("the group's flag CannotBeSeen is also isGhost")
		}
	})
}

// Ghost validity is inclusive at the deadline and checked when answering a status query.
func TestStatusSnapshotGhostDeadlineDecidedAtQueryTime(t *testing.T) {
	const start = int64(10000)
	timed := func(id enums.ConditionId, subID uint32, ticks int32) ConditionSpec {
		return ConditionSpec{Type: conditionGamemaster, ID: id, SubID: subID, Ticks: ticks}
	}
	type env struct {
		e     *stateEnv
		entry func() PlayerInfo
		agree func(label string)
	}
	setup := func(t *testing.T) *env {
		t.Helper()
		e := stateScenario(t, "", time.UnixMilli(start))
		v := &env{e: e}
		v.entry = func() PlayerInfo {
			for _, pl := range e.s.g.Status.Players() {
				if pl.Name == "Alice" {
					return pl
				}
			}
			t.Fatal("Alice absent status")
			return PlayerInfo{}
		}
		v.agree = func(label string) {
			t.Helper()
			alice := e.s.pl("Alice")
			if got, want := v.entry().IsGhostAt(e.s.g.now()), alice.IsGhost(); got != want {
				t.Errorf("%s: IsGhostAt (%d)=%t, isGhost=%t (%+v vision)", label, e.s.g.now(), got, want, v.entry())
			}
		}
		return v
	}

	t.Run("the deadline passes without a new publication", func(t *testing.T) {
		v := setup(t)
		v.e.s.must(func() {
			g, alice := v.e.s.g, v.e.s.pl("Alice")
			alice.addCondition(timed(enums.CONDITIONID_DEFAULT, 0, 10))
			snap := v.entry()
			if snap.Ghost || snap.GhostUntil != start+10 {
				t.Fatalf("Condition with deadline: vision %+v, want Ghost=false GhostUntil=%d", snap, start+10)
			}
			for _, step := range []struct {
				at   int64
				want bool
			}{{start + 9, true}, {start + 10, true}, {start + 11, false}} {
				v.e.vs.now = step.at
				if got := v.entry(); got != snap {
					t.Errorf("in %d the vision changed without publication: %+v → %+v", step.at, snap, got)
				}
				if got := v.entry().IsGhostAt(g.now()); got != step.want {
					t.Errorf("IsGhostAt (%d)=%t, expected %t", step.at, got, step.want)
				}
				v.agree("at " + strconv.FormatInt(step.at, 10))
			}
		})
	})
	t.Run("extending the deadline republishes the end time", func(t *testing.T) {
		v := setup(t)
		v.e.s.must(func() {
			alice := v.e.s.pl("Alice")
			alice.addCondition(timed(enums.CONDITIONID_DEFAULT, 0, 10))
			v.e.vs.now = start + 5
			alice.addCondition(timed(enums.CONDITIONID_DEFAULT, 0, 100))
			if got := v.entry().GhostUntil; got != start+105 {
				t.Errorf("GhostUntil after renewal=%d, expected %d", got, start+105)
			}
			v.e.vs.now = start + 20
			v.agree("after the old deadline")
			if !v.entry().IsGhostAt(v.e.s.g.now()) {
				t.Error("the renewal keeps the player hidden after the old deadline")
			}
		})
	})
	t.Run("no deadline, several deadlines, and another subID", func(t *testing.T) {
		v := setup(t)
		v.e.s.must(func() {
			alice := v.e.s.pl("Alice")
			alice.addCondition(timed(enums.ConditionId(1), 0, 100))
			alice.addCondition(timed(enums.ConditionId(2), 0, 10))
			if got := v.entry(); got.Ghost || got.GhostUntil != start+100 {
				t.Errorf("Two deadlines: %+v view, want the biggest end %d", got, start+100)
			}
			alice.addCondition(timed(enums.ConditionId(3), 0, 50))
			if got := v.entry().GhostUntil; got != start+100 {
				t.Errorf("a shorter deadline after does not lower the end: %d, expected %d", got, start+100)
			}
			v.e.vs.now = start + 60
			v.agree("one deadline has not expired")
			endless, _ := alice.addCondition(timed(enums.CONDITIONID_DEFAULT, 0, -1))
			if got := v.entry(); !got.Ghost {
				t.Errorf("Endless condition: %+v vision, want Ghost=true", got)
			}
			v.e.vs.now = start + 100000
			v.agree("no end")
			alice.removeConditionInstance(endless) // Expired conditions remain in the list before think removes them.
			if got := v.entry(); got.Ghost {
				t.Errorf("After removing the endless condition: %+v", got)
			}
			v.agree("only expired deadlines")
		})
		v = setup(t)
		v.e.s.must(func() {
			alice := v.e.s.pl("Alice")
			alice.addCondition(timed(enums.CONDITIONID_DEFAULT, 1, 100)) // Only GAMEMASTER_INVISIBLE (sub-ID 0) counts as ghost.
			if got := v.entry(); got.Ghost || got.GhostUntil != 0 {
				t.Errorf("Another subID is not ghost: %+v", got)
			}
			v.agree("different sub-ID")
		})
	})
	t.Run("condition suppression publishes again", func(t *testing.T) {
		v := setup(t)
		v.e.s.must(func() {
			g, alice := v.e.s.g, v.e.s.pl("Alice")
			alice.addCondition(timed(enums.CONDITIONID_DEFAULT, 0, -1))
			if !v.entry().Ghost {
				t.Fatal("fixture: Alice in ghost")
			}
			ring := &items.ItemType{}
			ring.Abilities.ConditionSuppressions = int32(conditionGamemaster)
			g.applyEquipAbilities(alice, ring, SLOT_RING, false)
			if got := v.entry(); got.Ghost || got.GhostUntil != 0 {
				t.Errorf("with the suppression connected the status does not hide Alice: %+v", got)
			}
			v.agree("suppression on")
			g.applyEquipAbilities(alice, ring, SLOT_RING, true)
			if !v.entry().Ghost {
				t.Error("taking Alice suppression back to ghost in status")
			}
			v.agree("suppression off")
		})
	})
}

func TestStatusSnapshot(t *testing.T) {
	start := time.UnixMilli(100_000)
	b := NewStatusBoard(start)
	if got := b.Uptime(start.Add(-2 * time.Second)); got != 0 {
		t.Errorf("uptime after clock rollback = %d, want 0", got)
	}
	if got := b.Uptime(start.Add(2999 * time.Millisecond)); got != 2 {
		t.Errorf("uptime = %d, want 2", got)
	}

	b.SetPlayers([]PlayerInfo{{Name: "Alice", Level: 42}, {Name: "Bob", Ghost: true}})
	snapshot := b.Players()
	snapshot[0] = snapshot[1]
	current := b.Players()
	if current[0] != (PlayerInfo{Name: "Alice", Level: 42}) || current[1] != (PlayerInfo{Name: "Bob", Ghost: true}) {
		t.Errorf("mutating a reader's slice changed the published players: %+v", current)
	}
}

func TestStatusDimensions(t *testing.T) {
	board := NewStatusBoard()
	board.SetMapDimensions(65_535, 65_536)
	if w, h := board.MapDimensions(); w != 65_535 || h != 65_536 {
		t.Errorf("World dimensions: %d × %d, expected 65535 × 65536", w, h)
	}
}

func TestUptimeTruncationAndWrap(t *testing.T) {
	start := time.Unix(17, 0)
	board := NewStatusBoard()
	mustEq(t, "uptime before the first status", board.Uptime(start), 0)
	board.Touch(start)
	board.Touch(start.Add(time.Second))
	for _, tc := range []struct {
		elapsed time.Duration
		want    uint32
	}{
		{-999 * time.Millisecond, 0},
		{-time.Second, 0},
		{999 * time.Millisecond, 0},
		{time.Second, 1},
		{4_294_967_295 * time.Second, 4_294_967_295},
		{4_294_967_296 * time.Second, 0},
	} {
		if got := board.Uptime(start.Add(tc.elapsed)); got != tc.want {
			t.Errorf("Uptime after %v: %d, expected %d", tc.elapsed, got, tc.want)
		}
	}
	mustEq(t, "one millisecond before the epoch truncates to zero", StatusMillis(time.Unix(-1, 999_000_001)), 0)
}

func TestStatusBoardStoresWorldMetadataAndPlayerSnapshots(t *testing.T) {
	b := NewStatusBoard(time.Unix(100, 0))
	if b.IsOnline("Ana") || b.Players() != nil {
		t.Error("Before the first SetPlayers there's no one")
	}
	src := []PlayerInfo{{Name: "Ana Maria", Level: 12, Vocation: 4}, {Name: "Bob", Level: 3}}
	b.SetPlayers(src)
	src[0].Name = "mudou"
	if !b.IsOnline("ana MARIA") || !b.IsOnline("bob") || b.IsOnline("mudou") || b.IsOnline("") {
		t.Error("IsOnline does not distinguish case")
	}
	if got := b.Players(); len(got) != 2 || got[0] != (PlayerInfo{Name: "Ana Maria", Level: 12, Vocation: 4}) {
		t.Errorf("Players = %v", got)
	}
	b.SetMotdID(7)
	b.SetMonstersOnline(5)
	b.SetNpcsOnline(2)
	b.SetMapDimensions(1000, 900)
	if w, h := b.MapDimensions(); b.MotdID() != 7 || b.MonstersOnline() != 5 || b.NpcsOnline() != 2 || w != 1000 || h != 900 {
		t.Error("atomic values")
	}
	if b.State() != GAMESTATE_STARTUP || b.Start().Unix() != 100 {
		t.Error("initial state")
	}
}

func TestStatusBoardSupportsConcurrentPlayerSnapshotReadsAndWrites(t *testing.T) {
	board := NewStatusBoard()
	visible := []PlayerInfo{{Name: "Alice", Level: 1}, {Name: "Bob", Level: 1}}
	names := []string{"Alice", "Ghost", "Bob"}
	board.SetPlayersAndNames(visible, names)
	initial := board.Players()

	stop := make(chan struct{})
	var readers sync.WaitGroup
	for i := 0; i < 4; i++ {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				players := board.Players()
				if len(players) < 1 || len(players) > 2 || players[0].Name != "Alice" {
					t.Errorf("Invalid status list: %v", players)
					return
				}
				if len(players) == 2 && (players[1].Name != "Bob" || players[0].Level != players[1].Level) {
					t.Errorf("inconsistent status list: %v", players)
					return
				}
				if !board.IsOnline("aLiCe") || !board.IsOnline("Ghost") || board.IsOnline("Nobody") {
					t.Error("online player consultation inconsistent")
					return
				}
			}
		}()
	}

	for i := uint32(0); i < 20_000; i++ {
		visible[0].Level, visible[1].Level = i+2, i+2
		n := 1 + int(i%2)
		board.SetPlayersAndNames(visible[:n], names[:n+1])
	}
	close(stop)
	readers.Wait()
	if initial[0].Level != 1 || initial[1].Level != 1 {
		t.Errorf("initial view changed: %v", initial)
	}
}

func TestStatusPlayersView(t *testing.T) {
	list := []PlayerInfo{{Name: "Alice", Level: 20, Vocation: 4}, {Name: "Bob", Level: 8, GhostUntil: 50}}
	tests := []struct {
		name      string
		publish   func(b *StatusBoard)
		wantLen   int
		wantNames []string
	}{
		{name: "nothing published", publish: func(*StatusBoard) {}},
		{name: "empty list", publish: func(b *StatusBoard) { b.SetPlayers(nil) }},
		{name: "two players", publish: func(b *StatusBoard) { b.SetPlayers(list) }, wantLen: 2, wantNames: []string{"Alice", "Bob"}},
		{name: "ghost names stay out of the list", wantLen: 1, wantNames: []string{"Alice"},
			publish: func(b *StatusBoard) { b.SetPlayersAndNames(list[:1], []string{"Alice", "Hidden"}) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := NewStatusBoard()
			tt.publish(b)
			v := b.StatusPlayersView()
			if v.Len() != tt.wantLen {
				t.Fatalf("Len = %d, want %d", v.Len(), tt.wantLen)
			}
			for i, name := range tt.wantNames {
				if got := v.At(i); got.Name != name || got != b.Players()[i] {
					t.Fatalf("At(%d) = %+v, want %q", i, got, name)
				}
			}
		})
	}
}

func TestStatusPlayersViewIdentityFollowsPublication(t *testing.T) {
	b := NewStatusBoard()
	empty1, empty2 := b.StatusPlayersView(), b.StatusPlayersView()
	if empty1 != empty2 {
		t.Fatal("two views of an empty board differ")
	}
	list := []PlayerInfo{{Name: "Alice", Level: 20}}
	b.SetPlayers(list)
	first := b.StatusPlayersView()
	again := b.StatusPlayersView()
	if first != again {
		t.Fatal("one publication produced two identities")
	}
	b.SetPlayers(list)
	second := b.StatusPlayersView()
	if first == second {
		t.Fatal("a new publication kept the old identity")
	}
	b.SetPlayers([]PlayerInfo{{Name: "Bob", Level: 1}})
	if first.Len() != 1 || first.At(0).Name != "Alice" || second.At(0).Name != "Alice" {
		t.Fatal("a later publication changed an earlier view")
	}
	list[0].Name = "Changed"
	if first.At(0).Name != "Alice" {
		t.Fatal("the view shares the caller's slice")
	}
	got := first.At(0)
	got.Name = "Local"
	if first.At(0).Name != "Alice" {
		t.Fatal("At returned the stored item instead of a copy")
	}
}

func TestStatusPlayersViewReadsWithoutCopying(t *testing.T) {
	b := NewStatusBoard()
	b.SetPlayers([]PlayerInfo{{Name: "Alice", Level: 20}, {Name: "Bob", Level: 8}})
	var level uint32
	if allocs := testing.AllocsPerRun(100, func() {
		view := b.StatusPlayersView()
		for i := 0; i < view.Len(); i++ {
			level += view.At(i).Level
		}
	}); allocs != 0 {
		t.Fatalf("reading the view allocated %v times", allocs)
	}
}
