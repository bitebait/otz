// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/server/servertest"
)

type sessionWriterProbe struct {
	persist.WorldSaveWriter
	writes       chan persist.SessionPayload
	resume       chan struct{}
	failPresence bool
}

func (w *sessionWriterProbe) Transfer(ctx context.Context, batch persist.TransferBatch) persist.WorldSaveResult {
	w.writes <- batch
	<-w.resume
	return persist.WorldSaveResult{ID: batch.ID, Outcome: persist.WorldSaveCommitted}
}

func (w *sessionWriterProbe) SaveWorld(ctx context.Context, batch persist.WorldSaveBatch) persist.WorldSaveResult {
	w.writes <- batch
	return persist.WorldSaveResult{ID: batch.ID, Outcome: persist.WorldSaveCommitted}
}

func (w *sessionWriterProbe) ExecuteSessionWrite(ctx context.Context, write persist.SessionWrite) persist.WorldSaveResult {
	w.writes <- write.Payload
	if _, ok := write.Payload.(persist.PresenceWrite); ok && w.failPresence {
		w.failPresence = false
		return persist.WorldSaveResult{ID: write.ID.Sequence, Outcome: persist.WorldSaveRolledBack, Err: errors.New("injected presence rollback")}
	}
	return persist.WorldSaveResult{ID: write.ID.Sequence, Outcome: persist.WorldSaveCommitted}
}

func nextSessionValue[T any](t *testing.T, values <-chan T) T {
	t.Helper()
	select {
	case value := <-values:
		return value
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for session persistence")
		var zero T
		return zero
	}
}

func newSessionWriteScenario(t *testing.T) *scenario {
	t.Helper()
	g := newItemParserTestGame(t)
	store := newFakeStore()
	g.SetPersistence(store)
	q := dispatch.New(dispatch.Options{})
	g.Attach(q)
	go q.Run()
	t.Cleanup(func() { q.Shutdown() })
	return &scenario{t: t, g: g, q: q, store: store}
}

func TestSessionDepartureFreezesPlayerWhileWriting(t *testing.T) {
	for _, tc := range []struct {
		name   string
		depart func(*Game, *Player)
	}{
		{"logout", func(g *Game, p *Player) { g.PlayerLogout(p.id) }},
		{"death", (*Game).finishDeathLogout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSessionWriteScenario(t)
			g := s.g
			writer := &sessionWriterProbe{writes: make(chan persist.SessionPayload, 2), resume: make(chan struct{}, 1)}
			removed := make(chan struct{})
			var removal sync.Once
			t.Cleanup(func() {
				close(writer.resume)
				g.CloseWorldWriter()
			})
			from, nearby, destination := pos(10, 10, 7), pos(11, 10, 7), pos(10, 11, 7)
			cfg := testConfig(t, "buyableAndSellableHouses = true\nhouseNeedPremium = true\nhotkeyAimbotEnabled = true")
			var player, partner *Player
			var item, targeted *Item
			var house *House
			var playerOffer, partnerOffer playerTrade
			const capacity = 480
			var used, usedEx int
			s.must(func() {
				g.Config = cfg
				g.SetWorldSaveWriter(writer, nil)
				g.StartWorldWriter()
				for _, at := range []position.Position{from, nearby, destination} {
					tile := newTile(at, true, nil)
					tile.ground = g.CreateItem(parserFixtureItemID, 0)
					if tile.ground == nil {
						t.Error("could not create ground")
						return
					}
					g.SetTile(at.X, at.Y, at.Z, tile)
				}
				player = g.newPlayer("Alice", &tradeCloseCaptureClient{
					recClient:   &recClient{},
					beforeClose: func() { player.SetCapacity(capacity) },
				})
				partner = g.newPlayer("Bob", &recClient{})
				player.guid, partner.guid = 1, 2
				player.loginPos = from
				house = g.Houses.Get(1, true)
				house.setOwner(partner.guid)
				if !g.internalPlaceCreature(&player.Creature, from, true) || !g.internalPlaceCreature(&partner.Creature, nearby, true) {
					t.Error("could not place players")
					return
				}
				item = g.CreateItem(parserFixtureItemID, 0)
				targeted = g.CreateItem(parserFixtureContainerID, 0)
				partnerItem := g.CreateItem(parserFixtureContainerID, 0)
				if item == nil || targeted == nil || partnerItem == nil {
					t.Error("could not create inventory items")
					return
				}
				targeted.Type().Useable = true
				player.inventory[SLOT_HEAD], player.inventory[SLOT_BACKPACK] = item, targeted
				partner.inventory[SLOT_BACKPACK] = partnerItem
				item.setParent(nil, nil, player)
				targeted.setParent(nil, nil, player)
				partnerItem.setParent(nil, nil, partner)
				scripts := &recScripts{
					onMove: func(_, creature *Creature, _, to *Tile, _ bool) uint32 {
						if creature == &player.Creature && to == nil {
							removal.Do(func() { close(removed) })
						}
						return 1
					},
					hasAction: func(*Item) bool { return true },
					useItem: func(*Player, *Item, position.PositionEx, uint32) bool {
						used++
						return true
					},
					useItemEx: func(*Player, *Item, position.PositionEx, position.PositionEx, bool, uint32) enums.ReturnValue {
						usedEx++
						return enums.RET_NOERROR
					},
				}
				g.Scripts = scripts
				g.PlayerInviteToParty(player.id, partner.id)
				g.PlayerJoinParty(partner.id, player.id)
				if player.party == nil || player.party != partner.party ||
					!g.startTrade(player, partner, item, nil) || !g.startTrade(partner, player, partnerItem, nil) {
					t.Error("could not start party and trade")
				}
				playerOffer, partnerOffer = player.trade, partner.trade
				itemPos, itemStack := g.itemPosition(item)
				targetedPos, targetedStack := g.itemPosition(targeted)
				g.PlayerUseItem(player.id, itemPos, itemStack, 0, item.Type().ClientID, false)
				player.nextAction = 0
				g.PlayerUseItemEx(player.id, targetedPos, targetedStack, targeted.Type().ClientID, nearby, 0, 0, false)
				player.nextAction = 0
				if used != 1 || usedEx != 1 || !item.PrepareMutation() {
					t.Error("could not use or mutate item before departure")
				}
				player.idleTime = 100
				// A push hook can begin a departure before movement is applied.
				hookCalled := false
				scripts.onPush = func(*Creature, *Creature) bool {
					hookCalled = true
					tc.depart(g, player)
					return true
				}
				client := partner.client.(*recClient)
				start := mark(client)
				moved := g.playerMoveCreature(partner.id, player.id, from, destination)
				scripts.onPush = nil
				if !hookCalled {
					t.Error("push did not reach the departure hook")
				}
				if moved || player.Position() != from || len(only(since(client, start), "cancel:")) != 0 {
					t.Error("push continued after departure began in the hook")
				}
			})
			if t.Failed() {
				return
			}
			batch, ok := nextSessionValue(t, writer.writes).(persist.TransferBatch)
			if !ok || len(batch.Players) != 1 || batch.Players[0].Record.GUID != 1 {
				t.Fatalf("transfer = %#v", batch)
			}
			if got := batch.Players[0].Record.Cap; got != capacity {
				t.Errorf("capacity in transfer = %v, want %v after closing trade", got, capacity)
			}
			s.must(func() {
				if player.party != nil || partner.party != nil || player.trade.phase != tradeNone || partner.trade.phase != tradeNone {
					t.Error("party or trade remains open during the transfer")
				}
				if g.PlayerByID(player.id) != player || g.livePlayer(player.id) != nil || g.livePlayer(partner.id) != partner {
					t.Error("only the departing player should be reserved")
				}
				tryDepartingPlayerActions(t, player, nearby)
				if player.inventory[SLOT_HEAD] != item || used != 1 || usedEx != 1 || player.Position() != from ||
					player.Capacity() != capacity || player.idleTime != 100 {
					t.Error("player changed during the transfer")
				}
			})
			checkDepartingPlayerPartnerActions(t, s, player, partner, house, playerOffer, partnerOffer, destination)
			writer.resume <- struct{}{}
			if presence, ok := nextSessionValue(t, writer.writes).(persist.PresenceWrite); !ok || presence.Online != 0 {
				t.Fatalf("logout presence = %#v", presence)
			}
			select {
			case <-removed:
			case <-servertest.Deadline(t):
				t.Fatal("player was not removed after the presence write")
			}
			s.must(func() {
				if g.PlayerByID(player.id) != nil || g.livePlayer(partner.id) != partner {
					t.Error("unexpected online players after commit")
				}
			})
		})
	}
}

func tryDepartingPlayerActions(t *testing.T, player *Player, nearby position.Position) {
	t.Helper()
	g := player.g
	item, targeted := player.inventory[SLOT_HEAD], player.inventory[SLOT_BACKPACK]
	itemPos, itemStack := g.itemPosition(item)
	targetedPos, targetedStack := g.itemPosition(targeted)
	g.PlayerMoveThing(player.id, itemPos, item.Type().ClientID, itemStack, nearby, 1)
	g.PlayerUseItem(player.id, itemPos, itemStack, 0, item.Type().ClientID, false)
	g.PlayerUseItemEx(player.id, targetedPos, targetedStack, targeted.Type().ClientID, nearby, 0, 0, false)
	g.PlayerMove(player.id, position.EAST)
	player.SetCapacity(player.Capacity() + 100)
	if item.PrepareMutation() || player.AddExperienceFromScript(100) {
		t.Error("script mutation was allowed during the transfer")
	}
	if g.attrPlayerAction(player, "capacity", newAttrTokens("900")) {
		t.Error("admin capacity change was allowed during the transfer")
	}
	if g.TeleportThing(&player.Creature, nil, nearby, false, false) != enums.RET_NOTPOSSIBLE {
		t.Error("teleport was allowed during the transfer")
	}
}

func checkDepartingPlayerPartnerActions(t *testing.T, s *scenario, player, partner *Player, house *House, playerOffer, partnerOffer playerTrade, destination position.Position) {
	t.Helper()
	g := s.g
	playerClient := player.client.(*tradeCloseCaptureClient).recClient
	partnerClient := partner.client.(*recClient)
	cancel, _ := CancelMessage(enums.RET_NOTPOSSIBLE)
	wantCancel := []string{"cancel:" + cancel}
	for _, tc := range []struct {
		name string
		act  func(*testing.T)
	}{
		{"start_trade", func(t *testing.T) {
			for _, offer := range []struct {
				from, to *Player
				item     *Item
				client   *recClient
			}{
				{player, partner, playerOffer.item, playerClient},
				{partner, player, partnerOffer.item, partnerClient},
			} {
				start := mark(offer.client)
				if g.startTrade(offer.from, offer.to, offer.item, nil) {
					t.Errorf("%s started trade with %s during departure", offer.from.name, offer.to.name)
				}
				wantEvents(t, offer.from.name, only(since(offer.client, start), "cancel:"), wantCancel)
			}
		}},
		{"accept_trade", func(t *testing.T) {
			// Exercise acceptance with the offers that departure already closed.
			player.trade, partner.trade = playerOffer, partnerOffer
			g.PlayerAcceptTrade(partner.id)
			if player.trade != playerOffer || partner.trade != partnerOffer {
				t.Error("trade acceptance changed the pending offers")
			}
			player.trade, partner.trade = playerTrade{}, playerTrade{}
		}},
		{"sell_house", func(t *testing.T) {
			start := mark(partnerClient)
			g.HouseSell(partner, player.name)
			wantEvents(t, "house sale", only(since(partnerClient, start), "cancel:"), wantCancel)
		}},
		{"push", func(t *testing.T) {
			scripts := g.Scripts.(*recScripts)
			scripts.onPush = func(*Creature, *Creature) bool {
				t.Error("push reached the script hook for a departing player")
				return true
			}
			defer func() { scripts.onPush = nil }()
			if g.playerMoveCreature(partner.id, player.id, player.Position(), destination) {
				t.Error("partner pushed the departing player")
			}
			to := g.Map.TileAt(destination)
			if rv := g.internalMoveCreatureTo(&partner.Creature, &player.Creature, player.tile, to, 0, false); rv != enums.RET_NOTPOSSIBLE {
				t.Errorf("moving the departing player returned %v", rv)
			}
		}},
		{"teleport_creature", func(t *testing.T) {
			if rv := g.internalTeleport(&player.Creature, nil, destination, false, 0, false); rv != enums.RET_NOTPOSSIBLE {
				t.Errorf("teleporting the departing player returned %v", rv)
			}
		}},
		{"battle_window", func(t *testing.T) {
			partner.idleTime = 100
			from, stack := g.itemPosition(partnerOffer.item)
			g.PlayerUseBattleWindow(partner.id, from, stack, player.id, partnerOffer.item.Type().ClientID, false)
			if partner.idleTime != 100 {
				t.Error("battle window allowed item use on the departing player")
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s.must(func() {
				from, nearby := player.Position(), partner.Position()
				tc.act(t)
				if player.trade != (playerTrade{}) || partner.trade != (playerTrade{}) {
					t.Error("trade remained open")
				}
				if player.inventory[SLOT_HEAD] != playerOffer.item || playerOffer.item.parentPlayer() != player ||
					partner.inventory[SLOT_BACKPACK] != partnerOffer.item || partnerOffer.item.parentPlayer() != partner {
					t.Error("trade item ownership changed")
				}
				if player.Position() != from || partner.Position() != nearby || house.owner != partner.guid {
					t.Error("player position or house ownership changed")
				}
			})
		})
	}
}

func TestSessionDeparturePublishesBeforeWorldSave(t *testing.T) {
	s := newScenario(t, "")
	s.do(func() { s.store.add("Alice", s.record(1, pos(110, 105, 7))) })
	client := s.login("Alice", 10)
	writer := &sessionWriterProbe{writes: make(chan persist.SessionPayload, 8), resume: make(chan struct{}, 1)}
	g := s.g
	t.Cleanup(func() {
		close(writer.resume)
		g.CloseWorldWriter()
	})

	s.must(func() {
		g.SetWorldSaveWriter(writer, nil)
		g.StartWorldWriter()
		g.PlayerLogout(client.accepted)
	})
	transfer, ok := nextSessionValue(t, writer.writes).(persist.TransferBatch)
	if !ok || len(transfer.Players) != 1 || transfer.Players[0].Record.GUID != 1 {
		t.Fatalf("transfer = %#v", transfer)
	}

	recordApplied := make(chan struct{}, 1)
	s.must(func() {
		if g.PlayerByID(client.accepted) == nil {
			t.Error("player removed while the transfer was in progress")
		}
		g.requestWorldSave(false)
		if !g.StoreOnlineRecord(persist.RecordWrite{Count: 2, Timestamp: 1700000000}, func() { recordApplied <- struct{}{} }) {
			t.Error("record not accepted")
		}
	})

	writer.resume <- struct{}{}
	presence, ok := nextSessionValue(t, writer.writes).(persist.PresenceWrite)
	if !ok || presence.Online != 0 {
		t.Fatalf("logout presence = %#v", presence)
	}
	save, ok := nextSessionValue(t, writer.writes).(persist.WorldSaveBatch)
	if !ok || save.Shallow || len(save.Players) != 0 {
		t.Fatalf("world save = %#v", save)
	}
	if _, ok := nextSessionValue(t, writer.writes).(persist.RecordWrite); !ok {
		t.Error("record write did not follow the world save barrier")
	}
	nextSessionValue(t, recordApplied)
	s.must(func() {
		if g.PlayerByID(client.accepted) != nil {
			t.Error("player remains online after commit")
		}
	})
}

func TestSessionDepartureShowsPlayerToRemovalCallbacks(t *testing.T) {
	s := newScenario(t, "")
	s.do(func() { s.store.add("Alice", s.record(1, pos(110, 105, 7))) })
	client := s.login("Alice", 10)
	writer := &sessionWriterProbe{writes: make(chan persist.SessionPayload, 4), resume: make(chan struct{}, 1)}
	g := s.g
	t.Cleanup(func() {
		close(writer.resume)
		g.CloseWorldWriter()
	})
	def := loadCommerceNPC(t)
	removed := make(chan struct{})
	var removal sync.Once
	var loggingOut []string
	var player *Player
	s.must(func() {
		g.SetWorldSaveWriter(writer, nil)
		g.StartWorldWriter()
		g.NPCLoader = func(string, string) (*datapack.NpcType, error) { return def, nil }
		g.Scripts = npcRemovalHooks{
			npcLifecycleHooks: npcLifecycleHooks{commerceHooks: commerceHooks{recScripts: s.scripts}},
			disappear: func(_ *NPC, c *Creature) {
				if c.player == player {
					loggingOut = append(loggingOut, fmt.Sprintf("npc disappear=%t", c.LoggingOut()))
				}
			},
		}
		s.scripts.onMove = func(_, c *Creature, _, to *Tile, _ bool) uint32 {
			if c.player == player && to == nil {
				loggingOut = append(loggingOut, fmt.Sprintf("move event=%t", c.LoggingOut()))
				removal.Do(func() { close(removed) })
			}
			return 1
		}
		if id, _ := g.CreateNPC(def.Key(), pos(109, 105, 7)); id == 0 {
			t.Error("could not create the NPC")
			return
		}
		player = g.PlayerByID(client.accepted)
		g.PlayerLogout(client.accepted)
		if !player.LoggingOut() {
			t.Error("player should be logging out while the save is in flight")
		}
	})
	if t.Failed() {
		return
	}
	nextSessionValue(t, writer.writes)
	writer.resume <- struct{}{}
	nextSessionValue(t, writer.writes)
	select {
	case <-removed:
	case <-servertest.Deadline(t):
		t.Fatal("player was not removed after the presence write")
	}
	s.must(func() {
		want := []string{"npc disappear=false", "move event=false"}
		if !slices.Equal(loggingOut, want) {
			t.Errorf("removal callbacks saw %v, want %v", loggingOut, want)
		}
	})
}

func TestSessionDepartureLeavesChannelWithPlayerVisible(t *testing.T) {
	s := newScenario(t, "")
	s.do(func() { s.store.add("Alice", s.record(1, pos(110, 105, 7))) })
	client := s.login("Alice", 10)
	writer := &sessionWriterProbe{writes: make(chan persist.SessionPayload, 4), resume: make(chan struct{}, 1)}
	g := s.g
	t.Cleanup(func() {
		close(writer.resume)
		g.CloseWorldWriter()
	})
	var left []string
	var player *Player
	s.must(func() {
		g.SetWorldSaveWriter(writer, nil)
		g.StartWorldWriter()
		player = g.PlayerByID(client.accepted)
		g.InitChat(loadChannelsXML(t, g, `<channel id="5" name="Public"/>`))
		g.Scripts = &chatHooks{recScripts: s.scripts, leave: func(p *Player, ch uint16, _ []*Player) {
			left = append(left, fmt.Sprintf("leave:%d loggingOut=%t", ch, p.LoggingOut()))
		}}
		if !g.OpenChannel(player.id, 5) {
			t.Error("player did not join the channel")
			return
		}
		g.PlayerLogout(player.id)
		if !player.LoggingOut() {
			t.Error("player should be logging out while the save is in flight")
		}
		if len(left) != 0 {
			t.Errorf("channel left before the save committed: %v", left)
		}
	})
	if t.Failed() {
		return
	}
	nextSessionValue(t, writer.writes)
	writer.resume <- struct{}{}
	nextSessionValue(t, writer.writes)
	s.must(func() {
		if want := []string{"leave:5 loggingOut=false"}; !slices.Equal(left, want) {
			t.Errorf("channel leave callbacks = %v, want %v", left, want)
		}
	})
}

func TestSessionDrainRetriesLatestPresence(t *testing.T) {
	s := newScenario(t, "")
	s.do(func() { s.store.add("Alice", s.record(1, pos(110, 105, 7))) })
	s.login("Alice", 10)
	writer := &sessionWriterProbe{writes: make(chan persist.SessionPayload, 3), failPresence: true}
	g := s.g
	t.Cleanup(g.CloseWorldWriter)
	drained := make(chan error, 1)
	s.must(func() {
		g.SetWorldSaveWriter(writer, nil)
		g.StartWorldWriter()
		g.writePlayerPresence(g.PlayerByName("Alice"), false)
		g.drainSessionWrites(func(err error) { drained <- err })
	})
	for range 2 {
		write, ok := nextSessionValue(t, writer.writes).(persist.PresenceWrite)
		if !ok || write.Online != 0 {
			t.Fatalf("presence write = %#v", write)
		}
	}
	if err := nextSessionValue(t, drained); err != nil {
		t.Fatal(err)
	}
}

func TestClosingPersistsBothSessionsOfClonedPlayer(t *testing.T) {
	s := newScenario(t, "allowClones = 2\n")
	s.do(func() { s.store.add("Alice", s.record(1, pos(110, 105, 7))) })
	first, second := s.login("Alice", 10), s.login("Alice", 10)
	writer := &sessionWriterProbe{writes: make(chan persist.SessionPayload, 5), resume: make(chan struct{}, 2)}
	g := s.g
	t.Cleanup(func() {
		close(writer.resume)
		g.CloseWorldWriter()
	})

	s.must(func() {
		g.SetWorldSaveWriter(writer, nil)
		g.StartWorldWriter()
		g.acceptWorldSave(true, nil)
		g.closedGameState()
	})
	for _, online := range []uint16{1, 0} {
		if batch, ok := nextSessionValue(t, writer.writes).(persist.TransferBatch); !ok || len(batch.Players) != 1 {
			t.Fatalf("transfer = %#v", batch)
		}
		writer.resume <- struct{}{}
		if presence, ok := nextSessionValue(t, writer.writes).(persist.PresenceWrite); !ok || presence.Online != online {
			t.Fatalf("presence = %#v, want %d", presence, online)
		}
	}
	if save, ok := nextSessionValue(t, writer.writes).(persist.WorldSaveBatch); !ok || len(save.Players) != 0 {
		t.Fatalf("world save = %#v", save)
	}
	s.must(func() {
		if g.PlayerByID(first.accepted) != nil || g.PlayerByID(second.accepted) != nil {
			t.Error("a clone remains online after close")
		}
	})
}
