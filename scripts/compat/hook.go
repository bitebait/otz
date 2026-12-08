package main

// Cross-references against the Go source (-go <dir>, default "internal").
//
// Statuses:
//
//	pending: analysis was disabled or evidence is unavailable (admin protocol, other config-dist keys,
//	             or an XML group with no identifiable loader).
//	implemented: the Go source provides static evidence for the item.
//	partial: Binder installs the item with setPartial("name", fn), which uses a partial implementation.
//	             A Set call for the same name takes precedence.
//	named error: the Go implementation consists of a stub that raises a named error.
//	absent: the section has a detector and the Go source provides no evidence for the item.
//
// Evidence by section (go/parser inspects .go files except *_test.go and doc.go without running them):
//
//	lua: Binder.Set("table", "name", …) or a NameFuncs() map[string]… function (BitFuncs → bit) means
//	              implemented. Lua extras use Set("npc"|"movements", …), for example "npc.selfSay". setPartial means partial.
//	              A name only listed in luaGlobalNames, luaNpcNames, luaMoveEventNames or {Name:"t", Names:[…]} is a named error
//	if Go references NotImplemented/ErrNotImplemented, otherwise absent. For lua-lib/const, the file must be eligible
//	              and the shared data/lib loader must be detected. Function global reads must exclude unimplemented native dependencies.
//	opcodes-in: case literals, equality tests, or ranges over the opcode (including constants) in internal/protogame
//	              (cast, account-manager, or game mode, inferred from the function or file name) and internal/protostatus (status mode).
//	              A body that references a named unimplemented or unsupported error is classified as a named error.
//	opcodes-out: Class::function appears in a port marker, a session sender, or a corresponding Go encoder.
//	protocols: a port marker or the service constructor identifies the class.
//	admin-manager: compare Manager MP_MSG_* and Admin AP_MSG_*/CMD_* by name and value, evaluating Go iota.
//	returnvalue: a Go constant with the same enumerator name (RET_*).
//	config: name: "key" in the specs table (ConfigManager::load).
//	config-dist: getConfigValue and effect bindings corroborate the key against the original scripts.
//	sql: CREATE TABLE [IF NOT EXISTS] name in a Go string or .sql file, or a SQL statement in internal/persist
//	              with the table name enclosed in backticks.
//	xml groups: a port marker or Go method identifies the loader symbol (xmlLoaders).
//	xml: an absent group yields an absent row. The header associates literals from its own file.
//	              Cross-file evidence within a package requires declarations linked to the same symbol.
//	              Without a discriminator, the loader file itself can provide evidence.
//
// Explicit markers override heuristics. compat:<section>:<key> means implemented, except that lua-lib still
// requires evidence of loading and dependencies.
// compat-err:<section>:<key> means named error, and compat-absent:<section>:<key> means absent.
// compat-partial:<section>:<key> means partial.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

const (
	statePending  = "pendente"
	stateDone     = "implementado"
	statePartial  = "parcial"
	stateNamedErr = "erro nomeado"
	stateAbsent   = "ausente"
)

// xmlLoaders maps each XML family to anchored patterns for the original Class::function loader symbols
// verified in reference/3777/src. Groups outside the table stay pending.
var xmlLoaders = map[string][]string{
	"data/XML/channels.xml":                    {`Chat::loadFromXml`},
	"data/XML/groups.xml":                      {`Groups::loadFromXml`},
	"data/XML/outfits.xml":                     {`Outfits::loadFromXml`},
	"data/XML/quests.xml":                      {`Quests::loadFromXml`},
	"data/XML/servers.xml":                     {`GameServers::loadFromXml`},
	"data/XML/stages.xml":                      {`Game::loadExperienceStages`},
	"data/XML/vocations.xml":                   {`Vocations::loadFromXml`},
	"data/actions/actions.xml":                 {`Actions::.*`},
	"data/creaturescripts/creaturescripts.xml": {`CreatureEvents::.*`},
	"data/globalevents/globalevents.xml":       {`GlobalEvents::.*`},
	"data/items/items.xml":                     {`Items::loadFromXml`},
	"data/items/randomization.xml":             {`Items::parseRandomizationBlock`},
	"data/monster/**/*.xml (monster files)":    {`Monsters::loadMonster`},
	"data/monster/monsters.xml":                {`Monsters::loadFromXml`},
	"data/movements/movements.xml":             {`MoveEvents::.*`},
	"data/npc/*.xml (NPC files)":               {`Npc::loadFromXml`, `Npc::loadInteraction`},
	"data/npc/lib/*.xml (NPC XML modules)":     {`Npc::loadInteraction`},
	"data/raids/example.xml":                   {`Raid::loadFromXml`},
	"data/raids/raids.xml":                     {`Raids::loadFromXml`},
	"data/spells/spells.xml":                   {`Spells::.*`},
	"data/talkactions/talkactions.xml":         {`TalkActions::.*`},
	"data/weapons/weapons.xml":                 {`Weapons::.*`},
	"data/world/forgotten-house.xml":           {`Houses::loadFromXml`},
	"data/world/forgotten-spawn.xml":           {`Spawns::loadFromXml`},
	"mods/*.xml (mods)":                        {`ScriptManager::loadMods`},
	"mods/monster/**/*.xml (mod monsters)":     {`Monsters::loadMonster`},
}

// xmlFuncLoaders maps package-level Go loader functions ("pkg.Func") to their
// original C++ XML loader symbols.
var xmlFuncLoaders = map[string]string{
	"datapack.LoadChannels":    "Chat::loadFromXml",
	"datapack.LoadGroups":      "Groups::loadFromXml",
	"datapack.LoadOutfits":     "Outfits::loadFromXml",
	"datapack.LoadQuests":      "Quests::loadFromXml",
	"datapack.LoadGameServers": "GameServers::loadFromXml",
	"datapack.LoadStages":      "Game::loadExperienceStages",
	"datapack.LoadVocations":   "Vocations::loadFromXml",
	"datapack.LoadMonsters":    "Monsters::loadFromXml",
	"datapack.LoadNpc":         "Npc::loadFromXml",
	"datapack.LoadRaids":       "Raids::loadFromXml",
	"datapack.LoadHouses":      "Houses::loadFromXml",
	"datapack.LoadSpawns":      "Spawns::loadFromXml",
}

// xmlMethodLoaders maps pointer-receiver Go loader methods ("pkg.Recv.Method")
// to their original C++ XML loader symbols.
var xmlMethodLoaders = map[string]string{
	"script.Actions.registerEvent":         "Actions::registerEvent",
	"script.CreatureEvents.getEvent":       "CreatureEvents::getEvent",
	"script.GlobalEvents.registerEvent":    "GlobalEvents::registerEvent",
	"items.loader.loadFromXml":             "Items::loadFromXml",
	"items.loader.parseRandomizationBlock": "Items::parseRandomizationBlock",
	"datapack.monsterLoader.loadMonster":   "Monsters::loadMonster",
	"datapack.monsterLoader.loadLoot":      "Monsters::loadLoot",
	"script.MoveEvents.LoadFromXml":        "MoveEvents::loadFromXml",
	"script.MoveEvents.getEvent":           "MoveEvents::getEvent",
	"script.MoveEvents.registerEvent":      "MoveEvents::registerEvent",
	"datapack.npcInteractionLoader.load":   "Npc::loadInteraction",
	"datapack.raidLoader.loadRaidFile":     "Raid::loadFromXml",
	"script.Spells.registerEvent":          "Spells::registerEvent",
	"script.TalkActions.getEvent":          "TalkActions::getEvent",
	"script.Weapons.registerEvent":         "Weapons::registerEvent",
	"script.ScriptManager.LoadMods":        "ScriptManager::loadMods",
}

// sessionSenders maps protogame.(*Session) methods whose Go names differ from
// the 1:1 SendX -> ProtocolGame::sendX convention.
var sessionSenders = map[string]string{
	"OnConnect":            "ProtocolGame::onConnect",
	"parseFirstPacket":     "ProtocolGame::parseFirstPacket",
	"SendShop":             "ProtocolGame::sendShop",
	"SendGoods":            "ProtocolGame::sendGoods",
	"SendCloseShop":        "ProtocolGame::sendCloseShop",
	"SendTradeItem":        "ProtocolGame::sendTradeItemRequest",
	"SendCloseTrade":       "ProtocolGame::sendCloseTrade",
	"moveUp":               "ProtocolGame::MoveUpCreature",
	"moveDown":             "ProtocolGame::MoveDownCreature",
	"putAddMapDescription": "ProtocolGame::AddMapDescription",
	"putTileCreature":      "ProtocolGame::AddTileCreature",
	"SendQuestLog":         "ProtocolGame::sendQuests",
	"SendQuestLine":        "ProtocolGame::sendQuestInfo",
	"SendMapMarker":        "ProtocolGame::sendAddMarker",
}

// sessionDirectSenders lists protogame.(*Session) SendX methods that map 1:1
// to ProtocolGame::sendX.
var sessionDirectSenders = map[string]bool{
	"SendExtendedOpcode":        true,
	"SendAddCreature":           true,
	"SendCreatureSay":           true,
	"SendCreatureHealth":        true,
	"SendCreatureLight":         true,
	"SendChangeSpeed":           true,
	"SendMagicEffect":           true,
	"SendAnimatedText":          true,
	"SendDistanceShoot":         true,
	"SendCreatureSkull":         true,
	"SendCreatureSquare":        true,
	"SendWorldLight":            true,
	"SendAddInventoryItem":      true,
	"SendUpdateInventoryItem":   true,
	"SendRemoveInventoryItem":   true,
	"SendStats":                 true,
	"SendSkills":                true,
	"SendIcons":                 true,
	"SendCancelTarget":          true,
	"SendTextMessage":           true,
	"SendCancel":                true,
	"SendCancelWalk":            true,
	"SendReLoginWindow":         true,
	"SendFYIBox":                true,
	"SendVIP":                   true,
	"SendPing":                  true,
	"SendContainer":             true,
	"SendCloseContainer":        true,
	"SendAddContainerItem":      true,
	"SendUpdateContainerItem":   true,
	"SendRemoveContainerItem":   true,
	"SendOutfitWindow":          true,
	"SendToChannel":             true,
	"SendChannelMessage":        true,
	"SendChannelsDialog":        true,
	"SendChannel":               true,
	"SendOpenPrivateChannel":    true,
	"SendRuleViolationsChannel": true,
	"SendRemoveReport":          true,
	"SendRuleViolationCancel":   true,
	"SendLockRuleViolation":     true,
	"SendCreatePrivateChannel":  true,
	"SendClosePrivate":          true,
	"SendTextWindow":            true,
	"SendHouseWindow":           true,
	"SendRemoveCreature":        true,
	"SendMoveCreature":          true,
	"SendCreatureTurn":          true,
	"SendAddTileItem":           true,
	"SendUpdateTileItem":        true,
	"SendRemoveTileItem":        true,
	"SendCreatureOutfit":        true,
	"SendUpdateTile":            true,
	"SendCreatureEmblem":        true,
	"SendCreatureShield":        true,
	"SendCreatureImpassable":    true,
	"SendVIPLogIn":              true,
	"SendVIPLogOut":             true,
	"SendTutorial":              true,
}

// protoGameEncoders maps package-level protogame put* encoders to their
// original ProtocolGame::* symbols.
var protoGameEncoders = map[string]string{
	"putAnimatedText":        "ProtocolGame::AddAnimatedText",
	"putAddContainerItem":    "ProtocolGame::AddContainerItem",
	"putUpdateContainerItem": "ProtocolGame::UpdateContainerItem",
	"putRemoveContainerItem": "ProtocolGame::RemoveContainerItem",
	"putCreature":            "ProtocolGame::AddCreature",
	"putCreatureHealth":      "ProtocolGame::AddCreatureHealth",
	"putCreatureLight":       "ProtocolGame::AddCreatureLight",
	"putCreatureOutfit":      "ProtocolGame::AddCreatureOutfit",
	"putSpeak":               "ProtocolGame::AddCreatureSpeak",
	"putDistanceShoot":       "ProtocolGame::AddDistanceShoot",
	"putInventoryItem":       "ProtocolGame::AddInventoryItem",
	"putRemoveInventoryItem": "ProtocolGame::RemoveInventoryItem",
	"putMagicEffect":         "ProtocolGame::AddMagicEffect",
	"putSkills":              "ProtocolGame::AddPlayerSkills",
	"putStats":               "ProtocolGame::AddPlayerStats",
	"putTextMessage":         "ProtocolGame::AddTextMessage",
	"putAddTileItem":         "ProtocolGame::AddTileItem",
	"putUpdateTileItem":      "ProtocolGame::UpdateTileItem",
	"putRemoveTileItem":      "ProtocolGame::RemoveTileItem",
	"putWorldLight":          "ProtocolGame::AddWorldLight",
}

// The mod manager sends these elements to their respective system loaders.
var modEventLoaders = map[string]string{
	"action":     "Actions::registerEvent",
	"instant":    "Spells::registerEvent",
	"rune":       "Spells::registerEvent",
	"talkaction": "TalkActions::getEvent",
	"event":      "CreatureEvents::getEvent",
}

var (
	reMarker     = regexp.MustCompile(`^//\s*compat(-err|-absent|-partial)?:([\w-]+):(.+?)\s*$`)
	rePortaTok   = regexp.MustCompile(`~?\w+::~?\w+|~?\w+|[/,;.()]`)
	reCreate     = regexp.MustCompile("(?i)CREATE\\s+TABLE\\s+(?:IF\\s+NOT\\s+EXISTS\\s+)?[`\"'\\[]?(\\w+)")
	reStoreTable = regexp.MustCompile("(?i)^(?:SELECT\\s+[^;]*?\\sFROM|INSERT\\s+INTO|UPDATE|DELETE\\s+FROM)\\s+`(\\w+)`")
	reNotImpl    = regexp.MustCompile(`(?i)^(err\w*(notimpl|unimpl|unsupport)\w*|notimplemented\w*)$`)
)

type goIndex struct {
	dir    string
	loaded bool

	markers      map[string]string          // "section:key" → status
	luaImpl      map[string]bool            // "name" or "table.name"
	luaPartial   map[string]bool            // installed by setPartial("name", fn)
	luaReg       map[string]bool            // registered names, including stubs
	stubErr      bool                       // the Go code references NotImplemented
	luaLibLoader luaLibStages               // shared library loading stages
	luaLibReads  map[string][]string        // library global reads checked against the datapack
	luaNative    map[string]string          // r3777 binding → source section
	ops          map[string]string          // "0X14/mode" → status
	symbols      map[string][]string        // "Class::fn" → files with the matching port marker
	protoSyms    map[string]bool            // verified outgoing symbols or opcode/symbol pairs
	protoClasses map[string]bool            // classes named in `// porta:` markers in proto* packages
	managerBytes map[string]string          // normalized Go name → decimal Manager byte value
	adminBytes   map[string]string          // normalized Go name → decimal Admin byte value
	combatTypes  map[string]bool            // names in combatTypeNames, excluding projectile and effect names
	consts       map[string]bool            // constant names
	cfgRead      map[string]bool            // name: "x" in specs
	sqlTabs      map[string]bool            // tables created or used by persist
	fileLits     map[string]map[string]bool // file → lowercase string literals
	parseErr     int

	xmlPorts map[string]map[string]xmlPort // C++ symbol → file → binding scope
}

type xmlPort struct {
	pkg      string
	fileWide bool
	lits     map[string]bool
}

func newGoIndex(dir string) *goIndex {
	return &goIndex{dir: dir, markers: map[string]string{}, luaImpl: map[string]bool{}, luaPartial: map[string]bool{}, luaReg: map[string]bool{},
		ops: map[string]string{}, symbols: map[string][]string{}, protoSyms: map[string]bool{}, protoClasses: map[string]bool{}, consts: map[string]bool{},
		cfgRead: map[string]bool{}, sqlTabs: map[string]bool{}, combatTypes: map[string]bool{}, fileLits: map[string]map[string]bool{},
		xmlPorts: map[string]map[string]xmlPort{}}
}

// loadGoIndex scans dir in lexical order. An empty or missing dir leaves the index unloaded and all rows pending.
func loadGoIndex(dir string) *goIndex {
	g := newGoIndex(dir)
	if dir == "" {
		return g
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return g
	}
	g.loaded = true
	type pf struct {
		rel  string
		file *ast.File
	}
	fset := token.NewFileSet()
	byDir := map[string][]pf{}
	var dirs []string
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if n := d.Name(); n == "vendor" || n == "testdata" || strings.HasPrefix(n, ".") && p != dir {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		switch {
		case strings.HasSuffix(p, ".sql"):
			if b, err := os.ReadFile(p); err == nil {
				g.scanSQL(string(b))
			}
		case strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, "_test.go"):
			f, err := parser.ParseFile(fset, p, nil, parser.ParseComments)
			if err != nil && f == nil {
				g.parseErr++
				return nil
			}
			dd := filepath.ToSlash(filepath.Dir(rel))
			if _, ok := byDir[dd]; !ok {
				dirs = append(dirs, dd)
			}
			byDir[dd] = append(byDir[dd], pf{rel, f})
		}
		return nil
	})
	sort.Strings(dirs)
	for _, d := range dirs {
		// package hex constants (for `case OpX:`)
		hex := map[string]string{}
		for _, f := range byDir[d] {
			g.collectConsts(f.file, hex)
		}
		if d == "protomanager" || d == "protoadmin" {
			var files []*ast.File
			for _, f := range byDir[d] {
				files = append(files, f.file)
			}
			if d == "protomanager" {
				g.managerBytes = packageConstants(d, fset, files)
			} else {
				g.adminBytes = packageConstants(d, fset, files)
			}
		}
		for _, f := range byDir[d] {
			g.scanFile(f.rel, d, f.file, hex)
		}
	}
	return g
}

// reBraceGroup expands Class::{a,b,c} in Go port headers into Class::a Class::b Class::c.
// A wildcard such as send* never expands. Only explicitly named symbols provide implementation
// evidence, so missing functions remain visible in the matrix.
var reBraceGroup = regexp.MustCompile(`~?\w+::\{[^}]*\}`)

func expandBraces(g string) string {
	i := strings.Index(g, "::{")
	cls, body := g[:i], g[i+3:len(g)-1]
	var parts []string
	for _, it := range strings.Split(body, ",") {
		it = strings.TrimSpace(it)
		if it == "" || strings.ContainsAny(it, "*{}") {
			continue
		}
		parts = append(parts, cls+"::"+it)
	}
	return strings.Join(parts, " ")
}

// portaSymbols extracts class/function pairs from a port block: Class::f, Class::f/g/h, or Class::f, g, h;.
// The comma-separated suffix takes lowercase words and stops at a semicolon, period, or parenthesis.
func portaSymbols(text string) [][2]string {
	text = reBraceGroup.ReplaceAllStringFunc(text, expandBraces)
	var out [][2]string
	cls, sep, listing := "", "", false
	for _, tok := range rePortaTok.FindAllString(text, -1) {
		if i := strings.Index(tok, "::"); i >= 0 {
			cls, sep, listing = tok[:i], "", true
			out = append(out, [2]string{cls, tok[i+2:]})
			continue
		}
		switch tok {
		case "/", ",":
			sep = tok
			continue
		case ";", ".", "(", ")":
			listing, sep = false, ""
			continue
		}
		if listing && sep != "" && (sep == "/" || (tok[0] >= 'a' && tok[0] <= 'z')) {
			out = append(out, [2]string{cls, tok})
			sep = ""
			continue
		}
		listing, sep = false, ""
	}
	return out
}

func appendUniq(l []string, s string) []string {
	for _, x := range l {
		if x == s {
			return l
		}
	}
	return append(l, s)
}

func litString(e ast.Expr) string {
	if bl, ok := e.(*ast.BasicLit); ok && bl.Kind == token.STRING {
		if s, err := strconv.Unquote(bl.Value); err == nil {
			return s
		}
	}
	return ""
}

func isEmptyLit(e ast.Expr) bool {
	bl, ok := e.(*ast.BasicLit)
	return ok && bl.Kind == token.STRING && bl.Value == `""`
}

func stringElems(e ast.Expr) []string {
	cl, ok := e.(*ast.CompositeLit)
	if !ok {
		return nil
	}
	out := []string{}
	for _, el := range cl.Elts {
		if s := litString(el); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// xmlEvidence returns the groups of literals associated with a loader. known is false when
// the family has no loader in the table.
func (g *goIndex) xmlEvidence(group string, requireDecl bool) (evidence []map[string]bool, known bool) {
	needles, ok := xmlLoaders[group]
	if !ok {
		return nil, false
	}
	for _, nd := range needles {
		re := regexp.MustCompile("^" + nd + "$")
		for s := range g.symbols {
			if re.MatchString(s) {
				evidence = append(evidence, g.xmlSymbolEvidence(s, requireDecl)...)
			}
		}
	}
	return evidence, true
}

func (g *goIndex) xmlSymbolEvidence(symbol string, requireDecl bool) []map[string]bool {
	byPkg := map[[2]string][]map[string]bool{}
	var evidence []map[string]bool
	for _, file := range g.symbols[symbol] {
		port, linked := g.xmlPorts[symbol][file]
		lits := port.lits
		if port.lits != nil {
			pkg := [2]string{path.Dir(file), port.pkg}
			byPkg[pkg] = append(byPkg[pkg], port.lits)
		}
		if port.fileWide || (!linked && !requireDecl) {
			lits = g.fileLits[file]
		}
		evidence = append(evidence, lits)
	}
	// Only declarations linked to the same exact symbol in the same package provide combined evidence.
	for _, declarations := range byPkg {
		if len(declarations) > 1 {
			lits := map[string]bool{}
			for _, declLits := range declarations {
				maps.Copy(lits, declLits)
			}
			evidence = append(evidence, lits)
		}
	}
	return evidence
}

// state returns the status of the item in Go.
func (g *goIndex) state(section string, row Row) string {
	key := row.Key
	if g == nil || !g.loaded {
		return statePending
	}
	if st, ok := g.markers[section+":"+key]; ok && (section != "lua-lib" || st != stateDone) {
		return st
	}
	yes := func(b bool) string {
		if b {
			return stateDone
		}
		return stateAbsent
	}
	switch section {
	case "lua", "lua-extra":
		if g.luaImpl[key] {
			return stateDone
		}
		if g.luaPartial[key] {
			return statePartial
		}
		if g.luaReg[key] && g.stubErr {
			return stateNamedErr
		}
		return stateAbsent
	case "lua-lib", "lua-const":
		return g.luaLibState(section, row)
	case "opcodes-in":
		// Matrix key, for example "0X14/cast": uppercase opcode and the original mode key.
		if i := strings.Index(key, "/"); i >= 0 {
			if st, ok := g.ops[strings.ToUpper(key[:i])+key[i:]]; ok {
				return st
			}
		}
		return stateAbsent
	case "opcodes-out":
		fn := key
		if i := strings.Index(key, "/"); i >= 0 {
			fn = key[i+1:]
		}
		return yes(g.protoSyms[key] || g.protoSyms[fn])
	case "protocols":
		cls := key
		if i := strings.Index(key, "/"); i >= 0 {
			cls = key[:i]
		}
		return yes(g.protoClasses[cls])
	case "admin-manager":
		if name, ok := strings.CutPrefix(key, "src/manager.h/MP_MSG_"); ok {
			name = strings.ToLower(strings.ReplaceAll(name, "_", ""))
			if name == "error" {
				name = "errorreply"
			}
			return yes(g.managerBytes[name] == row.Cols[1])
		}
		if name, ok := strings.CutPrefix(key, "src/admin.h/"); ok {
			return yes(g.adminBytes[normalizeAdminConst(name)] == row.Cols[1])
		}
		return statePending
	case "returnvalue":
		return yes(g.consts[key])
	case "config":
		return yes(g.cfgRead[key])
	case "config-dist":
		if bindings := configDistBindings[key]; bindings != nil && g.luaImpl["getConfigValue"] {
			for _, binding := range bindings {
				if !g.luaImpl[binding] {
					return statePending
				}
			}
			return stateDone
		}
		return statePending
	case "sql":
		return yes(g.sqlTabs[key])
	case "xml-groups":
		evidence, known := g.xmlEvidence(key, false)
		if !known {
			return statePending
		}
		return yes(len(evidence) > 0)
	case "xml":
		i := strings.Index(key, "|")
		if i < 0 {
			return statePending
		}
		group, path := key[:i], key[i+1:]
		name, disc := xmlElem(path)
		// Mahrdis's entry shows that the parent filter discards the attribute.
		if group == "data/monster/**/*.xml (monster files)" && path == "monster/attacks/attribute[key=areaEffect]" {
			name, disc = "attack", ""
		}
		requireDecl := disc != ""
		evidence, known := g.xmlEvidence(group, requireDecl)
		if !known {
			return statePending
		}
		if len(evidence) == 0 {
			return stateAbsent
		}
		switch key {
		case "data/movements/movements.xml|movements/movevent/vocation":
			if g.hasPkgLit("script", "equip") && g.hasPkgLit("datapack", "vocation") {
				return stateDone
			}
			return statePending
		case "data/spells/spells.xml|spells/conjure/vocation",
			"data/spells/spells.xml|spells/instant/vocation",
			"data/spells/spells.xml|spells/rune/vocation":
			parent := strings.TrimSuffix(strings.TrimPrefix(path, "spells/"), "/vocation")
			if g.hasPkgLit("script", parent) && g.hasPkgLit("datapack", "vocation") {
				return stateDone
			}
			return statePending
		}
		if group == "data/weapons/weapons.xml" {
			switch path {
			case "weapons/distance/vocation", "weapons/melee/vocation", "weapons/wand/vocation":
				parent := strings.TrimSuffix(strings.TrimPrefix(path, "weapons/"), "/vocation")
				if g.hasPkgLit("script", parent) && g.hasPkgLit("datapack", "vocation") {
					return stateDone
				}
				return statePending
			case "weapons/distance[type=earth]", "weapons/distance[type=energy]",
				"weapons/distance[type=fire]", "weapons/distance[type=ice]":
				if g.hasPkgLit("script", "distance") && g.hasPkgLit("script", "type") && g.combatTypes[disc] {
					return stateDone
				}
				return statePending
			case "weapons/wand[type=death]", "weapons/wand[type=earth]", "weapons/wand[type=energy]",
				"weapons/wand[type=fire]", "weapons/wand[type=ice]":
				if g.hasPkgLit("script", "wand") && g.hasPkgLit("script", "type") && g.combatTypes[disc] {
					return stateDone
				}
				return statePending
			}
		}
		if group == "data/items/items.xml" && strings.HasPrefix(path, "items/item/attribute[key=") {
			if slices.Contains(auditedItemAttributes, disc) {
				if !g.hasPkgLit("items", disc) {
					return statePending
				}
				return stateDone
			}
			suffix, absorb := strings.CutPrefix(disc, "absorbpercent")
			if absorb && slices.Contains(itemAbsorbSuffixes, suffix) {
				if !g.hasPkgLit("items", "absorbpercent") || !g.hasPkgLit("items", suffix) {
					return statePending
				}
				return stateDone
			}
		}
		if group == "mods/*.xml (mods)" {
			evidence = append(evidence, g.xmlSymbolEvidence(modEventLoaders[name], requireDecl)...)
		}
		for _, l := range evidence {
			// The <elements> filter discards Wolf's <elemetn>.
			if group == "data/monster/**/*.xml (monster files)" && path == "monster/elements/elemetn" && l["element"] {
				return stateDone
			}
			// The loader passes <loot> children to the shared block reader.
			if path == "monster/loot/item" && (group == "data/monster/**/*.xml (monster files)" ||
				group == "mods/monster/**/*.xml (mod monsters)") && l["loot"] {
				if len(g.symbols["Monsters::loadLoot"]) != 0 {
					return stateDone
				}
			}
			if l[name] && (disc == "" || l[disc]) {
				return stateDone
			}
		}
		return statePending
	}
	return statePending
}

func (g *goIndex) hasPkgLit(pkg, lit string) bool {
	for f, lits := range g.fileLits {
		if path.Dir(f) == pkg && lits[lit] {
			return true
		}
	}
	return false
}

// xmlElem extracts the last element name and discriminator value ([type=v] / [key=v]) from the path.
func xmlElem(path string) (name, disc string) {
	if i := strings.LastIndex(path, "/"); i >= 0 {
		path = path[i+1:]
	}
	if i := strings.Index(path, "["); i >= 0 {
		d := strings.TrimSuffix(path[i+1:], "]")
		if j := strings.Index(d, "="); j >= 0 {
			disc = strings.ToLower(d[j+1:])
		}
		path = path[:i]
	}
	return strings.ToLower(path), disc
}
