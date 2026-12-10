// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/tools"
)

func TestCastViewerSpeechKeepsOwnerAndRedPermissions(t *testing.T) {
	s, _ := chatScenario(t, "", cfx{name: "Alice", at: pos(105, 105, 7)})
	s.must(func() {
		g, owner := s.g, s.pl("Alice")
		owner.client = &viewerSpeechClient{}
		owner.SetCasting(true)
		channel := g.chatGetPrivateChannel(owner)
		if channel == nil {
			t.Fatal("private channel not open")
		}
		viewer := &viewerSpeechClient{}
		ticket, failure := g.AuthenticateCast(owner.name, "")
		if failure != "" {
			t.Fatal(failure)
		}
		g.Login(LoginRequest{Mode: LoginViewer, Cast: ticket}, viewer)
		for _, class := range []enums.SpeakClasses{enums.SPEAK_CHANNEL_Y, enums.SPEAK_CHANNEL_RN, enums.SPEAK_CHANNEL_RA} {
			for _, allowed := range []bool{false, true} {
				flags := uint64(0)
				if allowed {
					flags = 1<<enums.PlayerFlag_CanTalkRedChannel | 1<<enums.PlayerFlag_CanTalkRedChannelAnonymous
				}
				owner.group = &datapack.Group{Flags: flags}
				want := class
				if !allowed {
					want = enums.SPEAK_CHANNEL_Y
				}
				owner.removeConditions(conditionExhaust)
				g.ViewerSay(viewer, channel.id, class, "oi")
				for _, destination := range []*viewerSpeechClient{owner.client.(*viewerSpeechClient), viewer} {
					if destination.owner != owner || destination.name != "Viewer 1" || destination.class != want {
						t.Errorf("class %d, flags %v: owner=%p surname=%q class=%d, expected=%d", class, allowed, destination.owner, destination.name, destination.class, want)
					}
					destination.owner = nil
				}
			}
		}
	})
}

func TestCastViewerPongUpdatesOwner(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{name: "Alice", at: pos(105, 105, 7)})
	s.must(func() {
		g, owner := s.g, s.pl("Alice")
		clockAt(g, 42_000)
		owner.SetCasting(true)
		ticket, err := g.AuthenticateCast(owner.name, "")
		if err != "" {
			t.Fatal(err)
		}
		viewer := &recClient{}
		g.Login(LoginRequest{Mode: LoginViewer, Cast: ticket}, viewer)
		g.ViewerPing(&recClient{})
		if owner.lastPong == 42_000 {
			t.Error("unknown session updated pong")
		}
		g.ViewerPing(viewer)
		if owner.lastPong != 42_000 || viewer.has("ping") {
			t.Errorf("pong=%d events viewer=%v", owner.lastPong, viewer.events())
		}
	})
}

func TestCastViewersStayConnectedUntilOwnerIsRemoved(t *testing.T) {
	for _, tc := range []struct {
		name       string
		disconnect bool
	}{
		{"voluntary logout", false},
		{"queda seguida de inatividade", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := combatScenario(t, "", cfx{name: "Alice", at: pos(105, 105, 7)})
			s.must(func() {
				g, owner := s.g, s.pl("Alice")
				owner.SetCasting(true)
				ticket, failure := g.AuthenticateCast(owner.Name(), "")
				if failure != "" {
					t.Error(failure)
					return
				}
				viewer := &recClient{}
				g.Login(LoginRequest{Mode: LoginViewer, Cast: ticket}, viewer)
				if !owner.cast.active || len(owner.cast.viewers) != 1 || g.castViewers[viewer] == nil {
					t.Error("fixture: expected a viewer linked to the active cast")
					return
				}

				if tc.disconnect {
					now := clockAt(g, owner.lastPong)
					client := owner.client
					g.ClientDetached(owner.id, client)
					owner.ReleaseClient(client)
					if g.PlayerByID(owner.id) != owner || owner.client != nil || !owner.cast.active ||
						len(owner.cast.viewers) != 1 || g.castViewers[viewer] == nil || viewer.has("disconnect") {
						t.Error("the disconnect should release the owner's session and preserve the character and viewer")
						return
					}
					if casts := g.CastListForPassword(""); len(casts) != 1 || casts[0].Viewers != 1 {
						t.Errorf("active cast after disconnect: %v", casts)
					}
					*now += 59_999
					owner.onThink(500)
					if owner.IsRemoved() || viewer.has("disconnect") {
						t.Error("removal before 60 seconds without pong")
					}
					*now++
					owner.onThink(500)
				} else {
					g.PlayerLogout(owner.id)
				}

				if !owner.IsRemoved() || owner.cast.active || len(owner.cast.viewers) != 0 ||
					g.castViewers[viewer] != nil || viewer.count("disconnect") != 1 || len(g.CastList()) != 0 {
					t.Error("removal should close the cast and disconnect the viewer once")
				}
			})
		})
	}
}

func TestCastListPasswordsArePerClone(t *testing.T) {
	s := newScenario(t, "allowClones = 3\n")
	s.store.add("Alice", s.record(10, pos(105, 105, 7)))
	s.login("Alice", 100)
	s.login("Alice", 100)
	s.must(func() {
		g := s.g
		players := g.playersNamed("Alice")
		if len(players) != 2 {
			t.Fatal("expected two clones")
		}
		for i, password := range []string{"primeira", "segunda"} {
			players[i].SetCasting(true)
			players[i].SetCastPassword(password)
		}
		first := g.CastListForPassword("primeira")
		second := g.CastListForPassword("segunda")
		list := g.CastList()
		if len(first) != 2 || len(second) != 2 || len(list) != 2 {
			t.Fatalf("missing clones: %v, %v, %v", first, second, list)
		}
		if first[0].PasswordProtected || !first[1].PasswordProtected ||
			!second[0].PasswordProtected || second[1].PasswordProtected ||
			!list[0].PasswordProtected || !list[1].PasswordProtected {
			t.Errorf("password per session: %v, %v, %v", first, second, list)
		}
	})
}

func TestAuthenticateCastClones(t *testing.T) {
	s := newScenario(t, "allowClones = 3\n")
	s.store.add("Alice", s.record(10, pos(105, 105, 7)))
	s.login("Alice", 100)
	s.login("Alice", 100)
	s.must(func() {
		g := s.g
		players := g.playersNamed("Alice")
		if len(players) != 2 {
			t.Fatal("expected two clones")
		}
		first, second := players[0], players[1]
		second.SetCasting(true)
		second.SetCastPassword("segunda")
		if list := g.CastListForPassword("segunda"); len(list) != 1 || list[0].PasswordProtected {
			t.Fatalf("expected only the second clone announced and with password accepted: %v", list)
		}

		want := CastTicket{ownerID: second.id, revision: second.cast.revision, client: second.client}
		if ticket, err := g.AuthenticateCast("Alice", "segunda"); err != "" || ticket != want {
			t.Errorf("second clone with transmission: owner=%d, error=%q", ticket.ownerID, err)
		}
		if ticket, err := g.AuthenticateCast("alice", "segunda"); err != castMissing || ticket != (CastTicket{}) {
			t.Errorf("name with different box: owner=%d, error=%q", ticket.ownerID, err)
		}

		first.SetCasting(true)
		first.SetCastPassword("primeira")
		for _, password := range []string{"primeira", "segunda"} {
			if ticket, err := g.AuthenticateCast("Alice", password); err != castPasswordWrong || ticket != (CastTicket{}) {
				t.Errorf("diverging passwords with %q: owner=%d, error=%q", password, ticket.ownerID, err)
			}
		}

		first.SetCastPassword("segunda")
		check := expectRolls(t, g, rs(0, 1, tools.DistroUniform, 1), rs(0, 1, tools.DistroUniform, 0))
		for _, owner := range []*Player{second, first} {
			want := CastTicket{ownerID: owner.id, revision: owner.cast.revision, client: owner.client}
			if ticket, err := g.AuthenticateCast("Alice", "segunda"); err != "" || ticket != want {
				t.Errorf("draw after validating two clones: owner=%d, expected=%d, error=%q", ticket.ownerID, owner.id, err)
			}
		}
		check()
	})
}

func TestCastViewersReceiveSpeedAndOutfitChanges(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{name: "Alice", at: pos(105, 105, 7)})
	s.must(func() {
		g, owner := s.g, s.pl("Alice")
		owner.SetCasting(true)
		ticket, failure := g.AuthenticateCast(owner.name, "")
		if failure != "" {
			t.Fatal(failure)
		}
		viewer := &recClient{}
		g.Login(LoginRequest{Mode: LoginViewer, Cast: ticket}, viewer)
		monster := monsterOf(t, g, pos(106, 105, 7))

		mark := len(viewer.events())
		monster.addCondition(ConditionSpec{Type: conditionHaste, ID: enums.CONDITIONID_DEFAULT, Ticks: 5000, SpeedDelta: 40})
		if got := only(since(viewer, mark), "speed:"); len(got) != 1 {
			t.Errorf("the viewer receives the speed change: %v", since(viewer, mark))
		}
		mark = len(viewer.events())
		g.internalCreatureChangeOutfit(monster, enums.Outfit{LookType: 130}, true)
		if got := only(since(viewer, mark), "outfit:"); len(got) != 1 {
			t.Errorf("the viewer receives the outfit change: %v", since(viewer, mark))
		}
		withFlag(owner, enums.PlayerFlag_CanSenseInvisibility)
		mark = len(viewer.events())
		g.internalCreatureChangeVisible(monster, visibleAppear)
		if got := only(since(viewer, mark), "outfit:"); len(got) != 1 {
			t.Errorf("the viewer receives the outfit of the visibility exchange: %v", since(viewer, mark))
		}
	})
}

func TestCastViewersMirrorOwnerOutputs(t *testing.T) {
	s, cl := moveScenario(t)
	s.must(func() {
		g, owner, bob := s.g, s.pl("Alice"), s.pl("Bob")
		clockAt(g, 10000)
		owner.SetCasting(true)
		ticket, failure := g.AuthenticateCast(owner.name, "")
		if failure != "" {
			t.Fatal(failure)
		}
		viewer := &recClient{verbose: true}
		g.Login(LoginRequest{Mode: LoginViewer, Cast: ticket}, viewer)
		ownerC := cl["Alice"]
		ownerC.verbose = true
		at := pos(111, 105, 7)

		// mirrored compares the viewer’s packets with the owner’s packets.
		mirrored := func(name string, trigger func(), prefixes ...string) {
			t.Helper()
			mo, mv := len(ownerC.events()), len(viewer.events())
			trigger()
			got, want := only(since(viewer, mv), prefixes...), only(since(ownerC, mo), prefixes...)
			if len(want) == 0 {
				t.Errorf("%s: owner received nothing (fixture): %v", name, since(ownerC, mo))
				return
			}
			if !slices.Equal(got, want) {
				t.Errorf("%s: the viewer gets what the owner gets:\n owner=%v\n viewer=%v", name, want, got)
			}
		}

		mirrored("inventory and tile", func() {
			boots := placeItem(t, g, at, bootsID)
			owner.nextAction = 0
			g.PlayerMoveThing(owner.id, at, bootsSpr, 1, slotPos(SLOT_FEET), 1)
			owner.nextAction = 0
			g.PlayerMoveThing(owner.id, slotPos(SLOT_FEET), bootsSpr, 0, at, 1)
			_ = boots
		}, "remtile", "addtile", "addinv:", "reminv:", "updinv:", "stats")

		bag := placeItem(t, g, at, bagID)
		owner.addContainer(1, bag)
		coin := mustItem(t, g, 2148, 3)
		mirrored("container deltas", func() {
			g.AddContainerItem(bag, coin)
			g.updateStack(cyl{c: bag}, coin, 2)
			g.internalRemoveItem(coin, -1)
		}, "addcont:", "updcont:", "remcont:")
		mirrored("container reference observed", func() { owner.onSendContainer(bag) }, "container:")
		mirrored("container closing observed", func() { owner.onCloseContainer(bag) }, "closecont:")
		mirrored("close window by client", func() { g.PlayerCloseContainer(owner.id, 1) }, "closecont:")

		owner.addContainer(2, bag)
		mv := len(viewer.events())
		g.PlayerUpdateContainer(owner.id, 2)
		if got := only(since(viewer, mv), "container:"); len(got) != 0 {
			t.Errorf("PlayerUpdateContainer only goes to the owner: the viewer received %v", got)
		}

		mirrored("messages and cancellations", func() {
			owner.SendTextMessage(enums.MSG_INFO_DESCR, "oi")
			owner.SendCancel("não")
			owner.sendCancelWalk()
			owner.sendCancelTarget()
		}, "text:", "cancel:", "cancelwalk", "canceltarget")
		mirrored("combat indicators", func() {
			g.addMagicEffect(at, 5)
			g.animatedText(at, enums.Color(180), "7")
			g.sendDistanceEffect(owner.Position(), at, 2)
			bob.skull = enums.SKULL_WHITE
			g.updateCreatureSkull(&bob.Creature)
		}, "effect:", "animated:", "shoot:", "skull:")
		mirrored("statistics and skills", func() {
			owner.sendCombatStats()
			owner.setSkillLevel(enums.SKILL_SWORD, 61)
		}, "stats", "skills")
		mirrored("private channel window", func() {
			owner.sendCreatePrivateChannel(100, "Canal")
			owner.sendClosePrivate(100)
		}, "createpriv:", "closepriv:")
		mirrored("5 s ping", func() {
			owner.lastPing = 0
			owner.onThink(500)
		}, "ping")
	})
}

func TestCastOwnerAnnouncesCommunicationToggle(t *testing.T) {
	s, _ := chatScenario(t, "", cfx{name: "Alice", at: pos(105, 105, 7)})
	s.must(func() {
		g, owner := s.g, s.pl("Alice")
		owner.SetCasting(true)
		channel := g.chatGetPrivateChannel(owner)
		if channel == nil {
			t.Fatal("the cast opens the owner's private channel")
		}
		ticket, failure := g.AuthenticateCast(owner.name, "")
		if failure != "" {
			t.Fatal(failure)
		}
		viewer, other := &recClient{}, &recClient{}
		g.Login(LoginRequest{Mode: LoginViewer, Cast: ticket}, viewer)
		g.Login(LoginRequest{Mode: LoginViewer, Cast: ticket}, other)
		const on, off = "say:Alice:6:The cast owner turned communication on.@nil", "say:Alice:6:The cast owner turned communication off.@nil"
		if viewer.has(on) || viewer.has(off) {
			t.Fatalf("fixture: no notice before: %v", viewer.events())
		}

		g.PlayerCloseChannel(owner.id, channel.id+7)
		if viewer.has(off) {
			t.Error("closing another channel does not warn the cast")
		}
		g.PlayerCloseChannel(owner.id, channel.id)
		for _, v := range []*recClient{viewer, other} {
			if !v.has(off) || v.has(on) {
				t.Errorf("close the owner's private channel warns all viewers: %v", v.events())
			}
		}
		if g.chatGetPrivateChannel(owner) != nil {
			t.Error("owner's private channel has been deleted")
		}

		g.PlayerCreatePrivateChannel(owner.id)
		for _, v := range []*recClient{viewer, other} {
			if !v.has(on) {
				t.Errorf("open private channel warns all viewers: %v", v.events())
			}
		}
		before := len(viewer.events())
		g.PlayerCreatePrivateChannel(owner.id)
		if len(viewer.events()) != before {
			t.Errorf("already existing private channel does not warn again: %v", viewer.events()[before:])
		}
	})
}

func TestCastViewerPongRequiresOwnerSession(t *testing.T) {
	s, clients := combatScenario(t, "", cfx{name: "Alice", at: pos(110, 105, 7)})
	s.must(func() {
		g, owner := s.g, s.pl("Alice")
		now := clockAt(g, owner.lastPong+1)
		owner.SetCasting(true)
		viewer := &recClient{}
		ticket, failure := g.AuthenticateCast(owner.name, "")
		if failure != "" {
			t.Error(failure)
			return
		}
		g.Login(LoginRequest{Mode: LoginViewer, Cast: ticket}, viewer)
		g.ViewerPing(viewer)
		lastPong := *now
		if owner.lastPong != lastPong || g.castViewers[viewer] == nil {
			t.Error("the viewer must update the pong with the connected owner")
		}

		client := clients["Alice"]
		g.ClientDetached(owner.id, client)
		owner.ReleaseClient(client)
		if owner.client != nil || !owner.cast.active || viewer.has("disconnect") || len(g.CastList()) != 1 {
			t.Error("the owner's disconnect should preserve the active cast and its viewer")
		}

		*now += 59_999
		g.ViewerPing(viewer)
		owner.onThink(500)
		if owner.lastPong != lastPong || owner.IsRemoved() {
			t.Error("the viewer changed the period of inactivity of the disconnected session")
		}
		*now++
		owner.onThink(500)
		if !owner.IsRemoved() || len(g.CastList()) != 0 || g.castViewers[viewer] != nil || viewer.count("disconnect") != 1 {
			t.Error("the downtime should remove the player and close the cast once")
		}
	})
}

// Death ends cast viewing before prepare-death scripts may veto it.
func TestPlayerDeathKicksCastViewers(t *testing.T) {
	for _, tc := range []struct {
		name     string
		veto     bool
		hardcore bool
	}{{"death vetoed", true, false}, {"hardcore zone death vetoed", true, true}, {"death without veto", false, false}} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := combatScenario(t, "", cfx{name: "Alice", at: pos(105, 105, 7)})
			s.must(func() {
				g, owner := s.g, s.pl("Alice")
				owner.SetCasting(true)
				owner.SetCastPassword("senha")
				owner.SetCastDescription("hunt")
				ticket, failure := g.AuthenticateCast(owner.name, "senha")
				if failure != "" {
					t.Fatal(failure)
				}
				viewer := &recClient{}
				g.Login(LoginRequest{Mode: LoginViewer, Cast: ticket}, viewer)
				if len(owner.cast.viewers) != 1 || !owner.cast.active {
					t.Fatalf("fixture: a viewer in the active cast (viewers=%d)", len(owner.cast.viewers))
				}
				if tc.hardcore {
					owner.tile.SetFlag(TILESTATE_HARDCOREZONE)
				}
				if tc.veto {
					s.scripts.onPrepareDeath = func(*Creature, []DeathEntry) bool { return false }
				}
				owner.health = 0
				g.playerOnDeath(owner)
				if owner.cast.active || len(owner.cast.viewers) != 0 || owner.cast.password != "" || owner.cast.description != "" || owner.cast.next != 1 {
					t.Errorf("the cast is zeroed: active=%v viewers=%d password=%q description=%q next=%d", owner.cast.active, len(owner.cast.viewers),
						owner.cast.password, owner.cast.description, owner.cast.next)
				}
				if !viewer.has("disconnect") || g.castViewers[viewer] != nil {
					t.Errorf("the viewer is disconnected and ceases to exist: events=%v", viewer.events())
				}
			})
		})
	}
}
