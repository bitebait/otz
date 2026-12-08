// SPDX-License-Identifier: GPL-3.0-or-later

package items

import (
	"encoding/xml"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

const (
	refRoot  = "../../reference/3777"
	refItems = refRoot + "/data/items"
	refSrc   = refRoot + "/src"
)

func requireReference(t testing.TB) {
	t.Helper()
	if _, err := os.Stat(refRoot); os.IsNotExist(err) {
		t.Skip("reference/3777 is required for the original item fixtures and C++ sources")
	} else if err != nil {
		t.Fatal(err)
	}
}

func loadReal(t *testing.T) (*Catalog, []Warning) {
	t.Helper()
	requireReference(t)
	c, w, err := Load(filepath.Join(refItems, "items.otb"), filepath.Join(refItems, "items.xml"),
		Options{SkipItemsVersion: true, RandomizeTiles: true})
	if err != nil {
		t.Fatal(err)
	}
	return c, w
}

func BenchmarkLoadItemsXML(b *testing.B) {
	otbPath := filepath.Join(refItems, "items.otb")
	xmlPath := filepath.Join(refItems, "items.xml")
	requireReference(b)
	opt := Options{SkipItemsVersion: true, RandomizeTiles: true}
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		c := newCatalog(opt)
		l := &loader{c: c, st: c.cur.Load(), opt: opt, scratch: c.scratch}
		if err := l.loadFromOtb(otbPath); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		if err := l.loadFromXml(xmlPath); err != nil {
			b.Fatal(err)
		}
	}
}

func TestRealCounts(t *testing.T) {
	c, w := loadReal(t)
	if got := c.Version(); got != (Version{Major: 3, Minor: 20, Build: 20}) {
		t.Errorf("version = %+v", got)
	}
	if c.Count() != 12561+18 {
		t.Errorf("Count = %d, want %d", c.Count(), 12561+18)
	}
	groups := map[Group]int{}
	n := 0
	c.ForEach(func(it *ItemType) {
		if it.ID >= 100 {
			groups[it.Group]++
			n++
		}
	})

	if n != 12561 {
		t.Errorf("items with ID >= 100 = %d", n)
	}
	if len(w) != 0 {
		t.Errorf("unexpected warnings (%d): %v", len(w), w)
	}
	for _, id := range []int32{1, 2, 3, 99} {
		if c.Element(uint32(id)) != nil && c.Get(id).ID != uint16(id) {
			t.Errorf("id %d: %+v", id, c.Get(id).ID)
		}
	}
}

func TestSampleItems(t *testing.T) {
	c, _ := loadReal(t)
	allCombat := []enums.CombatType{enums.COMBAT_PHYSICALDAMAGE, enums.COMBAT_ENERGYDAMAGE, enums.COMBAT_EARTHDAMAGE,
		enums.COMBAT_FIREDAMAGE, enums.COMBAT_UNDEFINEDDAMAGE, enums.COMBAT_LIFEDRAIN, enums.COMBAT_MANADRAIN,
		enums.COMBAT_HEALING, enums.COMBAT_DROWNDAMAGE, enums.COMBAT_ICEDAMAGE, enums.COMBAT_HOLYDAMAGE, enums.COMBAT_DEATHDAMAGE}

	type exp struct {
		id     int32
		client uint16
		check  func(t *testing.T, it *ItemType)
	}
	handSlot := SlotpHand | SlotpAmmo
	tests := []exp{
		{2148, 3031, func(t *testing.T, it *ItemType) {
			eq(t, "name", it.Name, "gold coin")
			eq(t, "plural", it.PluralName, "gold coins")
			eq(t, "article", it.Article, "a")
			eq(t, "weight", it.Weight, float32(10)/100)
			eq(t, "worth", it.Worth, uint32(1))
			eq(t, "stackable", it.Stackable, true)
			eq(t, "pickupable", it.Pickupable, true)
			eq(t, "moveable", it.Moveable, true)
			eq(t, "money[1]", c.MoneyMap()[1], int32(2148))
		}},
		{2160, 3043, func(t *testing.T, it *ItemType) {
			eq(t, "worth", it.Worth, uint32(10000))
			eq(t, "money[10000]", c.MoneyMap()[10000], int32(2160))
		}},
		{2400, 3288, func(t *testing.T, it *ItemType) {
			eq(t, "desc", it.Description, "It is the Sword of Valor.")
			eq(t, "weight", it.Weight, float32(4200)/100)
			eq(t, "defense", it.Defense, int32(35))
			eq(t, "extradef", it.ExtraDefense, int32(3))
			eq(t, "attack", it.Attack, int32(48))
			eq(t, "weaponType", it.WeaponType, enums.WEAPON_SWORD)
			eq(t, "plural", it.PluralName, "magic swords")
			eq(t, "useable", it.Useable, true)
		}},
		{2463, 3357, func(t *testing.T, it *ItemType) {
			eq(t, "armor", it.Armor, int32(10))
			eq(t, "slotPosition", it.SlotPosition, handSlot|SlotpArmor)
			eq(t, "wieldPosition", it.WieldPosition, uint16(enums.SLOT_ARMOR))
			eq(t, "weight", it.Weight, float32(120))
		}},
		{1987, 2853, func(t *testing.T, it *ItemType) {
			eq(t, "group", it.Group, GroupContainer)
			eq(t, "type", it.Type, TypeContainer)
			eq(t, "isContainer", it.IsContainer(), true)
			eq(t, "maxItems", it.MaxItems, uint16(8))
			eq(t, "slotPosition", it.SlotPosition, handSlot|SlotpBackpack)
			eq(t, "wieldPosition", it.WieldPosition, uint16(enums.SLOT_BACKPACK))
		}},
		{1488, 2119, func(t *testing.T, it *ItemType) {
			eq(t, "group", it.Group, GroupMagicField)
			eq(t, "type", it.Type, TypeMagicField)
			eq(t, "replaceable", it.Replaceable, false)
			eq(t, "combat", it.CombatType, enums.COMBAT_FIREDAMAGE)
			eq(t, "blockPathFind", it.BlockPathFind, true)
			eq(t, "light", [2]int32{it.LightLevel, it.LightColor}, [2]int32{5, 206})
			if it.Condition == nil {
				t.Fatal("missing condition")
			}
			eq(t, "cond.type", it.Condition.Type, enums.ConditionFire)
			eq(t, "cond.len", len(it.Condition.Damages), 7)
			eq(t, "cond.d0", it.Condition.Damages[0], DamageInterval{Interval: 10000, Value: -10})
			eq(t, "cond.ticks", it.Condition.Ticks, int32(70000))
			eq(t, "cond.force", it.Condition.ForceUpdate, true)
		}},
		{2268, 3155, func(t *testing.T, it *ItemType) {
			eq(t, "type", it.Type, TypeRune)
			eq(t, "isRune", it.IsRune(), true)
			eq(t, "runeSpellName", it.RuneSpellName, "adori gran mort")
			eq(t, "weight", it.Weight, float32(70)/100)
		}},
		{2456, 3350, func(t *testing.T, it *ItemType) {
			eq(t, "weaponType", it.WeaponType, enums.WEAPON_DIST)
			eq(t, "slotPosition", it.SlotPosition, handSlot|SlotpTwoHand)
			eq(t, "wieldPosition", it.WieldPosition, uint16(enums.SLOT_TWO_HAND))
			eq(t, "ammoType", it.AmmoType, enums.AMMO_ARROW)
			eq(t, "range", it.ShootRange, uint32(6))
		}},
		{2544, 3447, func(t *testing.T, it *ItemType) {
			eq(t, "attack", it.Attack, int32(25))
			eq(t, "maxHitChance", it.MaxHitChance, int32(90))
			eq(t, "weaponType", it.WeaponType, enums.WEAPON_AMMO)
			eq(t, "ammoType", it.AmmoType, enums.AMMO_ARROW)
			eq(t, "shootType", it.ShootType, enums.SHOOT_EFFECT_ARROW)
			eq(t, "ammoAction", it.AmmoAction, enums.AMMOACTION_REMOVECOUNT)
			eq(t, "wieldPosition", it.WieldPosition, uint16(enums.SLOT_AMMO))
			eq(t, "slotPosition", it.SlotPosition, handSlot)
			eq(t, "plural", it.PluralName, "arrows")
			eq(t, "hitChance default", it.HitChance, int32(-1))
		}},
		{1754, 2487, func(t *testing.T, it *ItemType) {
			eq(t, "type", it.Type, TypeBed)
			eq(t, "partnerDir", it.BedPartnerDir, position.SOUTH)
			eq(t, "male", it.TransformUseTo[SexMale], uint16(1762))
			eq(t, "female", it.TransformUseTo[SexFemale], uint16(7778))
			eq(t, "1762.free", c.Get(1762).TransformToFree, uint16(1754))
			eq(t, "7778.free", c.Get(7778).TransformToFree, uint16(1754))
		}},
		{2164, 0, func(t *testing.T, it *ItemType) {
			eq(t, "charges", it.Charges, uint32(20))
			eq(t, "showCharges", it.ShowCharges, true)
			eq(t, "slot", it.SlotPosition, handSlot|SlotpRing)
			eq(t, "wield", it.WieldPosition, uint16(enums.SLOT_RING))
			for _, cb := range allCombat {
				if got := it.Abilities.Absorb(cb); got != 20 {
					t.Errorf("absorb[%d] = %d", cb, got)
				}
			}
			eq(t, "reflect", it.Abilities.Reflect(enums.REFLECT_PERCENT, enums.COMBAT_FIREDAMAGE), int16(0))
		}},
		{2173, 0, func(t *testing.T, it *ItemType) {
			eq(t, "preventDrop", it.Abilities.PreventDrop, true)
			eq(t, "charges", it.Charges, uint32(1))
			eq(t, "slot", it.SlotPosition, handSlot|SlotpNecklace)
		}},
	}
	for _, e := range tests {
		it := c.Get(e.id)
		if it.ID != uint16(e.id) {
			t.Errorf("ID %d: Get returned ID %d", e.id, it.ID)
			continue
		}
		if e.client != 0 {
			eq(t, "client", it.ClientID, e.client)
		}
		t.Run(it.Name, func(t *testing.T) { e.check(t, it) })
	}
}

func eq[T comparable](t *testing.T, what string, got, want T) {
	t.Helper()
	if got != want {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

func TestGetNeverNil(t *testing.T) {
	c, _ := loadReal(t)
	for _, id := range []int32{-1, 0, 50, 99, 20000, 65535, 1 << 30} {
		it := c.Get(id)
		if it == nil {
			t.Fatalf("Get(%d) = nil", id)
		}
	}
	e := c.Get(60000)
	if e.ID != 0 || e.ClientID != 100 || e.MaxItems != 8 || !e.Moveable || !e.ShowCount || e.DecayTo != -1 ||
		e.ShootRange != 1 || e.HitChance != -1 || e.SlotPosition != 0x230 || e.WieldPosition != 12 {
		t.Errorf("empty type: %+v", e)
	}
}

func TestLookups(t *testing.T) {
	c, _ := loadReal(t)

	linearClient := func(client int32) int32 {
		for i := uint32(100); c.Element(i) != nil; i++ {
			if int32(c.Element(i).ClientID) == client {
				return int32(i)
			}
		}
		return 0
	}
	linearName := func(name string) int32 {
		if name == "" {
			return -1
		}
		for i := uint32(100); c.Element(i) != nil; i++ {
			if strings.EqualFold(c.Element(i).Name, name) {
				return int32(i)
			}
		}
		return -1
	}
	for _, cl := range []int32{3031, 3043, 3288, 2119, 100, 1, 99999} {
		if got := int32(c.ByClientID(cl).ID); got != linearClient(cl) {
			t.Errorf("ByClientID(%d) = %d, linear %d", cl, got, linearClient(cl))
		}
	}
	for _, n := range []string{"gold coin", "Gold Coin", "MAGIC SWORD", "bag", "missing item", ""} {
		if got := c.IDByName(n); got != linearName(n) || (n == "" && got != -1) {
			t.Errorf("IDByName(%q) = %d, linear %d", n, got, linearName(n))
		}
	}
	if it, ok := c.ByName("plate armor"); !ok || it.ID != 2463 {
		t.Errorf("ByName(plate armor) = %v %v", it.ID, ok)
	}
}

func TestKeysCoveredBySource(t *testing.T) {
	requireReference(t)
	src, err := os.ReadFile(filepath.Join(refSrc, "items.cpp"))
	if err != nil {
		t.Fatal(err)
	}
	known := map[string]bool{}
	for _, m := range regexp.MustCompile(`tmpStrValue == "([a-z0-9\-]+)"`).FindAllStringSubmatch(string(src), -1) {
		known[m[1]] = true
	}
	data, err := os.ReadFile(filepath.Join(refItems, "items.xml"))
	if err != nil {
		t.Fatal(err)
	}
	used := map[string]bool{}
	for _, m := range regexp.MustCompile(`key="([^"]+)"`).FindAllStringSubmatch(string(data), -1) {
		used[strings.ToLower(m[1])] = true
	}
	for k := range used {
		if !known[k] {
			t.Errorf("items.xml key %q is missing from items.cpp", k)
		}
	}

	var sb strings.Builder
	sb.WriteString(`<items>`)
	families := []string{"absorbpercent", "reflectpercent", "reflectchance"}
	suffixes := []string{"all", "elements", "magic", "energy", "fire", "poison", "earth", "ice", "holy", "death", "lifedrain", "manadrain", "drown", "physical", "healing", "undefined"}
	for _, f := range families {
		for _, s := range suffixes {
			if known[f+s] {
				sb.WriteString(`<attribute key="` + f + s + `" value="1"/>`)
			} else {
				t.Errorf("suffix %s%s is missing from the source", f, s)
			}
		}
	}

	for k := range known {
		for _, f := range families {
			if strings.HasPrefix(k, f) && !knownCombatSuffix(strings.TrimPrefix(k, f)) {
				t.Errorf("unhandled source key %q", k)
			}
		}
	}
	for k := range known {
		if strings.HasPrefix(k, "suppress") {
			if _, ok := suppressKeys[k]; !ok {
				t.Errorf("unhandled source key %q", k)
			}
		}
		if strings.HasPrefix(k, "element") {
			if _, ok := elementKeys[k]; !ok {
				t.Errorf("unhandled source key %q", k)
			}
		}
	}
	for k := range suppressKeys {
		if !known[k] {
			t.Errorf("suppress %q is missing from the source", k)
		}
	}
	for k := range elementKeys {
		if !known[k] {
			t.Errorf("element %q is missing from the source", k)
		}
	}
}

func TestConstantsMatchSource(t *testing.T) {
	requireReference(t)
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(refSrc, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	cond := read("condition.h")
	for name, want := range map[string]int32{
		"POISON": enums.ConditionPoison, "FIRE": enums.ConditionFire, "ENERGY": enums.ConditionEnergy, "PHYSICAL": enums.ConditionPhysical,
		"HASTE": enums.ConditionHaste, "PARALYZE": enums.ConditionParalyze, "OUTFIT": enums.ConditionOutfit, "INVISIBLE": enums.ConditionInvisible,
		"LIGHT": enums.ConditionLight, "MANASHIELD": enums.ConditionManaShield, "INFIGHT": enums.ConditionInFight, "DRUNK": enums.ConditionDrunk,
		"EXHAUST": enums.ConditionExhaust, "REGENERATION": enums.ConditionRegeneration, "SOUL": enums.ConditionSoul, "DROWN": enums.ConditionDrown,
		"MUTED": enums.ConditionMuted, "ATTRIBUTES": enums.ConditionAttributes, "FREEZING": enums.ConditionFreezing, "DAZZLED": enums.ConditionDazzled,
		"CURSED": enums.ConditionCursed, "PACIFIED": enums.ConditionPacified, "GAMEMASTER": enums.ConditionGamemaster, "HUNTING": enums.ConditionHunting,
	} {
		m := regexp.MustCompile(`CONDITION_` + name + `\s*=\s*1 << (\d+)`).FindStringSubmatch(cond)
		if m == nil {
			t.Errorf("CONDITION_%s not found", name)
			continue
		}
		n, _ := strconv.Atoi(m[1])
		if int32(1)<<n != want {
			t.Errorf("CONDITION_%s = 1<<%d, got %d", name, n, want)
		}
	}
	slots := read("creature.h")
	for name, want := range map[string]uint16{
		"NECKLACE": uint16(enums.SLOT_NECKLACE), "BACKPACK": uint16(enums.SLOT_BACKPACK), "ARMOR": uint16(enums.SLOT_ARMOR), "RIGHT": uint16(enums.SLOT_RIGHT), "LEFT": uint16(enums.SLOT_LEFT),
		"LEGS": uint16(enums.SLOT_LEGS), "FEET": uint16(enums.SLOT_FEET), "RING": uint16(enums.SLOT_RING), "AMMO": uint16(enums.SLOT_AMMO), "DEPOT": uint16(enums.SLOT_DEPOT), "HAND": uint16(enums.SLOT_HAND),
	} {
		m := regexp.MustCompile(`SLOT_` + name + `\s*=\s*(\d+)`).FindStringSubmatch(slots)
		if m == nil {
			t.Errorf("SLOT_%s not found", name)
			continue
		}
		if n, _ := strconv.Atoi(m[1]); uint16(n) != want {
			t.Errorf("SLOT_%s = %d, got %d", name, n, want)
		}
	}
	hdr := read("items.h")
	for name, want := range map[string]uint16{
		"HEAD": SlotpHead, "NECKLACE": SlotpNecklace, "BACKPACK": SlotpBackpack, "ARMOR": SlotpArmor, "RIGHT": SlotpRight,
		"LEFT": SlotpLeft, "LEGS": SlotpLegs, "FEET": SlotpFeet, "RING": SlotpRing, "AMMO": SlotpAmmo, "DEPOT": SlotpDepot,
		"TWO_HAND": SlotpTwoHand,
	} {
		m := regexp.MustCompile(`SLOTP_` + name + `\s+1 << (\d+)`).FindStringSubmatch(hdr)
		if m == nil {
			t.Errorf("SLOTP_%s not found", name)
			continue
		}
		if n, _ := strconv.Atoi(m[1]); uint16(1)<<n != want {
			t.Errorf("SLOTP_%s = 1<<%d, got %d", name, n, want)
		}
	}
	loader := read("itemloader.h")
	for name, want := range map[string]uint32{
		"BLOCK_SOLID": flagBlockSolid, "BLOCK_PROJECTILE": flagBlockProjectile, "BLOCK_PATHFIND": flagBlockPathfind,
		"HAS_HEIGHT": flagHasHeight, "USEABLE": flagUseable, "PICKUPABLE": flagPickupable, "MOVEABLE": flagMoveable,
		"STACKABLE": flagStackable, "ALWAYSONTOP": flagAlwaysOnTop, "READABLE": flagReadable, "ROTABLE": flagRotable,
		"HANGABLE": flagHangable, "VERTICAL": flagVertical, "HORIZONTAL": flagHorizontal, "ALLOWDISTREAD": flagAllowDistRead,
		"LOOKTHROUGH": flagLookThrough,
	} {
		m := regexp.MustCompile(`FLAG_` + name + `\s*=\s*1 << (\d+)`).FindStringSubmatch(loader)
		if m == nil {
			t.Errorf("FLAG_%s not found", name)
			continue
		}
		if n, _ := strconv.Atoi(m[1]); uint32(1)<<n != want {
			t.Errorf("FLAG_%s = 1<<%d, got %d", name, n, want)
		}
	}

	order := []string{"SERVERID", "CLIENTID", "NAME", "DESCR", "SPEED", "SLOT", "MAXITEMS", "WEIGHT", "WEAPON", "AMU", "ARMOR",
		"MAGLEVEL", "MAGFIELDTYPE", "WRITEABLE", "ROTATETO", "DECAY", "SPRITEHASH", "MINIMAPCOLOR", "07", "08", "LIGHT",
		"DECAY2", "WEAPON2", "AMU2", "ARMOR2", "WRITEABLE2", "LIGHT2", "TOPORDER", "WRITEABLE3"}
	pos := func(n string) int {
		for i, o := range order {
			if o == n {
				return 0x10 + i
			}
		}
		return -1
	}
	if pos("SERVERID") != attrServerID || pos("CLIENTID") != attrClientID || pos("SPEED") != attrSpeed ||
		pos("LIGHT2") != attrLight2 || pos("TOPORDER") != attrTopOrder {
		t.Error("Attribute constants differ from the enum order")
	}
	enumBody := loader[strings.Index(loader, "enum itemattrib_t"):]
	enumBody = enumBody[:strings.Index(enumBody, "};")]
	idx := 0
	for _, line := range strings.Split(enumBody, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "ITEM_ATTR_") || strings.HasPrefix(line, "ITEM_ATTR_FIRST") || strings.HasPrefix(line, "ITEM_ATTR_LAST") {
			continue
		}
		name := strings.TrimSuffix(strings.TrimPrefix(strings.Split(line, " ")[0], "ITEM_ATTR_"), ",")
		if strings.Contains(line, "= ITEM_ATTR_FIRST") {
			name = "SERVERID"
		}
		if order[idx] != name {
			t.Errorf("itemattrib_t order: position %d = %s, want %s", idx, name, order[idx])
		}
		idx++
	}
	if idx != len(order) {
		t.Errorf("itemattrib_t has %d attributes, want %d", idx, len(order))
	}
}

func TestSimpleNumericAttributesAgainstOracle(t *testing.T) {
	c, _ := loadReal(t)
	data, err := os.ReadFile(filepath.Join(refItems, "items.xml"))
	if err != nil {
		t.Fatal(err)
	}
	type attr struct {
		Key   string `xml:"key,attr"`
		Value string `xml:"value,attr"`
	}
	type item struct {
		ID     string `xml:"id,attr"`
		Attrs  []attr `xml:"attribute"`
		Name   string `xml:"name,attr"`
		Plural string `xml:"plural,attr"`
	}
	var doc struct {
		Items []item `xml:"item"`
	}
	if err := xml.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	clamp := func(lo, hi, v int32) int32 { return max(lo, min(hi, v)) }
	type rule struct {
		keys []string
		get  func(*ItemType) int64
		conv func(int32) int64
	}
	id := func(v int32) int64 { return int64(v) }
	rules := []rule{
		{[]string{"armor"}, func(i *ItemType) int64 { return int64(i.Armor) }, id},
		{[]string{"defense"}, func(i *ItemType) int64 { return int64(i.Defense) }, id},
		{[]string{"extradefense", "extradef"}, func(i *ItemType) int64 { return int64(i.ExtraDefense) }, id},
		{[]string{"attack"}, func(i *ItemType) int64 { return int64(i.Attack) }, id},
		{[]string{"extraattack", "extraatk"}, func(i *ItemType) int64 { return int64(i.ExtraAttack) }, id},
		{[]string{"attackspeed"}, func(i *ItemType) int64 { return int64(i.AttackSpeed) }, id},
		{[]string{"rotateto"}, func(i *ItemType) int64 { return int64(i.RotateTo) }, id},
		{[]string{"containersize"}, func(i *ItemType) int64 { return int64(i.MaxItems) }, func(v int32) int64 { return int64(uint16(v)) }},
		{[]string{"maxtextlen", "maxtextlength"}, func(i *ItemType) int64 { return int64(i.MaxTextLen) }, func(v int32) int64 { return int64(uint16(v)) }},
		{[]string{"writeonceitemid"}, func(i *ItemType) int64 { return int64(i.WriteOnceItemID) }, func(v int32) int64 { return int64(uint16(v)) }},
		{[]string{"range"}, func(i *ItemType) int64 { return int64(i.ShootRange) }, func(v int32) int64 { return int64(uint32(v)) }},
		{[]string{"decayto"}, func(i *ItemType) int64 { return int64(i.DecayTo) }, id},
		{[]string{"duration"}, func(i *ItemType) int64 { return int64(i.DecayTime) }, func(v int32) int64 { return int64(max(0, v)) }},
		{[]string{"charges"}, func(i *ItemType) int64 { return int64(i.Charges) }, func(v int32) int64 { return int64(uint32(v)) }},
		{[]string{"leveldoor"}, func(i *ItemType) int64 { return int64(i.LevelDoor) }, func(v int32) int64 { return int64(uint32(v)) }},
		{[]string{"breakchance"}, func(i *ItemType) int64 { return int64(i.BreakChance) }, func(v int32) int64 { return int64(clamp(0, 100, v)) }},
		{[]string{"hitchance"}, func(i *ItemType) int64 { return int64(i.HitChance) }, func(v int32) int64 { return int64(clamp(-100, 100, v)) }},
		{[]string{"maxhitchance"}, func(i *ItemType) int64 { return int64(i.MaxHitChance) }, func(v int32) int64 { return int64(clamp(0, 100, v)) }},
		{[]string{"speed"}, func(i *ItemType) int64 { return int64(i.Abilities.Speed) }, id},
		{[]string{"healthgain"}, func(i *ItemType) int64 { return int64(i.Abilities.HealthGain) }, id},
		{[]string{"healthticks"}, func(i *ItemType) int64 { return int64(i.Abilities.HealthTicks) }, id},
		{[]string{"managain"}, func(i *ItemType) int64 { return int64(i.Abilities.ManaGain) }, id},
		{[]string{"manaticks"}, func(i *ItemType) int64 { return int64(i.Abilities.ManaTicks) }, id},
		{[]string{"skillsword"}, func(i *ItemType) int64 { return int64(i.Abilities.Skills[enums.SKILL_SWORD]) }, id},
		{[]string{"skillshield"}, func(i *ItemType) int64 { return int64(i.Abilities.Skills[enums.SKILL_SHIELD]) }, id},
		{[]string{"maxhealthpoints", "maxhitpoints"}, func(i *ItemType) int64 { return int64(i.Abilities.Stats[enums.STAT_MAXHEALTH]) }, id},
		{[]string{"maxmanapoints"}, func(i *ItemType) int64 { return int64(i.Abilities.Stats[enums.STAT_MAXMANA]) }, id},
		{[]string{"magiclevelpoints", "magicpoints"}, func(i *ItemType) int64 { return int64(i.Abilities.Stats[enums.STAT_MAGICLEVEL]) }, id},
	}
	checked := 0
	for _, it := range doc.Items {
		if it.ID == "" {
			continue
		}
		idv, _ := strconv.Atoi(it.ID)
		if idv > 20000 {
			idv -= 20000
		}
		got := c.Get(int32(idv))
		for _, r := range rules {
			var want int64
			found := false
			for _, a := range it.Attrs {
				for _, k := range r.keys {
					if strings.EqualFold(a.Key, k) {
						if v, ok := atoiOK(a.Value); ok {
							want, found = r.conv(v), true
						}
					}
				}
			}
			if !found {
				continue
			}
			checked++
			if g := r.get(got); g != want {
				t.Errorf("item %d %s: %d, want %d", idv, r.keys[0], g, want)
			}
		}
	}
	if checked < 2000 {
		t.Errorf("checked only %d attributes", checked)
	}
	t.Logf("checked %d numeric attributes against the oracle", checked)
}

func atoiOK(s string) (int32, bool) {
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, false
	}
	return int32(n), true
}

func TestGenerateDamageList(t *testing.T) {
	l := GenerateDamageList(-100, 5)
	prefix := []int32{5, 5, 5, 5, 4, 4, 4, 4, 4, 3, 3, 3, 3, 3, 3, 3}
	for i, v := range prefix {
		if i >= len(l) || l[i] != v {
			t.Fatalf("list = %v", l)
		}
	}
	var sum int32
	for i, v := range l {
		sum += v
		if i > 0 && v > l[i-1] {
			t.Fatalf("list is not sorted in descending order: %v", l)
		}
	}
	if sum < 98 || sum > 102 {
		t.Errorf("sum = %d, want about 100 (%v)", sum, l)
	}
}

func TestPoisonFieldWithStart(t *testing.T) {
	c, _ := loadReal(t)
	it := c.Get(1490)
	if it.Condition == nil || it.Condition.Type != enums.ConditionPoison || it.CombatType != enums.COMBAT_EARTHDAMAGE {
		t.Fatalf("poison field: %+v", it.Condition)
	}
	want := GenerateDamageList(-100, 5)
	if len(it.Condition.Damages) != len(want) {
		t.Fatalf("damage entries = %d, want %d", len(it.Condition.Damages), len(want))
	}
	for i, d := range it.Condition.Damages {
		if d.Interval != 5000 || d.Value != -want[i] {
			t.Fatalf("damage entry %d = %+v", i, d)
		}
	}
	if it.Condition.Ticks != 5000*int32(len(want)) || !it.Condition.ForceUpdate {
		t.Errorf("ticks/force = %d/%v", it.Condition.Ticks, it.Condition.ForceUpdate)
	}
}

func writeFile(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func otbFile(major, minor uint32, nodes [][3]uint16) []byte {
	esc := func(b []byte) []byte {
		var o []byte
		for _, c := range b {
			if c == 0xFD || c == 0xFE || c == 0xFF {
				o = append(o, 0xFD)
			}
			o = append(o, c)
		}
		return o
	}
	le32 := func(v uint32) []byte { return []byte{byte(v), byte(v >> 8), byte(v >> 16), byte(v >> 24)} }
	le16 := func(v uint16) []byte { return []byte{byte(v), byte(v >> 8)} }
	b := []byte{0, 0, 0, 0, 0xFE, 0}
	root := append(le32(0), 0x01, 140, 0)
	root = append(root, le32(major)...)
	root = append(root, le32(minor)...)
	root = append(root, le32(1)...)
	root = append(root, make([]byte, 128)...)
	b = append(b, esc(root)...)
	for _, n := range nodes {
		b = append(b, 0xFE, byte(n[0]))
		p := le32(1 << 6)
		p = append(p, 0x10, 2, 0)
		p = append(p, le16(n[1])...)
		p = append(p, 0x11, 2, 0)
		p = append(p, le16(n[2])...)
		b = append(b, esc(p)...)
		b = append(b, 0xFF)
	}
	return append(b, 0xFF)
}

const minimalXML = `<?xml version="1.0"?><items><item id="100" name="thing"/></items>`
const minimalRand = `<randomization><config defaultChance="50"/></randomization>`

func writeItemXMLWithDefaults(t *testing.T, dir, body string) string {
	t.Helper()
	writeFile(t, dir, "randomization.xml", []byte(minimalRand))
	return writeFile(t, dir, "items.xml", []byte(body))
}

func TestOTBVersionChecks(t *testing.T) {
	dir := t.TempDir()
	xmlP := writeItemXMLWithDefaults(t, dir, minimalXML)
	nodes := [][3]uint16{{0, 100, 5000}}
	cases := []struct {
		name         string
		major, minor uint32
		skip         bool
		wantErr      string
		wantWarn     string
	}{
		{"older version", 2, 20, true, "Old version detected", ""},
		{"newer version", 4, 20, true, "New version detected", ""},
		{"wrong client version", 3, 19, false, "Another (client) version of items.otb is required.", ""},
		{"wrong client version with checks skipped", 3, 19, true, "", ""},
		{"generic", 0xFFFFFFFF, 3, false, "", "items.otb using generic client version."},
		{"860", 3, 20, false, "", ""},
	}
	for _, c := range cases {
		p := writeFile(t, dir, "items.otb", otbFile(c.major, c.minor, nodes))
		cat, warns, err := Load(p, xmlP, Options{SkipItemsVersion: c.skip})
		if c.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Errorf("%s: err = %v", c.name, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if c.wantWarn != "" && (len(warns) == 0 || !strings.Contains(warns[0].Msg, c.wantWarn)) {
			t.Errorf("%s: warnings = %v", c.name, warns)
		}
		if cat.Get(100).ClientID != 5000 || cat.Get(100).Name != "thing" || cat.Get(100).PluralName != "things" {
			t.Errorf("%s: item 100 = %+v", c.name, cat.Get(100))
		}
	}
}

func TestOTBBadGroupAndGapFill(t *testing.T) {
	dir := t.TempDir()
	xmlP := writeItemXMLWithDefaults(t, dir, minimalXML)

	p := writeFile(t, dir, "items.otb", otbFile(3, 20, [][3]uint16{{3, 100, 1}}))
	_, _, err := Load(p, xmlP, Options{})
	var fe *FormatError
	if err == nil || !errors.As(err, &fe) || !strings.Contains(fe.Reason, "unknown item group 3") || fe.Offset <= 0 {
		t.Errorf("invalid group: %v", err)
	}

	p = writeFile(t, dir, "items.otb", otbFile(3, 20, [][3]uint16{{0, 100, 1}, {0, 103, 4}}))
	c, _, err := Load(p, xmlP, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if c.Get(101).ID != 102 || c.Get(101) != c.Get(102) || c.Get(103).ClientID != 4 || c.Count() != 2 {
		t.Errorf("gaps: %+v count=%d", c.Get(101), c.Count())
	}

	p = writeFile(t, dir, "items.otb", otbFile(3, 20, [][3]uint16{{0, 105, 1}, {0, 103, 4}}))
	if _, _, err = Load(p, xmlP, Options{}); err == nil || !strings.Contains(err.Error(), "out of order") {
		t.Errorf("order: %v", err)
	}

	if _, _, err = Load(filepath.Join(dir, "x.otb"), xmlP, Options{}); err == nil {
		t.Error("Loading a nonexistent OTB file should fail")
	}
}

func TestItemXMLStringEncoding(t *testing.T) {
	dir := t.TempDir()
	otbPath := writeFile(t, dir, "items.otb", otbFile(3, 20, [][3]uint16{{0, 100, 1}}))
	xmlPath := writeItemXMLWithDefaults(t, dir, `<items>
		<item id="100" name="café" article="a" plural="">
			<attribute key="Description" value="Preço €"/>
		</item>
	</items>`)
	catalog, warnings, err := Load(otbPath, xmlPath, Options{})
	if err != nil || len(warnings) != 0 {
		t.Fatalf("Load: %v, warnings: %v", err, warnings)
	}
	item := catalog.Get(100)
	eq(t, "Latin-1 name", item.Name, "caf\xe9")
	eq(t, "ASCII article", item.Article, "a")
	eq(t, "description outside Latin-1", item.Description, "Preço €")
}

func TestXMLWarnings(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "randomization.xml", []byte(`<randomization>
		<config defaultChance="150"/>
		<palette itemid="100" randomize="9;5"/>
		<palette itemid="100" randomize="1;2" chance="200"/>
		<palette itemid="100" randomize="1;2"/>
	</randomization>`))
	xmlP := writeFile(t, dir, "items.xml", []byte(`<items>
		<item id="100" name="a"/>
		<item id="100" name="b"/>
		<item id="100" name="c" override="true"/>
		<item id="101"><attribute key="type" value="nope"/><attribute key="bogus" value="1"/>
		  <attribute key="corpsetype" value="x"/><attribute key="fluidsource" value="x"/><attribute key="weapontype" value="x"/>
		  <attribute key="slottype" value="x"/><attribute key="ammotype" value="x"/><attribute key="shoottype" value="x"/>
		  <attribute key="effect" value="x"/><attribute key="ammoaction" value="x"/><attribute key="field" value="x"/>
		  <attribute key="transformto" value="102"/></item>
		<item fromid="1" toid="a"/>
		<item name="noid"/>
		<item fromid="5;6" toid="7"/>
		<item id="100"><attribute key="worth" value="5"/></item>
		<item id="101"><attribute key="worth" value="5"/></item>
	</items>`))
	otbP := writeFile(t, dir, "items.otb", otbFile(3, 20, [][3]uint16{{0, 100, 1}, {0, 101, 2}}))
	_, w, err := Load(otbP, xmlP, Options{})
	if err != nil {
		t.Fatal(err)
	}
	const lx = "[Warning - Items::loadFromXml] "
	want := []string{
		lx + "Duplicate registered item with id 100",
		lx + "Unknown type nope",
		lx + "Unknown key value bogus",
		lx + "Unknown corpseType x",
		lx + "Unknown fluidSource x",
		lx + "Unknown weaponType x",
		lx + "Unknown slotType x",
		lx + "Unknown ammoType x",
		lx + "Unknown shootType x",
		lx + "Unknown effect x",
		lx + "Unknown ammoAction x",
		lx + "Unknown field value x",
		lx + "Malformed entry (from: \"1\", to: \"a\")",
		lx + "No itemid found",
		lx + "Malformed entry (from: \"5;6\", to: \"7\")",
		lx + "Duplicate registered item with id 100",
		lx + "Duplicated money item 101 with worth 5!",
		lx + "Item 101 is not set as a bed-type.",
		lx + "Randomize chance cannot be higher than 100.",
		lx + "Randomize min cannot be higher than max.",
		"[Warning: Items::loadRandomization] Randomize chance cannot be higher than 100.",
		"[Warning - Items::parseRandomizationBlock] Duplicated item with id: 100",
		"[Warning - Items::parseRandomizationBlock] Duplicated item with id: 100",
	}
	var got []string
	for _, x := range w {
		got = append(got, x.Msg)
	}
	if len(got) != len(want) {
		t.Fatalf("warnings (%d):\n%s\nwant (%d):\n%s", len(got), strings.Join(got, "\n"), len(want), strings.Join(want, "\n"))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("warning %d:\n  %q\nwant\n  %q", i, got[i], want[i])
		}
	}
}

func TestXMLErrors(t *testing.T) {
	cases := []struct {
		name, items, randomization string
		wantWarn, wantErr          string
	}{
		{"malformed items", "<items>\n<item id=\"100\"\n</items>", minimalRand, "Cannot load items file.", "Line"},
		{"wrong items root", "<itemz/>", minimalRand, "Malformed items file.", "malformed"},
		{"wrong randomization root", minimalXML, "<wrong/>", "Malformed randomization file.", ""},
		{"missing randomization", minimalXML, "", "Cannot load randomization file.", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			otb := writeFile(t, dir, "items.otb", otbFile(3, 20, [][3]uint16{{0, 100, 1}}))
			xml := writeFile(t, dir, "items.xml", []byte(c.items))
			if c.randomization != "" {
				writeFile(t, dir, "randomization.xml", []byte(c.randomization))
			}
			_, warnings, err := Load(otb, xml, Options{})
			if err == nil || (c.wantErr != "" && !strings.Contains(err.Error(), c.wantErr)) {
				t.Errorf("error = %v, want substring %q", err, c.wantErr)
			}
			if len(warnings) == 0 || !strings.Contains(warnings[0].Msg, c.wantWarn) {
				t.Errorf("warnings = %v, want %q", warnings, c.wantWarn)
			}
		})
	}
}

func TestRandomized(t *testing.T) {
	c, _ := loadReal(t)
	if c.RandomizationChance() != 50 {
		t.Errorf("default chance = %d", c.RandomizationChance())
	}
	r := c.Randomization(101)
	if r != (RandomizationBlock{FromRange: 5711, ToRange: 5726, Chance: 70}) {
		t.Errorf("block 101 = %+v", r)
	}
	if c.Randomization(353) != (RandomizationBlock{FromRange: 352, ToRange: 354, Chance: 50}) {
		t.Errorf("block 353 = %+v", c.Randomization(353))
	}
	seen := map[uint16]bool{}
	for i := 0; i < 2000; i++ {
		id := c.Randomized(101)
		if id != 101 && (id < 5711 || id > 5726) {
			t.Fatalf("Randomized(101) = %d", id)
		}
		seen[id] = true
	}
	if !seen[101] || len(seen) < 5 {
		t.Errorf("unexpected distribution: %d values", len(seen))
	}
	off, _, err := Load(filepath.Join(refItems, "items.otb"), filepath.Join(refItems, "items.xml"), Options{SkipItemsVersion: true})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100; i++ {
		if off.Randomized(101) != 101 {
			t.Fatal("Randomized should return the original ID when randomizeTiles is disabled")
		}
	}
}
