// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/tools"
)

func TestVocations(t *testing.T) {
	needRef(t)
	path := filepath.Join(refData, "XML", "vocations.xml")
	v, w, err := LoadVocations(path)
	if err != nil || len(w) != 0 {
		t.Fatalf("%v %v", err, w)
	}
	root := readEls(t, path)
	want := root.kids("vocation")
	if len(want) != 9 || v.Len() != 9 {
		t.Fatalf("vocations: %d in file, %d loaded (want 9, MATRIX.md)", len(want), v.Len())
	}
	for _, e := range want {
		id := uint32(num(t, e.Attr["id"]))
		voc, ok := v.Lookup(id)
		if !ok {
			t.Fatalf("vocation %d is missing", id)
		}
		if voc.Name != e.Attr["name"] || voc.Description != e.Attr["description"] {
			t.Errorf("vocation %d name/description = %q/%q", id, voc.Name, voc.Description)
		}
		numAttrs := map[string]float64{
			"gaincap": float64(voc.GainCap), "gainhp": float64(voc.Gain[GainHealth]), "gainmana": float64(voc.Gain[GainMana]),
			"gainhpticks": float64(voc.GainTicks[GainHealth]), "gainhpamount": float64(voc.GainAmount[GainHealth]),
			"gainmanaticks": float64(voc.GainTicks[GainMana]), "gainmanaamount": float64(voc.GainAmount[GainMana]),
			"attackspeed": float64(voc.AttackSpeed), "soulmax": float64(voc.Gain[GainSoul]),
			"gainsoulticks": float64(voc.GainTicks[GainSoul]), "fromvoc": float64(voc.FromVocation), "lessloss": float64(voc.LessLoss),
			"manamultiplier": float64(voc.FormulaMultipliers[MultiplierMana]),
		}
		for k, got := range numAttrs {
			s, has := e.Attr[k]
			if !has {
				continue
			}
			if want := float64(float32(num(t, s))); got != want {
				t.Errorf("vocation %d %s = %v, want %v", id, k, got, want)
			}
		}
		if prem := e.Attr["needpremium"] == "1"; voc.NeedPremium != prem {
			t.Errorf("voc %d needpremium = %v", id, voc.NeedPremium)
		}
		if att := e.Attr["attackable"] != "no"; voc.Attackable != att {
			t.Errorf("voc %d attackable = %v", id, voc.Attackable)
		}
		sk := e.kids("skill")[0]
		for attr, idx := range map[string]enums.Skills{"fist": enums.SKILL_FIST, "club": enums.SKILL_CLUB, "sword": enums.SKILL_SWORD,
			"axe": enums.SKILL_AXE, "distance": enums.SKILL_DIST, "shielding": enums.SKILL_SHIELD, "fishing": enums.SKILL_FISH, "experience": enums.SKILL__LEVEL} {
			if got, want := voc.SkillMultipliers[idx], float32(num(t, sk.Attr[attr])); got != want {
				t.Errorf("vocation %d skill %s = %v, want %v", id, attr, got, want)
			}
		}
		fm := e.kids("formula")[0]
		for attr, idx := range map[string]int{"meleeDamage": MultiplierMelee, "distDamage": MultiplierDistance, "wandDamage": MultiplierWand,
			"magDamage": MultiplierMagic, "magHealingDamage": MultiplierHealing, "defense": MultiplierDefense, "magDefense": MultiplierMagicDefense, "armor": MultiplierArmor} {
			if got, want := voc.FormulaMultipliers[idx], float32(num(t, fm.Attr[attr])); got != want {
				t.Errorf("vocation %d formula %s = %v, want %v", id, attr, got, want)
			}
		}
	}
	knight, _ := v.Lookup(4)
	if knight.Name != "Knight" || knight.FromVocation != 4 || !knight.Attackable {
		t.Errorf("Knight = %+v", knight)
	}
	if got := knight.ReqMana(10); got != 31492800 {
		t.Errorf("ReqMana(10) = %d", got)
	}
	if got := knight.ReqSkillTries(int32(enums.SKILL_SWORD), 12); got != 55 {
		t.Errorf("ReqSkillTries = %d", got)
	}
	if v.IDByName("elite KNIGHT") != 8 || v.IDByName("x") != -1 || v.PromotedVocation(4) != 8 || v.PromotedVocation(8) != -1 || v.PromotedVocation(0) != -1 {
		t.Errorf("IDByName/PromotedVocation: %d %d %d %d", v.IDByName("elite KNIGHT"), v.PromotedVocation(4), v.PromotedVocation(8), v.PromotedVocation(0))
	}
	if d := v.Get(99); d.ID != 0 || d.Name != "" || d.AttackSpeed != 1500 || d.BaseSpeed != 220 || d.GainCap != 5 {
		t.Errorf("default: %+v", d)
	}
	if got := v.IDs(); len(got) != 9 || got[0] != 0 || got[8] != 8 {
		t.Errorf("ids = %v", got)
	}
}

func TestVocationParsingDetails(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "v.xml")
	body := `<vocations>
	<vocation name="no id"/>
	<vocation id="1" name="A" gainhealth="9" gaincapacity="7" fromvocation="3" basespeed="10">
		<skill id="3" base="77" multiplier="3.5"/>
		<skill id="20"/>
		<skill dist="1.7" distBase="5" exp="2.5"/>
		<absorb percentAll="10" percentFire="5" percentEarth="1"/>
		<reflect percentMagic="4" chanceAll="2" chanceFire="3"/>
	</vocation>
	<other/>
</vocations>`
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	v, w, err := LoadVocations(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(w) != 2 || w[0].Msg != "[Error - Vocations::parseVocationNode] Missing vocation id." ||
		w[1].Msg != "[Error - Vocations::parseVocationNode] No valid skill id (20)." {
		t.Errorf("warnings = %v", w)
	}
	a, _ := v.Lookup(1)
	if a.Gain[GainHealth] != 9 || a.GainCap != 7 || a.FromVocation != 3 || a.BaseSpeed != 10 {
		t.Errorf("aliases: %+v", a)
	}
	if a.SkillBase[3] != 77 || a.SkillMultipliers[3] != 3.5 || a.SkillBase[enums.SKILL_DIST] != 5 || a.SkillMultipliers[enums.SKILL_DIST] != 1.7 || a.SkillMultipliers[enums.SKILL__LEVEL] != 2.5 {
		t.Errorf("skills: %+v %+v", a.SkillBase, a.SkillMultipliers)
	}
	if a.Absorb(enums.COMBAT_FIREDAMAGE) != 15 || a.Absorb(enums.COMBAT_EARTHDAMAGE) != 11 || a.Absorb(enums.COMBAT_NONE) != 10 || a.Absorb(enums.COMBAT_HOLYDAMAGE) != 10 {
		t.Errorf("absorb: fire=%d earth=%d none=%d holy=%d", a.Absorb(enums.COMBAT_FIREDAMAGE), a.Absorb(enums.COMBAT_EARTHDAMAGE), a.Absorb(enums.COMBAT_NONE), a.Absorb(enums.COMBAT_HOLYDAMAGE))
	}
	if a.ReflectPercent(enums.COMBAT_DEATHDAMAGE) != 4 || a.ReflectChance(enums.COMBAT_FIREDAMAGE) != 5 || a.ReflectChance(enums.COMBAT_PHYSICALDAMAGE) != 2 {
		t.Errorf("reflect: %d %d %d", a.ReflectPercent(enums.COMBAT_DEATHDAMAGE), a.ReflectChance(enums.COMBAT_FIREDAMAGE), a.ReflectChance(enums.COMBAT_PHYSICALDAMAGE))
	}
	if _, _, err := LoadVocations(filepath.Join(dir, "nao.xml")); err == nil {
		t.Error("missing file")
	}
	_ = os.WriteFile(p, []byte("<x/>"), 0o600)
	if _, w, err := LoadVocations(p); err == nil || w[0].Msg != "[Error - Vocations::loadFromXml] Malformed vocations file." {
		t.Errorf("wrong root element: %v %v", err, w)
	}
}

func TestGroups(t *testing.T) {
	needRef(t)
	path := filepath.Join(refData, "XML", "groups.xml")
	g, w, err := LoadGroups(path)
	if err != nil || len(w) != 0 {
		t.Fatalf("%v %v", err, w)
	}
	want := readEls(t, path).kids("group")
	if g.Len() != len(want) || g.Len() != 6 {
		t.Fatalf("groups = %d, file %d", g.Len(), len(want))
	}
	for _, e := range want {
		id := uint32(num(t, e.Attr["id"]))
		gr, _ := g.Lookup(id)
		if gr.FullName != e.Attr["name"] || gr.Name != strings.ToLower(e.Attr["name"]) {
			t.Errorf("group %d name = %q/%q", id, gr.FullName, gr.Name)
		}
		if s, ok := e.Attr["flags"]; ok {
			if v, _ := strconv.ParseUint(s, 10, 64); gr.Flags != v {
				t.Errorf("group %d flags = %d", id, gr.Flags)
			}
		}
		if s, ok := e.Attr["customFlags"]; ok {
			if v, _ := strconv.ParseUint(s, 10, 64); gr.CustomFlags != v {
				t.Errorf("group %d customFlags = %d", id, gr.CustomFlags)
			}
		}
		if gr.GhostAccess != gr.Access {
			t.Errorf("group %d ghostAccess = %d", id, gr.GhostAccess)
		}
	}
	god, _ := g.Lookup(6)

	if god.NameViolationFlags != 170 || god.StatementViolationFlags != 213 || god.Outfit != 302 || god.DepotLimitValue != 5000 || god.MaxVipsValue != 500 {
		t.Errorf("God = %+v", god)
	}
	if !god.HasFlag(1) || god.HasFlag(0) || god.HasFlag(70) {
		t.Errorf("HasFlag: %d", god.Flags)
	}
	player, _ := g.Lookup(1)
	if player.DepotLimit(false) != 500 || player.DepotLimit(true) != 1000 || player.MaxVips(false, 20, 100) != 20 || player.MaxVips(true, 20, 100) != 100 || god.MaxVips(false, 20, 100) != 500 {
		t.Error("DepotLimit/MaxVips")
	}
	if g.IDByName("senior TUTOR") != 3 || g.IDByName("x") != -1 || g.Get(99).ID != 0 {
		t.Error("IDByName/Get")
	}
}

func TestOutfits(t *testing.T) {
	needRef(t)
	path := filepath.Join(refData, "XML", "outfits.xml")
	o, w, err := LoadOutfits(path)
	if err != nil || len(w) != 0 {
		t.Fatalf("%v %v", err, w)
	}
	root := readEls(t, path)
	var bySexCount [2]int
	total := 0
	for _, out := range root.kids("outfit") {
		for _, l := range out.kids("list") {
			total++
			g := l.Attr["gender"]
			lo, hi := g, g
			if i := strings.Index(g, "-"); i >= 0 {
				lo, hi = g[:i], g[i+1:]
			}
			a, b := int(num(t, lo)), int(num(t, hi))
			for sx := a; sx <= b; sx++ {
				if sx == 0 || sx == 1 {
					bySexCount[sx]++
				}
			}
		}
	}
	if o.Len() != total || len(o.ForSex(0)) != bySexCount[0] || len(o.ForSex(1)) != bySexCount[1] || total < 20 {
		t.Errorf("outfits: Len=%d sex0=%d sex1=%d, file: %d (%v)", o.Len(), len(o.ForSex(0)), len(o.ForSex(1)), total, bySexCount)
	}
	cit, ok := o.ByIDAndSex(1, 0)
	if !ok || cit.LookType != 136 || cit.Name != "Citizen" || cit.IsPremium || !cit.IsDefault || cit.Requirement != RequirementBoth {
		t.Errorf("outfit 1/0 = %+v", cit)
	}
	if m, _ := o.ByIDAndSex(1, 1); m.LookType != 128 {
		t.Errorf("outfit 1/1 = %+v", m)
	}
	nw, _ := o.ByIDAndSex(5, 0)
	if !nw.IsPremium || nw.Name != "Noblewoman" || o.OutfitID(132) != 5 || o.OutfitID(99999) != 0 {
		t.Errorf("outfit 5: %+v id=%d", nw, o.OutfitID(132))
	}
	if x, ok := o.ByLookType(137); !ok || x.OutfitID != 2 {
		t.Errorf("ByLookType(137) = %+v", x)
	}

	prev := uint32(0)
	for _, x := range o.ForSex(0) {
		if x.OutfitID < prev {
			t.Fatalf("ForSex returned entries out of order")
		}
		prev = x.OutfitID
	}
}

func TestOutfitParsingDetails(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "o.xml")
	body := `<outfits>
	<outfit name="x"/>
	<outfit id="9" quest="500" access="2" default="no">
		<list looktype="10" gender="0;1" addons="3" requirement="first" healthGain="4" speed="20">
			<skills fist="2" shielding="3" melee="1" weaponPercent="5"/>
			<stats maxHealth="50" magLevel="2" levelPercent="110"/>
			<suppress poison="yes" fire="no" gamemaster="true"/>
			<absorb percentElements="10"/>
			<reflect percentFire="7" chanceFire="40"/>
		</list>
		<list gender="0"/>
		<list looktype="11"/>
		<list looktype="12" gender="1" requirement="nope"/>
	</outfit>
	<outfit id="9"><list lookType="13" sex="0"/></outfit>
	<outfit id="9" override="yes"><list lookType="14" type="0" name="Over"/></outfit>
</outfits>`
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	o, w, err := LoadOutfits(p)
	if err != nil {
		t.Fatal(err)
	}
	wantW := []string{
		"[Error - Outfits::parseOutfitNode] Missing outfit id, skipping",
		"[Error - Outfits::parseOutfitNode] Missing looktype for an outfit with id 9",
		"[Error - Outfits::parseOutfitNode] Missing gender(s) for an outfit with id 9 and looktype 11",
		"[Warning - Outfits::loadFromXml] Unknown requirement tag value, using default (both)",
		"[Warning - Outfits::parseOutfitNode] Duplicated outfit for gender 1 with lookType 9",
		"[Warning - Outfits::parseOutfitNode] Duplicated outfit for gender 0 with lookType 9",
	}
	var got []string
	for _, x := range w {
		got = append(got, x.Msg)
	}
	if strings.Join(got, "\n") != strings.Join(wantW, "\n") {
		t.Errorf("warnings:\n%s", strings.Join(got, "\n"))
	}
	m0, _ := o.ByIDAndSex(9, 0)
	if m0.LookType != 14 || m0.Name != "Over" {
		t.Errorf("override: %+v", m0)
	}
	m1, _ := o.ByIDAndSex(9, 1)

	if m1.LookType != 10 {
		t.Errorf("sex 1: %+v", m1)
	}
	if m1.StorageID != 500 || m1.StorageValue != "1" || m1.AccessLevel != 2 || m1.IsDefault || m1.Name != "Outfit" || m1.Addons != 3 || m1.Requirement != RequirementFirst {
		t.Errorf("fields: %+v", m1)
	}
	if m1.Skills[enums.SKILL_FIST] != 3 || m1.Skills[enums.SKILL_SHIELD] != 3 || m1.Skills[enums.SKILL_CLUB] != 1 || m1.SkillsPercent[enums.SKILL_DIST] != 5 || m1.SkillsPercent[enums.SKILL_FIST] != 0 {
		t.Errorf("skills: %v %v", m1.Skills, m1.SkillsPercent)
	}
	if m1.Stats[enums.STAT_MAXHEALTH] != 50 || m1.Stats[enums.STAT_MAGICLEVEL] != 2 || m1.StatsPercent[enums.STAT_LEVEL] != 110 {
		t.Errorf("stats: %v %v", m1.Stats, m1.StatsPercent)
	}
	if m1.ConditionSuppressions != int32(1<<0|1<<22) || !m1.Regeneration || m1.HealthGain != 4 || m1.Speed != 20 {
		t.Errorf("suppress/regen: %d %v", m1.ConditionSuppressions, m1.Regeneration)
	}
	if m1.Absorb(enums.COMBAT_ICEDAMAGE) != 10 || m1.ReflectPercent(enums.COMBAT_FIREDAMAGE) != 7 || m1.ReflectChance(enums.COMBAT_FIREDAMAGE) != 40 {
		t.Error("absorb/reflect")
	}
	if pc, ch, ok := o.ReflectFor(10, 1, enums.COMBAT_FIREDAMAGE); !ok || pc != 7 || ch != 40 || o.AbsorbFor(10, 1, enums.COMBAT_FIREDAMAGE) != 10 {
		t.Errorf("ReflectFor/AbsorbFor")
	}
}

var reqManaOracle = []struct {
	mult           float32
	ml             uint32
	full, truncate uint64
}{
	{1.1, 1, 1600, 1600},
	{1.1, 2, 1760, 1760},
	{1.1, 5, 2342, 2342},
	{1.1, 10, 3772, 3772},
	{1.1, 15, 6075, 6075},
	{1.1, 20, 9785, 9785},
	{1.1, 25, 15759, 15759},
	{1.1, 30, 25380, 25380},
	{1.1, 40, 65831, 65831},
	{1.1, 60, 442882, 442882},
	{1.4, 1, 1600, 1600},
	{1.4, 2, 2240, 2240},
	{1.4, 5, 6146, 6146},
	{1.4, 10, 33057, 33057},
	{1.4, 15, 177792, 177792},
	{1.4, 20, 956208, 956208},
	{1.4, 25, 5142717, 5142717},
	{1.4, 30, 27658766, 27658766},
	{1.4, 40, 800042560, 800042560},
	{1.4, 60, 669381427200, 3661496320},
	{1.6, 1, 1600, 1600},
	{1.6, 2, 2560, 2560},
	{1.6, 5, 10485, 10485},
	{1.6, 10, 109951, 109951},
	{1.6, 15, 1152921, 1152921},
	{1.6, 20, 12089262, 12089262},
	{1.6, 25, 126765104, 126765104},
	{1.6, 30, 1329228544, 1329228544},
	{1.6, 40, 146150244352, 121356288},
	{1.6, 60, 1766848613842944, 2147483648},
	{3.0, 1, 1600, 1600},
	{3.0, 2, 4800, 4800},
	{3.0, 5, 129600, 129600},
	{3.0, 10, 31492800, 31492800},
	{3.0, 15, 7652750336, 3357783040},
	{3.0, 20, 1859618340864, 4192468992},
	{3.0, 25, 451887232974848, 838860800},
	{3.0, 30, 109808604223111168, 0},
	{4.0, 1, 1600, 1600},
	{4.0, 2, 6400, 6400},
	{4.0, 5, 409600, 409600},
	{4.0, 10, 419430400, 419430400},
	{4.0, 15, 429496729600, 0},
	{4.0, 20, 439804651110400, 0},
	{4.0, 25, 450359962737049600, 0},
}

func TestReqManaTruncatesLikeCacheMana(t *testing.T) {
	v := newVocation(1)
	trunc := 0
	for _, c := range reqManaOracle {
		v.FormulaMultipliers[MultiplierMana] = c.mult
		if got := v.ReqMana(c.ml); got != c.truncate {
			t.Errorf("ReqMana(mult %v, ml %d) = %d, C = %d (before truncation: %d)", c.mult, c.ml, got, c.truncate, c.full)
		}
		if c.full != c.truncate {
			trunc++
		}
	}
	if trunc == 0 {
		t.Error("Table has no value above 32 bits")
	}

	v.FormulaMultipliers[MultiplierMana] = 3.0
	if got := v.ReqMana(15); got != 3357783040 {
		t.Errorf("knight ML 15 = %d", got)
	}
}

var skillOrder = [8]enums.Skills{enums.SKILL_FIST, enums.SKILL_CLUB, enums.SKILL_SWORD, enums.SKILL_AXE,
	enums.SKILL_DIST, enums.SKILL_SHIELD, enums.SKILL_FISH, enums.SKILL__LEVEL}

func tableLines(id string, v *Vocation) map[string]string {
	out := map[string]string{}
	for s := int32(enums.SKILL_FIRST); s <= int32(enums.SKILL_LAST); s++ {
		var b strings.Builder
		key := fmt.Sprintf("S\t%s\t%d", id, s)
		b.WriteString(key)
		for level := int32(10); level <= 200; level++ {
			fmt.Fprintf(&b, " %d", v.ReqSkillTries(s, level))
		}
		out[key] = b.String()
	}
	var b strings.Builder
	key := "M\t" + id
	b.WriteString(key)
	for ml := uint32(0); ml <= 200; ml++ {
		fmt.Fprintf(&b, " %d", v.ReqMana(ml))
	}
	out[key] = b.String()
	return out
}

func fixtureVocation(t *testing.T, f []string) *Vocation {
	t.Helper()
	id := uint32(0)
	if f[1] != "default" {
		n, err := strconv.Atoi(f[1])
		if err != nil {
			t.Fatalf("id %q", f[1])
		}
		id = uint32(n)
	}
	v := newVocation(id)
	if f[2] != "-" {
		v.FormulaMultipliers[MultiplierMana] = float32(tools.Atof(f[2]))
	}
	for i, s := range skillOrder {
		if f[3+i] != "-" {
			v.SkillMultipliers[s] = float32(tools.Atof(f[3+i]))
		}
	}
	return v
}

func readReqTableLines(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile("testdata/reqtables.txt")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	return strings.Split(strings.TrimRight(text, "\n"), "\n")
}

func TestReqTablesMatchOriginal(t *testing.T) {
	lines := readReqTableLines(t)
	byID := map[string]*Vocation{}
	tables := map[string]map[string]string{}
	order := []string{}
	cases, bad := 0, 0
	for _, line := range lines {
		f := strings.Split(line, "\t")
		switch f[0] {
		case "V":
			if len(f) != 12 {
				t.Fatalf("V line: %q", line)
			}
			v := fixtureVocation(t, f)
			byID[f[1]] = v
			order = append(order, f[1])
			if got := fmt.Sprintf("%.9g", float64(v.FormulaMultipliers[MultiplierMana])); got != f[11] {
				t.Errorf("vocation %s: mana multiplier %s, original %s", f[1], got, f[11])
			}
		case "S", "M":
			id, key := f[1], f[0]+"\t"+f[1]
			if f[0] == "M" {
				id = strings.SplitN(f[1], " ", 2)[0]
				key = "M\t" + id
			} else {
				key += "\t" + strings.SplitN(f[2], " ", 2)[0]
			}
			v := byID[id]
			if v == nil {
				t.Fatalf("line %s has no preceding V line", key)
			}
			if tables[id] == nil {
				tables[id] = tableLines(id, v)
			}
			got := tables[id][key]
			cases++
			if !bytes.Equal([]byte(got), []byte(line)) {
				bad++
				if bad <= 5 {
					t.Errorf("%s: first difference: %s", key, firstDiff(got, line))
				}
			}
		default:
			t.Fatalf("line %q", line)
		}
	}
	if len(order) != 10 || cases != 10*8 {
		t.Fatalf("fixture: %d vocations, %d tables", len(order), cases)
	}
	if bad > 0 {
		t.Errorf("%d of %d tables differ from the original", bad, cases)
	}
	t.Logf("%d vocations, %d tables, %d values compared", len(order), cases, len(order)*(7*191+201))
}

func firstDiff(got, want string) string {
	g, w := strings.Fields(got), strings.Fields(want)
	for i := 0; i < len(g) && i < len(w); i++ {
		if g[i] != w[i] {
			return fmt.Sprintf("column %d: Go %s, original %s", i, g[i], w[i])
		}
	}
	return fmt.Sprintf("lengths %d and %d", len(g), len(w))
}

func TestReqTablesInputsMatchLoader(t *testing.T) {
	needRef(t)
	path := filepath.Join(refData, "XML", "vocations.xml")
	voc, _, err := LoadVocations(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := readReqTableLines(t)
	fixtureLine := map[string]string{}
	for _, line := range lines {
		f := strings.SplitN(line, "\t", 4)
		switch f[0] {
		case "S":
			fixtureLine[f[0]+"\t"+f[1]+"\t"+strings.SplitN(f[2], " ", 2)[0]] = line
		case "M":
			fixtureLine[f[0]+"\t"+strings.SplitN(f[1], " ", 2)[0]] = line
		}
	}
	n := 0
	for _, line := range lines {
		f := strings.Split(line, "\t")
		if f[0] != "V" || f[1] == "default" {
			continue
		}
		id, _ := strconv.Atoi(f[1])
		got, ok := voc.Lookup(uint32(id))
		if !ok {
			t.Fatalf("loader is missing fixture vocation %d", id)
		}
		want := fixtureVocation(t, f)
		if math.Float32bits(got.FormulaMultipliers[MultiplierMana]) != math.Float32bits(want.FormulaMultipliers[MultiplierMana]) ||
			got.SkillMultipliers != want.SkillMultipliers || got.SkillBase != want.SkillBase {
			t.Errorf("vocation %d: loader %v/%v, fixture %v/%v", id, got.SkillMultipliers, got.FormulaMultipliers[MultiplierMana],
				want.SkillMultipliers, want.FormulaMultipliers[MultiplierMana])
		}
		for key, line := range tableLines(f[1], got) {
			if line != fixtureLine[key] {
				t.Errorf("%s: loaded vocation differs from fixture: %s", key, firstDiff(line, fixtureLine[key]))
			}
		}
		n++
	}
	if n != voc.Len() {
		t.Errorf("fixture has %d vocations, loader has %d", n, voc.Len())
	}
}

var cvtFloatToU64Oracle = [...][2]uint64{
	{0x00000000, 0x0000000000000000},
	{0x3fc00000, 0x0000000000000001},
	{0x4f800000, 0x0000000100000000},
	{0x4f32d05e, 0x00000000b2d05e00},
	{0x5effffff, 0x7fffff8000000000},
	{0x5f000000, 0x8000000000000000},
	{0x5f0ac723, 0x8ac7230000000000},
	{0x5f800000, 0x0000000000000000},
	{0x5f800000, 0x0000000000000000},
	{0x7149f2ca, 0x0000000000000000},
	{0x7f800000, 0x0000000000000000},
	{0xff800000, 0x8000000000000000},
	{0x7fc00000, 0x8000000000000000},
	{0xbf800000, 0xffffffffffffffff},
	{0xdf000000, 0x8000000000000000},
	{0xf149f2ca, 0x8000000000000000},
}

var cvtDoubleToU32Oracle = [...][2]uint64{
	{0x0000000000000000, 0x00000000},
	{0x3ff8000000000000, 0x00000001},
	{0x41efffffffe00000, 0xffffffff},
	{0x41f0000000000000, 0x00000000},
	{0x41f0000000180000, 0x00000001},
	{0x41e65a0bc0000000, 0xb2d05e00},
	{0x430c6bf526340000, 0xa4c68000},
	{0x43dffffffffffffe, 0xfffff800},
	{0x43e0000000000000, 0x00000000},
	{0x43e158e460913d00, 0x00000000},
	{0x7e37e43c8800759c, 0x00000000},
	{0x7ff0000000000000, 0x00000000},
	{0xfff0000000000000, 0x00000000},
	{0x7ff8000000000000, 0x00000000},
	{0xbff0000000000000, 0xffffffff},
	{0xc1e65a0bc0000000, 0x4d2fa200},
	{0xc3e0000000000000, 0x00000000},
	{0xc3e158e460913d00, 0x00000000},
}

func TestX86ConversionsMatchGcc(t *testing.T) {
	for _, c := range cvtFloatToU64Oracle {
		f := math.Float32frombits(uint32(c[0]))
		if got := cvttss2siU64(f); got != c[1] {
			t.Errorf("(uint64_t)%v [%08x] = %016x, gcc %016x", f, c[0], got, c[1])
		}
	}
	for _, c := range cvtDoubleToU32Oracle {
		f := math.Float64frombits(c[0])
		if got := uint32(cvttsd2si64(f)); uint64(got) != c[1] {
			t.Errorf("(uint32_t)%v [%016x] = %08x, gcc %08x", f, c[0], got, c[1])
		}
	}
}

func TestOutfitReflectRoll(t *testing.T) {
	path := filepath.Join(t.TempDir(), "outfits.xml")
	const xml = `<outfits>
		<outfit id="30"><list lookType="10" sex="1"><reflect percentFire="37" chanceFire="100"/></list></outfit>
		<outfit id="20"><list lookType="10" sex="1"><reflect chanceFire="101"/></list></outfit>
		<outfit id="10"><list lookType="10" sex="1"><reflect percentFire="11" chanceFire="20"/></list></outfit>
		<outfit id="5"><list lookType="10" sex="0"><reflect percentFire="99" chanceFire="101"/></list></outfit>
		<outfit id="1"><list lookType="11" sex="1"><reflect percentFire="99" chanceFire="101"/></list></outfit>
	</outfits>`
	if err := os.WriteFile(path, []byte(xml), 0o600); err != nil {
		t.Fatal(err)
	}
	outfits, warnings, err := LoadOutfits(path)
	if err != nil || len(warnings) != 0 {
		t.Fatalf("LoadOutfits: %v, warnings %v", err, warnings)
	}
	for _, tc := range []struct {
		name    string
		look    uint32
		sex     uint16
		combat  enums.CombatType
		rolls   []int32
		percent int16
		chance  int16
	}{
		{"lowest ID wins", 10, 1, enums.COMBAT_FIREDAMAGE, []int32{19}, 11, 20},
		{"tie fails and the next nonzero percentage wins", 10, 1, enums.COMBAT_FIREDAMAGE, []int32{20, 99}, 37, 100},
		{"no successful roll", 10, 1, enums.COMBAT_FIREDAMAGE, []int32{100, 100}, 0, 0},
		{"different combat type", 10, 1, enums.COMBAT_ICEDAMAGE, nil, 0, 0},
		{"unknown look type", 99, 1, enums.COMBAT_FIREDAMAGE, nil, 0, 0},
		{"unknown sex", 10, 2, enums.COMBAT_FIREDAMAGE, nil, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rolls := tc.rolls
			roll := func(lo, hi int32) int32 {
				t.Helper()
				if lo != 1 || hi != 100 || len(rolls) == 0 {
					t.Fatalf("unexpected roll range [%d, %d], remaining rolls %v", lo, hi, rolls)
				}
				n := rolls[0]
				rolls = rolls[1:]
				return n
			}
			percent, chance, ok := outfits.ReflectFor(tc.look, tc.sex, tc.combat, roll)
			if percent != tc.percent || chance != tc.chance || ok != (tc.percent != 0) || len(rolls) != 0 {
				t.Fatalf("ReflectFor = (%d, %d, %t), want (%d, %d, %t), remaining rolls %v",
					percent, chance, ok, tc.percent, tc.chance, tc.percent != 0, rolls)
			}
		})
	}
}

func TestGroupNegativeLimits(t *testing.T) {
	p := filepath.Join(t.TempDir(), "groups.xml")
	if err := os.WriteFile(p, []byte(`<groups><group id="1" depotLimit="-1" maxVips="-2"/></groups>`), 0o600); err != nil {
		t.Fatal(err)
	}
	groups, warnings, err := LoadGroups(p)
	if err != nil || len(warnings) != 0 {
		t.Fatalf("%v %v", err, warnings)
	}
	g, ok := groups.Lookup(1)
	if !ok || g.DepotLimitValue != 0 || g.MaxVipsValue != 0 ||
		g.DepotLimit(false) != 500 || g.DepotLimit(true) != 1000 ||
		g.MaxVips(false, 20, 100) != 20 || g.MaxVips(true, 20, 100) != 100 ||
		g.MaxVips(false, -1, -2) != 0 || g.MaxVips(true, -1, -2) != 0 {
		t.Fatalf("limits: %+v", g)
	}
}

func TestOutfitCombatLookupOrder(t *testing.T) {
	p := filepath.Join(t.TempDir(), "outfits.xml")
	body := `<outfits>
	<outfit id="7"><list looktype="10" gender="0"><absorb percentFire="22"/><reflect percentFire="18" chanceFire="80"/></list></outfit>
	<outfit id="3"><list looktype="10" gender="0"><absorb percentFire="11"/><reflect percentFire="12" chanceFire="20"/></list></outfit>
</outfits>`
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	o, warnings, err := LoadOutfits(p)
	if err != nil || len(warnings) != 0 {
		t.Fatalf("%v %v", err, warnings)
	}
	outfits := o.ForSex(0)
	if len(outfits) != 2 || outfits[0].OutfitID != 3 || outfits[1].OutfitID != 7 {
		t.Fatalf("outfit order: %v", outfits)
	}
	outfits[0] = nil
	roll := func(_, _ int32) int32 { return 50 }
	combat := enums.COMBAT_FIREDAMAGE
	if pc, ch, ok := o.ReflectFor(10, 0, combat, roll); !ok || pc != 18 || ch != 80 {
		t.Fatalf("reflection fallback: %d/%d %t", pc, ch, ok)
	}
	if got := o.AbsorbFor(10, 0, combat); got != 11 {
		t.Fatalf("absorption: %d", got)
	}
	if allocations := testing.AllocsPerRun(100, func() {
		o.AbsorbFor(10, 0, combat)
		o.ReflectFor(10, 0, combat, roll)
	}); allocations != 0 {
		t.Fatalf("combat lookup allocated %.2f objects per call", allocations)
	}

	doc, err := tools.ParseXML("mod.xml", []byte(`<outfit id="3" override="yes"><list looktype="11" gender="0"><absorb percentFire="33"/></list></outfit>`))
	if err != nil {
		t.Fatal(err)
	}
	override, warnings := o.WithModOutfit(doc.Root)
	if len(warnings) != 0 || override.AbsorbFor(10, 0, combat) != 22 ||
		override.AbsorbFor(11, 0, combat) != 33 || o.AbsorbFor(10, 0, combat) != 11 {
		t.Fatalf("override lookup: old %d, new %d/%d, warnings %v", o.AbsorbFor(10, 0, combat),
			override.AbsorbFor(10, 0, combat), override.AbsorbFor(11, 0, combat), warnings)
	}
}
