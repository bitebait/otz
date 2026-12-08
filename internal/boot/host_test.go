// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/persist/persisttest"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/world"
)

type castOwnerRecords struct{ persisttest.Stub }

func (castOwnerRecords) LoadPlayer(string, bool) (persist.PlayerRecord, bool) {
	return persist.PlayerRecord{
		GUID: 1, AccountID: 1, Level: 1, Health: 100, HealthMax: 100, TownID: 1,
	}, true
}

func (castOwnerRecords) UpdateOnlineStatus(uint32, bool) bool { return true }

func TestHost_KickCastViewer(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.lua")
	if err := os.WriteFile(configPath, []byte("enableCast = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		t.Fatal(err)
	}
	g := world.NewGame(nil, nil)
	g.Config = cfg
	g.SetPersistence(castOwnerRecords{})
	temple := position.New(100, 100, 7)
	if err := g.LoadTile(temple, 0, 0, nil); err != nil {
		t.Fatal(err)
	}
	town := world.NewTown(1)
	town.SetPosition(temple)
	g.Towns.Add(1, town)

	ownerClient := new(evClient)
	g.Login(world.LoginRequest{Name: "Caster", AccountID: 1}, ownerClient)
	owner := g.PlayerByName("Caster")
	if owner == nil {
		t.Fatalf("caster login failed: %v", ownerClient.events())
	}
	owner.SetCasting(true)
	ticket, reason := g.AuthenticateCast("Caster", "")
	if reason != "" {
		t.Fatal(reason)
	}
	viewer := new(evClient)
	g.Login(world.LoginRequest{Mode: world.LoginViewer, Cast: ticket}, viewer)
	if !viewer.has("viewer:") {
		t.Fatalf("viewer login failed: %v", viewer.events())
	}

	h := host{}
	player := h.WrapPlayer(owner)
	viewers := h.CastViewers(player)
	if len(viewers) != 1 {
		t.Fatalf("cast viewers = %v, want one viewer", viewers)
	}
	name := viewers[0].Name
	if h.KickCastViewer(nil, name) {
		t.Fatal("kicking a viewer without a caster succeeded")
	}
	if !h.KickCastViewer(player, name) {
		t.Fatal("kicking a connected viewer failed")
	}
	if !viewer.has("disconnect") || len(h.CastViewers(player)) != 0 {
		t.Fatalf("viewer was not disconnected and removed: %v", viewer.events())
	}
	if h.KickCastViewer(player, name) {
		t.Fatal("kicking the removed viewer succeeded")
	}
}

func TestCastMirrorsSkillsStatsAndConditions860(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{
		config:          "enableCast=true\n",
		noAmbientSpawns: true,
		place:           placeObservedGameCharacters(levelEightKnight, levelEightKnight, nil, nil),
	})
	alice, bob := w.clients["Alice"], w.clients["Bob"]
	w.onQueue(func(g *world.Game) {
		g.PlayerByName("Alice").SetCasting(true)
		g.PlayerByName("Bob").SetCasting(true)
	})

	const timeout = 3 * time.Second
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(w.port))
	dialViewer := func(owner string) *testclient.Game {
		t.Helper()
		viewer, err := testclient.DialGame(addr, testclient.GameParams{
			Character: owner, Timeout: timeout,
			Items: func(cid uint16) testclient.ItemKind {
				it := w.s.Items.ByClientID(int32(cid))
				return testclient.ItemKind{HasCount: it.Stackable || it.IsSplash() || it.IsFluidContainer(), Ground: it.IsGroundTile(), OnTop: it.AlwaysOnTop}
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = viewer.Close() })
		if _, err := viewer.WaitOp(0x64, timeout); err != nil {
			t.Fatalf("joining %s's cast: %v; %s", owner, err, formatGameEventHistory(viewer.Hist))
		}
		if got, want := viewer.V.Self, w.clients[owner].V.Self; got != want {
			t.Fatalf("cast of %s: id on map = %d, expected %d", owner, got, want)
		}
		return viewer
	}

	peers := [...]struct {
		name   string
		client *testclient.Game
		inCast bool
	}{
		{"Alice", alice, true},
		{"Alice/espectador 1", dialViewer("Alice"), true},
		{"Alice/espectador 2", dialViewer("Alice"), true},
		{"Bob", bob, false},
		{"Bob/espectador", dialViewer("Bob"), false},
	}

	checkStep := func(t *testing.T, step string, change func(*world.Game), skills *testclient.Skills, stats *testclient.Stats) {
		t.Helper()
		var want []byte
		if skills != nil {
			want = append(want, 0xA1)
		}
		if stats != nil {
			want = append(want, 0xA0)
		}
		var marks [len(peers)]int
		for i, p := range peers {
			marks[i] = len(p.client.Hist)
		}
		w.onQueue(change)
		// The 0xAB reply follows the condition packets on the same queue.
		for _, p := range peers {
			if err := p.client.RequestChannels(); err != nil {
				t.Fatalf("%s/%s: 0x97: %v", step, p.name, err)
			}
		}
		for i, p := range peers {
			if _, err := p.client.WaitOp(0xAB, timeout); err != nil {
				t.Fatalf("%s/%s: 0xAB: %v", step, p.name, err)
			}
			hist := p.client.Hist[marks[i]:]
			var ops []byte
			for _, e := range hist {
				switch e.Op {
				case 0xA1:
					ops = append(ops, e.Op)
					if p.inCast && skills != nil && (e.Skills == nil || *e.Skills != *skills) {
						t.Errorf("%s/%s: skills = %v, expected %v", step, p.name, e.Skills, skills)
					}
				case 0xA0:
					ops = append(ops, e.Op)
					if p.inCast && stats != nil &&
						(e.Stats == nil || e.Stats.MaxMana != stats.MaxMana || e.Stats.MagicLevel != stats.MagicLevel) {
						t.Errorf("%s/%s: stats = %+v, expected maximum mana %d and magic level %d", step, p.name, e.Stats, stats.MaxMana, stats.MagicLevel)
					}
				}
			}
			expected := want
			if !p.inCast {
				expected = nil
			}
			if !slices.Equal(ops, expected) {
				t.Errorf("%s/%s: skills/stats = % X, expected % X; %s", step, p.name, ops, expected, formatGameEventHistory(hist))
			}
		}
	}

	const attributes = uint32(enums.ConditionAttributes)
	pid := alice.V.Self
	baseSkills, baseStats := alice.V.Skills, alice.V.Stats
	for _, tc := range []struct {
		name          string
		skills, stats bool
	}{
		{"skills_e_stats", true, true},
		{"so_skills", true, false},
		{"so_stats", false, true},
		{"deltas_zero", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := world.ConditionSpec{Type: attributes, ID: enums.CONDITIONID_COMBAT, SubID: 224, Ticks: -1}
			var applySkills, endSkills *testclient.Skills
			var applyStats, endStats *testclient.Stats
			if tc.skills {
				spec.Skills[enums.SKILL_CLUB], spec.Skills[enums.SKILL_SHIELD] = 5, 7
				added := baseSkills
				added[enums.SKILL_CLUB][world.SKILL_LEVEL] += 5
				added[enums.SKILL_SHIELD][world.SKILL_LEVEL] += 7
				applySkills, endSkills = &added, &baseSkills
			}
			if tc.stats {
				spec.Stats[enums.STAT_MAXMANA], spec.Stats[enums.STAT_MAGICLEVEL] = 17, 3
				added := baseStats
				added.MaxMana += 17
				added.MagicLevel += 3
				applyStats, endStats = &added, &baseStats
			}
			checkStep(t, "aplicar", func(g *world.Game) {
				if !g.ApplyCondition(pid, spec) || !g.PlayerByID(pid).HasCondition(attributes, spec.SubID) {
					t.Error("the condition was not applied.")
				}
			}, applySkills, applyStats)
			checkStep(t, "remover", func(g *world.Game) {
				if !g.RemoveCondition(pid, attributes, spec.SubID) || g.PlayerByID(pid).HasCondition(attributes, spec.SubID) {
					t.Error("condition not removed")
				}
			}, endSkills, endStats)
		})
	}
}

func TestCastMirrorsVisibleCombatDamageAndSkulls860(t *testing.T) {
	place := placeObservedGameCharacters(levelEightKnight, levelEightKnight, [][2]int32{{9, 0}}, nil)
	w := startObservedGame(t, observedGameConfig{
		config:          "enableCast=true\n",
		noAmbientSpawns: true,
		login:           []string{"Alice", "Bob"},
		place: func(s *Server) []gameTestCharacter {
			players := place(s)
			if players == nil {
				return nil
			}
			pos := players[0].pos
			carol := levelEightKnight
			carol.id, carol.name, carol.pos = 22, "Carol", gameTestPosition(int32(pos.X)+9, int32(pos.Y), int32(pos.Z))
			return append(players, carol)
		},
	})
	w.login("Carol")
	w.onQueue(func(g *world.Game) {
		for _, name := range []string{"Alice", "Bob", "Carol"} {
			g.PlayerByName(name).SetCasting(true)
		}
		if g.PlayerByName("Carol").CanSee(g.PlayerByName("Bob").Position()) {
			t.Error("Carol must be in search of the map (10 houses), but outside the view window")
		}
	})

	const timeout = 3 * time.Second
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(w.port))
	dialViewer := func(owner string) *testclient.Game {
		t.Helper()
		c, err := testclient.DialGame(addr, testclient.GameParams{
			Character: owner, Timeout: timeout,
			Items: func(cid uint16) testclient.ItemKind {
				it := w.s.Items.ByClientID(int32(cid))
				return testclient.ItemKind{HasCount: it.Stackable || it.IsSplash() || it.IsFluidContainer(), Ground: it.IsGroundTile(), OnTop: it.AlwaysOnTop}
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		if _, err := c.WaitOp(0x64, timeout); err != nil || c.V.Self != w.clients[owner].V.Self {
			t.Fatalf("cast map of %s: id %d, error %v", owner, c.V.Self, err)
		}
		return c
	}

	peers := [...]struct {
		name, owner string
		client      *testclient.Game
	}{
		{"Alice", "Alice", w.clients["Alice"]},
		{"Alice/viewer", "Alice", dialViewer("Alice")},
		{"Bob", "Bob", w.clients["Bob"]},
		{"Bob/viewer 1", "Bob", dialViewer("Bob")},
		{"Bob/viewer 2", "Bob", dialViewer("Bob")},
		{"Carol", "Carol", w.clients["Carol"]},
		{"Carol/viewer", "Carol", dialViewer("Carol")},
	}
	type update struct {
		op    byte
		id    uint32
		value uint32
	}
	check := func(stage string, act func(*world.Game), expected map[string][]update) {
		t.Helper()
		var marks [len(peers)]int
		for i, p := range peers {
			marks[i] = len(p.client.Hist)
		}
		w.onQueue(act)
		// 0xAB follows the action on each session, including viewers.
		for _, p := range peers {
			if err := p.client.RequestChannels(); err != nil {
				t.Fatalf("%s/%s: 0x97: %v", stage, p.name, err)
			}
		}
		for i, p := range peers {
			if _, err := p.client.WaitOp(0xAB, timeout); err != nil {
				t.Fatalf("%s/%s: 0xAB: %v", stage, p.name, err)
			}
			hist := p.client.Hist[marks[i]:]
			var got []update
			for _, e := range hist {
				switch e.Op {
				case 0x86:
					got = append(got, update{e.Op, e.ID, uint32(e.Color)})
				case 0x8C:
					got = append(got, update{e.Op, e.ID, e.Value})
				}
			}
			if want := expected[p.owner]; !slices.Equal(got, want) {
				t.Errorf("%s/%s: mark and life = %+v, expected %+v; %s", stage, p.name, got, want, formatGameEventHistory(hist))
			}
		}
	}

	a, b := w.clients["Alice"].V.Self, w.clients["Bob"].V.Self
	hit := update{0x8C, b, 95} // 400 HP - (40 / 2 for PvP), ceil(380 * 100 / 400).
	check("damage", func(g *world.Game) {
		p := world.NewCombatParams()
		p.Type = enums.COMBAT_PHYSICALDAMAGE
		if !g.CombatHealth(a, b, -40, -40, p) || g.PlayerByID(b).Health() != 380 {
			t.Error("Alice blow should take 20 HP out of Bob")
		}
	}, map[string][]update{
		"Alice": {hit, hit},
		"Bob":   {{0x86, a, 0}, hit, hit}, // Player::blockHit: private mark on Alice before both HP updates.
	})

	check("cure in ghost", func(g *world.Game) {
		bob := g.PlayerByID(b)
		bob.SetGroup(2) // Tutor has ghostAccess 1, above Alice and Carol.
		if !g.TalkFunction("ghost", &bob.Creature, "/ghost", "") || !bob.IsGhost() ||
			g.PlayerByID(a).CanSeeCreature(&bob.Creature) {
			t.Error("Bob was supposed to be invisible to the cast of Alice")
		}
		g.CreatureAddHealth(&bob.Creature, 20, enums.MAGIC_EFFECT_NONE, enums.COLOR_NONE, false)
	}, map[string][]update{"Bob": {{0x8C, b, 100}}})
}

func TestCastMirrorsPartyShieldsWithinSight860(t *testing.T) {
	var distant position.Position
	place := placeObservedGameCharacters(levelEightKnight, levelEightKnight, [][2]int32{{1, 0}, {11, 0}}, func(_ *Server, x, y, z int32) {
		distant = gameTestPosition(x+11, y, z)
	})
	w := startObservedGame(t, observedGameConfig{
		config:          "enableCast=true\n",
		noAmbientSpawns: true,
		place: func(s *Server) []gameTestCharacter {
			players := place(s)
			if players == nil {
				return nil
			}
			pos := players[0].pos
			carol := levelEightKnight
			carol.id, carol.name, carol.pos = 22, "Carol", gameTestPosition(int32(pos.X)+1, int32(pos.Y), int32(pos.Z))
			return append(players, carol)
		},
	})
	owners := [...]string{"Alice", "Bob", "Carol"}
	w.onQueue(func(g *world.Game) {
		for _, name := range owners {
			g.PlayerByName(name).SetCasting(true)
		}
	})

	const timeout = 3 * time.Second
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(w.port))
	dialViewer := func(owner string, id uint32) *testclient.Game {
		t.Helper()
		viewer, err := testclient.DialGame(addr, testclient.GameParams{
			Character: owner, Timeout: timeout,
			Items: func(cid uint16) testclient.ItemKind {
				it := w.s.Items.ByClientID(int32(cid))
				return testclient.ItemKind{HasCount: it.Stackable || it.IsSplash() || it.IsFluidContainer(), Ground: it.IsGroundTile(), OnTop: it.AlwaysOnTop}
			},
		})
		if err != nil {
			t.Fatalf("login to %s's cast: %v", owner, err)
		}
		t.Cleanup(func() { _ = viewer.Close() })
		if _, err := viewer.WaitOp(0x64, timeout); err != nil || viewer.V.Self != id {
			t.Fatalf("cast map of %s: id %d, expected %d, error %v", owner, viewer.V.Self, id, err)
		}
		return viewer
	}

	type peer struct {
		name, owner string
		client      *testclient.Game
	}
	var peers []peer
	for _, name := range owners {
		owner := w.clients[name]
		peers = append(peers, peer{name, name, owner}, peer{name + "/viewer", name, dialViewer(name, owner.V.Self)})
	}
	a, b := w.clients["Alice"], w.clients["Bob"]
	aID, bID := a.V.Self, b.V.Self

	barrier := func(stage string, p peer) {
		t.Helper()
		if err := p.client.RequestChannels(); err != nil {
			t.Fatalf("%s/%s: 0x97: %v", stage, p.name, err)
		}
		if _, err := p.client.WaitOp(0xAB, timeout); err != nil {
			t.Fatalf("%s/%s: 0xAB: %v", stage, p.name, err)
		}
	}
	for _, p := range peers {
		barrier("entrada", p)
		if p.client.V.CreaturePos[aID] != a.V.Pos || p.client.V.CreaturePos[bID] != b.V.Pos {
			t.Fatalf("%s should see Alice and Bob before the invitation", p.name)
		}
	}

	check := func(stage string, actor *testclient.Game, act func() error, aliceShield, bobShield enums.PartyShields) {
		t.Helper()
		marks := make([]int, len(peers))
		for i, p := range peers {
			marks[i] = len(p.client.Hist)
		}
		if err := act(); err != nil {
			t.Fatalf("%s: %v", stage, err)
		}
		// The first barrier uses the action socket to preserve queue order.
		for _, p := range peers {
			if p.client == actor {
				barrier(stage, p)
				break
			}
		}
		for i, p := range peers {
			if p.client != actor {
				barrier(stage, p)
			}
			var target uint32
			var want enums.PartyShields
			switch p.owner {
			case "Alice":
				target, want = bID, aliceShield
			case "Bob":
				target, want = aID, bobShield
			}
			hist := p.client.Hist[marks[i]:]
			var values []uint32
			for _, e := range hist {
				if e.Op == 0x91 && (target == 0 || e.ID == target) {
					values = append(values, e.Value)
				}
			}
			if want == enums.SHIELD_NONE && len(values) == 0 {
				continue
			}
			if want == enums.SHIELD_NONE || len(values) != 1 || values[0] != uint32(want) {
				t.Errorf("%s/%s: 0x91 target %d = %v, expected %d (zero means no frame); %s", stage, p.name, target, values, want, formatGameEventHistory(hist))
			}
		}
	}
	invite := func() error { return a.InviteParty(bID) }
	check("convite", a, invite, enums.SHIELD_WHITEBLUE, enums.SHIELD_WHITEYELLOW)
	check("ingresso", b, func() error { return b.JoinParty(aID) }, enums.SHIELD_BLUE, enums.SHIELD_YELLOW)

	w.onQueue(func(g *world.Game) {
		g.PlayerLeaveParty(bID)
		bob := g.PlayerByID(bID)
		if ret := g.TeleportThing(&bob.Creature, nil, distant, false, false); ret != enums.RET_NOERROR {
			t.Errorf("Teleport of Bob: %v", ret)
		}
		alice := g.PlayerByID(aID)
		if alice.CanSee(bob.Position()) || bob.CanSee(alice.Position()) {
			t.Error("Teleport must take Alice and Bob from each other's vision")
		}
	})
	for _, p := range peers {
		barrier("fim da party e teleporte", p)
	}
	check("invitation out of sight", a, invite, enums.SHIELD_NONE, enums.SHIELD_NONE)
	w.onQueue(func(g *world.Game) {
		alice, bob := g.PlayerByID(aID), g.PlayerByID(bID)
		// 0xA3 drops the invite when the target is outside the viewport.
		if alice.PartyLeader() != nil || bob.PartyLeader() != nil ||
			alice.PartyShield(&bob.Creature) != enums.SHIELD_NONE || bob.PartyShield(&alice.Creature) != enums.SHIELD_NONE {
			t.Error("invitation out of sight should be refused and maintain SHIELD_NONE")
		}
	})
}

func TestCastCommandsControlViewerAccess860(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{
		config:          "enableCast=true\n",
		noAmbientSpawns: true,
		place:           placeObservedGameCharacters(levelEightKnight, levelEightKnight, nil, nil),
	})
	alice, bob := w.clients["Alice"], w.clients["Bob"]

	setCast := func(owner *testclient.Game, command, reply string) {
		t.Helper()
		if err := owner.Say(enums.SPEAK_SAY, "!cast "+command); err != nil {
			t.Fatal(err)
		}
		if _, err := owner.Wait(func(e testclient.Event) bool { return e.Text == reply }, loginCastProbeTimeout); err != nil {
			t.Fatalf("!cast %s: %v", command, err)
		}
	}
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(w.port))
	dialViewer := func(owner string, password string, id uint32) *testclient.Game {
		t.Helper()
		viewer, err := testclient.DialGame(addr, testclient.GameParams{
			Character: owner, Password: password, Timeout: loginCastProbeTimeout,
			Items: func(cid uint16) testclient.ItemKind {
				it := w.s.Items.ByClientID(int32(cid))
				return testclient.ItemKind{HasCount: it.Stackable || it.IsSplash() || it.IsFluidContainer(), Ground: it.IsGroundTile(), OnTop: it.AlwaysOnTop}
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = viewer.Close() })
		if _, err := viewer.WaitOp(0x64, loginCastProbeTimeout); err != nil || viewer.V.Self != id {
			t.Fatalf("viewer of %s: id %d, expected %d, error %v", owner, viewer.V.Self, id, err)
		}
		return viewer
	}
	luaAssert := func(code string) {
		t.Helper()
		var err error
		w.onQueue(func(*world.Game) {
			vm := w.s.Scripts.TalkActions.Interface()
			if !vm.ReserveEnv() {
				err = fmt.Errorf("environment Lua unavailable")
				return
			}
			defer vm.ReleaseEnv()
			err = vm.State().DoString(fmt.Sprintf("local a,b=%d,%d; %s", alice.V.Self, bob.V.Self, code))
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	setCast(alice, "on", "Cast has started.")
	setCast(bob, "on", "Cast has started.")
	luaAssert(`
		assert(getPlayerCast(a).status == true and getPlayerCast(b).status == true)
		assert(doPlayerSetCastPassword(a, "pw"))
		assert(doPlayerSetCastDescription(a, "Alice ao vivo"))
		local c = getPlayerCast(a)
		assert(c.password == "pw" and c.description == "Alice ao vivo")
	`)
	first := dialViewer("Alice", "pw", alice.V.Self)
	other := dialViewer("Bob", "", bob.V.Self)
	second := dialViewer("Alice", "pw", alice.V.Self)
	if err := second.SayChannel(0xFFFF, "/nick Echo"); err != nil {
		t.Fatal(err)
	}
	if _, err := second.Wait(matchesCreatureSpeech("Your name was set to: Echo"), loginCastProbeTimeout); err != nil {
		t.Fatal(err)
	}
	luaAssert(`
		local ip = 16777343
		local viewers = getCastViewers(a)
		assert(viewers[0].name == "Viewer 1" and viewers[0].ip == ip and viewers[1] == nil)
		assert(viewers[2].name == "Echo" and viewers[2].ip == ip)
		assert(getCastViewers(b)[1].name == "Viewer 1")
		assert(doPlayerAddCastMute(a, "Viewer 1") and doPlayerAddCastMute(a, "Echo"))
		local mutes = getCastMutes(a)
		assert(#mutes == 2 and mutes[1].name == "Viewer 1" and mutes[1].ip == ip)
		assert(mutes[2].name == "Echo" and mutes[2].ip == ip)
		assert(doPlayerRemoveCastMute(a, "Echo"))
		mutes = getCastMutes(a)
		assert(#mutes == 1 and mutes[1].name == "Viewer 1" and mutes[1].ip == ip)
		assert(doPlayerRemoveCastMute(a, "Viewer 1") and next(getCastMutes(a)) == nil)
		assert(doPlayerAddCastBan(a, "Echo"))
		local bans = getCastBans(a)
		assert(#bans == 1 and bans[1].name == "Echo" and bans[1].ip == ip and getCastViewers(a)[2] == nil)
		assert(doPlayerRemoveCastBan(a, "Echo") and next(getCastBans(a)) == nil)
	`)
	if err := second.ExpectClosed(loginCastProbeTimeout); err != nil {
		t.Fatal(err)
	}
	setCast(alice, "off", "Cast has ended.")
	if err := first.ExpectClosed(loginCastProbeTimeout); err != nil {
		t.Fatal(err)
	}
	luaAssert(`
		assert(not getPlayerCast(a).status and next(getCastViewers(a)) == nil)
		assert(getCastViewers(b)[1].name == "Viewer 1")
	`)
	setCast(alice, "on", "Cast has started.")
	dialViewer("Alice", "", alice.V.Self)
	luaAssert(`assert(getCastViewers(a)[3].name == "Viewer 1")`)
	setCast(bob, "off", "Cast has ended.")
	if err := other.ExpectClosed(loginCastProbeTimeout); err != nil {
		t.Fatal(err)
	}
}

// doPlayerSetSkullEnd uses the spectator update path of luaDoCreatureSetSkullType
func TestLuaSkullUpdateReachesVisibleClientsAndViewers860(t *testing.T) {
	place := placeObservedGameCharacters(levelEightKnight, levelEightKnight, [][2]int32{{11, 0}}, nil)
	w := startObservedGame(t, observedGameConfig{
		config:          "enableCast=true\n",
		noAmbientSpawns: true,
		login:           []string{"Alice", "Bob"},
		place: func(s *Server) []gameTestCharacter {
			players := place(s)
			if players == nil {
				return nil
			}
			p := players[0].pos
			carol := levelEightKnight
			carol.id, carol.name, carol.pos = 22, "Carol", gameTestPosition(int32(p.X)+11, int32(p.Y), int32(p.Z))
			return append(players, carol)
		},
	})
	alice, bob, carol := w.clients["Alice"], w.clients["Bob"], w.login("Carol")
	target := alice.V.Self
	w.onQueue(func(g *world.Game) { g.PlayerByName("Bob").SetCasting(true) })

	const timeout = 3 * time.Second
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(w.port))
	viewer, err := testclient.DialGame(addr, testclient.GameParams{
		Character: "Bob", Timeout: timeout,
		Items: func(cid uint16) testclient.ItemKind {
			it := w.s.Items.ByClientID(int32(cid))
			return testclient.ItemKind{HasCount: it.Stackable || it.IsSplash() || it.IsFluidContainer(), Ground: it.IsGroundTile(), OnTop: it.AlwaysOnTop}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = viewer.Close() })
	if _, err := viewer.WaitOp(0x64, timeout); err != nil || viewer.V.Self != bob.V.Self {
		t.Fatalf("cast map: id %d, expected %d, error %v", viewer.V.Self, bob.V.Self, err)
	}

	peers := [...]struct {
		name    string
		client  *testclient.Game
		visible bool
	}{{"Alice", alice, true}, {"Bob", bob, true}, {"Bob/viewer", viewer, true}, {"Carol", carol, false}}
	barrier := func(t *testing.T, name string, c *testclient.Game) {
		t.Helper()
		if err := c.RequestChannels(); err != nil {
			t.Fatalf("%s: 0x97: %v", name, err)
		}
		if _, err := c.WaitOp(0xAB, timeout); err != nil {
			t.Fatalf("%s: 0xAB: %v", name, err)
		}
	}
	for _, p := range peers {
		barrier(t, p.name, p.client)
		cr := p.client.V.Creatures[target]
		if (cr != nil) != p.visible || (cr != nil && cr.Skull != uint8(enums.SKULL_NONE)) {
			t.Fatalf("%s: unexpected target on fixture: %+v", p.name, cr)
		}
	}

	for _, tc := range []struct {
		name string
		end  int64 // Unix seconds, as used by doPlayerSetSkullEnd.
		want enums.Skulls
	}{
		{"aplica", time.Now().Add(time.Minute).Unix(), enums.SKULL_RED},
		{"limpa", 0, enums.SKULL_NONE},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var marks [len(peers)]int
			for i, p := range peers {
				marks[i] = len(p.client.Hist)
			}
			var luaErr error
			w.onQueue(func(_ *world.Game) {
				vm := w.s.Scripts.TalkActions.Interface()
				if !vm.ReserveEnv() {
					luaErr = fmt.Errorf("environment Lua unavailable")
					return
				}
				defer vm.ReleaseEnv()
				luaErr = vm.State().DoString(fmt.Sprintf("assert(doPlayerSetSkullEnd(%d, %d, %d))", target, tc.end, enums.SKULL_RED))
			})
			if luaErr != nil {
				t.Fatal(luaErr)
			}
			for i, p := range peers {
				barrier(t, p.name, p.client)
				count := 0
				for _, e := range p.client.Hist[marks[i]:] {
					if e.Op == 0xAB {
						break
					}
					if (e.Op != 0x90 && e.Op != 0x91) || e.ID != target {
						continue
					}
					count++
					if e.Op != 0x90 || e.Value != uint32(tc.want) {
						t.Errorf("%s: icon %02x/%d, expected 90/%d", p.name, e.Op, e.Value, tc.want)
					}
				}
				wantCount := 0
				if p.visible {
					wantCount = 1
				}
				if count != wantCount {
					t.Errorf("%s: %d target updates, expected %d", p.name, count, wantCount)
				}
			}
		})
	}
}

// Manager libraries load at ">> Opening logs", before Game. Host queries must return
// Top-level scripts can query online players before the game exists, so the host must return an empty list during boot.
// getPlayersOnline() can run before a Game exists.
func TestHost_PlayerCreatureAndTileLookupsBeforeGame(t *testing.T) {
	h := host{&Server{}}
	players := h.OnlinePlayers()
	if players == nil || len(players) != 0 {
		t.Fatalf("OnlinePlayers before Game = %#v, want empty list not zero", players)
	}
	if c := h.CreatureByID(0x10000001); c != nil {
		t.Fatalf("CreatureByID before Game = %#v, want nil", c)
	}
	if tile := h.Tile(position.Position{X: 100, Y: 100, Z: 7}); tile != nil {
		t.Fatalf("Tile before Game = %#v, want nil", tile)
	}
}

func TestLuaForcedPartyLeaveAndCastCommands860(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{
		config:          "enableCast=true\n",
		noAmbientSpawns: true,
		place:           placeObservedGameCharacters(levelEightKnight, levelEightKnight, nil, nil),
	})
	alice, bob := w.clients["Alice"], w.clients["Bob"]
	aliceID, bobID := alice.V.Self, bob.V.Self

	luaAssert := func(t *testing.T, code string) {
		t.Helper()
		var err error
		w.onQueue(func(*world.Game) {
			vm := w.s.Scripts.TalkActions.Interface()
			if !vm.ReserveEnv() {
				err = fmt.Errorf("environment Lua unavailable")
				return
			}
			defer vm.ReleaseEnv()
			err = vm.State().DoString(fmt.Sprintf("local a,b=%d,%d; %s", aliceID, bobID, code))
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Run("party", func(t *testing.T) {
		luaAssert(t, `
			assert(getPlayerParty(a) == nil and getPlayerParty(b) == nil)
			assert(getPlayerParty(0) == false)
			assert(doPlayerJoinParty(0, a) == false and doPlayerLeaveParty(0) == false)
			assert(doPlayerJoinParty(b, a) == true and getPlayerParty(b) == nil)
		`)
		if err := alice.InviteParty(bobID); err != nil {
			t.Fatal(err)
		}
		if _, err := bob.Wait(func(e testclient.Event) bool {
			return e.Op == 0xB4 && strings.Contains(e.Text, "Alice has invited you")
		}, loginCastProbeTimeout); err != nil {
			t.Fatalf("8.60 invitation: %v", err)
		}
		luaAssert(t, `
			assert(getPlayerParty(a) == a and getPlayerParty(b) == nil)
			assert(doPlayerJoinParty(b, a) and getPlayerParty(b) == a)
		`)
		if _, err := bob.Wait(func(e testclient.Event) bool {
			return e.Op == 0xB4 && strings.HasPrefix(e.Text, "You have joined Alice's party.")
		}, loginCastProbeTimeout); err != nil {
			t.Fatalf("Party entry by Lua: %v", err)
		}

		const inFight = uint32(enums.ConditionInFight)
		w.onQueue(func(g *world.Game) {
			if !g.ApplyCondition(bobID, world.ConditionSpec{Type: inFight, ID: enums.CONDITIONID_DEFAULT, Ticks: 60000}) ||
				!g.PlayerByID(bobID).HasCondition(inFight, 0) {
				t.Error("Bob must be in combat to test the forced exit.")
			}
		})
		if err := bob.LeaveParty(); err != nil {
			t.Fatal(err)
		}
		if err := bob.RequestChannels(); err != nil {
			t.Fatal(err)
		}
		if _, err := bob.WaitOp(0xAB, loginCastProbeTimeout); err != nil {
			t.Fatalf("barrier after exit by 0xA7: %v", err)
		}
		luaAssert(t, `
			assert(getPlayerParty(b) == a)
			assert(doPlayerLeaveParty(b) and getPlayerParty(b) == a)
			assert(doPlayerLeaveParty(b, 0) and getPlayerParty(b) == a)
			assert(doPlayerLeaveParty(b, 1) and getPlayerParty(b) == nil and getPlayerParty(a) == nil)
		`)
		if e, err := bob.WaitOp(0xB3, loginCastProbeTimeout); err != nil || e.Channel != 1 {
			t.Fatalf("Party channel closing: channel %d, error %v", e.Channel, err)
		}
		if _, err := bob.Wait(func(e testclient.Event) bool {
			return e.Op == 0xB4 && e.Text == "You have left the party."
		}, loginCastProbeTimeout); err != nil {
			t.Fatalf("Forcibly exiting party by Lua: %v", err)
		}
		w.onQueue(func(g *world.Game) {
			if !g.PlayerByID(bobID).HasCondition(inFight, 0) {
				t.Error("the forced exit must maintain the combat condition")
			}
		})
	})
	t.Run("casts", func(t *testing.T) {
		luaAssert(t, `assert(next(getCastsOnline()) == nil)`)
		cast := func(client *testclient.Game, command, reply string) {
			t.Helper()
			if err := client.Say(enums.SPEAK_SAY, "!cast "+command); err != nil {
				t.Fatal(err)
			}
			if _, err := client.Wait(func(e testclient.Event) bool { return e.Text == reply }, loginCastProbeTimeout); err != nil {
				t.Fatalf("!cast %s: %v", command, err)
			}
		}
		cast(bob, "on", "Cast has started.")
		luaAssert(t, `local list = getCastsOnline(); assert(#list == 1 and list[1] == b)`)
		cast(alice, "on", "Cast has started.")
		luaAssert(t, `
			local list = getCastsOnline()
			assert(#list == 2 and list[1] == math.min(a, b) and list[2] == math.max(a, b))
		`)
		cast(bob, "off", "Cast has ended.")
		luaAssert(t, `local list = getCastsOnline(); assert(#list == 1 and list[1] == a)`)
	})
}
