// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"math/rand/v2"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

// Summon step-out runs after the master is unregistered. Kill credit skips the removed master.
func TestCreatureByIDIgnoresZeroAndRemoved(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, alice := e.s.g, e.s.pl("Alice")
		if g.CreatureByID(0) != nil {
			t.Error("id 0 is not a creature")
		}
		if g.CreatureByID(alice.id) != &alice.Creature {
			t.Error("living creature must be found")
		}
		alice.removed = true // Simulate removal before the registry entry is cleared.
		if g.creatures[alice.id] == nil || g.CreatureByID(alice.id) != nil {
			t.Error("creature marked as removed is not found by id")
		}
		alice.removed = false
	})
}

// Protocol callbacks retain the player pointer after public lookup rejects the removed player.
func TestPlayerByIDIgnoresZeroAndRemoved(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, alice := e.s.g, e.s.pl("Alice")
		if g.PlayerByID(0) != nil || g.PlayerByID(alice.id) != alice {
			t.Error("id 0 is not a player; live player is found")
		}
		monster := g.newMonster(&datapack.MonsterType{Health: 20, HealthMax: 20})
		if !g.placeNewMonster(monster, pos(109, 105, 7), false, false, false) || g.PlayerByID(monster.id) != nil {
			t.Error("creature that is not player is not found by PlayerByID")
		}
		alice.removed = true
		if g.PlayerByID(alice.id) != nil {
			t.Error("player marked as removed is not found by PlayerByID")
		}
		if g.protocolPlayer(alice.id) != alice {
			t.Error("protocol pointer still finds the removed player that follows registered")
		}
		client := e.cl["Alice"]
		mark := len(client.events())
		g.PlayerLogout(alice.id)
		if !slicesContains(since(client, mark), "disconnect") {
			t.Errorf("removed player logout must disconnect session: %v", since(client, mark))
		}
		g.ClientDetached(alice.id, alice.client)
		if alice.client != nil {
			t.Error("ClientDetached must release the removed player client still registered")
		}
		alice.removed = false
	})
}

type worldItemLedger struct {
	units map[uint16]uint64
	gold  uint64
}

func (l *worldItemLedger) add(typ *items.ItemType, count uint16) {
	if !typ.Stackable {
		count = 1
	}
	l.units[typ.ID] += uint64(count)
	switch typ.ID {
	case 2148:
		l.gold += uint64(count)
	case 2152:
		l.gold += 100 * uint64(count)
	case 2160:
		l.gold += 10_000 * uint64(count)
	}
}

func (l *worldItemLedger) addRecord(g *Game, roots []persist.ItemRecord) {
	for _, it := range roots {
		l.add(g.Items.Get(int32(it.ID)), it.Count)
		l.addRecord(g, it.Items)
	}
}

func (l worldItemLedger) equal(want worldItemLedger) bool {
	return l.gold == want.gold && maps.Equal(l.units, want.units)
}

func snapshotWorldItemLedger(t *testing.T, g *Game, context string) worldItemLedger {
	t.Helper()
	ledger := worldItemLedger{units: make(map[uint16]uint64)}
	itemsSeen := make(map[*Item]bool)
	var visit func(*Item, cyl)
	visit = func(it *Item, from cyl) {
		t.Helper()
		if it == nil || itemsSeen[it] {
			t.Fatalf("%s: nil, shared or cyclic item link at %p", context, it)
		}
		itemsSeen[it] = true
		if it.g != g || it.tile != from.t || it.parentContainer() != from.c || it.parentPlayer() != from.p || it.isVirtual() {
			t.Fatalf("%s: inconsistent parent for item %d at %p", context, it.ID, it)
		}
		count := it.ItemCount()
		if it.IsStackable() && (count == 0 || count > 100) {
			t.Fatalf("%s: invalid stack count %d for item %d", context, count, it.ID)
		}
		ledger.add(it.Type(), count)
		children := it.Contents()
		for _, child := range children {
			visit(child, cyl{c: it})
		}
		for _, child := range children[len(children):cap(children)] {
			if child != nil {
				t.Fatalf("%s: container retains item %p beyond its length", context, child)
			}
		}
	}
	spatial := make(map[*Creature]bool)
	for _, chunk := range g.Map.chunks {
		for _, column := range &chunk.tiles {
			for _, tile := range column {
				if tile == nil {
					continue
				}
				if g.Map.TileAt(tile.pos) != tile {
					t.Fatalf("%s: tile indexed at wrong coordinates %v", context, tile.pos)
				}
				if tile.ground != nil {
					visit(tile.ground, cyl{t: tile})
				}
				for _, it := range tile.items {
					visit(it, cyl{t: tile})
				}
				creatures := tile.Creatures()
				for _, c := range creatures {
					if c == nil || spatial[c] || c.IsRemoved() || c.tile != tile || g.creatures[c.id] != c {
						t.Fatalf("%s: invalid creature link at %v for %p", context, tile.pos, c)
					}
					spatial[c] = true
				}
				for _, c := range creatures[len(creatures):cap(creatures)] {
					if c != nil {
						t.Fatalf("%s: tile retains creature %p beyond its length", context, c)
					}
				}
				for _, it := range tile.items[len(tile.items):cap(tile.items)] {
					if it != nil {
						t.Fatalf("%s: tile retains item %p beyond its length", context, it)
					}
				}
			}
		}
	}
	leaves := make(map[*Creature]bool)
	for key, creatures := range g.leaves {
		for _, c := range creatures {
			if !spatial[c] || leaves[c] || leafKey(int32(c.tile.pos.X), int32(c.tile.pos.Y)) != key {
				t.Fatalf("%s: invalid spatial leaf link for creature %p", context, c)
			}
			leaves[c] = true
		}
		for _, c := range creatures[len(creatures):cap(creatures)] {
			if c != nil {
				t.Fatalf("%s: leaf retains creature %p beyond its length", context, c)
			}
		}
	}
	for id, c := range g.creatures {
		if !spatial[c] || !leaves[c] || id != c.id {
			t.Fatalf("%s: creature %d is missing from a spatial index", context, id)
		}
	}
	players := make(map[*Player]bool)
	for _, p := range g.playerOrder {
		if p == nil || !spatial[&p.Creature] || players[p] {
			t.Fatalf("%s: invalid player list entry %p", context, p)
		}
		players[p] = true
		ledger.gold += p.Balance()
		for _, it := range p.inventory {
			if it != nil {
				visit(it, cyl{p: p})
			}
		}
		for _, depot := range p.depots {
			locker := depot.locker
			if locker == nil || !locker.IsDepot() || locker.ext.depotOwner != p {
				t.Fatalf("%s: invalid depot for %s", context, p.name)
			}
			// A depot locker is an independent root linked by depotOwner.
			visit(locker, cyl{})
		}
	}
	for c := range spatial {
		p := c.player
		if p == nil {
			continue
		}
		if !players[p] || p.trade != (playerTrade{}) {
			t.Fatalf("%s: player %s is unregistered or retains a trade link", context, p.name)
		}
		for _, it := range p.openContainers {
			if !itemsSeen[it] {
				t.Fatalf("%s: %s has an orphaned open container %p", context, p.name, it)
			}
		}
	}
	return ledger
}

func newItemConservationScenario(t *testing.T) (*scenario, *rejectingWorldSaveStore, *House) {
	t.Helper()
	s := newScenario(t, "bankSystem = true\nuseHouseDataStorage = false\n")
	store := &rejectingWorldSaveStore{fakeStore: s.store}
	var house *House
	s.must(func() {
		g := s.g
		g.SetPersistence(store)
		g.Map = newMap()
		house = g.Houses.Get(1, true)
		house.owner, house.townID = 1, 1
		for x := uint16(110); x <= 114; x++ {
			for y := uint16(104); y <= 106; y++ {
				if x == 114 && y == 104 {
					continue
				}
				s.tile(x, y, 7, s.ids.ground)
			}
		}
		at := pos(114, 104, 7)
		tile := newTile(at, true, house)
		tile.InternalAddItem(mustItem(t, g, s.ids.ground, 0))
		g.SetTile(at.X, at.Y, at.Z, tile)
		house.AddTile(tile)
	})
	for i, name := range []string{"Alice", "Bob", "Carol"} {
		id := uint32(i + 1)
		rec := s.record(id, pos(111, uint16(104+i), 7))
		rec.Balance = 10_000
		store.add(name, rec)
		if name != "Carol" && s.login(name, id*10).accepted == 0 {
			t.Fatalf("could not log in %s", name)
		}
	}
	return s, store, house
}

func TestRandomizedWorldInvariants(t *testing.T) {
	const seed, operations = 3777, 10_000
	s, store, house := newItemConservationScenario(t)
	s.must(func() {
		g := s.g
		clockAt(g, 1_700_000_000_000)
		random := rand.New(rand.NewPCG(seed, 0))
		g.rnd = rand.New(rand.NewPCG(seed, 1))
		players := []*Player{s.pl("Alice"), s.pl("Bob")}
		equip(t, g, players[0], SLOT_LEFT, 2376, 1)
		equip(t, g, players[1], SLOT_LEFT, 2383, 1)
		for _, p := range players {
			if p.depot(1) == nil {
				t.Fatalf("missing depot for %s", p.name)
			}
		}

		boxes := []*Item{
			placeItem(t, g, pos(110, 104, 7), 1987),
			placeItem(t, g, pos(113, 104, 7), 1987),
			mustItem(t, g, 1987, 1),
		}
		boxes[0].internalAddThing(boxes[2])
		boxes[1].internalAddThing(mustItem(t, g, arrowsID, 90))
		bag := mustItem(t, g, 1987, 1)
		bag.internalAddThing(mustItem(t, g, 2148, 17))
		cargoTile := g.Map.TileAt(pos(110, 105, 7))
		cargoTile.InternalAddItem(bag)
		houseTile := house.tiles[0]
		coins := placeItem(t, g, houseTile.pos, 2152)
		coins.SetItemCount(31)
		if !g.saveHouseItems() {
			t.Fatal("could not save the initial house contents")
		}

		ledger := func(context string) worldItemLedger {
			l := snapshotWorldItemLedger(t, g, context)
			l.gold += store.get(3).Balance
			for _, p := range players {
				if p.IsRemoved() {
					rec := store.get(p.guid)
					l.gold += rec.Balance
					l.addRecord(g, rec.Inventory)
					l.addRecord(g, rec.Depots)
				}
			}
			return l
		}
		want := ledger("initial state")
		if want.units[arrowsID] != 90 || want.gold != 33_117 {
			t.Fatalf("fixture starts with %d arrows and %d gold", want.units[arrowsID], want.gold)
		}
		var cancelTrade bool
		g.Scripts = commerceHooks{recScripts: s.scripts, accept: func(p, _ *Player, _, _ *Item) bool {
			if cancelTrade {
				g.PlayerCloseTrade(p.id)
			}
			return true
		}}
		const (
			stackMove = iota
			containerMove
			cycleRejection
			trade
			bank
			houseMove
			logout
			teleport
			operationKinds
		)
		var counts [operationKinds]int
		var splits, merges, cancelledTrades, tradeFailures, bankFailures, houseFailures, logoutFailures int
		for step := range operations {
			kind := random.IntN(operationKinds)
			counts[kind]++
			ctx := fmt.Sprintf("seed %d, operation %d, kind %d", seed, step, kind)
			playerIndex := random.IntN(len(players))
			p := players[playerIndex]
			switch kind {
			case stackMove:
				type stackSource struct{ box, stack *Item }
				var available []stackSource
				for _, box := range boxes {
					for _, item := range box.Contents() {
						if item.ID == arrowsID {
							available = append(available, stackSource{box, item})
						}
					}
				}
				if len(available) == 0 {
					t.Fatalf("%s: no stack to move", ctx)
				}
				from := available[random.IntN(len(available))]
				target := boxes[random.IntN(len(boxes))]
				for target == from.box {
					target = boxes[random.IntN(len(boxes))]
				}
				count := uint32(1 + random.IntN(int(from.stack.ItemCount())))
				hasStack := slices.ContainsFunc(target.Contents(), func(it *Item) bool { return it.ID == arrowsID })
				if hasStack {
					merges++
				} else if count < uint32(from.stack.ItemCount()) {
					splits++
				}
				if rv, _ := g.internalMoveItem(nil, cyl{c: from.box}, cyl{c: target}, from.stack, indexWhereever, count, 0); rv != enums.RET_NOERROR {
					t.Fatalf("%s: stack move returned %d", ctx, rv)
				}
			case containerMove:
				from, _ := itemCyl(bag)
				destinations := []cyl{{c: boxes[0]}, {c: boxes[1]}, {c: boxes[2]}, {t: cargoTile}}
				to := destinations[random.IntN(len(destinations))]
				for to == from {
					to = destinations[random.IntN(len(destinations))]
				}
				if rv, moved := g.internalMoveItem(nil, from, to, bag, indexWhereever, 1, 0); rv != enums.RET_NOERROR || moved != bag {
					t.Fatalf("%s: container move returned %d", ctx, rv)
				}
			case cycleRejection:
				from, _ := itemCyl(boxes[0])
				if rv, _ := g.internalMoveItem(nil, from, cyl{c: boxes[2]}, boxes[0], indexWhereever, 1, 0); rv == enums.RET_NOERROR {
					t.Fatalf("%s: container was accepted by its own child", ctx)
				}
			case trade:
				cancelTrade = random.IntN(3) == 0
				if cancelTrade {
					cancelledTrades++
				}
				partner := players[1-playerIndex]
				refuse := !cancelTrade && step%3 == 0
				if refuse {
					tradeFailures++
					store.failGUID, store.rejectPlayer = p.guid, 1
				}
				left, right := exchangeTestTradeItems(t, g, p, partner)
				if store.rejectPlayer != 0 {
					t.Fatalf("%s: trade did not attempt the rejected save", ctx)
				}
				if !cancelTrade && !refuse {
					p, partner = partner, p
				}
				if left.HoldingPlayer() != p || right.HoldingPlayer() != partner {
					t.Fatalf("%s: trade finished with unexpected ownership (cancel=%t reject=%t)", ctx, cancelTrade, refuse)
				}
			case bank:
				target := players[1-playerIndex].name
				if random.IntN(2) == 0 {
					target = "Carol"
				}
				refuse := target == "Carol" && random.IntN(3) == 0
				if refuse {
					bankFailures++
					store.failGUID, store.rejectPlayer = []uint32{p.guid, 3}[random.IntN(2)], 1
				}
				if ok := p.TransferMoneyTo(target, uint64(1+random.IntN(3))); ok == refuse || store.rejectPlayer != 0 {
					t.Fatalf("%s: bank result %t with refusal %t", ctx, ok, refuse)
				}
			case houseMove:
				owner := players[0]
				if coins.tile == houseTile {
					before := slices.Clone(store.tiles)
					refuse := random.IntN(3) == 0
					if refuse {
						houseFailures++
						if random.IntN(2) == 0 {
							store.rejectTiles = 1
						} else {
							store.failGUID, store.rejectPlayer = owner.guid, 1
						}
					}
					if ok := transferToDepotForTest(house); ok == refuse || store.rejectPlayer != 0 || store.rejectTiles != 0 {
						t.Fatalf("%s: house transfer result %t with refusal %t", ctx, ok, refuse)
					}
					if refuse && !reflect.DeepEqual(before, store.tiles) {
						t.Fatalf("%s: house contents changed in storage after rejected transfer", ctx)
					}
					if !refuse {
						coins = owner.depots[1].locker.Contents()[0]
					}
				} else {
					locker := owner.depots[1].locker
					coins = locker.Contents()[0]
					rv, moved := g.internalMoveItem(nil, cyl{c: locker}, cyl{t: houseTile}, coins, indexWhereever, uint32(coins.ItemCount()), 0)
					if rv != enums.RET_NOERROR || moved == nil || !g.saveHouseItems() || !owner.Save(false) {
						t.Fatalf("%s: could not return coins to house, result %d", ctx, rv)
					}
					coins = moved
				}
			case logout:
				refuse := random.IntN(8) == 0
				if refuse {
					logoutFailures++
					store.failGUID, store.rejectPlayer = p.guid, 3
				}
				g.PlayerLogout(p.id)
				if p.IsRemoved() == refuse || store.rejectPlayer != 0 {
					t.Fatalf("%s: logout removed=%t with refusal %t", ctx, p.IsRemoved(), refuse)
				}
				if refuse {
					break
				}
				p.ReleaseClient(p.client)
				if _, reserved := g.usedAutoIDs[p.id]; reserved || len(p.depots) != 0 ||
					slices.ContainsFunc(p.inventory[:], func(it *Item) bool { return it != nil }) {
					t.Fatalf("%s: released player retains an ID or items", ctx)
				}
				if got := ledger(ctx); !got.equal(want) {
					t.Fatalf("%s: offline quantities and gold = %v / %d; want %v / %d", ctx, got.units, got.gold, want.units, want.gold)
				}
				client := &recClient{name: p.name}
				g.Login(LoginRequest{Name: p.name, AccountID: p.accountID, OS: enums.CLIENTOS_WINDOWS, Version: 860, IP: 0x0100007F}, client)
				players[playerIndex] = g.livePlayer(client.accepted)
				if players[playerIndex] == nil || players[playerIndex] == p {
					t.Fatalf("%s: fresh login failed for %s", ctx, p.name)
				}
			case teleport:
				at := p.Position()
				at.X = 223 - at.X
				if rv := g.internalTeleport(&p.Creature, nil, at, true, FLAG_NOLIMIT, true); rv != enums.RET_NOERROR || p.Position() != at {
					t.Fatalf("%s: teleport returned %d and placed player at %v", ctx, rv, p.Position())
				}
			}
			g.cleanup()
			if got := ledger(ctx); !got.equal(want) {
				t.Fatalf("%s: quantities and gold = %v / %d; want %v / %d", ctx, got.units, got.gold, want.units, want.gold)
			}
		}
		if slices.Contains(counts[:], 0) || min(splits, merges, cancelledTrades, tradeFailures, bankFailures, houseFailures, logoutFailures, store.tileFailures) == 0 {
			t.Fatalf("insufficient operation coverage: counts=%v splits=%d merges=%d cancellations=%d failures trade/bank/house/logout=%d/%d/%d/%d (%d tile writes)",
				counts, splits, merges, cancelledTrades, tradeFailures, bankFailures, houseFailures, logoutFailures, store.tileFailures)
		}
		for range eventCreatureCount {
			g.checkCreatures()
		}
		for _, creatures := range g.checkVecs {
			for _, c := range creatures[:cap(creatures)] {
				if c != nil && (c.IsRemoved() || g.creatures[c.id] != c) {
					t.Fatalf("creature %d retained by the think queue after a full cycle", c.id)
				}
			}
		}
		t.Logf("seed=%d operations=%d counts=%v splits=%d merges=%d trade cancellations=%d rejected trades=%d rejected player/tile writes=%d/%d",
			seed, operations, counts, splits, merges, cancelledTrades, tradeFailures, store.playerFailures, store.tileFailures)
	})
}

func loadIsolatedTestCatalog(t *testing.T) *items.Catalog {
	t.Helper()
	catalog, _, err := items.Load(filepath.Join(refData, "items.otb"), filepath.Join(refData, "items.xml"), items.Options{SkipItemsVersion: true})
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func TestDispatchRecoveredPanics(t *testing.T) {
	s := newScenario(t, combatCfg)
	s.q.Shutdown()
	var logs logBuf
	var panicAfterTask bool
	s.q = dispatch.New(dispatch.Options{
		Logger: slog.New(slog.NewJSONHandler(&logs, nil)),
		AfterTask: func() {
			if panicAfterTask {
				panicAfterTask = false
				panic("injected flush panic")
			}
		},
	})
	g := s.g
	g.Attach(s.q)
	go s.q.Run()
	s.store.add("Alice", s.record(1, pos(110, 105, 7)))
	s.login("Alice", 10)
	alice := s.player("Alice")
	if alice == nil {
		t.Fatal("fixture player failed to log in")
	}
	if got := s.q.TickMetrics().RecoveredPanics; got != 0 {
		t.Fatalf("initial recovered panics = %d, want 0", got)
	}

	from, to := pos(111, 105, 7), pos(111, 106, 7)
	var item *Item
	var move func() bool
	s.must(func() {
		item = placeItem(t, g, from, 2376)
		_, stack := g.itemPosition(item)
		sprite := item.Type().ClientID
		move = func() bool { return g.playerMoveItem(alice.id, from, sprite, stack, to, 1) }
		s.scripts.onMoveItem = func(*Creature, *Item, position.Position, position.Position) bool {
			panicAfterTask = true
			panic("injected move hook panic")
		}
	})
	s.do(func() { move() })

	// This task starts after the dispatcher recovers both panics.
	var moved bool
	s.must(func() {
		source, destination := g.Map.TileAt(from), g.Map.TileAt(to)
		if got := s.q.TickMetrics().RecoveredPanics; got != 2 {
			t.Errorf("recovered panics = %d, want 2", got)
		}
		if item.tile != source || !slices.Contains(source.Items(), item) || slices.Contains(destination.Items(), item) {
			t.Error("move panic changed source or destination tile membership")
		}
		s.scripts.onMoveItem = nil
		moved = move() && item.tile == destination && slices.Contains(destination.Items(), item) && !slices.Contains(source.Items(), item)
	})
	if !moved {
		t.Fatal("move did not succeed after recovery")
	}
	if got := s.q.TickMetrics().RecoveredPanics; got != 2 {
		t.Fatalf("recovered panics after successful move = %d, want 2", got)
	}

	logs.mu.Lock()
	logData := bytes.Clone(logs.buf.Bytes())
	logs.mu.Unlock()
	decoder := json.NewDecoder(bytes.NewReader(logData))
	for _, want := range []struct{ origin, message string }{
		{"task ", "injected move hook panic"},
		{"AfterTask", "injected flush panic"},
	} {
		var entry struct {
			Level  string `json:"level"`
			Origin string `json:"origin"`
			Panic  string `json:"panic"`
			Stack  string `json:"stack"`
		}
		if err := decoder.Decode(&entry); err != nil {
			t.Fatalf("decode panic log: %v", err)
		}
		if entry.Level != "ERROR" || !strings.HasPrefix(entry.Origin, want.origin) || entry.Panic != want.message || entry.Stack == "" {
			t.Errorf("incomplete panic log: level=%q origin=%q panic=%q stack present=%t", entry.Level, entry.Origin, entry.Panic, entry.Stack != "")
		}
	}
}

func TestBenchmarkFixturesPreserveWorldSemantics(t *testing.T) {
	t.Run("AStar", func(t *testing.T) {
		var first []position.Direction
		for range 2 {
			g, c, to := worldBenchPath(t)
			dirs, ok := g.getPathTo(c, to, 24)
			if !ok {
				t.Fatal("A* did not find the route")
			}
			route := walk(c.Position(), dirs)
			if route[len(route)-1] != to || !slices.Contains(route, position.New(107, 102, 7)) {
				t.Fatalf("route did not cross the opening to destination: %v", route)
			}
			for _, at := range route {
				if tile := g.Map.TileAt(at); tile == nil || tile.HasFlag(TILESTATE_IMMOVABLEBLOCKSOLID) {
					t.Fatalf("route passed locked position: %v", at)
				}
			}
			if first != nil && !slices.Equal(dirs, first) {
				t.Fatalf("route varied between equal worlds: %v and %v", first, dirs)
			}
			first = dirs
		}
	})
	t.Run("Spectators", func(t *testing.T) {
		want := []position.Position{
			position.New(88, 88, 8), position.New(96, 88, 8), position.New(104, 88, 8),
			position.New(88, 96, 8), position.New(96, 96, 7), position.New(96, 96, 8),
			position.New(104, 96, 7), position.New(104, 96, 8),
			position.New(88, 104, 8), position.New(96, 104, 7), position.New(96, 104, 8),
			position.New(104, 104, 7), position.New(104, 104, 8),
		}
		for range 2 {
			g, center := worldBenchSpectators(t)
			var got []position.Position
			for _, c := range g.spectators(center) {
				got = append(got, c.Position())
			}
			if !slices.Equal(got, want) {
				t.Fatalf("order of viewers = %v, expected %v", got, want)
			}
		}
	})
	t.Run("CombatDamage", func(t *testing.T) {
		for range 2 {
			g, attacker, target := worldBenchCombat(t)
			for _, total := range []int32{17, 34} {
				if !worldBenchHit(g, attacker, target) || target.health != 83 {
					t.Fatalf("health after the hit = %d, expected 83", target.health)
				}
				record := target.damageMap[attacker.id]
				if record.total != total || record.ticks != 10000 || target.lastDamageSource != enums.COMBAT_ENERGYDAMAGE {
					t.Fatalf("registered damage = %+v, expected %d at 10000 ms", record, total)
				}
			}
		}
	})
	t.Run("QueueTick", func(t *testing.T) {
		for range 2 {
			step, c := worldBenchQueueTick(t)
			for i, want := range []uint32{500, 0, 500, 0} {
				if !step() || c.blockTicks != want {
					t.Fatalf("tick %d: cumulative interval = %d, expected %d", i+1, c.blockTicks, want)
				}
			}
			if c.blockCount != 2 {
				t.Fatalf("blocks after four ticks = %d, expected 2", c.blockCount)
			}
		}
	})
}
