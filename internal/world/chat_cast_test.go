// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/enums"
)

const chatCastPromo = "try A+B today"

func TestChatCastPlayerAdvertising(t *testing.T) {
	for _, tc := range []struct {
		name, settings  string
		blocked, shadow bool
	}{
		{"stock", "", false, false},
		{"off", `antiAdvertisingList="a+b"`, false, false},
		{"empty list", `antiAdvertising=true`, false, false},
		{"shadow", `antiAdvertising=true; antiAdvertisingList=" a+b, ,A+B "`, true, true},
		{"warning", `antiAdvertising=true; antiAdvertisingList="a+b"; antiAdvertisingShadowMute=false`, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Mkdir(filepath.Join(dir, "chat"), 0o755); err != nil {
				t.Fatal(err)
			}
			cfg := fmt.Sprintf("%senableCast=true\nmaxMessageBuffer=0\nlogsDirectory=%q\n%s\n", chatCfg, dir+"/", tc.settings)
			s, clients := combatScenario(t, cfg, cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(111, 105, 7), 1})
			g := s.g
			defs := loadChannelsXML(t, g, `<channel id="5" name="Public" logged="yes"/><channel id="65535" name="Private Chat"/>`)
			s.must(func() {
				g.InitChat(defs)
				defer g.CloseChat()
				alice, bob := s.pl("Alice"), s.pl("Bob")
				a, b := clients["Alice"], clients["Bob"]
				alice.SetCasting(true)
				viewer := chatCastJoin(g, alice, 1)
				if g.castViewers[viewer] == nil {
					t.Error("viewer did not join")
					return
				}
				g.PlayerOpenChannel(alice.id, 5)
				g.PlayerOpenChannel(bob.id, 5)
				var observed []string
				g.SetChatObserver(chatObs{&observed})
				for _, route := range []struct {
					class    enums.SpeakClasses
					channel  uint16
					receiver string
				}{
					{class: enums.SPEAK_SAY}, {class: enums.SPEAK_WHISPER}, {class: enums.SPEAK_YELL},
					{class: enums.SPEAK_PRIVATE, receiver: bob.name},
					{class: enums.SPEAK_CHANNEL_Y, channel: 5},
					{class: enums.SPEAK_CHANNEL_Y, channel: 65000},
				} {
					am, bm, vm := mark(a), mark(b), mark(viewer)
					g.PlayerSay(alice.id, route.channel, route.class, route.receiver, chatCastPromo)
					if !tc.blocked {
						if !strings.Contains(strings.ToLower(strings.Join(since(b, bm), "\n")), strings.ToLower(chatCastPromo)) {
							t.Errorf("speech class %d, channel %d did not reach Bob", route.class, route.channel)
						}
						continue
					}
					want := "text:0x1a:" + advertisingBlocked
					if tc.shadow {
						want = "say:Alice:6:" + chatCastPromo + "@nil"
					}
					wantEvents(t, "blocked speaker", chatEv(a, am, "say:", "text:", "tochan:"), []string{want})
					wantEvents(t, "blocked recipient", chatEv(b, bm, "say:", "text:", "tochan:"), nil)
					wantEvents(t, "speaker's cast viewer", chatEv(viewer, vm, "say:", "text:", "tochan:"), nil)
				}
				if tc.blocked && (len(observed) != 0 || alice.HasCondition(conditionMuted, 1)) {
					t.Errorf("blocked speech reached the observer or started yell cooldown: %v", observed)
				}
				g.PlayerSay(alice.id, 5, enums.SPEAK_CHANNEL_Y, "", "try aaab today")
				if !b.has("try aaab today") {
					t.Error("legitimate text was filtered as a pattern")
				}
			})
			log, err := os.ReadFile(filepath.Join(dir, "chat", "Public.log"))
			if err != nil || !strings.Contains(string(log), "try aaab today") || strings.Contains(string(log), chatCastPromo) == tc.blocked {
				t.Errorf("public chat log = %q, error = %v", log, err)
			}
		})
	}
}

func TestChatCastAdvertisingNormalize(t *testing.T) {
	for _, tc := range []struct {
		name    string
		enabled bool
	}{
		{"off", false},
		{"on", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := fmt.Sprintf("antiAdvertising=true; antiAdvertisingList=%q; antiAdvertisingShadowMute=false; antiAdvertisingNormalize=%t; maxMessageBuffer=0\n",
				".com,.example", tc.enabled)
			s, clients := chatScenario(t, cfg, cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(111, 105, 7), 1})
			s.must(func() {
				a, b := clients["Alice"], clients["Bob"]
				for _, msg := range []struct {
					text    string
					warning string
				}{
					{"Welcome, come on my brother's internet", ""},
					{"Visit х．с о м now", "You can't send this message, forbidden words."},
					{"Visit х．е х а м р l е now", advertisingBlocked},
				} {
					am, bm := mark(a), mark(b)
					s.g.PlayerSay(s.pl("Alice").id, 0, enums.SPEAK_SAY, "", msg.text)
					if tc.enabled && msg.warning != "" {
						wantEvents(t, msg.text+" sender", chatEv(a, am, "text:"), []string{"text:0x1a:" + msg.warning})
						wantEvents(t, msg.text+" recipient", chatEv(b, bm, "say:"), nil)
					} else if !strings.Contains(strings.Join(since(b, bm), "\n"), msg.text) {
						t.Errorf("%q did not reach Bob", msg.text)
					}
				}
			})
		})
	}
}

func TestChatCastAdvertisingPreservesServerSpeech(t *testing.T) {
	s, clients := chatScenario(t, `antiAdvertising=true; antiAdvertisingList="a+b,invite"`+"\n",
		cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(111, 105, 7), 1})
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		client := clients["Alice"]
		scripts := &recScripts{talkEat: "!test a+b", spellRet: map[string]enums.ReturnValue{"spell a+b": enums.RET_NOERROR}}
		g.Scripts = scripts
		m := mark(client)
		g.PlayerSay(p.id, 0, enums.SPEAK_SAY, "", "!test a+b")
		g.PlayerSay(p.id, 0, enums.SPEAK_SAY, "", "spell a+b")
		g.PlayerSay(p.id, 0, enums.SPEAK_PRIVATE_PN, "", "npc a+b")
		wantEvents(t, "script and NPC paths", chatEv(client, m, "say:", "text:"), nil)
		if len(scripts.talks) != 3 || len(scripts.spells) != 2 {
			t.Errorf("unexpected script calls: talk actions %v, spells %v", scripts.talks, scripts.spells)
		}
		p.acctManager = managerNew
		g.PlayerSay(p.id, 0, enums.SPEAK_SAY, "", chatCastPromo)
		p.acctManager = managerNone
		if !client.has("Account Manager: ") {
			t.Error("account manager dialogue did not run")
		}
		m = mark(client)
		g.PlayerSay(p.id, 0, enums.SPEAK_PRIVATE, "Nobody", chatCastPromo)
		wantEvents(t, "offline target", chatEv(client, m, "say:", "text:"), []string{"text:0x1a:A player with this name is not online."})
		n := mark(clients["Bob"])
		g.CreatureSay(&p.Creature, enums.SPEAK_SAY, chatCastPromo, false)
		if !strings.Contains(strings.Join(since(clients["Bob"], n), "\n"), chatCastPromo) {
			t.Error("speech emitted by the server went through the player input filter")
		}
	})
}

func TestChatCastViewerAdvertising(t *testing.T) {
	for _, shadow := range []bool{true, false} {
		t.Run(fmt.Sprintf("shadow=%t", shadow), func(t *testing.T) {
			cfg := fmt.Sprintf("enableCast=true; antiAdvertising=true; antiAdvertisingList=%q; antiAdvertisingShadowMute=%t; castChatIntervalMs=100\n", "a+b,selene", shadow)
			s, clients := chatScenario(t, cfg, cfx{"Alice", pos(110, 105, 7), 1})
			s.must(func() {
				g, p := s.g, s.pl("Alice")
				now := clockAt(g, 0)
				p.SetCasting(true)
				channel := g.chatGetPrivateChannel(p)
				sender, other, owner := chatCastJoin(g, p, 1), chatCastJoin(g, p, 2), clients["Alice"]
				for _, id := range []uint16{5, channel.id} {
					sm, om, pm := mark(sender), mark(other), mark(owner)
					g.ViewerSay(sender, id, enums.SPEAK_CHANNEL_Y, chatCastPromo)
					g.ViewerSay(other, channel.id, enums.SPEAK_CHANNEL_Y, "normal speech")
					want := []string{fmt.Sprintf("viewer say Viewer 2 %d normal speech %d", enums.SPEAK_CHANNEL_Y, channel.id)}
					wantEvents(t, "other viewer", chatEv(other, om, "viewer say", "text:"), want)
					wantEvents(t, "cast owner", chatEv(owner, pm, "viewer say", "text:"), want)
					if id == channel.id {
						blocked := "text:0x1a:" + advertisingBlocked
						if shadow {
							blocked = fmt.Sprintf("viewer say Viewer 1 %d %s 0", enums.SPEAK_PRIVATE, chatCastPromo)
						}
						want = append([]string{blocked}, want...)
					}
					wantEvents(t, "sending viewer", chatEv(sender, sm, "viewer say", "text:"), want)
					*now += 100
				}
				m := mark(sender)
				delete(channel.users, p.id)
				g.ViewerSay(sender, channel.id, enums.SPEAK_CHANNEL_Y, chatCastPromo)
				if events := since(sender, m); len(events) != 0 {
					t.Errorf("viewer without channel membership got %v", events)
				}
				channel.users[p.id] = p
				*now += 100
				g.ViewerSay(sender, channel.id, enums.SPEAK_CHANNEL_Y, "/nick Selene")
				if g.castViewers[sender].name != "Selene" {
					t.Error("viewer command was filtered")
				}
			})
		})
	}
}

func TestChatCastStableModerationAndInterval(t *testing.T) {
	s, clients := chatScenario(t, "enableCast=true; castStableModeration=true; castChatIntervalMs=100\n",
		cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(111, 105, 7), 1})
	s.must(func() {
		g, p, otherPlayer := s.g, s.pl("Alice"), s.pl("Bob")
		now := clockAt(g, 0)
		p.SetCasting(true)
		channel := g.chatGetPrivateChannel(p).id
		first, second := chatCastJoin(g, p, 17), chatCastJoin(g, p, 17)
		id := g.castViewers[first].id
		if otherPlayer.SetCastAccess("Viewer 1", false, true) || otherPlayer.KickCastViewer("Viewer 1") {
			t.Error("another player moderated this cast")
		}
		if !p.SetCastAccess("Viewer 1", false, true) {
			t.Error("owner could not mute the viewer")
		}
		g.ViewerSay(first, channel, enums.SPEAK_CHANNEL_Y, "/nick Selene")
		g.ViewerSay(first, channel, enums.SPEAK_CHANNEL_Y, "/nick Aurora")
		if v := g.castViewers[first]; v.id != id || v.name != "Selene" {
			t.Errorf("viewer ID or interval changed across rename: ID %d, name %q", v.id, v.name)
		}
		if entries := p.CastAccess(false); len(entries) != 1 || entries[0] != (CastAccessEntry{Name: "Selene", IP: 17}) {
			t.Errorf("muted viewers = %v", entries)
		}
		if p.SetCastAccess("Viewer 1", false, false) || p.KickCastViewer("Viewer 1") {
			t.Error("old alias still resolves")
		}
		g.ViewerSay(second, channel, enums.SPEAK_CHANNEL_Y, "same IP can talk")
		*now = 99
		g.ViewerSay(first, channel, enums.SPEAK_CHANNEL_Y, "too early")
		if first.has("You are muted on this cast.") {
			t.Error("viewer passed the interval early")
		}
		*now = 100
		g.ViewerSay(first, channel, enums.SPEAK_CHANNEL_Y, "muted after rename")
		owner := clients["Alice"]
		if !first.has("You are muted on this cast.") || owner.has("muted after rename") || !owner.has("same IP can talk") {
			t.Error("mute did not follow the session independently of the shared IP")
		}
		if !p.SetCastAccess("Selene", false, false) {
			t.Error("current alias could not be unmuted")
		}
		*now = 200
		g.ViewerSay(first, channel, enums.SPEAK_CHANNEL_Y, "unmuted session")
		if !owner.has("unmuted session") || p.HasCondition(conditionExhaust, 64597) {
			t.Error("unmuted viewer did not use its own interval")
		}
		m := mark(first)
		if !p.SetCastAccess("Selene", false, true) || !p.KickCastViewer("Selene") {
			t.Error("current alias could not be muted and kicked")
		}
		g.ViewerLogout(first)
		wantEvents(t, "kicked viewer", since(first, m), []string{"disconnect"})
		replacement := chatCastJoin(g, p, 17)
		if v := g.castViewers[replacement]; v == nil || v.id == id || len(p.CastAccess(false)) != 0 {
			t.Error("reconnect reused the kicked session or inherited its mute")
		}
		g.ViewerSay(replacement, channel, enums.SPEAK_CHANNEL_Y, "new session")
		if !owner.has("new session") {
			t.Error("new session could not speak immediately")
		}
		if !p.SetCastAccess("Viewer 2", true, true) {
			t.Error("IP ban failed")
		}
		rejected := chatCastJoin(g, p, 17)
		if !rejected.has("You are banned from this cast.") {
			t.Error("IP ban did not reject a new connection")
		}
	})
}

func TestChatCastLegacyInterval(t *testing.T) {
	s, clients := chatScenario(t, "enableCast=true\n", cfx{"Alice", pos(110, 105, 7), 1})
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		clockAt(g, 0)
		p.SetCasting(true)
		channel := g.chatGetPrivateChannel(p).id
		first, second := chatCastJoin(g, p, 1), chatCastJoin(g, p, 2)
		g.ViewerSay(first, channel, enums.SPEAK_CHANNEL_Y, "first session")
		g.ViewerSay(second, channel, enums.SPEAK_CHANNEL_Y, "second session")
		owner := clients["Alice"]
		if !owner.has("first session") || owner.has("second session") || !p.HasCondition(conditionExhaust, 64597) {
			t.Error("zero interval did not share the owner's legacy exhaustion")
		}
		p.removeConditions(conditionExhaust)
		g.ViewerSay(second, channel, enums.SPEAK_CHANNEL_Y, "second session")
		if !owner.has("second session") {
			t.Error("second viewer could not speak after exhaustion ended")
		}
	})
}

func TestChatCastViewerLimit(t *testing.T) {
	for _, limit := range []int{0, 1, 255} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			cfg := fmt.Sprintf("enableCast=true; castMaxViewers=%d\n", limit)
			s, _ := chatScenario(t, cfg, cfx{"Alice", pos(110, 105, 7), 1})
			s.must(func() {
				g, p := s.g, s.pl("Alice")
				p.SetCasting(true)
				g.PlayerCloseChannel(p.id, g.chatGetPrivateChannel(p).id)
				capacity := limit
				if limit == 0 {
					capacity = 50
				}
				ticket, _ := g.AuthenticateCast(p.name, "")
				first := &recClient{}
				request := LoginRequest{Mode: LoginViewer, Cast: ticket, IP: 1}
				g.Login(request, first)
				g.Login(request, first)
				for i := 1; i < capacity; i++ {
					g.Login(request, &recClient{})
				}
				if list := g.CastList(); len(list) != 1 || int(list[0].Viewers) != capacity || len(g.castViewers) != capacity {
					t.Errorf("published capacity = %v, live viewers = %d, want %d", list, len(g.castViewers), capacity)
				}
				full := chatCastJoin(g, p, 2)
				if !full.has(fmt.Sprintf("The cast reached the maximum viewer limit (%d).", capacity)) {
					t.Error("additional viewer was not rejected with the configured cap")
				}
				p.SetCastPassword("changed")
				stale := &recClient{}
				g.Login(request, stale)
				if !stale.has(castPasswordWrong) {
					t.Error("capacity masked the stale password ticket")
				}
				p.cast.bans = []castAccess{{ip: 3}}
				if banned := chatCastJoin(g, p, 3); !banned.has("You are banned from this cast.") {
					t.Error("capacity masked the IP ban")
				}
				if !p.KickCastViewer("Viewer 1") {
					t.Error("kick did not release a slot")
				}
				g.ViewerLogout(first)
				replacement := chatCastJoin(g, p, 4)
				if len(g.castViewers) != capacity || g.castViewers[replacement] == nil {
					t.Error("replacement viewer could not use the released slot")
				}
				g.ViewerLogout(replacement)
				g.ViewerLogout(replacement)
				if list := g.CastListForPassword("changed"); len(list) != 1 || int(list[0].Viewers) != capacity-1 {
					t.Errorf("count after logout = %v", list)
				}
				p.SetCasting(false)
				if len(g.CastList()) != 0 || len(g.castViewers) != 0 {
					t.Error("closing the cast left occupied slots")
				}
			})
		})
	}
}

func TestChatCastMonsterExperience(t *testing.T) {
	for _, bonus := range []int{0, 20} {
		t.Run(fmt.Sprint(bonus), func(t *testing.T) {
			cfg := fmt.Sprintf("enableCast=true; castExpBonusPercent=%d; rateExperience=2; rateStaminaAboveNormal=1.49; extraPartyExperiencePercent=0\n", bonus)
			s, _ := chatScenario(t, cfg, cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
			s.must(func() {
				g, p, member := s.g, s.pl("Alice"), s.pl("Bob")
				p.stamina, member.stamina = 2460*STAMINA_MULTIPLIER, 2460*STAMINA_MULTIPLIER
				p.SetCasting(true)
				for viewers := 0; viewers <= 2; viewers++ {
					if viewers != 0 {
						chatCastJoin(g, p, uint32(viewers))
					}
					solo, shared := uint64(17), uint64(8)
					if viewers != 0 && bonus != 0 {
						solo, shared = 21, 10
					}
					start := p.experience
					g.creatureGainExperience(&p.Creature, 6, true)
					if got := p.experience - start; got != solo {
						t.Errorf("%d viewers: solo XP = %d, want %d", viewers, got, solo)
					}
					party := &party{leader: p, members: []*Player{member}, active: true, enabled: true}
					p.party, member.party = party, party
					start, otherStart := p.experience, member.experience
					g.creatureGainExperience(&p.Creature, 6, true)
					if got, other := p.experience-start, member.experience-otherStart; got != shared || other != 8 {
						t.Errorf("%d viewers: party XP = %d, %d, want %d, 8", viewers, got, other, shared)
					}
					start = p.experience
					g.creatureGainExperience(&p.Creature, 6, false)
					if got := p.experience - start; got != 3 {
						t.Errorf("%d viewers: PvP XP = %d, want 3", viewers, got)
					}
					p.party, member.party = nil, nil
				}
			})
		})
	}
}

func TestChatCastViewerConcurrentAdmission(t *testing.T) {
	s, _ := chatScenario(t, "enableCast=true; castMaxViewers=1\n", cfx{"Alice", pos(110, 105, 7), 1})
	g := s.g
	var ticket CastTicket
	s.must(func() {
		p := s.pl("Alice")
		p.SetCasting(true)
		ticket, _ = g.AuthenticateCast(p.name, "")
	})
	from := make(chan struct{})
	posted := make(chan bool, 2)
	clients := []*recClient{{}, {}}
	for _, client := range clients {
		go func() {
			<-from
			posted <- s.q.Post(func() {
				g.Login(LoginRequest{Mode: LoginViewer, Cast: ticket}, client)
			})
		}()
	}
	close(from)
	for range 2 {
		if !<-posted {
			t.Fatal("could not submit a viewer login to the world queue")
		}
	}
	s.must(func() {
		if len(g.castViewers) != 1 {
			t.Errorf("concurrent requests reserved %d slots, want 1", len(g.castViewers))
		}
		for _, client := range clients {
			if g.castViewers[client] == nil && !client.has("The cast reached the maximum viewer limit (1).") {
				t.Error("the extra concurrent viewer received no limit refusal")
			}
		}
	})
}

func chatCastJoin(g *Game, owner *Player, ip uint32) *recClient {
	client := &recClient{}
	ticket, _ := g.AuthenticateCast(owner.name, owner.cast.password)
	g.Login(LoginRequest{Mode: LoginViewer, Cast: ticket, IP: ip}, client)
	return client
}
