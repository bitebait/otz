// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

func TestPartyPvP(t *testing.T) {
	e := stateScenario(t, "useFragHandler = true\n", time.Unix(10, 0))
	e.s.must(func() {
		g, alice, bob := e.s.g, e.s.pl("Alice"), e.s.pl("Bob")
		alice.secure = SECUREMODE_ON
		if rv := g.canTarget(alice, &bob.Creature); rv != enums.RET_TURNSECUREMODETOATTACKUNMARKEDPLAYERS {
			t.Errorf("secure mode against a stranger: %v", rv)
		}
		g.PlayerInviteToParty(alice.id, bob.id)
		g.PlayerJoinParty(bob.id, alice.id)
		if skull := alice.SkullType(&bob.Creature); skull != enums.SKULL_GREEN {
			t.Errorf("partner without skull should appear green: %v", skull)
		}
		g.PlayerSetAttackedCreature(alice.id, bob.id)
		if alice.attacked != &bob.Creature || alice.pzLocked || alice.skull != enums.SKULL_NONE ||
			!alice.HasCondition(conditionInFight, 0) || !alice.hasAttacked(bob.id) {
			t.Error("Safe mode must accept the partner without applying pzLock or white skull")
		}
		entry := deathEntry{killer: &alice.Creature, last: true, justify: true}
		if !alice.onKilledCreature(&bob.Creature, &entry) || entry.unjustified || alice.pzLocked {
			t.Error("Partner death should not generate unjustified fragment or pzLock")
		}
		bob.removeConditions(conditionInFight)
		g.PlayerLeaveParty(bob.id)
		alice.onAttackedCreature(&bob.Creature)
		if !alice.pzLocked || alice.skull != enums.SKULL_WHITE {
			t.Error("Against stranger the attack must continue applying pzLock and white skull")
		}
		if !alice.onKilledCreature(&bob.Creature, &entry) || !entry.unjustified {
			t.Error("Against stranger death must continue generating unwarranted fragment")
		}
	})
}

func newNearbyPlayerScenario(t *testing.T, count int) (*scenario, []cfx, map[string]*recClient) {
	t.Helper()
	players := make([]cfx, count)
	for i := range players {
		players[i] = cfx{fmt.Sprintf("Player%d", i), pos(uint16(105+i%3), uint16(105+i/3), 7), 4}
	}
	s, clients := combatScenario(t, "", players...)
	return s, players, clients
}

func TestPartyShieldBatchOrderAndEligibility(t *testing.T) {
	s, fixtures, clients := newNearbyPlayerScenario(t, 9)
	s.must(func() {
		g := s.g
		now := clockAt(g, 10_000)
		var players []*Player
		var recorders []*partyShieldRecorder
		for _, fx := range fixtures {
			p := s.pl(fx.name)
			r := &partyShieldRecorder{recClient: clients[fx.name], owner: p}
			p.client = r
			p.level = 80
			players, recorders = append(players, p), append(recorders, r)
		}
		leader, members := players[0], players[1:]
		leader.level, members[0].level = 90, 30
		for _, p := range members {
			g.PlayerInviteToParty(leader.id, p.id)
			g.PlayerJoinParty(p.id, leader.id)
		}
		group := leader.party
		if group == nil || !slices.Equal(group.members, members) {
			t.Error("party join order changed")
			return
		}
		group.activity = make(map[*Player]int64)
		for _, p := range players[:len(players)-1] {
			group.activity[p] = *now
		}
		targets := append(slices.Clone(members), leader)
		for _, active := range []bool{true, false} {
			for _, r := range recorders {
				r.events = nil
			}
			g.PlayerSharePartyExperience(leader.id, active)
			var want []partyShieldEvent
			for i, target := range targets {
				shield := enums.SHIELD_BLUE
				switch {
				case target == leader && active:
					shield = enums.SHIELD_YELLOW_NOSHAREDEXP
				case target == leader:
					shield = enums.SHIELD_YELLOW
				case active && (i == 0 || target == players[len(players)-1]):
					shield = enums.SHIELD_BLUE_NOSHAREDEXP_BLINK
				case active:
					shield = enums.SHIELD_BLUE_NOSHAREDEXP
				}
				want = append(want, partyShieldEvent{target.id, shield})
			}
			for _, r := range recorders {
				if !slices.Equal(r.events, want) {
					t.Errorf("active=%t, observer %s got %v, want %v", active, r.owner.name, r.events, want)
				}
			}
		}
		next := members[0]
		g.PlayerPassPartyLeadership(leader.id, next.id)
		if group.leader != next || group.hasMember(next) || !group.hasMember(leader) {
			t.Error("leadership change left the old membership")
		}
		g.PlayerLeaveParty(leader.id)
		if group.hasMember(leader) || next.partyShieldFor(leader) != enums.SHIELD_NONE {
			t.Error("departed member kept the party shield")
		}
	})
}

func TestReplaceKickReopensPartyChannel(t *testing.T) {
	s, clients := chatScenario(t, "replaceKickOnLogin = true\n",
		cfx{name: "Alice", at: pos(110, 105, 7)},
		cfx{name: "Bob", at: pos(112, 105, 7)})
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		scheduler := &vsched{}
		g.SetEventScheduler(scheduler)
		g.PlayerInviteToParty(alice.id, bob.id)
		g.PlayerJoinParty(bob.id, alice.id)
		g.PlayerRequestChannels(alice.id)
		party := alice.party
		if party == nil || party.channel == nil || bob.party != party {
			t.Error("fixture: the party channel is missing")
			return
		}
		channel := party.channel
		g.PlayerOpenChannel(alice.id, channelPartyID)
		g.PlayerOpenChannel(bob.id, channelPartyID)
		if channel.users[alice.id] != alice || channel.users[bob.id] != bob {
			t.Error("fixture: the two players must open the channel")
			return
		}
		leaves := 0
		g.Scripts = &chatHooks{recScripts: s.scripts, leave: func(p *Player, ch uint16, users []*Player) {
			if p == alice && ch == channelPartyID {
				leaves++
				if len(users) != 1 || users[0] != bob {
					t.Errorf("users after exit: %v", names(users))
				}
			}
		}}
		oldClient, replacement := clients["Alice"], &recClient{}
		g.Login(LoginRequest{Name: alice.name, AccountID: alice.accountID}, replacement)
		if leaves != 1 || channel.users[alice.id] != nil || alice.party != party || channel.users[bob.id] != bob {
			t.Error("exchange should remove Alice from the channel once and preserve party")
		}
		g.ClientDetached(alice.id, oldClient)
		alice.ReleaseClient(oldClient)
		scheduler.advance(1000)
		g.PlayerOpenChannel(alice.id, channelPartyID)
		if !replacement.has("chan:1:Party") || channel.users[alice.id] != alice {
			t.Errorf("the new session did not reopen the channel: %v", replacement.events())
		}
	})
}

type partyLootDelivery struct {
	recipient string
	class     enums.MessageClasses
	text      string
}

type partyLootClient struct {
	GameClient
	name       string
	deliveries *[]partyLootDelivery
}

func (c *partyLootClient) SendTextMessage(class enums.MessageClasses, text string) {
	*c.deliveries = append(*c.deliveries, partyLootDelivery{c.name, class, text})
}

func TestPartyLootOrder(t *testing.T) {
	const lootText = "Loot of a rat: nothing."
	s, _ := combatScenario(t, "monsterLootMessageType = 27",
		cfx{"Alice", pos(105, 105, 7), 4},
		cfx{"Beto", pos(106, 105, 7), 4},
		cfx{"Carla", pos(107, 105, 7), 4},
		cfx{"Dora", pos(108, 105, 7), 4},
	)
	var deliveries []partyLootDelivery
	s.do(func() {
		g := s.g
		leader, first, second, solo := s.pl("Alice"), s.pl("Carla"), s.pl("Beto"), s.pl("Dora")
		for _, member := range []*Player{first, second} {
			g.PlayerInviteToParty(leader.id, member.id)
			g.PlayerJoinParty(member.id, leader.id)
		}
		g.PlayerInviteToParty(leader.id, solo.id)
		for _, p := range []*Player{leader, first, second, solo} {
			p.client = &partyLootClient{GameClient: p.client, name: p.name, deliveries: &deliveries}
		}
	})

	for _, tc := range []struct {
		name, owner string
		recipients  []string
	}{
		{"party", "Beto", []string{"Carla", "Beto", "Alice"}},
		{"solo", "Dora", []string{"Dora"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []partyLootDelivery
			s.do(func() {
				deliveries = nil
				g := s.g
				rat := g.newMonster(&datapack.MonsterType{
					Name: "Rat", NameDescription: "a rat", LookCorpse: 5964,
					LootMessage: datapack.MonsterLootMsgBoth,
				})
				owner := s.pl(tc.owner)
				corpse := g.monsterCorpse(rat, []deathEntry{{killer: &owner.Creature}})
				g.monsterDropLoot(rat, corpse)
				got = slices.Clone(deliveries)
			})
			var want []partyLootDelivery
			for _, name := range tc.recipients {
				want = append(want, partyLootDelivery{name, enums.MSG_STATUS_CONSOLE_BLUE, lootText})
			}
			if !slices.Equal(got, want) {
				t.Errorf("loot deliveries=%v, expected %v", got, want)
			}
		})
	}
}

func TestPartyChannelReload(t *testing.T) {
	for _, tc := range []struct {
		name, xml, title string
		fail             bool
	}{
		{name: "new", xml: `<channel id="1" name="Depois"/>`, title: "Depois"},
		{name: "empty", xml: `<channel id="1" name=""/>`},
		{name: "omitted", xml: `<channel id="1"/>`, title: "Antes"},
		{name: "failure", title: "Antes", fail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, clients := combatScenario(t, "maxMessageBuffer = 0\n",
				cfx{"Alice", pos(110, 105, 7), 1},
				cfx{"Bob", pos(111, 105, 7), 1},
				cfx{"Carol", pos(112, 105, 7), 1},
			)
			g := s.g
			initial := loadChannelsXML(t, g, `<channel id="1" name="Antes"/>`)
			var defs *datapack.Channels
			if !tc.fail {
				defs = loadChannelsXML(t, g, tc.xml)
			}
			s.must(func() {
				alice, bob := s.pl("Alice"), s.pl("Bob")
				a, b, c := clients["Alice"], clients["Bob"], clients["Carol"]
				g.InitChat(initial)
				g.PlayerInviteToParty(alice.id, bob.id)
				g.PlayerJoinParty(bob.id, alice.id)
				g.PlayerRequestChannels(alice.id)
				g.PlayerOpenChannel(alice.id, channelPartyID)
				g.PlayerOpenChannel(bob.id, channelPartyID)
				group, old := alice.party, g.chatGetChannel(alice, channelPartyID)
				if group == nil || bob.party != group || old == nil || old.name != "Antes" || len(old.users) != 2 {
					t.Error("the preparation must leave the two members enrolled in the channel Before")
					return
				}

				am, bm := mark(a), mark(b)
				g.Reloader = &fakeReloader{channels: defs, chOK: !tc.fail}
				if got := g.reloadInfo(RELOAD_CHAT, 0); got != !tc.fail {
					t.Errorf("reload returned %t", got)
				}
				if alice.party != group || bob.party != group || group.channel != nil {
					t.Error("the reload must keep the party and drop the channel")
				}
				wantEvents(t, "reload without 0xB3 for Alice", chatEv(a, am, "closepriv:"), nil)
				wantEvents(t, "reload without 0xB3 for Bob", chatEv(b, bm, "closepriv:"), nil)

				am = mark(a)
				g.PlayerOpenChannel(alice.id, channelPartyID)
				wantEvents(t, "0x98 before 0x97", chatEv(a, am, "chan:"), nil)
				if g.chatGetChannel(alice, channelPartyID) != nil {
					t.Error("0x98 should not create discarded channel")
				}

				say := func(phase, toAlice, toBob, toCarol string) {
					t.Helper()
					am, bm, cm := mark(a), mark(b), mark(c)
					g.PlayerSay(alice.id, channelPartyID, enums.SPEAK_CHANNEL_Y, "", phase)
					for _, client := range []struct {
						rec    *recClient
						mark   int
						packet string
					}{
						{a, am, toAlice}, {b, bm, toBob}, {c, cm, toCarol},
					} {
						var want []string
						if client.packet != "" {
							want = []string{client.packet}
						}
						wantEvents(t, phase, chatEv(client.rec, client.mark, "say:", "tochan:"), want)
					}
				}
				const local = "say:Alice:1:"
				const party = "tochan:1:7:Alice:"
				say("no channel", local+"no channel@110,105,7", local+"no channel@110,105,7", local+"no channel@110,105,7")

				am = mark(a)
				g.PlayerRequestChannels(alice.id)
				wantEvents(t, "0x97 creates the channel", chatEv(a, am, "chans:"), []string{"chans:1=" + tc.title})
				channel := g.chatGetChannel(alice, channelPartyID)
				if channel == nil || channel == old || len(channel.users) != 0 {
					t.Error("0x97 must create another instance without registration")
				}
				say("not subscribed", local+"not subscribed@110,105,7", local+"not subscribed@110,105,7", local+"not subscribed@110,105,7")

				am = mark(a)
				g.PlayerOpenChannel(alice.id, channelPartyID)
				wantEvents(t, "Alice reopens the channel", chatEv(a, am, "chan:"), []string{"chan:1:" + tc.title})
				say("Alice inscrita", party+"Alice inscrita:0", "", "")

				bm = mark(b)
				g.PlayerOpenChannel(bob.id, channelPartyID)
				wantEvents(t, "Bob reopens the channel", chatEv(b, bm, "chan:"), []string{"chan:1:" + tc.title})
				say("ambos inscritos", party+"ambos inscritos:0", party+"ambos inscritos:0", "")
			})
		})
	}
}

func TestPartyEligibilityAndCollectiveExperience(t *testing.T) {
	s, _ := chatScenario(t, "extraPartyExperienceLimit = 20\nextraPartyExperiencePercent = 5\n",
		cfx{name: "Alice", at: pos(105, 105, 7)}, cfx{name: "Bob", at: pos(106, 105, 7)})
	s.must(func() {
		g, leader, member := s.g, s.pl("Alice"), s.pl("Bob")
		now := clockAt(g, 2_000)
		g.PlayerInviteToParty(leader.id, member.id)
		if g.chatGetChannel(member, channelPartyID) != nil {
			t.Error("invitation granted party channel")
		}
		g.PlayerJoinParty(member.id, leader.id)
		g.PlayerRequestChannels(member.id)
		party := leader.party
		if party == nil || party != member.party || g.chatGetChannel(member, channelPartyID) == nil {
			t.Fatal("Party entry without channel access")
		}
		if rv := g.internalTeleport(&member.Creature, nil, pos(135, 105, 7), true, FLAG_NOLIMIT, false); rv != enums.RET_NOERROR {
			t.Fatalf("could not move member to the shared experience range limit: %v", rv)
		}
		leader.level, member.level = 30, 19
		leader.partyActivity(1)
		member.partyActivity(1)
		if party.canShare() {
			t.Error("19 level passed to 30 leader")
		}
		member.level = 20
		if !party.canShare() {
			t.Error("20 and dx 30 level were refused")
		}
		*now += 120_000
		if !party.canShare() {
			t.Error("activity expired when the deadlines were equal")
		}
		*now++
		if party.canShare() {
			t.Error("activity persisted after the deadline")
		}
		*now = 2_000
		leaderExp, memberExp := leader.experience, member.experience
		party.shareExperience(19, false)
		if leader.experience-leaderExp != 9 || member.experience-memberExp != 9 {
			t.Errorf("xp-base 19: %d, %d", leader.experience-leaderExp, member.experience-memberExp)
		}
		// Reset XP and level so the second assertion gets the same individual modifiers.
		leader.experience, member.experience = leaderExp, memberExp
		leader.level, member.level = 30, 20
		party.shareExperience(20, false)
		if leader.experience-leaderExp != 10 || member.experience-memberExp != 10 {
			t.Errorf("xp-base 20: %d, %d", leader.experience-leaderExp, member.experience-memberExp)
		}
	})
}

func TestPartyKillUsesPublishedSharedExperience(t *testing.T) {
	s, _ := chatScenario(t, "experienceShareActivity = 100\nextraPartyExperiencePercent = 0\nrateExperience = 1\nrateStaminaAboveNormal = 1\n",
		cfx{name: "Alice", at: pos(105, 105, 7), voc: 4}, cfx{name: "Bob", at: pos(106, 105, 7), voc: 4})
	s.must(func() {
		g, leader, member := s.g, s.pl("Alice"), s.pl("Bob")
		now := clockAt(g, 2_000)
		g.PlayerInviteToParty(leader.id, member.id)
		g.PlayerJoinParty(member.id, leader.id)
		leader.partyActivity(1)
		member.partyActivity(1)
		g.PlayerSharePartyExperience(leader.id, true)
		party := leader.party
		if party == nil || !party.active || !party.enabled {
			t.Fatal("Party didn't publish the XP division.")
		}
		*now += 101
		if party.canShare() {
			t.Fatal("the activity should be unsuccessful")
		}
		leaderExp, memberExp := leader.experience, member.experience
		g.creatureGainExperience(&leader.Creature, 20, true)
		if !party.enabled || leader.experience-leaderExp != 10 || member.experience-memberExp != 10 {
			t.Fatalf("XP before update: leader=%d, member=%d, enabled=%t", leader.experience-leaderExp, member.experience-memberExp, party.enabled)
		}
		leader.partyActivity(1)
		g.creatureGainExperience(&leader.Creature, 20, true)
		if party.enabled || leader.experience-leaderExp != 30 || member.experience-memberExp != 10 {
			t.Fatalf("XP after update: leader=%d, member=%d, enabled=%t", leader.experience-leaderExp, member.experience-memberExp, party.enabled)
		}
	})
}

func TestPartySelfAndSummonHealCounts(t *testing.T) {
	s, _ := chatScenario(t, "",
		cfx{name: "Alice", at: pos(105, 105, 7)}, cfx{name: "Bob", at: pos(106, 105, 7)})
	s.must(func() {
		g, healer, member := s.g, s.pl("Alice"), s.pl("Bob")
		now := clockAt(g, 2_000)
		g.PlayerInviteToParty(healer.id, member.id)
		g.PlayerJoinParty(member.id, healer.id)
		party := healer.party
		if party == nil {
			t.Fatal("could not form party")
		}
		member.partyActivity(1)
		g.PlayerSharePartyExperience(healer.id, true)
		healer.gainHealth(&healer.Creature, 1)
		if party.activity[healer] != *now || !party.enabled {
			t.Error("healing itself did not publish activity nor enabled the division")
		}
		summon := g.newMonster(&datapack.MonsterType{Name: "Summon", Health: 9, HealthMax: 10})
		if !g.placeNewMonster(summon, pos(107, 105, 7), false, false, false) {
			t.Fatal("could not place summon")
		}
		summon.setMaster(&healer.Creature)
		*now++
		summon.gainHealth(&healer.Creature, 5)
		if party.activity[healer] != *now || summon.healMap[healer.id].total != 1 {
			t.Error("Healing the summon did not credit the effective gain")
		}
		lastActivity := party.activity[healer]
		*now++
		summon.gainHealth(&healer.Creature, 5)
		if party.activity[healer] != lastActivity {
			t.Error("healing with full life renewed activity")
		}
	})
}

type partySignalCaptureClient struct {
	*recClient
	player       *Player
	order        *[]string
	onSelfShield func()
}

func (c *partySignalCaptureClient) SendCreatureShield(target *Creature) {
	if target == &c.player.Creature && c.onSelfShield != nil {
		c.onSelfShield()
	}
	*c.order = append(*c.order, fmt.Sprintf("%s:shield:%s:%d", c.player.name, target.Name(), c.player.partyShieldFor(target.player)))
	c.recClient.SendCreatureShield(target)
}

func (c *partySignalCaptureClient) SendTextMessage(class enums.MessageClasses, text string) {
	*c.order = append(*c.order, c.player.name+":text")
	c.recClient.SendTextMessage(class, text)
}

func TestPartyChannelOpensAfterListingAndClosesOnLastInvitationRevocation(t *testing.T) {
	for _, tc := range []struct {
		name, xml, partyName string
	}{
		{name: "default", partyName: "Party"},
		{name: "configured", xml: `<channel id="1" name="Explorers"/>`, partyName: "Explorers"},
		{name: "empty", xml: `<channel id="1" name=""/>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, clients := moveScenario(t)
			defs := loadChannelsXML(t, s.g, tc.xml)
			public := loadChannelsXML(t, s.g, `<channel id="7" name="Trade"/>`)
			s.must(func() {
				g, leader, invitee := s.g, s.pl("Alice"), s.pl("Bob")
				g.InitChat(defs)
				g.InitChat(public)
				var order []string
				leader.client = &partySignalCaptureClient{clients["Alice"], leader, &order, func() {
					p := leader.party
					if p == nil || p.leader != leader || p.active || p.enabled || len(p.activity) != 0 ||
						len(p.members) != 0 || len(p.invites) != 0 {
						t.Error("the initial shield must leave with the published leader and the party without members, invitations or XP shared")
					}
					if p != nil && p.channel != nil {
						t.Error("initial shield exited after channel creation")
					}
				}}
				invitee.client = &partySignalCaptureClient{recClient: clients["Bob"], player: invitee, order: &order}
				g.PlayerInviteToParty(leader.id, invitee.id)
				leader.client, invitee.client = clients["Alice"], clients["Bob"]
				wantEvents(t, "creation and invite order", order, []string{
					fmt.Sprintf("Alice:shield:Alice:%d", enums.SHIELD_YELLOW),
					"Alice:text", "Bob:text",
					fmt.Sprintf("Alice:shield:Bob:%d", enums.SHIELD_WHITEBLUE),
					fmt.Sprintf("Bob:shield:Alice:%d", enums.SHIELD_WHITEYELLOW),
				})
				if !leader.inviting(invitee) || g.chatGetChannel(invitee, channelPartyID) != nil {
					t.Error("only the leader has ties with the group during the invitation")
				}

				client := clients["Alice"]
				mark := len(client.events())
				g.PlayerOpenChannel(leader.id, channelPartyID)
				if g.chatGetChannel(leader, channelPartyID) != nil {
					t.Error("0x98 created or found a channel before listing by 0x97")
				}
				wantEvents(t, "open before listing", only(since(client, mark), "chan:"), nil)

				mark = len(client.events())
				g.PlayerRequestChannels(leader.id)
				ch := g.chatGetChannel(leader, channelPartyID)
				if ch == nil || ch.name != tc.partyName || len(ch.users) != 0 {
					t.Errorf("0x97 must create %q channel without enrolling anyone", tc.partyName)
				}
				g.PlayerOpenChannel(leader.id, channelPartyID)
				wantEvents(t, "list and open", only(since(client, mark), "chans:", "chan:"), []string{
					"chans:1=" + tc.partyName + ",7=Trade", "chan:1:" + tc.partyName,
				})
				if ch == nil || ch.users[leader.id] != leader {
					t.Error("0x98 did not sign the leader on the listed channel")
				}

				mark = len(client.events())
				inviteeMark := len(clients["Bob"].events())
				g.PlayerRevokePartyInvitation(leader.id, invitee.id)
				wantEvents(t, "close when the party disbands", only(since(client, mark), "closepriv:"), []string{"closepriv:1"})
				wantEvents(t, "close for invitee", only(since(clients["Bob"], inviteeMark), "closepriv:"), nil)
				if leader.party != nil || g.chatGetChannel(leader, channelPartyID) != nil {
					t.Error("the revocation of the only invitation must undo the party and remove the channel")
				}
				if ch != nil && len(ch.users) != 0 {
					t.Error("the broken channel still has users")
				}
			})
		})
	}
}

func TestPartyMemberBecomingIdleClearsSharedExperiencePoints(t *testing.T) {
	for _, present := range []bool{true, false} {
		name := "present"
		if !present {
			name = "absent"
		}
		t.Run(name, func(t *testing.T) {
			s, clients := moveScenario(t)
			s.must(func() {
				g, leader, member := s.g, s.pl("Alice"), s.pl("Bob")
				now := clockAt(g, 2_000)
				g.PlayerInviteToParty(leader.id, member.id)
				g.PlayerJoinParty(member.id, leader.id)
				leader.partyActivity(1)
				member.partyActivity(1)
				g.PlayerSharePartyExperience(leader.id, true)
				p := leader.party
				if !p.active || !p.enabled {
					t.Fatal("fixture must publish Shared XP enabled")
				}
				if !present {
					// Detect an extra evaluation without removing a second item.
					delete(p.activity, member)
				}
				client := clients["Alice"]
				mark := len(client.events())
				member.onIdleStatus()
				if _, exists := p.activity[member]; exists || p.activity[leader] != *now {
					t.Error("idle should clear only the points of the member")
				}
				shields := only(since(client, mark), "shield")
				if !p.active || p.enabled != !present || (len(shields) > 0) != present {
					t.Errorf("Present points=%t: enabled=%t, shield updates=%d", present, p.enabled, len(shields))
				}
			})
		})
	}
}

func TestPartyLeaveClearsSharedExperiencePoints(t *testing.T) {
	s, _ := chatScenario(t, "",
		cfx{name: "Alice", at: pos(110, 105, 7)}, cfx{name: "Bob", at: pos(111, 105, 7)}, cfx{name: "Carol", at: pos(112, 105, 7)})
	s.must(func() {
		g, leader, member, leaving := s.g, s.pl("Alice"), s.pl("Bob"), s.pl("Carol")
		now := clockAt(g, 2_000)
		leader.level, member.level, leaving.level = 30, 30, 10
		for _, other := range []*Player{member, leaving} {
			g.PlayerInviteToParty(leader.id, other.id)
			g.PlayerJoinParty(other.id, leader.id)
			other.partyActivity(1)
		}
		leader.partyActivity(1)
		g.PlayerSharePartyExperience(leader.id, true)
		p := leader.party
		if !p.active || p.enabled || p.activity[leaving] != *now {
			t.Fatal("fixture must have the Carol and XP points ineligible")
		}
		g.PlayerLeaveParty(leaving.id)
		if leaving.party != nil || !p.active || !p.enabled || len(p.activity) != 2 ||
			p.activity[leader] != *now || p.activity[member] != *now {
			t.Error("the output should clear the Carol score and recalculate to the remaining two")
		}
	})
}

func TestPartyShieldsReachOnlyPlayersCast(t *testing.T) {
	s := newScenario(t, "")
	s.store.add("Alice", s.record(1, position.New(105, 105, 7)))
	s.store.add("Beto", s.record(2, position.New(106, 105, 7)))
	s.store.add("Carla", s.record(3, position.New(107, 105, 7)))
	alice, beto := s.login("Alice", 10), s.login("Beto", 20)
	s.login("Carla", 30)
	s.do(func() {
		g := s.g
		a, b, c := g.PlayerByName("Alice"), g.PlayerByName("Beto"), g.PlayerByName("Carla")
		aClient := &partyShieldRecorder{recClient: alice, owner: a}
		bClient := &partyShieldRecorder{recClient: beto, owner: b}
		a.client, b.client = aClient, bClient
		viewer := func(p *Player) *partyShieldRecorder {
			r := &partyShieldRecorder{recClient: &recClient{}, owner: p}
			p.cast.viewers = append(p.cast.viewers, &castViewer{client: r, owner: p})
			return r
		}
		aView, bView, cView := viewer(a), viewer(b), viewer(c)
		check := func(owner, watcher *partyShieldRecorder, want partyShieldEvent) {
			if !slices.Contains(owner.events, want) || !slices.Equal(owner.events, watcher.events) {
				t.Errorf("%s: owner %v, viewer %v, missed or diverged %v", owner.owner.name, owner.events, watcher.events, want)
			}
		}
		g.PlayerInviteToParty(a.id, b.id)
		check(aClient, aView, partyShieldEvent{b.id, enums.SHIELD_WHITEBLUE})
		check(bClient, bView, partyShieldEvent{a.id, enums.SHIELD_WHITEYELLOW})
		g.PlayerJoinParty(b.id, a.id)
		check(aClient, aView, partyShieldEvent{b.id, enums.SHIELD_BLUE})
		check(bClient, bView, partyShieldEvent{a.id, enums.SHIELD_YELLOW})
		if len(cView.events) != 0 {
			t.Errorf("outsiders cast received %v shields", cView.events)
		}
		g.internalTeleport(&b.Creature, nil, position.New(135, 105, 7), false, 0, false)
		count := len(aView.events)
		a.partyIcons(b)
		if len(aView.events) != count || len(aClient.events) != count {
			t.Error("the session accepted a shield outside the visible area")
		}
		a.client = nil
		a.partyIcons(a)
		if len(aView.events) != count {
			t.Error("the viewer received unattended shield")
		}
		a.client = aClient
	})
}

func TestPartyInvitationReciprocity(t *testing.T) {
	s, clients := moveScenario(t)
	s.must(func() {
		g, leader, invitee := s.g, s.pl("Alice"), s.pl("Bob")
		g.PlayerInviteToParty(leader.id, leader.id)
		g.PlayerInviteToParty(leader.id, 0)
		if leader.party != nil {
			t.Error("an invite to oneself or to an absent player created a party")
		}
		g.PlayerInviteToParty(leader.id, invitee.id)
		p := leader.party
		if p == nil || p.leader != leader || invitee.party != nil ||
			!slices.Equal(p.invites, []*Player{invitee}) || !slices.Equal(invitee.partyInvitations, []*party{p}) {
			t.Error("valid invitation must publish a reference on each side")
			return
		}
		leaderMark, inviteeMark := mark(clients["Alice"]), mark(clients["Bob"])
		g.PlayerInviteToParty(leader.id, invitee.id)
		g.PlayerInviteToParty(invitee.id, leader.id)
		if !slices.Equal(p.invites, []*Player{invitee}) || !slices.Equal(invitee.partyInvitations, []*party{p}) ||
			invitee.party != nil || len(leader.partyInvitations) != 0 ||
			mark(clients["Alice"]) != leaderMark || mark(clients["Bob"]) != inviteeMark {
			t.Error("duplicate or reciprocal invitation published changes")
		}
	})
}

func TestPartyInvitationRemoval(t *testing.T) {
	s, clients := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4},
		cfx{"Bob", pos(112, 105, 7), 4}, cfx{"Carla", pos(111, 105, 7), 4})
	s.must(func() {
		g, leader, invitee, other := s.g, s.pl("Alice"), s.pl("Bob"), s.pl("Carla")
		g.PlayerInviteToParty(leader.id, invitee.id)
		g.PlayerInviteToParty(leader.id, other.id)
		p := leader.party
		if p == nil || !slices.Equal(p.invites, []*Player{invitee, other}) {
			t.Error("the fixture invites are missing")
			return
		}

		var order []string
		watch := func(from, to *Player) *partyInviteClient {
			return &partyInviteClient{clients[from.name], func(target *Creature) {
				if target != &to.Creature {
					return
				}
				order = append(order, from.name)
				if !slices.Equal(p.invites, []*Player{other}) || !slices.Contains(invitee.partyInvitations, p) {
					t.Errorf("%s: shield came out of the order of withdrawal of both sides", from.name)
				}
			}}
		}
		leader.client, invitee.client = watch(leader, invitee), watch(invitee, leader)
		g.PlayerRevokePartyInvitation(leader.id, invitee.id)
		leader.client, invitee.client = clients["Alice"], clients["Bob"]
		wantEvents(t, "shields after revocation", order, []string{"Alice", "Bob"})
		if leader.party != p || len(invitee.partyInvitations) != 0 ||
			!slices.Equal(p.invites, []*Player{other}) || !slices.Equal(other.partyInvitations, []*party{p}) {
			t.Error("revoke an invitation affected the remaining invitation or left reference")
		}

		leaderMark := mark(clients["Alice"])
		p.removeInvite(leader)
		if mark(clients["Alice"]) != leaderMark {
			t.Error("withdrawal of invitation absent sent shield")
		}

		g.PlayerLeaveParty(leader.id)
		if leader.party != nil || len(p.invites) != 0 || len(other.partyInvitations) != 0 {
			t.Error("dissolution left the remaining invitation")
		}
	})
}

func TestPartyInvitationClearOnLogout(t *testing.T) {
	s, clients := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4},
		cfx{"Bob", pos(112, 105, 7), 4}, cfx{"Carla", pos(111, 105, 7), 4},
		cfx{"Davi", pos(113, 105, 7), 4})
	s.must(func() {
		g, first, second, leaving, other := s.g, s.pl("Alice"), s.pl("Bob"), s.pl("Carla"), s.pl("Davi")
		g.PlayerInviteToParty(first.id, leaving.id)
		g.PlayerInviteToParty(second.id, leaving.id)
		g.PlayerInviteToParty(second.id, other.id)
		g.PlayerInviteToParty(leaving.id, other.id)
		firstParty, secondParty, leavingParty := first.party, second.party, leaving.party
		if firstParty == nil || secondParty == nil || leavingParty == nil ||
			!slices.Equal(leaving.partyInvitations, []*party{firstParty, secondParty}) ||
			!slices.Equal(other.partyInvitations, []*party{secondParty, leavingParty}) {
			t.Error("the three parties or reciprocal invitations were missing")
			return
		}

		var order []string
		for _, leader := range []*Player{first, second} {
			leader.client = &partyInviteClient{clients[leader.name], func(target *Creature) {
				if target != &leaving.Creature {
					return
				}
				order = append(order, leader.name)
				if len(leaving.partyInvitations) != 0 {
					t.Errorf("%s: first empty the list of incoming invitations, then notify the parties", leader.name)
				}
				if leaving.party != leavingParty || slices.Contains(leader.party.invites, leaving) {
					t.Errorf("%s: Cleanup must remove the invitation before the shield and before leaving the party itself", leader.name)
				}
			}}
		}
		g.PlayerLogout(leaving.id)
		first.client, second.client = clients["Alice"], clients["Bob"]
		wantEvents(t, "cleanup in arrival order", order, []string{"Alice", "Bob"})
		if !leaving.IsRemoved() || leaving.party != nil || len(leaving.partyInvitations) != 0 ||
			first.party != nil || len(firstParty.invites) != 0 || len(leavingParty.invites) != 0 ||
			second.party != secondParty || !slices.Equal(secondParty.invites, []*Player{other}) ||
			!slices.Equal(other.partyInvitations, []*party{secondParty}) {
			t.Error("logout left invitation or improper party bonds")
		}
	})
}

func TestPartyChannelAndCorpse(t *testing.T) {
	s, _ := moveScenario(t)
	s.store.add("Carol", s.record(3, pos(113, 105, 7)))
	s.login("Carol", 30)
	d := loadChannelsXML(t, s.g, `<channel id="1" name="Explorers"/>`)
	s.must(func() {
		g, leader, member, invited := s.g, s.pl("Alice"), s.pl("Bob"), s.pl("Carol")
		g.InitChat(d)
		g.PlayerInviteToParty(leader.id, member.id)
		p := leader.party
		if p == nil || p.leader != leader || p.active || p.enabled || len(p.activity) != 0 || len(p.members) != 0 {
			t.Fatal("Incorrect party initial status")
		}
		g.PlayerRequestChannels(leader.id)
		if got := g.chatGetChannel(leader, channelPartyID); got == nil || got.name != "Explorers" {
			t.Error("The leader's channel must be called Explorers by channels.xml")
		}
		if !leader.inviting(member) || leader.canOpenCorpse(member.guid) || member.canOpenCorpse(leader.guid) {
			t.Fatal("a guest must be on the invitation list and outside party permissions")
		}

		g.PlayerJoinParty(member.id, leader.id)
		g.PlayerInviteToParty(leader.id, invited.id)
		if leader.inviting(member) || leader.partyShieldFor(member) != enums.SHIELD_BLUE ||
			member.partyShieldFor(leader) != enums.SHIELD_YELLOW {
			t.Fatal("entry must exchange invitation for member and leader shields")
		}
		if !member.canOpenCorpse(leader.guid) || !leader.canOpenCorpse(member.guid) ||
			leader.canOpenCorpse(invited.guid) || member.canOpenCorpse(invited.guid) {
			t.Fatal("only leader and member can open each other's corpses")
		}

		now := clockAt(g, 2_000)
		rat := g.newMonster(&datapack.MonsterType{Name: "Rat", IsHostile: true, Health: 10, HealthMax: 10})
		if !g.placeNewMonster(rat, pos(112, 106, 7), false, false, false) {
			t.Fatal("did not put the hostile monster")
		}
		rat.drainHealth(&member.Creature, enums.COMBAT_PHYSICALDAMAGE, 1)
		if got := p.activity[member]; got != *now {
			t.Errorf("Hostile monster damage recorded %d ms, expected %d", got, *now)
		}
		member.onIdleStatus()
		if _, ok := p.activity[member]; ok {
			t.Error("idle kept the activity")
		}
		rat.drainHealth(&member.Creature, enums.COMBAT_PHYSICALDAMAGE, 1)
		g.PlayerLeaveParty(member.id)
		if _, ok := p.activity[member]; ok || member.party != nil || leader.canOpenCorpse(member.guid) {
			t.Error("exit kept activity, bond or permission of the former member")
		}
	})
}

func TestPartyClosePrivateReachesCastViewers(t *testing.T) {
	watch := func(t *testing.T, g *Game, owner *Player) *recClient {
		t.Helper()
		owner.SetCasting(true)
		ticket, failure := g.AuthenticateCast(owner.name, "")
		if failure != "" {
			t.Fatal(failure)
		}
		viewer := &recClient{}
		g.Login(LoginRequest{Mode: LoginViewer, Cast: ticket}, viewer)
		return viewer
	}
	party2 := func(g *Game, leader, member *Player) {
		g.PlayerInviteToParty(leader.id, member.id)
		g.PlayerJoinParty(member.id, leader.id)
	}
	closes := func(c *recClient, mark int) []string { return only(since(c, mark), "closepriv:") }

	t.Run("a member with a spectator leaves", func(t *testing.T) {
		s, cl := moveScenario(t)
		s.must(func() {
			g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
			clockAt(g, 10000)
			party2(g, bob, alice)
			viewer := watch(t, g, alice)
			g.PlayerRequestChannels(bob.id)
			ch := bob.party.channel
			if !ch.addUser(alice) || !ch.addUser(bob) {
				t.Fatal("fixture: both join the party channel")
			}
			ma, mb, mv := len(cl["Alice"].events()), len(cl["Bob"].events()), len(viewer.events())
			g.PlayerLeaveParty(alice.id)
			if alice.party != nil {
				t.Fatal("Fixture: Alice exited party")
			}
			want := []string{"closepriv:1"}
			if got := closes(cl["Alice"], ma); !slices.Equal(got, want) {
				t.Errorf("the owner receives 0xB3 from party channel: %v", got)
			}
			if got := closes(viewer, mv); !slices.Equal(got, want) {
				t.Errorf("the viewer receives the 0xB3 equal to the owner: %v (%v owner)", got, closes(cl["Alice"], ma))
			}
			if got := closes(cl["Bob"], mb); !slices.Equal(got, want) {
				t.Errorf("the leader receives 0xB3 by undoing the party: %v", got)
			}
			if _, in := ch.users[alice.id]; in {
				t.Error("Alice leaves the party channel")
			}
			if _, in := ch.users[bob.id]; in {
				t.Error("Bob leaves the party channel")
			}
		})
	})
	t.Run("leader and member with a spectator when disbanding", func(t *testing.T) {
		s, cl := moveScenario(t)
		s.must(func() {
			g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
			clockAt(g, 10000)
			party2(g, alice, bob)
			vAlice, vBob := watch(t, g, alice), watch(t, g, bob)
			ma, mb, mva, mvb := len(cl["Alice"].events()), len(cl["Bob"].events()), len(vAlice.events()), len(vBob.events())
			g.PlayerLeaveParty(alice.id)
			if alice.party != nil || bob.party != nil {
				t.Fatal("fixture: party disbanded")
			}
			ownerA, ownerB := closes(cl["Alice"], ma), closes(cl["Bob"], mb)
			if len(ownerA) == 0 || len(ownerB) == 0 {
				t.Fatalf("fixture: both owners receive 0xB3: Alice=%v Bob=%v", ownerA, ownerB)
			}
			if got := closes(vAlice, mva); !slices.Equal(got, ownerA) {
				t.Errorf("Leader's viewer: %v, owner %v", got, ownerA)
			}
			if got := closes(vBob, mvb); !slices.Equal(got, ownerB) {
				t.Errorf("Member's viewer: %v, owner %v", got, ownerB)
			}
		})
	})
	t.Run("without a session, leaving the channel still applies", func(t *testing.T) {
		s, _ := moveScenario(t)
		s.must(func() {
			g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
			clockAt(g, 10000)
			party2(g, bob, alice)
			g.PlayerRequestChannels(bob.id)
			ch := bob.party.channel
			if !ch.addUser(alice) {
				t.Fatal("fixture: Alice joins the party channel")
			}
			alice.client = nil
			g.PlayerLeaveParty(alice.id)
			if _, in := ch.users[alice.id]; in {
				t.Error("No Alice session continues on party channel after leaving")
			}
		})
	})
}

func TestGhostClosesTradeAndLeavesParty(t *testing.T) {
	ghostFlag := func(alice *Player) {
		grp := *alice.group
		grp.GhostAccess = 5
		alice.group = &grp
	}
	t.Run("party member with an open trade", func(t *testing.T) {
		e := stateScenario(t, "", time.Unix(10, 0))
		e.s.must(func() {
			g, alice, bob := e.s.g, e.s.pl("Alice"), e.s.pl("Bob")
			ghostFlag(alice)
			g.PlayerInviteToParty(bob.id, alice.id)
			g.PlayerJoinParty(alice.id, bob.id)
			if alice.party == nil || alice.party != bob.party {
				t.Fatal("fixture: Alice should be a member of Bob party")
			}
			alice.trade, bob.trade = playerTrade{phase: tradeInitiated, partner: bob}, playerTrade{phase: tradeAcknowledge, partner: alice}
			markA, markB := len(e.cl["Alice"].events()), len(e.cl["Bob"].events())
			if !g.TalkFunction("ghost", &alice.Creature, "/ghost", "") {
				t.Fatal("Ghost consumes speech")
			}
			if alice.party != nil {
				t.Errorf("ghost removes Alice from the party: Alice in party=%v", alice.party != nil)
			}
			if alice.trade.phase != tradeNone || alice.trade.partner != nil || bob.trade.phase != tradeNone || bob.trade.partner != nil {
				t.Errorf("the ghost closes the exchange of the two sides: Alice=%+v Bob=%+v", alice.trade, bob.trade)
			}
			if !e.cl["Alice"].has("text:0x1a:Trade cancelled.") || !e.cl["Bob"].has("text:0x1a:Trade cancelled.") {
				t.Errorf("both receive 'Trade cancelled.': Alice=%v Bob=%v", since(e.cl["Alice"], markA), since(e.cl["Bob"], markB))
			}
			if !e.cl["Alice"].has("text:0x19:You have left the party.") {
				t.Errorf("Alice receives 'You have left the party.': %v", only(since(e.cl["Alice"], markA), "text:"))
			}
			if !e.cl["Alice"].has("text:0x19:You are now invisible.") {
				t.Errorf("Alice receives 'You are now invisible.': %v", only(since(e.cl["Alice"], markA), "text:"))
			}
		})
	})
	t.Run("pending invitation", func(t *testing.T) {
		e := stateScenario(t, "", time.Unix(10, 0))
		e.s.must(func() {
			g, alice, bob := e.s.g, e.s.pl("Alice"), e.s.pl("Bob")
			ghostFlag(alice)
			g.PlayerInviteToParty(bob.id, alice.id)
			if len(alice.partyInvitations) != 1 {
				t.Fatalf("Alice should have an invitation: %d", len(alice.partyInvitations))
			}
			if !g.TalkFunction("ghost", &alice.Creature, "/ghost", "") {
				t.Fatal("Ghost consumes speech")
			}
			if len(alice.partyInvitations) != 0 {
				t.Errorf("the ghost clears party invites: %d", len(alice.partyInvitations))
			}
			if bob.party != nil {
				t.Error("without members or invitations to the party of the leader falls apart")
			}
			if !g.TalkFunction("ghost", &alice.Creature, "/ghost", "") || alice.IsGhost() {
				t.Fatal("player must be visible again")
			}
			g.PlayerInviteToParty(bob.id, alice.id)
			if len(alice.partyInvitations) != 1 {
				t.Errorf("visible player should be invited again: %d invitations", len(alice.partyInvitations))
			}
		})
	})
}

func TestNoPartyMessagesAfterLeaving(t *testing.T) {
	s, clients := combatScenario(t, "maxMessageBuffer = 0\n",
		cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(111, 105, 7), 1}, cfx{"Carol", pos(112, 105, 7), 1})
	channels := loadChannelsXML(t, s.g, `<channel id="1" name="Party"/>`)
	s.must(func() {
		g, alice, bob, carol := s.g, s.pl("Alice"), s.pl("Bob"), s.pl("Carol")
		g.InitChat(channels)
		for _, member := range []*Player{bob, carol} {
			g.PlayerInviteToParty(alice.id, member.id)
			g.PlayerJoinParty(member.id, alice.id)
		}
		g.PlayerRequestChannels(alice.id)
		for _, p := range []*Player{alice, bob, carol} {
			g.PlayerOpenChannel(p.id, channelPartyID)
		}
		channel := g.chatGetChannel(alice, channelPartyID)
		if channel == nil || len(channel.users) != 3 {
			t.Fatal("fixture: the three players must be on the channel")
		}
		a, b, c := clients["Alice"], clients["Bob"], clients["Carol"]
		bm := mark(b)
		g.PlayerSay(alice.id, channelPartyID, enums.SPEAK_CHANNEL_Y, "", "before")
		wantEvents(t, "member before leaving", chatEv(b, bm, "tochan:"), []string{"tochan:1:7:Alice:before:0"})
		bm = mark(b)
		g.PlayerLeaveParty(bob.id)
		wantEvents(t, "closes the former member's channel", chatEv(b, bm, "closepriv:"), []string{"closepriv:1"})
		if bob.party != nil || channel.users[bob.id] != nil || g.chatGetChannel(carol, channelPartyID) != channel {
			t.Fatal("the exit must remove Bob from the channel and preserve the party of others")
		}
		am, bm, cm := mark(a), mark(b), mark(c)
		g.PlayerSay(alice.id, channelPartyID, enums.SPEAK_CHANNEL_Y, "", "later")
		want := []string{"tochan:1:7:Alice:later:0"}
		wantEvents(t, "leader", chatEv(a, am, "tochan:"), want)
		wantEvents(t, "former member without speech", chatEv(b, bm, "tochan:", "say:"), nil)
		wantEvents(t, "remaining member", chatEv(c, cm, "tochan:"), want)
	})
}

func TestPartyInvitationBoundaries(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		g.PlayerInviteToParty(alice.id, alice.id)
		g.PlayerInviteToParty(alice.id, math.MaxUint32)
		g.PlayerJoinParty(bob.id, alice.id)
		if alice.party != nil || bob.party != nil {
			t.Error("invalid invite or uninvited join created a party")
		}
		g.PlayerInviteToParty(alice.id, bob.id)
		g.PlayerInviteToParty(alice.id, bob.id)
		if alice.party == nil || !slices.Equal(alice.party.invites, []*Player{bob}) ||
			!slices.Equal(bob.partyInvitations, []*party{alice.party}) {
			t.Error("duplicate invitations did not reduce to one on each side")
			return
		}
		g.PlayerRevokePartyInvitation(alice.id, bob.id)
		g.PlayerJoinParty(bob.id, alice.id)
		if bob.party != nil || len(bob.partyInvitations) != 0 {
			t.Error("revoked invitation was still joinable")
		}
		g.PlayerInviteToParty(alice.id, bob.id)
		g.PlayerJoinParty(bob.id, alice.id)
		g.PlayerJoinParty(bob.id, alice.id)
		if bob.party == nil || bob.party != alice.party || !slices.Equal(bob.party.members, []*Player{bob}) ||
			len(bob.partyInvitations) != 0 || len(bob.party.invites) != 0 {
			t.Error("joining did not consume the invitation and create exactly one member")
		}
	})
}

func TestShieldInviteCooldown(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		name, lua := "default", ""
		if enabled {
			name, lua = "active", "inviteExhaustMs = 200\n"
		}
		t.Run(name, func(t *testing.T) {
			s, clients, _ := guildScenario(t, lua,
				gfx{name: "Alice", at: pos(110, 105, 7), mod: inGuild(1, 11, enums.GUILDLEVEL_LEADER, "Clan", "Leader")},
				gfx{name: "Bob", at: pos(111, 105, 7)},
				gfx{name: "Carol", at: pos(112, 105, 7)},
			)
			s.must(func() {
				g, alice, bob, carol := s.g, s.pl("Alice"), s.pl("Bob"), s.pl("Carol")
				talk := func(string) {}
				now := clockAt(g, 10000)
				g.PlayerCreatePrivateChannel(alice.id)
				channel := g.chatGetPrivateChannel(alice)
				if channel == nil {
					t.Fatal("private channel was not created")
				}
				g.PlayerChannelInvite(alice.id, "Missing")
				g.PlayerChannelInvite(alice.id, "Alice")
				g.PlayerChannelInvite(alice.id, "Bob")
				if !channel.isInvited(bob) {
					t.Fatal("valid private channel invite was not sent")
				}
				before := mark(clients["Alice"])
				g.PlayerChannelInvite(alice.id, "Bob")
				g.PlayerInviteToParty(alice.id, bob.id)
				g.guildInvite(alice, "!invite Carol", talk)
				if alice.inviting(bob) == enabled || carol.isGuildInvited(alice.guildID) == enabled {
					t.Fatalf("after channel invite: party=%t guild=%t, cooldown enabled=%t",
						alice.inviting(bob), carol.isGuildInvited(alice.guildID), enabled)
				}
				if !enabled {
					return
				}
				if alice.party != nil {
					t.Fatal("blocked party invite created a party")
				}
				wait, _ := CancelMessage(enums.RET_YOUHAVETOWAIT)
				wantEvents(t, "cooldown", chatEv(clients["Alice"], before, "cancel:"), []string{cancelText(wait), cancelText(wait)})

				*now = 10199
				g.PlayerInviteToParty(alice.id, bob.id)
				if alice.inviting(bob) {
					t.Fatal("party invite passed before the cooldown ended")
				}
				*now = 10200
				g.PlayerInviteToParty(alice.id, bob.id)
				g.guildInvite(alice, "!invite Carol", talk)
				if !alice.inviting(bob) || carol.isGuildInvited(alice.guildID) {
					t.Fatal("party invite did not start a shared cooldown")
				}
				*now = 10400
				g.guildInvite(alice, "!invite Carol", talk)
				g.PlayerChannelInvite(alice.id, "Carol")
				if !carol.isGuildInvited(alice.guildID) || channel.isInvited(carol) {
					t.Fatal("guild invite did not start a shared cooldown")
				}
				*now = 10600
				g.PlayerChannelInvite(alice.id, "Carol")
				if !channel.isInvited(carol) {
					t.Fatal("private channel invite was refused after cooldown")
				}
			})
		})
	}
}

func TestGuildAndPartyChannelCleanup(t *testing.T) {
	f := guildChatFixture(t)
	f.s.must(func() {
		g, a, b, c, d := f.s.g, f.s.pl("Alice"), f.s.pl("Bob"), f.s.pl("Cid"), f.s.pl("Dan")
		clockAt(g, 1_700_000_000_000)
		for _, member := range []*Player{b, c} {
			g.PlayerInviteToParty(a.id, member.id)
			g.PlayerJoinParty(member.id, a.id)
		}
		g.PlayerInviteToParty(a.id, d.id)
		for _, member := range []*Player{a, b, c} {
			g.PlayerRequestChannels(member.id)
			g.PlayerOpenChannel(member.id, channelPartyID)
		}
		d.guild.invites = []uint32{a.guildID, 2}
		group := a.party
		guildChat, partyChat := g.chatGetChannel(a, channelGuildID), g.chatGetChannel(a, channelPartyID)
		if group == nil || guildChat == nil || partyChat == nil ||
			len(guildChat.users) != 3 || len(partyChat.users) != 3 ||
			!slices.Equal(group.members, []*Player{b, c}) || !slices.Equal(d.partyInvitations, []*party{group}) {
			t.Error("expected three members and a pending invitation before cleanup")
			return
		}

		if !g.chatTalkToChannel(a, enums.SPEAK_CHANNEL_Y, "!disband", channelGuildID) {
			t.Error("leader command did not disband the guild")
			return
		}
		for _, member := range []*Player{a, b, c} {
			if member.guildID != 0 || member.rankID != 0 || member.hasEnemy() || member.party != group {
				t.Errorf("%s: guild state survived or disband affected the party", member.Name())
			}
		}
		if len(guildChat.users) != 0 || len(partyChat.users) != 3 ||
			!slices.Equal(d.guild.invites, []uint32{2}) || !slices.Equal(d.partyInvitations, []*party{group}) {
			t.Error("disband must remove guild channel users and the guild invitation while preserving the party")
		}

		g.PlayerLogout(a.id)
		if !a.IsRemoved() || a.party != nil || group.leader != b ||
			!slices.Equal(group.members, []*Player{c}) || len(partyChat.users) != 2 ||
			partyChat.users[a.id] != nil || !slices.Equal(d.partyInvitations, []*party{group}) {
			t.Error("leader logout did not hand off the party or left a stale channel member")
		}
		g.PlayerLeaveParty(b.id)
		g.PlayerLeaveParty(c.id)
		g.PlayerJoinParty(d.id, c.id)
		if b.party != nil || c.party != nil || d.party != nil ||
			len(d.partyInvitations)+len(group.invites)+len(group.members)+len(group.activity)+len(partyChat.users) != 0 {
			t.Error("party dissolution left members, invitations, activity or channel users")
		}
	})
}
