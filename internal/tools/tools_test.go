// SPDX-License-Identifier: GPL-3.0-or-later

package tools

import (
	"math"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

func TestAtoi(t *testing.T) {
	cases := map[string]int32{
		"12abc": 12, "  -5": -5, "+7": 7, "abc": 0, "": 0, "0x10": 0, "1e3": 1, "-": 0,
		"2147483647": 2147483647, "2147483648": -2147483648,
		"4294967296": 0, "99999999999": 1215752191,
		"99999999999999999999": -1,
		"\t\n 42":              42,
	}
	for in, want := range cases {
		if got := Atoi(in); got != want {
			t.Errorf("Atoi(%q) = %d, want %d", in, got, want)
		}
	}
	if Atoll("9223372036854775808") != 9223372036854775807 || Atoll("-9223372036854775809") != -9223372036854775808 || Atoll("123x") != 123 {
		t.Error("Atoll")
	}
}

func TestStringHelpers(t *testing.T) {
	if !BooleanString("YES") || !BooleanString("True") || !BooleanString("2") || BooleanString("0") || BooleanString("no") || BooleanString("") {
		t.Error("BooleanString")
	}
	if got := ParseIntegerVec("1;5-8;x;0;10"); !reflect.DeepEqual(got, []int32{1, 5, 6, 7, 8, 0, 10}) {
		t.Errorf("ParseIntegerVec = %v", got)
	}
	if got := ExplodeString("a;;b;", ";"); !reflect.DeepEqual(got, []string{"a", "", "b", ""}) {
		t.Errorf("ExplodeString = %q", got)
	}
	if ToLower("AbÇ") != "abÇ" {
		t.Errorf("ToLower = %q", ToLower("AbÇ"))
	}
	if UpChar('a') != 'A' || UpChar(0xE9) != 0xC9 || UpChar('1') != '1' || UpChar(0xC9) != 0xC9 {
		t.Error("UpChar")
	}
	if TrimString("  x y  ") != "x y" || TrimLeft("\r\n  a", "\r") != "\n  a" || TrimRight("abc..", ".") != "abc" {
		t.Error("trim")
	}
	if s, ok := ReplaceString("aXbXc", "X", "XX"); !ok || s != "aXXbXXc" {
		t.Errorf("ReplaceString = %q", s)
	}
	if !HasBitSet(6, 7) || HasBitSet(8, 7) {
		t.Error("HasBitSet")
	}
}

func TestUTF8ToLatin1(t *testing.T) {
	if s, ok := UTF8ToLatin1("Olá ç"); !ok || s != "Ol\xe1 \xe7" {
		t.Errorf("latin1 = %q %v", s, ok)
	}
	for _, bad := range []string{"", "日本", "\x80", "a\xF8", "a\xC3\x28", "€"} {
		if s, ok := UTF8ToLatin1(bad); ok {
			t.Errorf("UTF8ToLatin1(%q) = %q, should fail", bad, s)
		}
	}
	if s, ok := UTF8ToLatin1("ab\xC3"); !ok || s != "ab" { // libxml2 keeps the converted prefix of a truncated sequence.
		t.Errorf("truncated = %q %v", s, ok)
	}
}

func TestXMLDocument(t *testing.T) {
	doc, err := ParseXML("t.xml", []byte("\xef\xbb\xbf<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<!-- c0 -->\n<root a=\"1\" b=\"Olá\" c=\"x &amp; y\">\n  <!-- c1 -->\n  <e k=\"v\">text<![CDATA[ cdata ]]><i>in</i></e>\n  <e/>\n</root>\n"))
	if err != nil {
		t.Fatal(err)
	}
	r := doc.Root
	if r.Name != "root" || !r.Is("root") {
		t.Fatalf("root = %q", r.Name)
	}

	var kinds []string
	for _, c := range r.Children {
		kinds = append(kinds, c.Name)
	}
	if strings.Join(kinds, ",") != "text,comment,text,e,text,e,text" {
		t.Errorf("children = %v", kinds)
	}
	if v, ok := r.ReadInteger("a"); !ok || v != 1 {
		t.Error("ReadInteger")
	}
	if v, ok := r.ReadString("b"); !ok || v != "Ol\xe1" {
		t.Errorf("ReadString b = %q", v)
	}
	if v, _ := r.ReadString("c"); v != "x & y" {
		t.Errorf("entity = %q", v)
	}
	if _, ok := r.ReadString("zz"); ok {
		t.Error("missing attribute")
	}
	if _, ok := r.Children[0].Prop("a"); ok {
		t.Error("Text node unexpectedly has a property")
	}
	e := r.Children[3]
	if e.ContentString() != "text cdata in" {
		t.Errorf("ContentString = %q", e.ContentString())
	}
	var best string
	if !ParseContentString(e.Children, &best) || best != "cdata " {
		t.Errorf("ParseContentString = %q", best)
	}
	if e.Line != 5 || r.Line != 3 {
		t.Errorf("lines = %d %d", e.Line, r.Line)
	}
}

func TestXMLErrors(t *testing.T) {
	cases := map[string]string{
		"<a>":                  "Premature end",
		"<a></b>":              "mismatch",
		"":                     "empty",
		"<a/><b/>":             "Extra content",
		"<a x=\"1\" x=\"2\"/>": "redefined",
		"text":                 "Start tag expected",
		"<a>&nope;</a>":        "",
		"<a\n b=1/>":           "",
		"<?xml version=\"1.0\" encoding=\"koi8\"?><a/>": "encoding",
	}
	for in, want := range cases {
		_, err := ParseXML("f.xml", []byte(in))
		if err == nil {
			t.Errorf("%q should fail", in)
			continue
		}
		if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(want)) || !strings.HasPrefix(err.Error(), "f.xml") && !strings.Contains(err.Error(), "f.xml") {

			if want != "" {
				t.Errorf("%q: %v", in, err)
			}
		}
	}
	_, err := ParseXML("f.xml", []byte("<a>\n<b>\n</a>"))
	xe, ok := err.(*XMLError)
	if !ok || xe.Line != 3 || xe.Path != "f.xml" {
		t.Errorf("error position: %#v", err)
	}

	doc, err := ParseXML("l.xml", []byte("<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?><a v=\"\xe1\"/>"))
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := doc.Root.ReadString("v"); v != "\xe1" {
		t.Errorf("declared latin1 = %q", v)
	}
}

func TestParseAllDatapackXML(t *testing.T) {
	root := "../../reference/3777"
	if _, err := os.Stat(root); err != nil {
		t.Skip("reference/3777 is missing")
	}
	n := 0
	for _, dir := range []string{"data", "mods"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".xml") {
				return err
			}
			if _, perr := ParseXMLFile(p); perr != nil {
				t.Errorf("%s: %v", p, perr)
			}
			n++
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if n < 400 {
		t.Errorf("only %d XML files", n)
	}
	t.Logf("read %d XML files", n)
}

func TestNames(t *testing.T) {
	if GetMagicEffect("RedSpark") != enums.MAGIC_EFFECT_DRAW_BLOOD || GetMagicEffect("zzz") != enums.MAGIC_EFFECT_UNKNOWN {
		t.Error("GetMagicEffect")
	}
	if GetShootType("flamingarrow") != enums.SHOOT_EFFECT_FLAMMINGARROW || GetShootType("") != enums.SHOOT_EFFECT_UNKNOWN {
		t.Error("GetShootType")
	}
	if GetCombatType("Life Drain") != enums.COMBAT_LIFEDRAIN || GetCombatType("x") != enums.COMBAT_NONE {
		t.Error("GetCombatType")
	}
	if GetAmmoType("poisonarrow") != enums.AMMO_ARROW || GetAmmoType("x") != enums.AMMO_NONE {
		t.Error("GetAmmoType")
	}
	if GetAmmoAction("remove count") != enums.AMMOACTION_REMOVECOUNT || GetAmmoAction("x") != enums.AMMOACTION_NONE {
		t.Error("GetAmmoAction")
	}
	if GetFluidType("COCONUT MILK") != enums.FLUID_COCONUTMILK || GetFluidType("x") != enums.FLUID_NONE {
		t.Error("GetFluidType")
	}
	if GetSkillID("magic level") != enums.SKILL__MAGLEVEL || GetSkillID("x") != enums.SKILL_FIST {
		t.Error("GetSkillID")
	}
	if GetCombatName(enums.COMBAT_MANADRAIN) != "mana drain" || GetCombatName(enums.COMBAT_NONE) != "unknown" {
		t.Error("GetCombatName")
	}
	if GetSkulls("RED") != enums.SKULL_RED || GetShields("blue") != enums.SHIELD_BLUE || GetEmblems("2") != enums.EMBLEM_RED {
		t.Error("skulls/shields/emblems")
	}
	if GetDirection("NORTH") != position.SOUTH || GetDirection("north-east") != position.NORTHEAST || GetDirection("2") != position.SOUTH || GetDirection("w") != position.WEST {
		t.Error("GetDirection is case-sensitive and should fall back to SOUTH")
	}
}

func TestNameTablesMatchSource(t *testing.T) {
	b, err := os.ReadFile("../../reference/3777/src/tools.cpp")
	if err != nil {
		t.Skip("reference/3777 is missing")
	}
	src := string(b)
	count := func(varName string) int {
		m := regexp.MustCompile(`(?s)` + varName + `\[\]\s*=\s*\{(.*?)\n\};`).FindStringSubmatch(src)
		if m == nil {
			t.Fatalf("table %s not found", varName)
		}
		return len(regexp.MustCompile(`\{"[^"]+",`).FindAllString(m[1], -1))
	}
	for name, got := range map[string]int{
		"magicEffectNames": len(magicEffectNames), "shootTypeNames": len(shootTypeNames), "combatTypeNames": len(combatTypeNames),
		"ammoTypeNames": len(ammoTypeNames), "ammoActionNames": len(ammoActionNames), "fluidTypeNames": len(fluidTypeNames),
		"skillIdNames": len(skillIdNames),
	} {
		if want := count(name); got != want {
			t.Errorf("%s: %d lines, source %d", name, got, want)
		}
	}
}

func TestRandomRange(t *testing.T) {
	for i := 0; i < 2000; i++ {
		if v := RandomRange(3, 9, DistroUniform); v < 3 || v > 9 {
			t.Fatalf("uniform = %d", v)
		}
		if v := RandomRange(9, 3, DistroNormal); v < 3 || v > 9 {
			t.Fatalf("normal = %d", v)
		}
		if v := RandomRange(3, 9, DistroSquare); v < 3 || v > 9 {
			t.Fatalf("square = %d", v)
		}
	}
	if RandomRange(5, 5, DistroUniform) != 5 {
		t.Error("empty range")
	}
}

var atofOracle = []struct {
	in   string
	bits uint64
}{
	{"0x1p3", 0x4020000000000000},
	{"0X1.8p1", 0x4008000000000000},
	{"0x10", 0x4030000000000000},
	{"0xff", 0x406fe00000000000},
	{"0xFFp-4", 0x402fe00000000000},
	{"0x.8", 0x3fe0000000000000},
	{"0x1.", 0x3ff0000000000000},
	{"0x", 0x0000000000000000},
	{"0xg", 0x0000000000000000},
	{"0x.p1", 0x0000000000000000},
	{"0x1p", 0x3ff0000000000000},
	{"0x1p+", 0x3ff0000000000000},
	{"0x1p+2", 0x4010000000000000},
	{"-0x1.8p1", 0xc008000000000000},
	{"+0x2", 0x4000000000000000},
	{"  0x10 ", 0x4030000000000000},
	{"inf", 0x7ff0000000000000},
	{"INF", 0x7ff0000000000000},
	{"Inf", 0x7ff0000000000000},
	{"-inf", 0xfff0000000000000},
	{"+inf", 0x7ff0000000000000},
	{"infinity", 0x7ff0000000000000},
	{"INFINITY", 0x7ff0000000000000},
	{"infinit", 0x7ff0000000000000},
	{"infx", 0x7ff0000000000000},
	{"in", 0x0000000000000000},
	{"-infinity", 0xfff0000000000000},
	{"nan", 0x7ff8000000000000},
	{"NAN", 0x7ff8000000000000},
	{"-nan", 0xfff8000000000000},
	{"nan(123)", 0x7ff800000000007b},
	{"nan(abc_9)", 0x7ff8000000000000},
	{"nan(", 0x7ff8000000000000},
	{"nan(!)", 0x7ff8000000000000},
	{"nancy", 0x7ff8000000000000},
	{"+nan", 0x7ff8000000000000},
	{"1.5", 0x3ff8000000000000},
	{"  -2.5e3x", 0xc0a3880000000000},
	{".5", 0x3fe0000000000000},
	{"5.", 0x4014000000000000},
	{"1e5", 0x40f86a0000000000},
	{"1e", 0x3ff0000000000000},
	{"1E+", 0x3ff0000000000000},
	{"1e+3", 0x408f400000000000},
	{".", 0x0000000000000000},
	{"-", 0x0000000000000000},
	{".e3", 0x0000000000000000},
	{"1e400", 0x7ff0000000000000},
	{"-1e400", 0xfff0000000000000},
	{"1e-400", 0x0000000000000000},
	{"0x1p2000", 0x7ff0000000000000},
	{"0x1p-2000", 0x0000000000000000},
	{"0x1.fffffffffffffp1023", 0x7fefffffffffffff},
	{"0x1.fffffffffffff8p1023", 0x7ff0000000000000},
	{"0x123456789abcdef0123", 0x44723456789abcdf},
	{"0x0.0000000000001p-1022", 0x0000000000000001},
	{"", 0x0000000000000000},
	{"abc", 0x0000000000000000},
	{"\t\n 7", 0x401c000000000000},
	{"1_0", 0x3ff0000000000000},
	{"1,5", 0x3ff0000000000000},
	{"0b1", 0x0000000000000000},
	{"00x10", 0x0000000000000000},
	{"0x0x1", 0x0000000000000000},
	{"1.7976931348623157e308", 0x7fefffffffffffff},
	{"4.9e-324", 0x0000000000000001},
	{"2.2250738585072014e-308", 0x0010000000000000},
	{"nan(0x1f)", 0x7ff800000000001f},
	{"nan(017)", 0x7ff800000000000f},
	{"nan(12ab)", 0x7ff8000000000000},
	{"nan(1_0)", 0x7ff8000000000000},
	{"nan(0b11)", 0x7ff8000000000000},
	{"nan(99999999999999999999)", 0x7fffffffffffffff},
	{"nan(0x8000000000000)", 0x7ff8000000000000},
	{"nan(0x7ffffffffffff)", 0x7fffffffffffffff},
	{"nan(0xfffffffffffff)", 0x7fffffffffffffff},
	{"nan(0x1ffffffffffff)", 0x7ff9ffffffffffff},
	{"-nan(5)", 0xfff8000000000005},
	{"nan(0)", 0x7ff8000000000000},
	{"nan()", 0x7ff8000000000000},
	{"nan( 5)", 0x7ff8000000000000},
	{"nan(5 )", 0x7ff8000000000000},
	{"nan(08)", 0x7ff8000000000000},
	{"1.5e2x", 0x4062c00000000000},
	{"  -2.25", 0xc002000000000000},
	{"3.", 0x4008000000000000},
	{"1e-2", 0x3f847ae147ae147b},
}

func TestAtofMatchesC(t *testing.T) {
	for _, c := range atofOracle {
		if got := math.Float64bits(Atof(c.in)); got != c.bits {
			t.Errorf("Atof(%q) = %016x (%v), C atof = %016x (%v)", c.in, got, math.Float64frombits(got), c.bits, math.Float64frombits(c.bits))
		}
	}
}

func TestLastXMLError(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "bad.xml")
	if err := os.WriteFile(p, []byte("<houses>\n<house>\n</houses>\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := ParseXMLFile(p)
	got := LastXMLError(err)
	if !strings.HasPrefix(got, "Line: 3, Info: ") || !strings.HasSuffix(got, "\n") || strings.Count(got, "\n") != 1 || strings.Contains(got, "bad.xml") {
		t.Errorf("malformed: %q", got)
	}
	if got := LastXMLError(&XMLError{Path: "x", Msg: "sem linha"}); got != "Info: sem linha\n" {
		t.Errorf("line 0: %q", got)
	}
	missing := filepath.Join(dir, "nao-existe.xml")
	_, err = ParseXMLFile(missing)
	if got := LastXMLError(err); got != "Info: failed to load external entity \""+missing+"\"\n" {
		t.Errorf("missing file: %q", got)
	}
}
