// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/tools"
)

type countingMonsters struct {
	fakeReloader
	mu        sync.Mutex
	g         *Game
	dir       string
	index     string
	files     map[string]string
	fail      map[string]error
	reads     map[string]int
	root      any
	next      any
	swapAt    int
	rootCalls int
	isolated  int
	shared    int
	loads     int
	stamp     int
	block     func()
	hooks     *stateHooks
}

type monsterPass struct {
	health       int32
	fresh, gone  datapack.MonsterSpellKind
	script       uint64
	freshAttacks int
	goneAttacks  int
	sawMonster   bool
}

func (s *countingMonsters) MonsterReloadXML() (string, datapack.XMLLoader) {
	return s.dir, s.load
}

func (s *countingMonsters) MonsterXMLRoot() (string, any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rootCalls++
	if s.swapAt > 0 && s.rootCalls >= s.swapAt {
		return s.dir, s.next
	}
	return s.dir, s.root
}

func (s *countingMonsters) Monsters() (*datapack.Monsters, bool) {
	s.isolated++
	return s.reload(s.load, true)
}

func (s *countingMonsters) MonstersWithXML(read datapack.XMLLoader) (*datapack.Monsters, bool) {
	s.shared++
	ready := false
	if s.hooks != nil && s.shared%2 == 0 {
		ready = s.hooks.spellStamp > s.stamp
	} else if s.hooks != nil {
		s.stamp = s.hooks.spellStamp
	}
	return s.reload(read, ready)
}

func (s *countingMonsters) Raids() (*datapack.Raids, bool) { return nil, false }

func (s *countingMonsters) reload(read datapack.XMLLoader, spellsReady bool) (*datapack.Monsters, bool) {
	opt := datapack.MonsterOptions{ReadXML: read, Prior: s.g.Monsters}
	opt.SpellExists = func(name string) bool {
		if spellsReady {
			return name == "fresh"
		}
		return name == "gone"
	}
	opt.LoadSpellScript = func(spell *datapack.MonsterSpell) (bool, []datapack.Warning) {
		s.loads++
		if spellsReady {
			spell.ScriptRef = 1
		}
		return true, nil
	}
	catalog, _, err := s.g.Monsters.Reload(s.index, nil, opt)
	if err != nil {
		return nil, false
	}
	return catalog, true
}

func (s *countingMonsters) monsterPath(name string) string {
	return filepath.Join(s.dir, "monster", name)
}

func (s *countingMonsters) load(path string) (*tools.XMLDoc, error) {
	path = filepath.Clean(path)
	s.mu.Lock()
	if s.reads == nil {
		s.reads = map[string]int{}
	}
	s.reads[path]++
	body, ok := s.files[path]
	err := s.fail[path]
	s.mu.Unlock()
	if s.block != nil && path == s.index {
		s.block()
	}
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, &fs.PathError{Op: "read", Path: path, Err: fs.ErrNotExist}
	}
	return tools.ParseXML(path, []byte(body))
}

func (s *countingMonsters) readCounts() map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.reads)
}

func newCountingMonsters(t *testing.T, g *Game) *countingMonsters {
	t.Helper()
	dir := t.TempDir() + string(filepath.Separator)
	source := &countingMonsters{
		// Non-zero allocations stay distinct. A zero-size value can share one address.
		g: g, dir: dir, root: new(int), next: new(int),
		files: map[string]string{}, fail: map[string]error{},
	}
	source.index = source.monsterPath("monsters.xml")
	g.Reloader = source
	return source
}

func (s *countingMonsters) setMonsters(index string, files map[string]string) {
	s.files[filepath.Clean(s.index)] = index
	for path, body := range files {
		s.files[s.monsterPath(path)] = body
	}
}

func attackKind(monster *datapack.MonsterType, name, script string) (datapack.MonsterSpellKind, int, uint64) {
	if monster == nil {
		return 0, 0, 0
	}
	var kind datapack.MonsterSpellKind
	var ref uint64
	n := 0
	for _, spell := range monster.Attacks {
		if name != "" && spell.Name == name {
			kind = spell.Kind
			n++
		}
		if script != "" && spell.Script == script {
			ref = spell.ScriptRef
			n++
		}
	}
	return kind, n, ref
}

func placeReloadNPC(t *testing.T, g *Game, onReload func(string)) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "bob.xml")
	if err := os.WriteFile(path, []byte(`<npc name="Bob"/>`), 0o600); err != nil {
		t.Fatal(err)
	}
	def, _, err := datapack.LoadNpc(path, datapack.NpcOptions{})
	if err != nil {
		t.Fatal(err)
	}
	n := &NPC{}
	g.initCreature(&n.Creature, def.Name())
	n.npc = n
	n.setDefinition(def)
	g.npcs = append(g.npcs, n)
	g.sched = &vsched{}
	g.NPCLoader = func(_, live string) (*datapack.NpcType, error) {
		if live != "" && onReload != nil {
			onReload(live)
		}
		return def, nil
	}
}

func TestFullReloadParsesMonsterXMLOnce(t *testing.T) {
	log := &logBuf{}
	g := NewGame(nil, slog.New(slog.NewTextHandler(log, nil)))
	g.Scripts = &stateHooks{recScripts: &recScripts{}}
	g.Monsters = &datapack.Monsters{}
	source := newCountingMonsters(t, g)
	source.hooks = g.Scripts.(*stateHooks)
	source.setMonsters(`<monsters>
		<monster name="Shared" file="shared.xml"/>
		<monster name="Missing" file="missing.xml"/>
	</monsters>`, map[string]string{
		"shared.xml": `<monster name="Shared"><health now="5" max="6"/></monster>`,
	})
	var during monsterPass
	var duringReads map[string]int
	placeReloadNPC(t, g, func(string) {
		monster := g.Monsters.Get("Shared")
		during.sawMonster = monster != nil
		if monster != nil {
			during.health = monster.Health
		}
		duringReads = source.readCounts()
	})

	g.reloadInfo(RELOAD_ALL, 0)
	shared := g.Monsters.Get("Shared")
	if !during.sawMonster || during.health != 5 || shared == nil || shared.Health != 5 || g.Monsters.Get("Missing") != nil {
		t.Fatalf("first catalog: during=%+v final health=%v", during, shared)
	}
	if !maps.Equal(duringReads, source.readCounts()) {
		t.Fatalf("spell pass read monster XML again: during %v final %v", duringReads, source.readCounts())
	}
	want := map[string]int{source.index: 1, source.monsterPath("shared.xml"): 1, source.monsterPath("missing.xml"): 1}
	if !maps.Equal(source.readCounts(), want) || source.isolated != 0 || source.shared != 2 {
		t.Fatalf("reads %v isolated %d shared %d, want one parse and two applications", source.readCounts(), source.isolated, source.shared)
	}

	source.files[source.monsterPath("shared.xml")] = `<monster name="Shared"><health now="9" max="9"/></monster>`
	g.reloadInfo(RELOAD_ALL, 0)
	if g.Monsters.Get("Shared") == nil || g.Monsters.Get("Shared").Health != 9 {
		t.Fatalf("edited catalog health = %v", g.Monsters.Get("Shared"))
	}
	for path, count := range want {
		want[path] = count + 1
	}
	if !maps.Equal(source.readCounts(), want) {
		t.Fatalf("second reload reads %v, want %v", source.readCounts(), want)
	}

	before := source.readCounts()
	if g.reloadInfo(RELOAD_MONSTERS, 0) != true || source.isolated != 1 {
		t.Fatal("isolated monster reload did not read through the catalog loader")
	}
	if g.reloadInfo(RELOAD_SPELLS, 0) != true || source.isolated != 2 {
		t.Fatal("isolated spell reload did not read monsters again")
	}
	for path, count := range before {
		if source.readCounts()[path] != count+2 {
			t.Fatalf("isolated reloads reads %v, started from %v", source.readCounts(), before)
		}
	}

	kept := g.Monsters
	source.fail[source.index] = fs.ErrInvalid
	if g.reloadInfo(RELOAD_ALL, 0) || g.Monsters != kept {
		t.Fatal("invalid index replaced the catalog")
	}
	if source.readCounts()[source.index] != before[source.index]+2+1 {
		t.Fatalf("invalid index reads = %d", source.readCounts()[source.index])
	}
	joined := strings.Join(log.lines(), "\n")
	if !strings.Contains(joined, "Failed to reload monsters.") || !strings.Contains(joined, "Failed to reload monsters when reloading spells.") {
		t.Fatalf("index failure log: %s", joined)
	}
}

func TestFullReloadReappliesSpellsOnTheCurrentGeneration(t *testing.T) {
	g := NewGame(nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	hooks := &stateHooks{recScripts: &recScripts{}}
	g.Scripts = hooks
	source := newCountingMonsters(t, g)
	source.hooks = hooks
	source.setMonsters(`<monsters><monster name="Caster" file="caster.xml"/></monsters>`, map[string]string{
		"caster.xml": `<monster name="Caster"><health now="5" max="6"/>
			<attacks><attack name="gone"/><attack name="fresh"/><attack script="bolt.lua"/></attacks></monster>`,
	})
	var first monsterPass
	placeReloadNPC(t, g, func(string) {
		monster := g.Monsters.Get("Caster")
		first.sawMonster = monster != nil
		first.gone, first.goneAttacks, _ = attackKind(monster, "gone", "")
		first.fresh, first.freshAttacks, _ = attackKind(monster, "fresh", "")
		_, _, first.script = attackKind(monster, "", "bolt.lua")
	})
	g.reloadInfo(RELOAD_ALL, 0)
	monster := g.Monsters.Get("Caster")
	_, goneN, _ := attackKind(monster, "gone", "")
	freshKind, freshN, _ := attackKind(monster, "fresh", "")
	_, _, script := attackKind(monster, "", "bolt.lua")
	if !first.sawMonster || first.gone != datapack.MonsterSpellRegistered || first.freshAttacks != 0 || first.script != 0 {
		t.Fatalf("NPC saw %+v", first)
	}
	if goneN != 0 || freshKind != datapack.MonsterSpellRegistered || freshN != 1 || script != 1 || source.loads != 2 {
		t.Fatalf("final spells: gone %d fresh %v/%d script %d loads %d", goneN, freshKind, freshN, script, source.loads)
	}

	source.loads = 0
	hooks.reloadOK = map[ReloadKind]bool{RELOAD_SPELLS: false}
	kept := g.Monsters
	reads := source.readCounts()
	if g.reloadInfo(RELOAD_ALL, 0) || g.Monsters == kept || source.loads != 1 {
		t.Fatalf("spell failure loads %d catalog changed %v", source.loads, g.Monsters != kept)
	}
	for path, count := range reads {
		if path != source.index && source.readCounts()[path] != count+1 {
			t.Fatalf("spell failure read %s %d times after %d", path, source.readCounts()[path], count)
		}
	}
	if source.readCounts()[source.index] != reads[source.index]+1 {
		t.Fatal("spell failure parsed the index twice")
	}
}

func TestFullReloadWithoutMonsterXMLUsesCatalogLoader(t *testing.T) {
	g := NewGame(nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	g.Scripts = &stateHooks{recScripts: &recScripts{}}
	legacy := &legacyMonsters{}
	g.Reloader = legacy
	g.reloadInfo(RELOAD_ALL, 0)
	if legacy.calls != 2 {
		t.Fatalf("full reload called Monsters %d times", legacy.calls)
	}
	if !g.reloadInfo(RELOAD_MONSTERS, 0) || !g.reloadInfo(RELOAD_SPELLS, 0) || legacy.calls != 4 {
		t.Fatalf("isolated reloads called Monsters %d times", legacy.calls)
	}
}

type legacyMonsters struct {
	fakeReloader
	calls int
}

func (l *legacyMonsters) Monsters() (*datapack.Monsters, bool) {
	l.calls++
	return &datapack.Monsters{}, true
}

func (l *legacyMonsters) Raids() (*datapack.Raids, bool) { return &datapack.Raids{}, true }
