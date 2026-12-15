package main

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type xmlStat struct {
	count int
	files map[string]bool
	attrs map[string]int
	first string
}

type xmlGroup struct {
	name    string
	files   map[string]bool
	paths   map[string]*xmlStat
	entries int
	perFile bool // the root is the entry for monsters and NPCs
	errs    []string
}

func xmlGroupOf(rel string) (name string, perFile bool) {
	switch {
	case strings.HasPrefix(rel, "data/monster/") && rel != "data/monster/monsters.xml":
		return "data/monster/**/*.xml (monster files)", true
	case strings.HasPrefix(rel, "data/npc/lib/"):
		return "data/npc/lib/*.xml (NPC XML modules)", false
	case strings.HasPrefix(rel, "data/npc/"):
		return "data/npc/*.xml (NPC files)", true
	case strings.HasPrefix(rel, "mods/monster/"):
		return "mods/monster/**/*.xml (mod monsters)", true
	case strings.HasPrefix(rel, "mods/") && strings.Count(rel, "/") == 1:
		return "mods/*.xml (mods)", false
	}
	return rel, false
}

// xmlTypeDiscriminator reports whether a root child's type attribute selects how to handle the element.
// Other type attributes are data. For example, <look type="N"> gives an NPC or monster look type.
// Treating those attributes as discriminators introduced 263 spurious rows.
func xmlTypeDiscriminator(group, elem string) bool {
	switch group {
	case "data/creaturescripts/creaturescripts.xml", "data/globalevents/globalevents.xml",
		"data/movements/movements.xml", "data/weapons/weapons.xml", "mods/*.xml (mods)":
		return true
	}
	return false
}

func lineAt(starts []int, off int64) int {
	return sort.SearchInts(starts, int(off)+1)
}

func scanXML(root string) ([]*xmlGroup, error) {
	files := append(listFiles(root, "data", ".xml"), listFiles(root, "mods", ".xml")...)
	groups := map[string]*xmlGroup{}
	for _, rel := range files {
		b, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			return nil, err
		}
		gname, perFile := xmlGroupOf(rel)
		g := groups[gname]
		if g == nil {
			g = &xmlGroup{name: gname, files: map[string]bool{}, paths: map[string]*xmlStat{}, perFile: perFile}
			groups[gname] = g
		}
		g.files[rel] = true
		starts := []int{0}
		for i, c := range b {
			if c == '\n' {
				starts = append(starts, i+1)
			}
		}
		dec := xml.NewDecoder(bytes.NewReader(b))
		dec.Strict = false
		dec.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) { return in, nil }
		var stack []string
		for {
			off := dec.InputOffset()
			tok, err := dec.RawToken()
			if err == io.EOF {
				break
			}
			if err != nil {
				g.errs = append(g.errs, rel+": "+err.Error())
				break
			}
			switch t := tok.(type) {
			case xml.StartElement:
				depth := len(stack) + 1
				stack = append(stack, t.Name.Local)
				if depth > 3 {
					continue
				}
				key := strings.Join(stack, "/")
				attrs := map[string]string{}
				for _, a := range t.Attr {
					attrs[a.Name.Local] = a.Value
				}
				disc := ""
				if depth == 2 && xmlTypeDiscriminator(gname, t.Name.Local) {
					if v, ok := attrs["type"]; ok {
						disc = "[type=" + v + "]"
					}
				}
				if depth == 3 && t.Name.Local == "attribute" {
					if v, ok := attrs["key"]; ok {
						disc = "[key=" + v + "]"
					}
				}
				key += disc
				st := g.paths[key]
				if st == nil {
					st = &xmlStat{files: map[string]bool{}, attrs: map[string]int{}, first: loc(rel, lineAt(starts, off))}
					g.paths[key] = st
				}
				st.count++
				st.files[rel] = true
				for _, a := range t.Attr {
					st.attrs[a.Name.Local]++
				}
				if (perFile && depth == 1) || (!perFile && depth == 2) {
					g.entries++
				}
			case xml.EndElement:
				if len(stack) > 0 {
					stack = stack[:len(stack)-1]
				}
			}
		}
	}
	var out []*xmlGroup
	for _, k := range sortedKeys(groups) {
		out = append(out, groups[k])
	}
	return out, nil
}

var itemAbsorbSuffixes = []string{"all", "death", "earth", "energy", "fire", "holy", "ice", "lifedrain", "manadrain", "physical", "poison"}

var auditedItemAttributes = []string{
	"allowpickupable", "ammoaction", "ammotype", "armor", "attack", "blockprojectile",
	"breakchance", "charges", "containersize", "corpsetype", "decayto",
	"defense", "description", "duration", "effect", "elementearth", "elementenergy",
	"elementfire", "elementice", "extradef", "femaletransformto",
	"field", "floorchange", "fluidsource", "forceserialize", "healthgain",
	"healthticks", "hitchance", "invisible", "leveldoor", "magiclevelpoints",
	"maletransformto", "managain", "manaticks", "manashield", "maxhitchance", "maxtextlen",
	"partnerdirection", "preventdrop", "range", "readable", "replaceable", "rotateto",
	"runespellname", "shoottype", "showattributes", "showcharges", "showcount", "showduration",
	"skillaxe", "skillclub", "skilldist", "skillfist", "skillshield", "skillsword",
	"slottype", "speed", "stopduration", "suppressdrown", "suppressdrunk",
	"transformdeequipto", "transformequipto", "transformto", "type", "walkstack", "weapontype",
	"weight", "worth", "writeonceitemid", "writeable",
}

func buildXML(root string) (*Section, []*xmlGroup, error) {
	groups, err := scanXML(root)
	if err != nil {
		return nil, nil, err
	}
	s := &Section{ID: "xml", Title: "Datapack and mod XML records", Owner: "Data",
		Source: "data/**/*.xml, mods/*.xml",
		Unit:   "XML element (path depth up to 3, [type=…] on root children, [key=…] on <attribute>)",
		Header: []string{"File/group", "Element", "Entries", "Files", "Attributes used", "First occurrence", "Area", "Status"}}
	s.Notes = append(s.Notes,
		"`items.xml`, `absorbPercent*` family: All adds to every type (`src/items.cpp:1097`). Death adds to death (:1152), Earth and Poison to earth (:1137), Energy to energy (:1127), Fire to fire (:1132), Holy to holy (:1147), Ice to ice (:1142), LifeDrain to life drain (:1157), ManaDrain to mana drain (:1162), and Physical to physical (:1172). Go uses the same mapping in `internal/items/loadxml_combat.go:31–85,87–112`.",
		"All 11 keys read `value` as int32 and add it to a signed int16 accumulator. For each equipped item, `Player::blockHit` adds `ceil(damage × percentage / 100)` to the blocked amount and consumes a charge when applicable. (`src/items.h:101`, `src/player.cpp:2153–2168,2199–2204` ↔ `internal/items/types.go:197`, `internal/world/combat_defense.go:106–124,154–155`).",
		"`absorbPercentAll` fills all 2049 int16 indices, including combinations. Look groups uniform nonzero protection. When values overlap, it visits indices in numeric order and omits zeros. The 8.60 client received `protection all +5%` in 0xB4 for elven amulet 2198. (`src/items.cpp:1097–1103`, `src/item.cpp:899–947,1166–1214` ↔ `internal/items/loadxml_combat.go:12–21`, `internal/items/loadxml_attributes.go:233–251`, `internal/world/itemdesc.go:215–259`, `internal/boot.Test.*LookAndContainerCapacity860`).",
		"`allowpickupable` and `blockprojectile` read int32 and test `!= 0` (`src/items.cpp:637–645` ↔ `internal/items/loadxml_attributes.go:292–313`). The former allows a pickupable item on top of a blocker and affects item selection on use (`src/tile.cpp:704–715`, `src/game.cpp:589–599` ↔ `internal/world/game_move_item.go:82–91`, `internal/world/game_use.go:153–163`). The latter blocks the line of fire and the combat tile (`src/item.cpp:705–706`, `src/map.cpp:552`, `src/combat.cpp:218` ↔ `internal/world/item.go:501–502`, `internal/world/sight.go:64`, `internal/world/combat_area.go:403`).",
		"`ammoType` selects compatible ammunition and a default hit chance cap of 90 or 75. `ammoAction` selects whether ammunition is consumed or moved. `breakChance` clamps to 0–100 and tests a roll of 1–100 with strict `<` in `MOVEBACK`. (`src/items.cpp:833–842,914–930`, `src/player.cpp:300–329`, `src/weapons.cpp:433–461,660–679,857–866` ↔ `internal/items/loadxml_attributes.go:329–335,401–412`, `internal/script/weapons.go:232–250`, `internal/world/weapon.go:110–124,374–397`).",
		"`armor` and `attack` retain signed int32 values. Equipped armor reduces damage, and attack contributes to melee and ranged damage. (`src/items.cpp:597–615`, `src/player.cpp:421–433`, `src/creature.cpp:980–996`, `src/weapons.cpp:609–626,673–678,868–879` ↔ `internal/items/loadxml_attributes.go:41–63`, `internal/world/game_combat.go:488–506,537–548`, `internal/world/weapon.go:417–435`).",
		"`charges` reads int32, stores uint32 on the type, and narrows the instance charge count to uint16 or the stack count to uint8. Each use consumes one charge until zero. (`src/items.cpp:899–902`, `src/item.cpp:183–197`, `src/item.h:313–314,339,532–538`, `src/weapons.cpp:443–457` ↔ `internal/items/loadxml_attributes.go:375–390`, `internal/world/item.go:212–225,318,379–388`, `internal/world/weapon.go:386–396`).",
		"`containerSize` narrows int32 to uint16 on the type. Instance capacity is uint32. With zero capacity, display and loot use `min(255, size+1)` while `full()` already returns true. Automatic insertion fails. An explicit slot or `FLAG_NOLIMIT` allows insertion in the fixture. On 8.60, 0x6E reports 1 for empty container 10015 and 8 for bag 1987. Automatic dragging to slot 255 fails without losing the item. (`src/items.cpp:692–695`, `src/container.h:73–81`, `src/container.cpp:295–300`, `src/monsters.cpp:97–99,177–179`, `src/protocolgame.cpp:1976–1994` ↔ `internal/items/loadxml_attributes.go:91–100`, `internal/world/game_items.go:21,33–50,267–270`, `internal/world/monster_death.go:100–104`, `internal/protogame/out.go:337`, `internal/protogame/out.go:222–230`, `internal/boot.Test.*LookAndContainerCapacity860`).",
		"`corpseType` maps the five names to `RaceType` and exposes the enum as `getItemInfo().corpseType`. (`src/items.cpp:672–689`, `src/luascript.cpp:9797` ↔ `internal/items/loadxml_attributes.go:80–99`, `internal/script/luaitems.go:326`).",
		"`decayTo` reads signed int32. A negative value prevents decay, zero removes the item, and a positive value is converted to a uint16 target ID (`src/items.cpp:874–877`, `src/item.cpp:1659–1668`, `src/game.cpp:4803–4817` ↔ `internal/items/loadxml_attributes.go:360–363`, `internal/world/item.go:524–532`, `internal/world/decay.go:56–69`). D47 records the recursion guard for virtual items.",
		"`defense` and `extradef` retain signed int32 values. Defense adds 5 to the weapon's defense, compares against shield defense, and retains the larger bonus when the shield wins. The factor uses vocation speed in the common case. Weapon-specific speed and dual-wield timing follow their own rules. (`src/items.cpp:602–610`, `src/player.cpp:436–482,503–518,4401–4404` ↔ `internal/items/loadxml_attributes.go:46–63`, `internal/world/game_combat.go:335–359`, `internal/world/combat_defense.go:218–288`).",
		"`description` shows XML text when the player looks from at most one tile away. An instance description takes precedence, and `PLAYERNAME` and time tokens are substituted. Trophy 10542 verifies `PLAYERNAME` and `YEAR`. (`data/items/items.xml:16865–16868`, `src/items.cpp:577–581`, `src/item.cpp:1506–1573` ↔ `internal/items/loadxml_attributes.go:25–28`, `internal/world/itemdesc.go:432–451,525–557`).",
		"`duration` clamps negative seconds to zero and multiplies by 1000 in uint32 before storing milliseconds on the instance. The scheduler deducts ticks and expires the item. (`src/items.cpp:889–893`, `src/item.h:319–325`, `src/game.cpp:4819–4864` ↔ `internal/items/loadxml_attributes.go:374–390`, `internal/world/item.go:416–423`, `internal/world/decay.go:72–105`).",
		"`effect` maps the name to an enum and stores it in the trash holder constructor. Water 493 emits effect 1 even after transforming into lava 598 in place. New lava and a clone emit effect 15. The pool flag used when NPCs and monsters cross tiles has its own check. (`src/items.cpp:853–864`, `src/item.cpp:70–71,200–211,247–265`, `src/trashholder.h:27,67–70`, `src/trashholder.cpp:25–46`, `src/game.cpp:2067–2094,2116–2132` ↔ `internal/items/loadxml_attributes.go:344–351`, `internal/world/item.go:213–222,245–261`, `internal/world/item_mutations.go:399–480`, `internal/world/tile_redirect.go:56–85`).",
		"`elementEarth`, `elementEnergy`, `elementFire`, and `elementIce` become earth, energy, fire, and ice `CombatType` values, with weapon damage converted int32 → int16 → int32. Melee deducts the value from physical attack and deals a second hit of that type. Weapons 2409, 7869, 2392, and 2396 contribute 8, 4, 11, and 18 points respectively to the weapon spec. (`src/items.cpp:1608–1639`, `src/items.h:101`, `src/weapons.cpp:532–553,609–649` ↔ `internal/items/loadxml_combat.go:49–56`, `internal/items/loadxml_attributes.go:262–277`, `internal/script/weapons.go:224–230`, `internal/world/weapon.go:257–273,417–424,462–466`).",
		"`femaleTransformTo` reads int32 and stores the ID as uint16. It fills in the male target and the destination's unoccupied form if unset. The bed selects a sex-specific appearance on use and returns to the unoccupied form on wake-up. Tests cover use and waking. (`src/items.cpp:1711–1722`, `src/beds.cpp:119–128,142–166,198–216` ↔ `internal/items/loadxml_attributes.go:511–535`, `internal/world/house_beds.go:79–90,115–143,152–164`).",
		"`field` maps eight damage types, preserves millisecond intervals, and reverses the damage sign. Fire and poison tests cover applying the condition and its duration. When a creature steps on a blocking field, it acts as the remover for one item and `onRemoveItem` receives its CID. In ghost mode the field remains and the event does not fire. Tests verified the removal actor and event CID (`src/combat.cpp:1391–1396` ↔ `internal/world/field.go:81–87`, `Test.*FieldStepRemoveItemActor`). The checks also cover access, a removed owner, drowning, protection, and damage attribution (`src/items.cpp:1487–1600`, `src/movement.cpp:942–962`, `src/combat.cpp:1397–1431` ↔ `internal/items/loadxml_attributes.go:494`, `internal/items/loadxml_combat.go:87–178`, `internal/world/field.go:18–23,33–60,73–79,88–109`).",
		"`floorchange` maps cardinal names, `down`, and the `Ex` variants to tile flags. Movement resolves the direction in X/Y and uses Z+1 when going down or Z−1 when going up. (`src/items.cpp:647–671`, `src/tile.cpp:749–856,1597–1654` ↔ `internal/items/loadxml_attributes.go:98–120`, `internal/world/tile.go:169–195`, `internal/world/tile_creature.go:257–357`).",
		"`fluidSource` and `levelDoor` appear in `getItemInfo`. The datapack fills vial 2006 with water from source 1154. Door 1227 with AID 1008 and base 1000 rejects a level 7 player and opens for a level 8 player to pass. (`src/items.cpp:697–707,750–754`, `src/luascript.cpp:9792,9839` ↔ `internal/items/loadxml_attributes.go:101–107,142–160`, `internal/script/luaitems.go:324,353`, `data/actions/scripts/liquids/containers.lua:115–118`, `data/actions/scripts/other/doors.lua:22,78`).",
		"`forceSerialize` reads int32 and includes the item in saves when nonzero. The binary and relational filters look up the type of the current ID. In an isolated catalog with `type=key`, container 1415 becomes ordinary fixed item 430 in place and is no longer saved. Items that pass the filter are encoded using the instance class, including when saving children. Tests cover both formats and an 8.60 SQLite restart. (`src/item.h:274,283,288–302`, `src/game.cpp:2094–2132`, `src/iomapserialize.cpp:541–582,648–674,859–895` ↔ `internal/world/house_items.go:397–400,420–452,477–505`, `internal/world.Test.*HouseSaveFiltersByTransformedItemType`, `internal/boot.Test.*HouseBedRestart860`).",
		"`healthGain` enables regeneration and sets the signed HP delta. `healthTicks` sets the period in milliseconds, with zero retaining the default of 1000 ms. Unequipping removes the slot's condition. (`src/items.cpp:965–980`, `src/movement.cpp:1018–1033,1109–1110`, `src/condition.cpp:634–637,724–758` ↔ `internal/items/loadxml_attributes.go:224–243`, `internal/world/equip.go:103–113,206–209`, `internal/world/condition.go:499–525`).",
		"`hitChance` clamps the signed integer to −100–100. A registered ranged weapon uses an explicit positive chance or a table indexed by distance and skill. With ammunition, it adds the launcher's chance before rolling 1 to 100. (`src/items.cpp:930–934`, `src/weapons.cpp:660–670,702–819` ↔ `internal/items/loadxml_attributes.go:193–217`, `internal/script/weapons.go:232–242`, `internal/world/weapon.go:491–523`).",
		"`invisible` tests for a nonzero integer and applies an indefinite slot-bound invisibility condition. `magiclevelpoints` adds signed points on equip, reverses the change on unequip, and clamps the effective level at zero. (`src/items.cpp:955–959,1067–1071`, `src/movement.cpp:996–1000,1058–1065,1093–1094,1133–1140`, `src/player.cpp:594–595,680–704` ↔ `internal/items/loadxml_attributes.go:216–237,461–483`, `internal/world/equip.go:72–78,96–101,149–164`, `internal/world/player_state.go:113–115`).",
		"`maleTransformTo` reads int32 and stores the ID as uint16. It fills in the female destination and unoccupied form if unset. The Go test verifies 1756/1757 → 1768/1769 for a male character using the bed. Both save formats were checked for fixed items. (`src/items.cpp:1698–1709`, `src/beds.cpp:198–216` ↔ `internal/items/loadxml_attributes.go:504–527`, `internal/world/house_beds.go:79–88,139–164`).",
		"`manaGain` and `manaTicks` enable equipment regeneration. The signed delta goes through the condition's uint32 field. The interval is already in milliseconds, with zero retaining 1000 ms. Equipped ring 2168 becomes 2205 and restores 4 mana after 3000 ms outside a protection zone. (`data/items/items.xml:2240–2252`, `src/items.cpp:981–995`, `src/movement.cpp:1018–1033,1109–1110`, `src/condition.cpp:634–637,724–765` ↔ `internal/items/loadxml_attributes.go:526–529`, `internal/world/equip.go:101–111,206–209`, `internal/world/condition.go:508–519`).",
		"`manashield` tests for nonzero int32. Equipped energy ring 2204 applies the indefinite condition in the ring slot. Eligible damage consumes mana before health, and unequipping removes the condition. A script veto through `statsChange` follows a separate branch. (`data/items/items.xml:2230–2239`, `src/items.cpp:997–1001`, `src/movement.cpp:1002–1006,1096–1097`, `src/game.cpp:4457–4482` ↔ `internal/items/loadxml_attributes.go:405–407`, `internal/world/equip.go:103–108`, `internal/world/combat_vitals.go:109–135`).",
		"`maxHitChance` clamps int32 to 0–100. Only positive values override the weapon registration defaults of 75 or 90. Without an explicit `hitChance`, 75, 90, and 100 select tables by distance and skill. Other positive values supply a fixed chance before the launcher bonus. (`src/items.cpp:935–939`, `src/weapons.cpp:660–671,702–819` ↔ `internal/items/loadxml_attributes.go:197–221`, `internal/script/weapons.go:232–242`, `internal/world/weapon.go:425–523`).",
		"`maxTextLen` reads int32 and narrows it to uint16. The writable window sends the limit in 0x96, and the server rejects 0x89 when the byte count exceeds it. Letter 2597 advertises 512 and rejects 513 bytes. (`src/items.cpp:722–726`, `src/items.h:149`, `src/actions.cpp:564–579`, `src/game.cpp:2827–2832`, `src/protocolgame.cpp:2631–2648` ↔ `internal/items/loadxml_attributes.go:118–121`, `internal/world/game_state.go:714–744`, `internal/protogame/out.go:589–600`).",
		"`partnerDirection` uses the same aliases, values 0–7, and south by default. When occupying or releasing a bed pair, the lookup checks the ground first and then scans neighboring tile items in reverse order (`src/items.cpp:1693–1697`, `src/tools.cpp:760–787,850–885`, `src/beds.cpp:83–88,121–127,165–171`, `src/tile.cpp:234–251` ↔ `internal/items/loadxml_attributes.go:500–523`, `internal/tools/names.go:186–195`, `internal/world/house_beds.go:16–28,74–83,128–136`, `internal/world/tile_redirect.go:93–103`). Tests checked two candidate beds. `Test.*BedPartnerAndHouseCleanup` confirms that the last candidate wins. Tests also cover releasing the pair across save and relog.",
		"`preventDrop` tests for nonzero int32. On a death with full penalties, equipped amulet 2173 preserves the items before the corpse is created and loses one charge after death. D2 records the separate `preventLoss` safeguard. (`src/items.cpp:950–954`, `src/player.cpp:2229–2281` ↔ `internal/items/loadxml_attributes.go:209–233`, `internal/world/death.go:265–296,333–341`).",
		"For `range`, XML reads int32 and stores uint32, then compares as int32 against the larger X/Y displacement on the same floor. Ammunition defers to a registered weapon and uses the stored range if none is registered. Tests verified that range −1 rejects five tiles and range 5 accepts five but rejects six. (`src/items.cpp:864–868`, `src/player.h:604,1165`, `src/weapons.cpp:279–294,684–696` ↔ `internal/items/loadxml_attributes.go:352–355`, `internal/world/weapon.go:100–120,209–228`, `Test.*WeaponSignedRange`).",
		"`readable` tests for nonzero int32. Using scroll 2598 opens the read-only window and invalidates the previous write reference. The packet reports the existing text's byte count as uint16. (`src/items.cpp:717–721`, `src/actions.cpp:564–579`, `src/protocolgame.cpp:2631–2648` ↔ `internal/items/loadxml_attributes.go:114–117`, `internal/world/game_use.go:430`, `internal/world/game_state.go:720–733`, `internal/protogame/out.go:589–600`).",
		"`replaceable` also accepts `replacable` and defaults to true. The value on the first magic field on a tile determines whether a new field replaces it. The Go test covers replacement and blocking. (`src/items.cpp:90,1688–1692`, `src/combat.h:353`, `src/tile.cpp:977–1004` ↔ `internal/items/loadxml_attributes.go:496–519`, `internal/world/field.go:95–109`, `internal/world/world_save.go:506`).",
		"For `rotateTo`, XML stores int32. Zero is rejected before resetting idle time. Destination 65536 passes the initial test, narrows to uint16 zero, and preserves the instance while resetting idle time. The control test verified 1442 → 1476. (`src/items.cpp:627–631`, `src/item.h:306`, `src/game.cpp:2776–2818` ↔ `internal/items/loadxml_attributes.go:66–87`, `internal/world/player_session.go:27–52`, `Test.*RotateTruncatedDestination`).",
		"`runeSpellName` stores the XML text. When set, Look puts it in quotes and parentheses after the rune name. The same text appears in `getItemInfo`. Rune 2268 shows `adori gran mort`. (`src/items.cpp:582–586`, `src/item.cpp:786–789`, `src/luascript.cpp:9844` ↔ `internal/items/loadxml_attributes.go:29–32`, `internal/world/itemdesc.go:288–291`, `internal/script/luaitems.go:359`).",
		"`shootType` resolves names case-insensitively. An invalid name retains the previous effect and logs a warning. Registering a ranged weapon, ammunition, or wand passes the enum to combat. The tests observe 2 and 4 before packet encoding for an arrow and wand 2190. Packet 0x85 writes the effect plus one as uint8 when at least one endpoint is visible and the effect is within the valid range. (`src/items.cpp:842–851`, `src/tools.cpp:1161–1169`, `src/weapons.cpp:679,960`, `src/protocolgame.cpp:2256–2267,2849–2856` ↔ `internal/items/loadxml_attributes.go:336–342`, `internal/tools/names.go:40–47`, `internal/script/weapons.go:112–116,249–252`, `internal/protogame/client.go:185–204`, `internal/protogame/out.go:312–319`).",
		"`showattributes` uses nonzero int32 to enable the attributes branch without armor. Talisman 2161 shows +10% energy protection. The test verified narrowing reflection to i16 and comparing all 2049 positions. Uniform 10% chance with 25% reflection gives `small damage`, and 50% reflection for physical alone gives `mixed damage`. With differing chances, the description lists only entries where both values are nonzero. (`src/items.cpp:909–912,1196–1203,1287–1293`, `src/item.cpp:1123–1151,1216–1307` ↔ `internal/items/loadxml_attributes.go:375–391,233–258`, `internal/world/itemdesc.go:263–310,350–353`, `Test.*LookReflection`).",
		"`showcharges` tests for nonzero int32 and displays the instance's current subtype as the number of charges. The talisman 2161 test checked 200, 1, and 0, with singular wording only for 1. (`src/items.cpp:904–907`, `src/item.cpp:301–311,779–783,1432–1433` ↔ `internal/items/loadxml_attributes.go:384–409`, `internal/world/item.go:332–340`, `internal/world/itemdesc.go:280–286,383–389`).",
		"`showcount` defaults to true and tests for nonzero int32. It controls the default plural suffix and, for stacks larger than one, the count, plural, and weight sentence. Three pieces of meat 2666 show `meat` and `It weighs 39.00 oz.`. Three gold coins show `3 gold coins` and `They weigh 0.30 oz.`. (`src/items.cpp:55,592–595,1740–1746`, `src/item.cpp:1580–1620`, `src/item.h:190` ↔ `internal/items/loadxml_attributes.go:37–40,538–551`, `internal/items/types.go:235`, `internal/world/itemdesc.go:126–166,434–444`).",
		"`showduration` tests for nonzero int32. Look shows `brand-new` for wand 2162 without an instance duration attribute. When duration exists, it divides int32 milliseconds by 1000 and truncates. Up to 60 seconds shows less than one minute, 61 to 119 shows one minute, and 120 and above uses integer division by 60. (`src/items.cpp:894–897`, `src/item.cpp:1435–1449`, `src/item.h:469–476` ↔ `internal/items/loadxml_attributes.go:376–378`, `internal/world/item.go:413`, `internal/world/itemdesc.go:390–405`).",
		"`skillAxe`, `skillClub`, `skillDist`, `skillFist`, `skillShield`, and `skillSword` read signed int32 skill bonuses. Equipping applies the bonus, unequipping reverses it, and both send 0xA1. The effective level is `max(0, base + bonus)` and takes one byte in the packet. (`src/items.cpp:1002–1035`, `src/movement.cpp:1035–1053,1111–1129`, `src/player.cpp:615–621`, `src/protocolgame.cpp:2917–2934` ↔ `internal/items/loadxml_attributes.go:408–461`, `internal/world/equip.go:34–38,115–128,174–201`, `internal/protogame/out.go:180–187`).",
		"In the datapack, rings 2211, 2212, and 2210 add 4 to axe, club, and sword respectively, contributing to melee damage. Ring 2203 adds 5 to unarmed fist skill. Armor 2500 adds 3 to distance skill, used for damage and for hit chance without `hitChance`. Ring 6301 subtracts 10 from shielding, used when the shield determines defense. The Go test equipped and removed all six pieces from the original catalog and routed events to the native World handler. (`data/items/items.xml:2226,2289,2298,2307,3675,10345`, `data/movements/movements.xml:381–410,537–541`, `src/player.cpp:392–416,436–482`, `src/weapons.cpp:339,611,713,877` ↔ `internal/world/game_combat.go:382–387`, `internal/world/combat_defense.go:209–288`, `internal/world/weapon.go:372–407,495–500`).",
		"`slotType` resolves names case-insensitively and changes the slot mask and use slot, both uint16. `ammo` and `hand` affect only the use slot, and invalid names preserve both. The equipment query rejects boots 2195 in the head slot and bow 2456 with a shield in the other hand. It allows the bow when the hands are free. (`src/items.cpp:57–58,780–830`, `src/items.h:149`, `src/player.cpp:273–290,2668–2778`, `src/luascript.cpp:9811–9812` ↔ `internal/items/loadxml_attributes.go:339–373`, `internal/world/game_items.go:85–146`, `internal/world/weapon.go:70–88`, `internal/script/luaitems.go:341–342`).",
		"`speed` preserves signed int32. Equipping boots 2195 changes speed by +40 and boots 7457 by −12. Unequipping reverses the delta. Packet 0x8F to the direct client uses uint16 step speed. Look divides the bonus by two with truncation. Cast broadcasts for 0x8F use a separate flow. (`src/items.cpp:960–964`, `src/movement.cpp:1008–1014,1099–1105`, `src/item.cpp:1042–1052,1309–1319`, `src/game.cpp:4268–4282`, `src/player.h:882–886,1104–1114`, `src/protocolgame.cpp:2210–2223` ↔ `internal/items/loadxml_attributes.go:446–449`, `internal/world/equip.go:110–119`, `internal/world/condition.go:351–361`, `internal/world/game_combat.go:261–266`, `internal/world/itemdesc.go:193–196`, `internal/protogame/client.go:156–174`).",
		"`stopduration` tests for nonzero int32. Inactive item 2208 keeps its stored duration and cannot decay. When it becomes 2211 again, it uses the remaining duration. Without a stored duration, it receives the XML value of 1800 s converted to 1800000 ms. (`src/items.cpp:869–872`, `src/item.cpp:247–265,1659–1668` ↔ `internal/items/loadxml_attributes.go:356–359`, `internal/world/game_items.go:323–327`, `internal/world/item.go:415–431,538–547`).",
		"`suppressDrown` and `suppressDrunk` test for nonzero int32 and select bits 15 and 11. Equipping sets the bit, unequipping clears it, and both update the uint16 icon mask in 0xA2. Helmet 5461 suppresses drowning damage while equipped. Ring 2213 becomes 2215 when equipped and suppresses random movement direction and `Hicks!` speech until removed. (`src/items.cpp:1407–1411,1427–1431`, `src/movement.cpp:1011–1015,1102–1106`, `src/player.cpp:292–299,526–552`, `src/protocolgame.cpp:1965–1973`, `src/condition.cpp:1150–1161`, `src/creature.cpp:277–302,1497–1520` ↔ `internal/items/loadxml_combat.go:32,130`, `internal/items/loadxml_attributes.go:263–268`, `internal/world/equip.go:113–119`, `internal/world/creature_events.go:61–78`, `internal/world/condition.go:75–92`, `internal/world/condition_damage.go:194–207`, `internal/world/creature.go:266–284`, `internal/protogame/client.go:247–251`).",
		"`transformDeEquipTo` and `transformEquipTo` read int32 and store uint16 IDs. Equip transforms only after requirements are checked. Unequip transforms only on complete removal. Equipping ring 2169 and removing it to the ground follows 2169 → 2206 → 2169 in one instance. Equip starts decay on the transformation result. Unequip uses the old item, so a replacement of another class does not start decaying in that branch. With matching type and layer, the ID changes in place. A different type in the same layer takes the old index. Changing layers removes and reinserts the item with copied attributes. The references cover flags, replacement, and per-instance capacity. (`src/items.cpp:879–887`, `src/items.h:148`, `src/movement.cpp:968–995,1080–1092`, `src/game.cpp:1546–1584,2046–2157` ↔ `internal/items/loadxml_attributes.go:364–371`, `internal/world/equip.go:155–201`, `internal/world/game_move_item.go:229–261`, `internal/world/item_mutations.go:399–480`).",
		"`transformTo` reads int32 and stores the uint16 ID of the unoccupied bed form. When using an occupied bed, zero rejects the action and a nonzero value allows waking the occupant. On waking or lying down without a sex-specific form, it applies the ID only if the target is also a bed. The 1768/1769 → 1756/1757 cycle preserves both instances. Tests cover use, waking, and the save filter for fixed items. (`src/items.cpp:1724–1727`, `src/items.h:148`, `src/beds.cpp:133–139,162–172,198–216` ↔ `internal/items/loadxml_attributes.go:523–547`, `internal/world/house_beds.go:63–72,128–159`, `Test.*HouseBedSaveLoadAndRelog`).",
		"`type` resolves ten names case-insensitively. `container` also changes the group. The factory uses the group for containers and the type for depots, teleports, fields, doors, trash holders, mailboxes, and beds. Keys and runes keep a generic instance when no specialized branch applies. `getTileItemByType` validates the number before converting it to the enum and finds the first item of that type. Legacy OTBM remapping is separate. Tests cover the `canRemove` guard for special classes. (`src/items.cpp:530–560`, `src/items.h:45–59,116–129`, `src/item.cpp:45–87`, `src/luascript.cpp:4676–4768` ↔ `internal/items/loadxml_attributes.go:18–45`, `internal/items/types.go:29–44,257–268`, `internal/world/item.go:114–148,412–420`, `internal/script/luaapi_item_attributes.go:75–118`).",
		"Clones and instance replacement in `transformTo`: the factory and assignment retain a missing map. Go preserves nil and copies typed values to an independent map. The only explicit caller of the C++ direct copy constructor is `Item(const Item&)`, for which no use was found in the r3777 tree. Source inspection confirmed the ordinary flow. (`src/itemattributes.cpp:22–26`, `src/itemattributes.h:72–74,98–102`, `src/item.h:150`, `src/item.cpp:200–224` ↔ `internal/world/itemattr.go:104–114`, `internal/world/item.go:249–258`, `internal/world/game_items.go:365–366`, `TestAttributesCloneIsIndependent`).",
		"`walkStack` defaults to true and accepts nonzero int32. The ground under the target player controls whether another player can share the tile in a protection zone, in optional PvP with no war hostility and an attackable vocation, or below the protection level with an attackable vocation. The GM access limit still applies, with a separate ghost branch. In a protection zone, ground 415 allows entry and 416 rejects it. The client uses the inverse in the blocking byte. Non-player creatures inheriting walk-through behavior from their master follow separate rules. (`src/items.cpp:41,1729–1733`, `src/player.cpp:890–908`, `src/tile.cpp:590–622`, `src/protocolgame.cpp:1743,2892` ↔ `internal/items/loadxml_attributes.go:530–551`, `internal/items/types.go:232`, `internal/world/creature_state.go:167–195`, `internal/world/tile_creature.go:158–164`, `internal/protogame/client.go:150`, `internal/protogame/client_extra.go`).",
		"`weaponType` resolves eight names and the aliases `dist`, `rod`, and `ammo`. Without explicit registration, swords, clubs, axes, and fists use melee. Distance weapons without ammunition and ammunition itself use the ranged dispatcher. Shields and wands are excluded from defaults, and the wand uses its XML registration. Bows select registered compatible ammunition and keep the launcher's range. Evidence covers a sword, a bow with an arrow, and a wand. Weapon-specific speed and dual-wield timing follow separate rules. The test verified signed range. (`src/items.cpp:755–779`, `src/const.h:347–358`, `src/weapons.cpp:58–106`, `src/player.cpp:300–390` ↔ `internal/items/loadxml_attributes.go:145–189`, `internal/enums/enums_gen.go:316–329`, `internal/script/weapons.go:359–396`, `internal/world/weapon.go:100–171`).",
		"`weight` converts int32 hundredths of an ounce to float32 ounces. Stack weight multiplies in float32 before widening to float64. Backpacks sum child weights and inventories sum slots in float64. The capacity check uses a strict inequality against free capacity. The trade message pluralizes stackable items even with showcount=0. Recomputing backpack weight after undoing a merge is a separate case. (`src/items.cpp:587–590`, `src/item.cpp:769–774`, `src/container.cpp:128–130`, `src/player.cpp:554–565,2630–2646` ↔ `internal/items/loadxml_attributes.go:33–36`, `internal/world/item.go:551–563,597–614`, `internal/world/player.go:154–164`, `internal/world/game_items.go:66–80`).",
		"`worth` keeps i32 as the denomination key and u32 on the item type. Duplicate denominations require override. Stack value multiplies the count widened to u32 by the denomination, then converts back to i32. The sum uses u64. Removal uses i64, consumes stacks in ascending order of value, and makes change from the largest denominations down. Gold, platinum, and crystal are worth 1, 100, and 10000. The test pays 120 from 150 and retains 30. (`src/items.cpp:732–744`, `src/item.h:270`, `src/game.cpp:1909–2044` ↔ `internal/items/loadxml_attributes.go:126–135`, `internal/world/game_money.go:17–22,45–146`, `TestApiMoney`).",
		"`writeOnceItemId` narrows i32 to u16. After validating the window ID, byte count, range, and authorization, the server writes the text and applies a nonzero target ID. The test turns paper 1947 into 1954 and preserves the text. (`src/items.cpp:727–730`, `src/game.cpp:2821–2887` ↔ `internal/items/loadxml_attributes.go:123–143`, `internal/world/game_state.go:736–784`, `TestStateWriteItemSixSteps`).",
		"`writeable` accepts `writable`. A nonzero i32 enables reading and writing. Using letter 2597 opens window 0x96 with a 512-byte limit and stores the write reference. Scroll 2598 opens a read-only window and invalidates the previous reference. Writability also includes the immovable item in house saves. (`src/items.cpp:709–721`, `src/actions.cpp:564–579`, `src/item.h:274,283` ↔ `internal/items/loadxml_attributes.go:109–117`, `internal/world/game_state.go:720–733`, `internal/world/house_items.go:397–400`, `TestStateTextWindowOnUse`).",
		"`actions/action`: the 8.60 session confirmed nodes 50–53, including healing, effects, consumption, requirements, and a vial in the free slot. It also confirmed the second choice in node 49, 6558→7589 in the same stack with a red effect. (`data/actions/actions.xml:59–63`, `src/actions.cpp:672–694,774–849` ↔ `internal/boot.Test.*OriginalPotions860`, `internal/boot.Test.*DemonicBloodManaPotion860`).",
		"`actions/action`: the 8.60 session confirmed node 54. Antidote 8474 removes poison, emits a blue effect, and is consumed. The stock `potion.empty` error prevents delivery of 7636 and passes the same use to `default.lua`, which rejects it. Coverage is 55/330 distinct actions. (`data/actions/actions.xml:3,64`, `data/actions/scripts/liquids/antidote_potion.lua:12–30`, `src/actions.cpp:636–700` ↔ `internal/script/actions.go:365–391`, `internal/boot.Test.*OriginalAntidote860`).",
		"Mahrdis `areaEffect`: `redshimmer` in `mahrdis.xml:23` is a sibling of `<attack>` and has no effect under either loader. The physical attack keeps `NONE`. The fire attack reads `firearea` from its own node. (`src/monsters.cpp:822–850,1133–1148` ↔ `internal/datapack/monsters_monster.go:139–140,316–326`, `internal/datapack/monsters_spell.go:451–478`, `internal/world/monster_combat.go:236`).",
		"Wolf `elemetn`: only `<element>` enters the modifier map. `deathPercent=-5` in `wolf.xml:28` is omitted, and `icePercent=-5` on the preceding line reaches the damage calculation. (`src/monsters.cpp:1351–1385`, `src/monster.cpp:502–526` ↔ `internal/datapack/monsters_monster.go:176–181,481–504`, `internal/world/combat_defense.go:56–61,139–146`).",
		"For base and mod `loot/item`, the loader accepts `countmax` and `chance1`, ignores `chancemax` and `change`, and reads `inside` for container IDs. Bad Bug loads 3976 (10, 50000) and Training Monk loads bag 1987 with four child entries. On drop, r3777 compares with `<` after narrowing to uint16. Go compares `ceil(roll/rateLoot)` in float64. Both use the remainder of the same roll for the stack (`src/scriptmanager.cpp:221–247`, `src/monsters.cpp:89–110,137–188,1331–1349,1466–1554` ↔ `internal/script/scriptmanager.go:319–324`, `internal/boot/boot_extra.go:66–76`, `internal/datapack/monsters_monster.go:162–174`, `internal/datapack/monsters_loot.go:11–49,74–91`, `internal/world/monster_death.go:102–142`). Hunting stamina consumption and party announcement order are separate flows.",
		"`distance/vocation`, `melee/vocation`, and `wand/vocation`: all 94 original nodes (20, 58, and 16) were checked, covering 71 weapons. The map includes the direct promotion. `showInDescription=0` hides the name in Look while keeping the vocation eligible. Ammunition defers vocation checks to the registered launcher. The 8.60 sword scenario covers wrong-vocation rejection and level-based reduction. The bow session confirmed that bow 8857 rejects the wrong vocation without consuming arrow 7365, allows a Royal Paladin, and dispatches and consumes the arrow on success. The earth wand rejects level 6 and fires at level 7. The fire wand accepts the promoted base vocation. (`src/tools.cpp:1423–1506`, `src/weapons.cpp:236–258,309–319,684–697` ↔ `internal/script/weapons.go:197–208`, `internal/datapack/vocations.go:426–466`, `internal/world/weapon.go:209–253`).",
		"`wand[type]`: the 16 records pass the appropriate death (4), earth (3), energy (3), fire (3), or ice (3) enum to native combat. Wands bypass armor and shield blocking and take the projectile from ItemType. The earlier Vortex evidence covers energy. In seven scenarios, the 8.60 session measured HP, mana, and damage against the Orc for earth (15→18), ice (16→16), fire (16→16), and death (30→32). Those scenarios did not cover arrow damage amounts or projectile error branches. The attack filter reads `level` and `maglevel` as i32 and compares them as u32 after the range check. The component test covered equality, −1, and reduction from 100% to 50% or 25% with `wieldUnproperly`. The 8.60 session used the original datapack. (`src/weapons.cpp:188–199,230–231,309–319,367–385,934–978`, `src/weapons.h:84–85` ↔ `internal/script/weapons.go:106–132,154–164,193–195,213–218,251–252`, `internal/tools/names_gen.go:137–153`, `internal/world/weapon.go:235–253,275–284,448–458`).",
		"`movevent/vocation`: 260 nodes across 76 Equip records load the vocation and its direct promotion. `showInDescription=0` hides the name in Look while keeping access. Native Equip consults the map before changing the item. With the filter active in custom XML because of vocation, premium, or another positive requirement, r3777 converts `lvl=-1` or `maglv=-1` to uint32(4294967295) and rejects an ordinary player. Go uses the same u32 comparison and leaves the filter inactive when −1 is the only requirement. The component test verifies the Equip query and application, preserving the ID, speed, and packets on rejection. Evidence covers equality, promotion, wrong vocation, `IgnoreEquipCheck`, and transformation on success. Source review verified the premium trigger. (`src/tools.cpp:1446–1506`, `src/movement.cpp:223–227,856–892,968–1009` ↔ `internal/script/movement_xml.go:90–144`, `internal/script/movement_register.go:60–66`, `internal/script/movement_call.go:105–135`, `internal/datapack/vocations.go:426–466`, `internal/world/equip.go:16–25,179–208`, `internal/world.Test.*EquipRequirementsUnsignedWhenActive`).",
		"`conjure/vocation` (116 nodes / 42 records) and `instant/vocation` (189 / 55) both check vocation during execution. Native Conjure checks the map before creating the item. An instant spell that requires learning checks whether the spell was learned before checking the map. A vocation rejection sends cancellation and POFF. The 8.60 session covered rejection and acceptance by base vocation, including Strong Haste's cost and effect and transformation of the reagent into Wild Growth. Spellbook listing and NPC teaching are separate flows. (`src/spells.cpp:563–570,645–660,1021–1026,1456–1465,1477–1481,1621–1632` ↔ `internal/script/spells_xml.go:151,186–190,250–251`, `internal/script/spells_instant.go:68–141,130–143`, `internal/world/spell.go:82–127,455–460`).",
		"`rune/vocation`: six nodes for Holy Missile, Wild Growth, and Paralyze filter vocation on rune use and supply Look text. The promotion remains eligible and the XML hides its name. Player selection uses the rune rule and does not require learning. The 8.60 session confirmed that Wild Growth rejects and accepts by base vocation, reduces two charges to one, and produces a projectile and plant. Promotion and last-charge behavior were outside that session. (`src/spells.cpp:645–660,1643–1672,1809–1843`, `src/item.cpp:787–804` ↔ `internal/script/spells_xml.go:307–329`, `internal/script/spells_instant.go:153–158`, `internal/script/spells_checks.go:60–89`, `internal/world/spell.go:115–121,252–260`, `internal/world/itemdesc.go:326–338`).",
		"`mod/action`: highscore book 1981 registers a buffer. AIDs 150 and 158 invoke skills 0 and 8 and open the dialog. AIDs outside 150–158 store `_result=false`. A subsequent valid call still opens the dialog and inherits the false VM return, as in the original. The 8.60 session confirmed the rankings for AID 150 and an empty standard window after the buffer rejected AID 149. The item's name comes from the `mod/item` node. (`mods/highscorebook.xml:3–10`, `src/scriptmanager.cpp:290–301`, `src/actions.cpp:774–810` ↔ `internal/script/scriptmanager.go:371–380`, `internal/script/baseevents.go:225–242`, `internal/script/actions.go:281–292,338–359`, `internal/script/execute.go:49–64`).",
		"`mod/instant` and `mod/rune`: Apocalypse registers the words `exevo mas lux` and vocations 1/5. All six runes register distinct IDs, an active charge, magic level 20, extended range, and solid blocking. All seven scripts reached the combat dispatcher in a component test with a test host. The 8.60 session verified vocation rejection, a 900 mana deduction, and Apocalypse's immediate effects. Component tests cover rune dispatch. File ordering across mods is a separate check. (`mods/customspells.xml:4–15`, `src/scriptmanager.cpp:290–301`, `src/spells.cpp:115–171,1643–1672,1809–1843` ↔ `internal/script/scriptmanager.go:351–353,371–380`, `internal/script/baseevents.go:225–235`, `internal/script/spells_xml.go:342–377`, `internal/script/spells_instant.go:16–64`, `internal/script/spells_checks.go:63–87`).",
		"`mod/item`: startup installs `Handlers.Item` before loading mods. The node forwards its ID and attributes to `Catalog.ParseModItem`. `TestParseModItemHighscoreBook` and `TestModItemRenamesHighscoreBook` verify that item 1981 is named `highscore book` in the catalog with the original mod. (`mods/highscorebook.xml:10`, `src/scriptmanager.cpp:250–254`, `src/items.cpp:495–511` ↔ `internal/boot/startup_scripts.go:27–33`, `internal/boot/boot_extra.go`, `internal/script/scriptmanager.go:356–360`, `internal/items/moditem.go:28`).",
	)
	nerr := 0
	for _, g := range groups {
		for _, p := range sortedKeys(g.paths) {
			st := g.paths[p]
			as := sortedKeys(st.attrs)
			attrs := strings.Join(as, ", ")
			if len(as) > 24 {
				attrs = strings.Join(as[:24], ", ") + fmt.Sprintf(", … (+%d)", len(as)-24)
			}
			s.add(g.name+"|"+p, g.name, p, strconv.Itoa(st.count), strconv.Itoa(len(st.files)), attrs, st.first, xmlOwner(g.name))
		}
		nerr += len(g.errs)
		for _, e := range g.errs {
			s.Notes = append(s.Notes, "XML could not be fully parsed by encoding/xml: "+e)
		}
	}
	s.Notes = append([]string{"This section lists the elements. Entry counts by group appear in the XML families table."}, s.Notes...)
	return s, groups, nil
}

// xmlOwner returns Data unless the loader and use belong to another area.
// The Lua engine (internal/script) loads weapons.xml, and combat (internal/world) uses it.
func xmlOwner(group string) string {
	if o, ok := xmlOwners[group]; ok {
		return o
	}
	return "Data"
}

var xmlOwners = map[string]string{
	"data/weapons/weapons.xml": "World + Lua",
}
