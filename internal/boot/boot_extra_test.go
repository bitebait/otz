// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/world"
)

func TestMonsterSpellSurvivesReloadFailures(t *testing.T) {
	original := filepath.Join(refRoot(t), "data")
	env := newReservedEnv(t, "")
	data := filepath.Join(env.dir, "data")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) string {
		t.Helper()
		body, err := os.ReadFile(path)
		must(err)
		return string(body)
	}
	write := func(path, body string) {
		t.Helper()
		must(os.WriteFile(path, []byte(body), 0o600))
	}
	linkExcept := func(dir string, exceptions ...string) {
		t.Helper()
		source := filepath.Join(original, dir)
		target := filepath.Join(data, dir)
		must(os.MkdirAll(target, 0o755))
		entries, err := os.ReadDir(source)
		must(err)
		for _, entry := range entries {
			omit := false
			for _, name := range exceptions {
				omit = omit || entry.Name() == name
			}
			if !omit {
				must(os.Symlink(filepath.Join(source, entry.Name()), filepath.Join(target, entry.Name())))
			}
		}
	}
	linkExcept("", "monster", "spells")
	linkExcept("monster", "monsters.xml")
	linkExcept("spells", "spells.xml", "scripts")
	linkExcept("spells/scripts")
	monsterIndex := filepath.Join(data, "monster", "monsters.xml")
	spellsIndex := filepath.Join(data, "spells", "spells.xml")
	baseMonsters := read(filepath.Join(original, "monster", "monsters.xml"))
	baseSpells := read(filepath.Join(original, "spells", "spells.xml"))
	write(monsterIndex, strings.Replace(baseMonsters, "</monsters>", `<monster name="Reload Spell Caster" file="reload_spell_caster.xml"/></monsters>`, 1))
	write(spellsIndex, baseSpells)
	write(filepath.Join(data, "monster", "reload_spell_caster.xml"), `<monster name="Reload Spell Caster"><attacks><attack script="reload_monster_spell.lua"/></attacks></monster>`)
	write(filepath.Join(data, "spells", "scripts", "reload_monster_spell.lua"), `
local combat = createCombatObject()
function onCastSpell(cid, var) monsterSpellCast = true; return true end`)
	configFile := env.opts.Overrides.ConfigFile
	write(configFile, read(configFile)+"\ndataDirectory = "+strconv.Quote(data+"/")+"\n")
	must(os.Mkdir(filepath.Join(env.dir, "mods"), 0o755))
	t.Chdir(env.dir)

	var tick *gameEventClock
	env.opts.beforeLoadSpawns = func(s *Server, _ *otbm.Header) {
		tick = &gameEventClock{Queue: s.Queue, now: time.Now().UnixMilli()}
		s.Game.Now = func() int64 { return tick.now }
		s.Game.SetEventScheduler(tick)
	}
	s, _ := startRun(t, env)
	vm := s.Scripts.Spells.Interface()
	type observation struct {
		catalog    *datapack.Monsters
		generation uint64
		ref        uint64
		cast       bool
	}
	observe := func() observation {
		return removedOnQueue(t, s, func() observation {
			seen := observation{generation: vm.StateGeneration()}
			if s.Monsters == nil || s.Monsters != s.Game.Monsters {
				return seen
			}
			seen.catalog = s.Monsters
			monster := s.Monsters.Get("Reload Spell Caster")
			if monster != nil && len(monster.Attacks) == 1 {
				spell := monster.Attacks[0]
				seen.ref = spell.ScriptRef
				seen.cast = vm.LoadBuffer(`monsterSpellCast = nil`) &&
					s.Game.Scripts.CastMonsterSpell(&world.Creature{}, nil, spell, 0, 0) &&
					vm.LoadBuffer(`assert(monsterSpellCast == true)`)
			}
			return seen
		})
	}
	initial := observe()
	if initial.catalog == nil || initial.ref == 0 || !initial.cast {
		t.Fatalf("initial catalog did not perform magic: %+v", initial)
	}
	reload := func(previous observation, keepGeneration, catalogChanged bool, expected ...string) observation {
		t.Helper()
		offset := len(env.out.String())
		if !removedOnQueue(t, s, func() bool {
			ok := s.Game.ReloadInfo(world.RELOAD_SPELLS, 0)
			tick.advance(50)
			return ok
		}) {
			t.Fatal("queue rejected the spell reload")
		}
		next := observe()
		out := env.out.String()[offset:]
		logged := true
		pos := 0
		for _, part := range expected {
			i := strings.Index(out[pos:], part)
			if i < 0 {
				logged = false
				break
			}
			pos += i + len(part)
		}
		if (keepGeneration && !logged) || next.catalog == nil || next.ref != initial.ref || !next.cast ||
			(next.generation == previous.generation) != keepGeneration ||
			(next.catalog != previous.catalog) != catalogChanged {
			t.Fatalf("reload lost catalog or kept magic: before=%+v after=%+v maintainGeration=%t", previous, next, keepGeneration)
		}
		requireInOrder(t, out, expected...)
		return next
	}

	write(monsterIndex, baseMonsters)
	current := reload(initial, false, true)
	write(monsterIndex, "<invalid/>")
	write(spellsIndex, "<invalid/>")
	current = reload(current, true, false, "Malformed spells.xml file.", "Failed to reload spells.")
	write(spellsIndex, baseSpells)
	reload(current, false, false, "Malformed monsters file.", "Failed to reload monsters when reloading spells.")
}

// Clear the loaded raids before attempting the reload so a later mod reload cannot restore the discarded entries.
// Boot's registry empty so a later mod reload cannot restore discarded raids.
func TestReloadRaidsClearsRegistryOnFailure(t *testing.T) {
	dir := t.TempDir()
	data := filepath.Join(dir, "data") + "/"
	if err := os.MkdirAll(data+"raids", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(data+"raids/raids.xml", []byte("<raids><raid"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "config.lua")
	if err := os.WriteFile(cfgPath, []byte("dataDirectory = "+strconv.Quote(data)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadWith(cfgPath, config.Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{ConfigHolder: config.NewHolder(cfg), out: newConsole(io.Discard), Raids: &datapack.Raids{}}

	rs, ok := reloader{s}.Raids()
	if rs != nil || ok {
		t.Fatalf("Raids() = %v, %v; want nil, false", rs, ok)
	}
	if s.Raids != nil {
		t.Fatal("boot raids record should be empty after failure")
	}
}

func TestReloadTalkActionsResetsVMAndRestoresMods860(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{realDatapack: true, noAmbientSpawns: true, place: placeChatTestCharacters(chatTestMage), seed: seedAdministratorRole})
	a := w.clients["Alice"]
	blue := func(s string) func(testclient.Event) bool { return matchesGameText(enums.MSG_STATUS_CONSOLE_BLUE, s) }
	say := func(param string) func() error { return sendScriptTestSpeech(a, "/reload "+param) }
	var vmCleared bool
	var markErr error
	w.onQueue(func(*world.Game) {
		markErr = w.s.Scripts.TalkActions.Interface().State().DoString("beforeReloadFlag = true")
	})
	if markErr != nil {
		t.Fatal(markErr)
	}
	hist := w.sendAndObserveGameAction(a, say("talkactions"), blue("Reloaded successfully."))
	requireGameEventSequence(t, "reload talkactions", hist["Alice"], blue("Reloading talkactions..."), blue("Reloaded successfully."))
	w.onQueue(func(*world.Game) {
		vmCleared = w.s.Scripts.TalkActions.Interface().State().DoString("assert(beforeReloadFlag == nil)") == nil &&
			slices.Contains(w.s.Scripts.TalkActions.Words(), "!changender")
	})
	if !vmCleared {
		t.Fatal("VM did not recharge or mod!changender did not return")
	}

	const reloaded = "Reloaded successfully."
	success, failure := blue(reloaded), blue("Failed to reload some parts.")
	hist = w.sendAndObserveGameAction(a, say("all"), func(ev testclient.Event) bool {
		return success(ev) || failure(ev)
	})
	requireOnlyGameOpcodes(t, "reload all", hist["Alice"], 0xB4)
	var messages []string
	for _, ev := range hist["Alice"] {
		if ev.Op == 0xB4 && ev.Class == byte(enums.MSG_STATUS_CONSOLE_BLUE) {
			messages = append(messages, ev.Text)
		}
	}
	if want := []string{"Reloading all...", reloaded}; !slices.Equal(messages, want) {
		t.Fatalf("reload all messages = %q, want %q", messages, want)
	}
	// A successful spell reload also refreshes the monster catalog.
	// Reload the monster definitions through the server's original datapack.
	hist = w.sendAndObserveGameAction(a, say("spells"), success)
	requireGameEventSequence(t, "reload spells", hist["Alice"], blue("Reloading spells..."), success)
}

func TestReloadInvokedFromScriptDoesNotReenterVM860(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "npc", "scripts")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "npc", "probe.xml"), []byte(`<npc name="Probe" script="probe.lua"/>`), 0600); err != nil {
		t.Fatal(err)
	}
	src := `function onCreatureSay(cid, type, msg) if msg == 'wares' then openShopWindow(cid, {{id=2148,buy=1,sell=1,name='gold'}}, function() end, function() end) end end
 function onPlayerCloseChannel(cid) end
 function onPlayerEndTrade(cid) local f=function() end; if not openShopWindow(cid, {}, f, f) then doPlayerSendTextMessage(cid, 19, 'reopen rejected') else doPlayerSendTextMessage(cid, 19, 'reopen accepted') end end`
	if err := os.WriteFile(filepath.Join(dir, "probe.lua"), []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	def, _, err := datapack.LoadNpcByName("probe", datapack.NpcOptions{DataDir: root})
	if err != nil {
		t.Fatal(err)
	}
	var tile position.Position
	w := startObservedGame(t, observedGameConfig{realDatapack: true, noAmbientSpawns: true, place: placeObservedGameCharacters(levelEightKnight, levelEightKnight, [][2]int32{{1, 0}}, func(_ *Server, x, y, z int32) { tile = gameTestPosition(x+1, y, z) })})
	a := w.clients["Alice"]
	w.onQueue(func(g *world.Game) {
		g.Scripts = &houseTradeScriptFixtures{GameScripts: g.Scripts, def: def}
		g.CreateNPC("Lua82Example", tile)
	})
	w.settle()
	if err := a.SayToNPC("wares"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.WaitOp(0x7A, 4*time.Second); err != nil {
		t.Fatal(err)
	}
	w.onQueue(func(g *world.Game) {
		if !g.ReloadInfo(world.RELOAD_NPCS, 0) {
			t.Error("reload")
		}
	})
	if _, err := a.Wait(func(e testclient.Event) bool { return e.Op == 0xB4 && e.Text == "reopen rejected" }, 4*time.Second); err != nil {
		t.Fatalf("callback: %v %s", err, formatGameEventHistory(a.Hist))
	}
	if _, err := a.WaitOp(0x7C, 4*time.Second); err != nil {
		t.Fatal(err)
	}
}

func TestReloadNPCsClosesOpenShops860(t *testing.T) {
	var tile position.Position
	w := startObservedGame(t, observedGameConfig{realDatapack: true, noAmbientSpawns: true, place: placeObservedGameCharacters(levelEightKnight, levelEightKnight, [][2]int32{{1, 0}}, func(_ *Server, x, y, z int32) { tile = gameTestPosition(x+1, y, z) }), seed: func(t *testing.T, d *sql.DB) { execFixtureSQL(t, d, `UPDATE players SET group_id=6 WHERE id=11`) }})
	var uid uint32
	w.onQueue(func(g *world.Game) { uid, _ = g.CreateNPC("Lua82Example", tile) })
	if uid == 0 {
		t.Fatal("NPC not created")
	}
	w.settle()
	for _, name := range []string{"Alice", "Bob"} {
		c := w.clients[name]
		if err := c.SayToNPC("hi"); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Wait(func(e testclient.Event) bool { return e.Op == 0xAA && strings.Contains(e.Text, "Welcome, "+name) }, 4*time.Second); err != nil {
			t.Fatalf("%s hi: %v", name, err)
		}
		if err := c.SayToNPC("wares"); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Wait(func(e testclient.Event) bool { return e.Op == 0x7A }, 4*time.Second); err != nil {
			t.Fatalf("%s wares: %v", name, err)
		}
	}

	w.settle()
	alice, bob := w.clients["Alice"], w.clients["Bob"]
	mark := len(bob.Hist)
	if err := alice.CloseNPCChannel(); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.Wait(func(e testclient.Event) bool { return e.Op == 0x7C }, 4*time.Second); err != nil {
		t.Fatalf("Alice 9E: %v", err)
	}
	w.settle()
	rejectMatchingGameEvents(t, "Bob store after 9E of Alice", bob.Hist[mark:], func(e testclient.Event) bool { return e.Op == 0x7C })
	if err := alice.SayToNPC("hi"); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.Wait(func(e testclient.Event) bool { return e.Op == 0xAA && strings.Contains(e.Text, "Welcome, Alice.") }, 4*time.Second); err != nil {
		t.Fatalf("Alice reopening with hi: %v", err)
	}
	if err := alice.SayToNPC("wares"); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.Wait(func(e testclient.Event) bool { return e.Op == 0x7A }, 4*time.Second); err != nil {
		t.Fatalf("Alice reopen shop: %v", err)
	}
	w.settle()
	var before *world.Creature
	w.onQueue(func(g *world.Game) { before = g.CreatureByID(uid) })
	if before == nil {
		t.Fatalf("NPC %d absent before reload", uid)
	}
	if err := alice.Say(enums.SPEAK_SAY, "/reload npcs"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Alice", "Bob"} {
		c := w.clients[name]
		if _, err := c.Wait(func(e testclient.Event) bool { return e.Op == 0x7C }, 4*time.Second); err != nil {
			t.Fatalf("%s 7C after reload: %v; %s", name, err, formatGameEventHistory(c.Hist))
		}
	}
	var keptNPC bool
	w.onQueue(func(g *world.Game) {
		after := g.CreatureByID(uid)
		keptNPC = after == before && after.ID() == uid
	})
	if !keptNPC {
		t.Fatalf("reload removed or recreated NPC %d", uid)
	}
	w.settle()
	mark = len(alice.Hist)
	if err := alice.PurchaseItem(gameTestItemSprite(w.gameSessionFixture, 2148), 1, 1, false, false); err != nil {
		t.Fatal(err)
	}
	w.settle()
	rejectMatchingGameEvents(t, "old callback after reload", alice.Hist[mark:], func(e testclient.Event) bool { return e.Op == 0xAA || e.Op == 0x7B })
}

func TestReloadRaidsUpdatesSchedulingGeneration860(t *testing.T) {
	var tile position.Position
	w := startObservedGame(t, observedGameConfig{realDatapack: true, manualTime: true, noAmbientSpawns: true, place: placeObservedGameCharacters(levelEightKnight, levelEightKnight, [][2]int32{{1, 0}}, func(_ *Server, x, y, z int32) { tile = gameTestPosition(x+1, y, z) }), seed: func(t *testing.T, d *sql.DB) { execFixtureSQL(t, d, `UPDATE players SET group_id=6 WHERE id=11`) }})
	dir := t.TempDir()
	catalog := func(name string, id int, delay int) *datapack.Raids {
		t.Helper()
		body := fmt.Sprintf(`<raid><itemspawn delay="%d" id="%d" x="%d" y="%d" z="%d"/></raid>`, delay, id, tile.X, tile.Y, tile.Z)
		if err := os.WriteFile(filepath.Join(dir, name+".xml"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		index := filepath.Join(dir, "index.xml")
		if err := os.WriteFile(index, []byte(fmt.Sprintf(`<raids><raid name="%s" file="%s.xml" interval2="1" margin="0"/></raids>`, name, name)), 0600); err != nil {
			t.Fatal(err)
		}
		rs, warnings, err := datapack.LoadRaids(index)
		if err != nil || len(warnings) != 0 || rs.Len() != 1 {
			t.Fatalf("catalog %s: %v %v", name, err, warnings)
		}
		return rs
	}
	old, newer := catalog("old", 2148, 2500), catalog("new", 2152, 100)
	var started, missing bool
	w.onQueue(func(g *world.Game) {
		g.MonsterRandom = func(lo, hi int32) int32 { return lo }
		g.SetRaids(old)
		started, missing = g.ExecuteRaid("old")
	})
	if !started || missing {
		t.Fatalf("old start=%v missing=%v", started, missing)
	}
	c := w.clients["Alice"]
	if err := c.Say(enums.SPEAK_SAY, "/reload raids"); err != nil {
		t.Fatal(err)
	}
	w.syncClient(c)
	w.advance(50) // Lua's reload defers the world operation by the minimum scheduler delay.
	if _, err := c.Wait(func(e testclient.Event) bool {
		return e.Op == 0xB4 && (strings.Contains(e.Text, "Reloaded successfully") || strings.Contains(e.Text, "Failed to reload"))
	}, 6*time.Second); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(c.Hist[len(c.Hist)-1].Text, "Failed") {
		t.Fatal("reload raids failed")
	}
	w.onQueue(func(g *world.Game) { g.SetRaids(newer) })
	count := func() (oldCount, newCount int) {
		w.onQueue(func(g *world.Game) {
			for _, it := range g.Map.TileAt(tile).DownItems() {
				switch it.ID {
				case 2148:
					oldCount++
				case 2152:
					newCount++
				}
			}
		})
		return
	}
	w.advance(3000)
	if a, b := count(); a != 0 || b != 0 {
		t.Fatalf("before check: old=%d new=%d", a, b)
	}
	w.advance(57000)
	if a, b := count(); a != 0 || b != 0 {
		t.Fatalf("check before spawn: old=%d new=%d", a, b)
	}
	w.advance(100)
	a, b := count()
	if a != 0 {
		t.Fatalf("ancient event changed map: %d", a)
	}
	if b == 0 {
		t.Fatal("new periodic check did not produce item")
	}
	t.Logf("new generation executed item after check: new=%d", b)
}

func TestReloadMonstersAndRaids860(t *testing.T) {
	var tile position.Position
	w := startObservedGame(t, observedGameConfig{realDatapack: true, noAmbientSpawns: true, place: placeObservedGameCharacters(levelEightKnight, levelEightKnight, [][2]int32{{1, 0}}, func(_ *Server, x, y, z int32) { tile = gameTestPosition(x+1, y, z) }), seed: func(t *testing.T, d *sql.DB) { execFixtureSQL(t, d, `UPDATE players SET group_id=6 WHERE id=11`) }})
	var uid uint32
	var before *world.Creature
	w.onQueue(func(g *world.Game) { uid, _ = g.CreateMonster("Rat", tile, false, false); before = g.CreatureByID(uid) })
	if before == nil {
		t.Fatal("Rat not created")
	}
	c := w.clients["Alice"]
	for _, name := range []string{"monsters", "raids"} {
		if err := c.Say(enums.SPEAK_SAY, "/reload "+name); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Wait(func(e testclient.Event) bool {
			return e.Op == 0xB4 && (strings.Contains(e.Text, "Reloaded successfully") || strings.Contains(e.Text, "Failed to reload"))
		}, 6*time.Second); err != nil {
			t.Fatalf("reload %s: %v; %s", name, err, formatGameEventHistory(c.Hist))
		}
		if e := c.Hist[len(c.Hist)-1]; strings.Contains(e.Text, "Failed") {
			t.Fatalf("reload %s: %s", name, e.Text)
		}
		var same bool
		w.onQueue(func(g *world.Game) { same = g.CreatureByID(uid) == before })
		if !same {
			t.Fatalf("reload %s replaced Rat %d", name, uid)
		}
	}
}
