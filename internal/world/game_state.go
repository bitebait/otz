// SPDX-License-Identifier: GPL-3.0-or-later

// Only the game queue mutates runtime state.

package world

import (
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

// Item and house editors share one window counter, incremented even when clearing a target.
type windowState struct {
	windowTextID uint32
	writeItem    *Item
	maxWriteLen  uint16
	editHouse    *House
	editListID   uint32
	houseWindow  *houseWindowText
}

func (w *windowState) getWriteItem() (it *Item, windowTextID uint32, maxLen uint16) {
	return w.writeItem, w.windowTextID, w.maxWriteLen
}

func (w *windowState) setWriteItem(it *Item, maxLen uint16) {
	w.windowTextID++
	if it != nil {
		w.writeItem, w.maxWriteLen = it, maxLen
	} else {
		w.writeItem, w.maxWriteLen = nil, 0
	}
}

func (w *windowState) getEditHouse() (h *House, windowTextID, listID uint32) {
	return w.editHouse, w.windowTextID, w.editListID
}

func (w *windowState) setEditHouse(h *House, listID uint32) {
	w.windowTextID++
	w.editHouse, w.editListID, w.houseWindow = h, listID, nil
}

type eventScheduler interface {
	AddEvent(delay time.Duration, t dispatch.Task) dispatch.EventID
	StopEvent(id dispatch.EventID) bool
	Post(t dispatch.Task) bool
	Stop()
}

// SetEventScheduler replaces the default queue scheduler before timers are registered.
func (g *Game) SetEventScheduler(s eventScheduler) {
	g.assertOnQueue("SetEventScheduler")
	g.sched = s
}

type stateData struct {
	admissions    *admissionQueue
	sched         eventScheduler
	loc           *time.Location
	trace         func(step string)
	localState    GameState
	globalSaveMsg [3]bool
	saveEvent     dispatch.EventID
	globalTimer   dispatch.EventID
	globalThink   dispatch.EventID
}

const (
	// Global event timer interval is in milliseconds.
	globalTimerInterval = 1000 * time.Millisecond
	// Minimum scheduler delay is in milliseconds.
	schedulerMinTicks = dispatch.MinTicks
)

func (g *Game) traceStep(step string) {
	if g.trace != nil {
		g.trace(step)
	}
}

func (g *Game) stopQueue() {
	switch {
	case g.sched != nil:
		g.sched.Stop()
	case g.queue != nil:
		g.queue.Stop()
	}
}

// Convert the game clock from milliseconds to whole seconds before applying the local time zone.
func (g *Game) localTime() time.Time {
	loc := g.loc
	if loc == nil {
		loc = time.Local
	}
	return time.Unix(g.nowSeconds(), 0).In(loc)
}

// Convert elapsed milliseconds to seconds, formatted with six significant digits.
func formatSeconds(ms int64) string { return strconv.FormatFloat(float64(ms)/1000, 'g', 6, 64) }

func (g *Game) curState() GameState {
	if g.Status != nil {
		return g.Status.State()
	}
	if g.localState == 0 {
		return GAMESTATE_NORMAL
	}
	return g.localState
}

func (g *Game) putState(s GameState) {
	if g.Status != nil {
		g.Status.SetState(s)
	} else {
		g.localState = s
	}
	switch s {
	case GAMESTATE_MAINTAIN:
		g.rejectAdmissions(loginMaintenance)
	case GAMESTATE_SHUTDOWN:
		g.StopAdmissions()
	}
}

// GameState returns the world's current lifecycle state.
func (g *Game) GameState() GameState { return g.curState() }

// SetGameStateNow applies a lifecycle state change on the game queue.
func (g *Game) SetGameStateNow(s GameState) bool {
	g.assertOnQueue("SetGameStateNow")
	return g.setGameState(s)
}

// BootSetGameState requires Attach first so startup can schedule timers before Queue.Run.
func (g *Game) BootSetGameState(s GameState) { g.setGameState(s) }

// Send the script's announcement before kicking players.
func (g *Game) SetGameState(s GameState) {
	g.assertOnQueue("SetGameState")
	g.postTask(func() { g.setGameState(s) })
}

func (g *Game) setGameState(ns GameState) bool {
	cur := g.curState()
	if cur == GAMESTATE_SHUTDOWN ||
		g.saves.globalRent && (ns == GAMESTATE_NORMAL || ns == GAMESTATE_CLOSED) {
		return false
	}
	if job := g.saves.inFlight; job != nil {
		job.restore = false
	}
	if cur == ns {
		return true
	}
	g.putState(ns)
	g.traceStep("state:" + strconv.Itoa(int(ns)))
	switch ns {
	case GAMESTATE_INIT:
		g.initGameState()
	case GAMESTATE_SHUTDOWN:
		g.shutdownGameState()
	case GAMESTATE_CLOSED:
		g.closedGameState()
	}
	return true
}

func (g *Game) initGameState() {
	g.placePendingNPCs()
	g.startSpawns()
	if g.AfterNPCStartup != nil {
		g.AfterNPCStartup()
	}
	g.startRaids()
	if g.AfterRaidStartup != nil {
		g.AfterRaidStartup()
	}
	g.LoadGameState()
	g.checkHighscores()
	g.traceStep("init:loadGameState")
	g.globalEventsStartup()
	g.traceStep("init:startup")
	if g.Moderation != nil {
		g.Moderation.ClearTemporials()
	}
	g.traceStep("init:temporials")
	if g.cfgBool(config.InitPremiumUpdate) {
		g.traceStep("init:premium")
		g.updatePremiumDays()
	}
}

// Run the startup hook before scheduling the timer and think callbacks.
func (g *Game) globalEventsStartup() {
	if g.Scripts != nil {
		g.Scripts.GlobalStartup()
	}
	if g.globalTimer == 0 {
		g.globalTimer = g.addEvent(globalTimerInterval, g.globalTimerTask)
	}
	if g.globalThink == 0 {
		g.globalThink = g.addEvent(schedulerMinTicks, g.globalThinkTask)
	}
}

// The timer hook checks the elapsed wall-clock interval between callbacks.
func (g *Game) globalTimerTask() {
	if g.Scripts != nil {
		g.Scripts.GlobalTimer(g.localTime())
	}
	g.globalTimer = g.addEvent(globalTimerInterval, g.globalTimerTask)
}

// Pass game-clock milliseconds to the think hook.
func (g *Game) globalThinkTask() {
	if g.Scripts != nil {
		g.Scripts.GlobalThink(g.now())
	}
	g.globalThink = g.addEvent(schedulerMinTicks, g.globalThinkTask)
}

// Shutdown runs the event, kicks players, pays house rent, saves and then stops the queue.
func (g *Game) shutdownGameState() {
	if g.ShutdownHook == nil {
		if err := g.ShutdownPersistence(true); err != nil {
			g.fail(err.Error())
		}
		g.stopQueue()
		return
	}
	// The hook drains the tasks already accepted and then runs the final cut, so none of them
	// can change the world after it.
	g.saves.nativePending = true
	g.saves.shuttingDown = true
	g.putState(GAMESTATE_SHUTDOWN)
	g.stopGlobalEvents()
	g.postTask(g.ShutdownHook)
	g.stopQueue()
}

// Try each player once in creature ID order, even if a logout veto would leave them on the list.
func (g *Game) closedGameState() {
	for _, p := range g.OnlinePlayers() {
		if !p.IsRemoved() && !p.HasFlag(enums.PlayerFlag_CanAlwaysLogin) {
			p.kickPlayer(true, true)
		}
	}
	g.traceStep("closed:kick")
	if g.saves.ordered != nil {
		g.saves.closedOK = false
		g.requestWorldSaveThen(false, func(err error) {
			g.saves.closedOK = err == nil
			if g.saves.reopenAfterClose && g.saves.closedOK && g.curState() == GAMESTATE_CLOSED {
				g.setGameState(GAMESTATE_NORMAL)
			}
			g.saves.reopenAfterClose = false
		})
		return
	}
	if g.saves.writer != nil {
		g.saves.closedOK = g.saveWorldNow(false) == nil
		return
	}
	g.saveGameState(false)
}

func (g *Game) updatePremiumDays() {
	if g.Accounts != nil {
		g.Accounts.UpdatePremiumDays()
	}
}

func (p *Player) savePlayerRec(preSave, shallow bool) bool {
	if p.g.Players == nil {
		return false
	}
	rec := p.toRecord()
	p.g.admissionWrote(rec.GUID)
	p.g.admissionWroteAccount(rec.AccountID)
	return p.g.Players.SavePlayer(&rec, preSave, shallow)
}

// SaveServer requests a world save through the game queue.
func (g *Game) SaveServer(shallow bool) {
	g.assertOnQueue("SaveServer")
	if g.saves.ordered != nil {
		if g.acceptWorldSave(shallow, nil) {
			g.queue.PostCompletion(g.pumpSessionWrites)
		}
		return
	}
	g.postTask(func() {
		if g.saves.writer != nil {
			g.requestWorldSave(shallow)
		} else {
			g.saveGameState(shallow)
		}
	})
}

// SaveServerNow runs a synchronous world save on the game queue.
func (g *Game) SaveServerNow(shallow bool) {
	g.assertOnQueue("SaveServerNow")
	if g.saves.writer != nil {
		if err := g.saveWorldNow(shallow); err != nil {
			g.fail(err.Error())
		}
		return
	}
	g.saveGameState(shallow)
}

func (g *Game) saveGameState(shallow bool) {
	g.log.Info("> Saving server...")
	start := g.now()
	if g.curState() == GAMESTATE_NORMAL {
		g.setGameState(GAMESTATE_MAINTAIN)
	}
	for _, p := range g.OnlinePlayers() {
		p.loginPos = p.Position()
		p.savePlayerRec(false, shallow)
	}
	g.traceStep("save:players")
	storage := "relational"
	if g.cfgBool(config.HouseStorage) { // Read useHouseDataStorage again for each save.
		storage = "binary"
	}
	g.saveMap()
	g.traceStep("save:map")
	if g.Scripts != nil {
		g.Scripts.SaveGlobalStorage()
	}
	if g.curState() == GAMESTATE_MAINTAIN {
		g.setGameState(GAMESTATE_NORMAL)
	}
	g.log.Info(fmt.Sprintf("> SAVE: Complete in %s seconds using %s house storage.", formatSeconds(g.now()-start), storage))
}

// CleanMap removes eligible items from tiles and returns the number removed.
func (g *Game) CleanMap() uint32 {
	g.assertOnQueue("CleanMap")
	return g.cleanMapEx()
}

func (it *Item) cleanableFromTile() bool {
	if !it.IsMoveable() || it.IsLoadedFromMap() {
		return false
	}
	protected, _ := it.attrs.Bool("scriptprotected")
	return !protected
}

func (g *Game) cleanTileItems(tile *Tile) uint32 {
	return g.cleanTileItemsMatching(tile, (*Item).cleanableFromTile)
}

func (g *Game) cleanTileItemsMatching(tile *Tile, eligible func(*Item) bool) (removed uint32) {
	callbacks, _ := g.Scripts.(interface{ ItemMoveCallbackCount() uint64 })
	for i := 0; i < len(tile.items); {
		it := tile.items[i]
		if !eligible(it) {
			i++
			continue
		}
		before := len(tile.items)
		var callbackCount uint64
		if callbacks != nil {
			callbackCount = callbacks.ItemMoveCallbackCount()
		}
		if g.internalRemoveItem(it, -1) != enums.RET_NOERROR {
			i++
			continue
		}
		removed++
		switch {
		case len(tile.items) == before-1 &&
			(g.Scripts == nil || callbacks != nil && callbacks.ItemMoveCallbackCount() == callbackCount):
			// The next item has shifted into this index.
		case len(tile.items) < before:
			i = 0
		default:
			i++
		}
	}
	return removed
}

// Visit existing tiles in z, y, x order while skipping gaps in the sparse map.
func (g *Game) eachTileRowMajor(f func(*Tile)) {
	type rowKey struct{ z, cy uint16 }
	rows := make(map[rowKey][]uint16)
	for key := range g.Map.chunks {
		k := rowKey{z: uint16(key >> 32), cy: uint16(key >> 16)}
		rows[k] = append(rows[k], uint16(key))
	}
	for _, xs := range rows {
		slices.Sort(xs)
	}
	for z := uint16(0); z < MapMaxLayers; z++ {
		for y := uint32(1); y <= g.Map.Height; y++ {
			for _, cx := range rows[rowKey{z: z, cy: uint16(y >> chunkBits)}] {
				c := g.Map.chunks[chunkKey(cx<<chunkBits, uint16(y), z)]
				for lx := uint32(0); lx < chunkSize; lx++ {
					x := uint32(cx)<<chunkBits | lx
					if x < 1 || x > g.Map.Width {
						continue
					}
					if tile := c.tiles[lx][y&chunkMask]; tile != nil {
						f(tile)
					}
				}
			}
		}
	}
}

func (g *Game) cleanMapEx() (count uint32) {
	start := g.now()
	var tiles uint32
	marked := int64(-1)
	if g.curState() == GAMESTATE_NORMAL {
		g.setGameState(GAMESTATE_MAINTAIN)
	}
	skip := TILESTATE_PROTECTIONZONE
	if g.cfgBool(config.CleanProtectedZones) {
		skip = TILESTATE_HOUSE
	}
	visit := func(tile *Tile) {
		if tile.HasFlag(skip) || len(tile.items) == 0 {
			return
		}
		tiles++
		count += g.cleanTileItems(tile)
	}
	if g.cfgBool(config.StoreTrash) {
		marked = int64(len(g.trashTiles))
		for _, pos := range g.trashTiles {
			tile := g.Map.TileAt(pos)
			if tile == nil {
				continue
			}
			tile.ResetFlag(TILESTATE_TRASHED)
			visit(tile)
		}
		g.trashTiles = nil
	} else {
		g.eachTileRowMajor(visit)
	}
	if g.curState() == GAMESTATE_MAINTAIN {
		g.setGameState(GAMESTATE_NORMAL)
	}
	msg := "> CLEAN: Removed " + strconv.FormatUint(uint64(count), 10) + " item"
	if count != 1 {
		msg += "s"
	}
	msg += " from " + strconv.FormatUint(uint64(tiles), 10) + " tile"
	if tiles != 1 {
		msg += "s"
	}
	if marked == 1 {
		msg += " (1 was marked)"
	} else if marked >= 0 {
		msg += " (" + strconv.FormatInt(marked, 10) + " were marked)"
	}
	g.log.Info(msg + " in " + formatSeconds(g.now()-start) + " seconds.")
	return count
}

func (g *Game) broadcastMessage(text string, t enums.MessageClasses) bool {
	if t < enums.MSG_CLASS_FIRST || t > enums.MSG_CLASS_LAST {
		return false
	}
	g.log.Info("> Broadcasted message: \"" + text + "\".")
	for _, p := range g.OnlinePlayers() {
		p.SendTextMessage(t, text)
	}
	return true
}

// ReloadAllNow reloads the supported runtime data on the game queue.
func (g *Game) ReloadAllNow() {
	g.assertOnQueue("ReloadAllNow")
	g.reloadInfo(RELOAD_ALL, 0)
}

// Defer reload by 50 ms so the active Lua call can return before its VM is reset.
func (g *Game) ReloadInfo(kind ReloadKind, pid uint32) bool {
	g.assertOnQueue("ReloadInfo")
	if kind < RELOAD_ACTIONS || kind > RELOAD_ALL {
		return false
	}
	g.addEvent(schedulerMinTicks, func() { g.reloadInfo(kind, pid) })
	return true
}

func (g *Game) reloadScripts(kind ReloadKind) bool {
	return g.Scripts != nil && g.Scripts.ReloadSystem(kind)
}

func (g *Game) reloadInfo(kind ReloadKind, pid uint32) bool {
	done := g.reloadPart(kind)
	if kind != RELOAD_MODS && kind != RELOAD_ALL {
		g.reloadResult("mods", g.reloadScripts(RELOAD_MODS))
	}
	if pid == 0 {
		return done
	}
	p := g.PlayerByID(pid)
	if p == nil || p.IsRemoved() {
		return done
	}
	if done {
		p.SendTextMessage(enums.MSG_STATUS_CONSOLE_BLUE, "Reloaded successfully.")
		return true
	}
	if kind == RELOAD_ALL {
		p.SendTextMessage(enums.MSG_STATUS_CONSOLE_BLUE, "Failed to reload some parts.")
	} else {
		p.SendTextMessage(enums.MSG_STATUS_CONSOLE_BLUE, "Failed to reload.")
	}
	return false
}

func (g *Game) reloadResult(part string, ok bool) bool {
	if !ok {
		g.fail("[Error - Game::reloadInfo] Failed to reload " + part + ".")
	}
	return ok
}

func (g *Game) reloadPart(kind ReloadKind) bool {
	switch kind {
	case RELOAD_ACTIONS:
		return g.reloadResult("actions", g.reloadScripts(kind))
	case RELOAD_CONFIG:
		return g.reloadResult("config", g.reloadConfig())
	case RELOAD_CREATUREEVENTS:
		return g.reloadResult("creature events", g.reloadScripts(kind))
	case RELOAD_GAMESERVERS:
		// This reload branch is only present in the original login-server build.
		return false
	case RELOAD_GLOBALEVENTS:
		return g.reloadResult("global events", g.reloadScripts(kind))
	case RELOAD_GROUPS:
		return false
	case RELOAD_HIGHSCORES:
		g.reloadHighscores()
		return true
	case RELOAD_ITEMS, RELOAD_OUTFITS, RELOAD_WEAPONS:
		g.log.Info("[Notice - Game::reloadInfo] Reload type is not supported.")
		return true
	case RELOAD_MODS:
		return g.reloadResult("mods", g.reloadScripts(kind))
	case RELOAD_MONSTERS:
		return g.reloadResult("monsters", g.reloadMonsterCatalog())
	case RELOAD_MOVEEVENTS:
		return g.reloadResult("move events", g.reloadScripts(kind))
	case RELOAD_NPCS:
		g.reloadNPCs()
		return true
	case RELOAD_SPELLS:
		if !g.reloadResult("spells", g.reloadScripts(kind)) {
			return false
		}
		if !g.reloadMonsterCatalog() {
			g.fail("[Error - Game::reloadInfo] Failed to reload monsters when reloading spells.")
			return false
		}
		return true
	case RELOAD_TALKACTIONS:
		return g.reloadResult("talk actions", g.reloadScripts(kind))
	case RELOAD_CHAT, RELOAD_QUESTS, RELOAD_RAIDS, RELOAD_STAGES, RELOAD_VOCATIONS:
		return g.reloadCatalog(kind)
	case RELOAD_ALL:
		return reloadAllParts(g.reloadPart)
	default:
		g.warn("[Warning - Game::reloadInfo] Reload type not found.")
		return false
	}
}

func reloadAllParts(reloadPart func(ReloadKind) bool) bool {
	const unassignedReloadKind ReloadKind = 9
	done := true
	for part := RELOAD_ACTIONS; part <= RELOAD_WEAPONS; part++ {
		// Only subsystems with a reload result should affect the full reload status.
		switch part {
		case RELOAD_GAMESERVERS, RELOAD_GROUPS, unassignedReloadKind:
			continue
		}
		if !reloadPart(part) {
			done = false
		}
	}
	reloadPart(RELOAD_MODS)
	return done
}

func (g *Game) reloadCatalog(kind ReloadKind) bool {
	var done bool
	switch kind {
	case RELOAD_CHAT:
		var ch *datapack.Channels
		if g.Reloader != nil {
			ch, done = g.Reloader.Channels()
		}
		// A failed channel reload can still replace state, matching the C++ clear-before-load order.
		return g.reloadResult("chat", g.reloadChat(ch, done))
	case RELOAD_QUESTS:
		var q *datapack.Quests
		if g.Reloader != nil {
			q, done = g.Reloader.Quests()
		}
		if q != nil { // A non-nil result replaces quests even on failure because reload clears them first.
			g.Quests = q
		}
		return g.reloadResult("quests", done)
	case RELOAD_RAIDS:
		g.clearRaids()
		if r, ok := g.Reloader.(MonsterRaidReloader); ok {
			if catalog, loaded := r.Raids(); loaded && catalog != nil {
				g.SetRaids(catalog)
				g.SetRaidsIndexLoaded(true)
				done = g.startRaids()
			}
		}
		return g.reloadResult("raids", done)
	case RELOAD_STAGES:
		var st *datapack.Stages
		if g.Reloader != nil {
			st, done = g.Reloader.Stages()
		}
		if st != nil {
			g.Stages = st
			g.stageZeros = nil
		}
		return g.reloadResult("stages", done)
	case RELOAD_VOCATIONS:
		var v *datapack.Vocations
		if g.Reloader != nil {
			v, done = g.Reloader.Vocations()
		}
		if v != nil {
			g.Vocations = v
			g.reassociateVocations()
		}
		if !done {
			g.log.Info("[Notice - Game::reloadInfo] Reload type is not supported.")
		}
	}
	return done
}

// Rebind online players to the new vocation catalog before the old definitions are lost.
func (g *Game) reassociateVocations() {
	for _, p := range g.OnlinePlayers() {
		if _, ok := g.Vocations.Lookup(p.vocationID); !ok {
			g.warn(fmt.Sprintf("[Warning - Vocations::getVocation] Vocation %d not found.", p.vocationID))
		}
		p.vocation = g.Vocations.Get(p.vocationID)
	}
}

func (g *Game) reloadConfig() bool {
	cur := g.cfg()
	if cur == nil {
		return false
	}
	oldPrice := cur.Number(config.HousePrice) // Compare the configured int32 house price as uint32 before updating unowned doors.
	nc, err := cur.Reload()
	if err != nil {
		return false
	}
	if g.ConfigHolder != nil {
		g.ConfigHolder.Store(nc)
	} else {
		g.Config = nc
	}
	g.refreshHouseSaveScope()
	if !datapack.HousePriceChanged(oldPrice, nc.Number(config.HousePrice)) {
		return true
	}
	pricing := datapack.HousePricing{
		PricePerSquare: nc.Number(config.HousePrice),
		RentAsPrice:    nc.Bool(config.HouseRentasprice),
		PriceAsRent:    nc.Bool(config.HousePriceasrent),
	}
	for _, id := range g.Houses.IDs() {
		h := g.Houses.Get(id, false)
		h.price, h.rent = datapack.ReloadHousePrice(uint32(len(h.tiles)), h.price, h.rent, pricing)
		if h.owner == 0 {
			h.updateDoorDescription()
		}
	}
	return true
}

// The status clock is truncated to milliseconds before computing uptime in seconds.
func (g *Game) WorldUpTime() uint32 {
	if g.Status == nil {
		return 0
	}
	var now time.Time
	switch {
	case g.StatusNow != nil:
		now = g.StatusNow()
	case g.Now != nil:
		now = time.UnixMilli(g.Now()) // Game.Now already returns whole milliseconds.
	default:
		now = time.Now()
	}
	g.Status.Touch(now)
	return g.Status.Uptime(now)
}

// SetWorldTypeValue applies a numeric world type if it is valid.
func (g *Game) SetWorldTypeValue(v uint32) bool {
	if v < uint32(WORLDTYPE_OPTIONAL) || v > uint32(WORLDTYPE_HARDCORE) {
		return false
	}
	g.SetWorldType(WorldType(v))
	return true
}

func (p *Player) sendTextWindow(it *Item, maxLen uint16, canWrite bool) {
	if p.client != nil {
		p.client.SendTextWindow(p.windowTextID, it, maxLen, canWrite)
	}
}

func (g *Game) useReadableItem(p *Player, it *Item) enums.ReturnValue {
	t := it.Type()
	if !t.CanReadText {
		return enums.RET_CANNOTUSETHISOBJECT
	}
	if t.CanWriteText {
		p.setWriteItem(it, t.MaxTextLen)
		p.sendTextWindow(it, t.MaxTextLen, true)
	} else {
		p.setWriteItem(nil, 0)
		p.sendTextWindow(it, 0, false)
	}
	return enums.RET_NOERROR
}

// PlayerWriteItem handles the text submitted through an item writing window.
func (g *Game) PlayerWriteItem(pid, windowTextID uint32, text string) {
	g.assertOnQueue("PlayerWriteItem")
	p := g.livePlayer(pid)
	if p == nil {
		return
	}
	it, internalID, maxLen := p.getWriteItem()
	if len(text) > int(maxLen) || windowTextID != internalID {
		return
	}
	if it == nil || it.IsRemoved() {
		p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
		return
	}
	if d, attached := itemCyl(it); attached && (!g.waitRentCylinder(d) || !d.present(it)) {
		p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
		return
	}
	if owner := it.HoldingPlayer(); owner != nil && owner != p {
		p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
		return
	}
	if !position.AreInRange3(1, 1, 0, it.Position(), p.Position()) {
		p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
		return
	}
	g.traceStep("write:checked")
	if g.Scripts != nil && !g.Scripts.OnTextEdit(p, it, text) {
		return
	}
	g.traceStep("write:textedit")
	if text != "" {
		if it.text() != text {
			it.attrs.SetString("text", text)
			it.attrs.SetString("writer", p.Name())
			it.attrs.SetInt("date", int32(g.nowSeconds()))
		}
	} else {
		t := it.Type()
		if t.Text == "" {
			it.attrs.Erase("text")
		} else {
			it.attrs.SetString("text", "")
		}
		it.attrs.Erase("writer")
		if t.Date == 0 {
			it.attrs.Erase("date")
		} else {
			it.attrs.SetInt("date", 0)
		}
	}
	g.traceStep("write:stored")
	if newID := it.Type().WriteOnceItemID; newID != 0 {
		g.transformItem(it, newID, -1)
	}
	g.traceStep("write:transform")
	p.setWriteItem(nil, 0)
}

// PlayerReportBug accepts an in-game bug report from a player with permission.
func (g *Game) PlayerReportBug(pid uint32, comment string) {
	g.assertOnQueue("PlayerReportBug")
	p := g.livePlayer(pid)
	if p == nil || !p.HasFlag(enums.PlayerFlag_CanReportBugs) {
		return
	}
	if g.Scripts != nil {
		g.Scripts.OnReportBug(p, comment)
	}
}

// PlayerExtendedOpcode passes a player's custom opcode and payload to scripts.
func (g *Game) PlayerExtendedOpcode(pid uint32, op uint8, buffer string) {
	g.assertOnQueue("PlayerExtendedOpcode")
	p := g.livePlayer(pid)
	if p == nil {
		return
	}
	if g.Scripts != nil {
		g.Scripts.OnExtendedOpcode(p, op, buffer)
	}
}

// SetMonsterCatalog replaces the catalog used to look up monster types.
func (g *Game) SetMonsterCatalog(catalog *datapack.Monsters) {
	g.assertOnQueue("SetMonsterCatalog")
	g.Monsters = catalog
}

func (g *Game) reloadMonsterCatalog() bool {
	if r, ok := g.Reloader.(MonsterRaidReloader); ok {
		catalog, loaded := r.Monsters()
		if catalog != nil {
			g.SetMonsterCatalog(catalog)
		}
		return loaded
	}
	return false
}
