// SPDX-License-Identifier: GPL-3.0-or-later

//
// Generates enums_gen.go from the C++ enum blocks. Without -update, the test
// checks the generated file byte for byte. It skips if reference/ is missing.
//
//	go test ./internal/enums -run TestGeneratedMatchesSource -update

package enums

import (
	"flag"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "reescreve enums_gen.go a partir de reference/3777/src")

// sources lists the headers in generation order.
var sources = []string{"const.h", "enums.h", "thing.h"}

type cppEntry struct {
	Name  string
	Value int64
	Hex   bool // The value came from a plain hexadecimal literal.
}

type cppEnum struct {
	CName   string
	Source  string
	Entries []cppEntry
}

var (
	reBlockComment = regexp.MustCompile(`(?s)/\*.*?\*/`)
	reLineComment  = regexp.MustCompile(`//[^\n]*`)
	reEnum         = regexp.MustCompile(`(?s)\benum\s+(\w+)\s*\{([^}]*)\}`)
)

func srcDir(t testing.TB) string {
	t.Helper()
	dir := filepath.Join("..", "..", "reference", "3777", "src")
	if _, err := os.Stat(filepath.Join(dir, "const.h")); err != nil {
		t.Skip("reference/3777/src is missing")
	}
	return dir
}

func parseEnums(t testing.TB, dir string) []cppEnum {
	t.Helper()
	var out []cppEnum
	known := map[string]int64{} // Names carry across enums (FluidTypes_t uses FluidColors_t).
	for _, f := range sources {
		raw, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			t.Fatal(err)
		}
		text := reBlockComment.ReplaceAllString(string(raw), "")
		text = reLineComment.ReplaceAllString(text, "")
		for _, m := range reEnum.FindAllStringSubmatch(text, -1) {
			e := cppEnum{CName: m[1], Source: f}
			next := int64(0)
			for _, part := range strings.Split(m[2], ",") {
				part = strings.TrimSpace(part)
				if part == "" {
					continue
				}
				name, expr, hasExpr := strings.Cut(part, "=")
				name = strings.TrimSpace(name)
				ent := cppEntry{Name: name}
				if hasExpr {
					expr = strings.TrimSpace(expr)
					v, err := evalExpr(expr, known)
					if err != nil {
						t.Fatalf("%s: %s = %s: %v", e.CName, name, expr, err)
					}
					next = v
					ent.Hex = strings.HasPrefix(strings.ToLower(expr), "0x") && !strings.ContainsAny(expr, " +-<")
				}
				ent.Value = next
				known[name] = next
				next++
				e.Entries = append(e.Entries, ent)
			}
			out = append(out, e)
		}
	}
	return out
}

// evalExpr handles integers, previously seen names, unary -, + and <<.
// As in C++, + binds more tightly than <<.
func evalExpr(s string, known map[string]int64) (int64, error) {
	p := &exprParser{toks: tokenize(s), known: known}
	v, err := p.shift()
	if err != nil {
		return 0, err
	}
	if p.pos != len(p.toks) {
		return 0, fmt.Errorf("unparsed text %q", p.toks[p.pos:])
	}
	return v, nil
}

var reTok = regexp.MustCompile(`0[xX][0-9a-fA-F]+|\d+|\w+|<<|[-+()]`)

func tokenize(s string) []string { return reTok.FindAllString(s, -1) }

type exprParser struct {
	toks  []string
	pos   int
	known map[string]int64
}

func (p *exprParser) peek() string {
	if p.pos < len(p.toks) {
		return p.toks[p.pos]
	}
	return ""
}

func (p *exprParser) shift() (int64, error) {
	v, err := p.add()
	for err == nil && p.peek() == "<<" {
		p.pos++
		var r int64
		if r, err = p.add(); err == nil {
			v <<= uint(r)
		}
	}
	return v, err
}

func (p *exprParser) add() (int64, error) {
	v, err := p.unary()
	for err == nil && (p.peek() == "+" || p.peek() == "-") {
		op := p.peek()
		p.pos++
		var r int64
		if r, err = p.unary(); err == nil {
			if op == "+" {
				v += r
			} else {
				v -= r
			}
		}
	}
	return v, err
}

func (p *exprParser) unary() (int64, error) {
	tok := p.peek()
	p.pos++
	switch {
	case tok == "-":
		v, err := p.unary()
		return -v, err
	case tok == "(":
		v, err := p.shift()
		if err == nil && p.peek() != ")" {
			err = fmt.Errorf("missing )")
		}
		p.pos++
		return v, err
	case tok == "":
		return 0, fmt.Errorf("empty expression")
	case tok[0] >= '0' && tok[0] <= '9':
		return strconv.ParseInt(tok, 0, 64)
	default:
		v, ok := p.known[tok]
		if !ok {
			return 0, fmt.Errorf("unknown name %q", tok)
		}
		return v, nil
	}
}

// goTypeName: "MagicEffect_t" → "MagicEffect"; "skills_t" → "Skills".
func goTypeName(c string) string {
	c = strings.TrimSuffix(c, "_t")
	return strings.ToUpper(c[:1]) + c[1:]
}

// underlying uses uint8 for ReturnValue and int32
// for the other C++ enums.
func underlying(c string) string {
	if c == "ReturnValue" {
		return "uint8"
	}
	return "int32"
}

func render(t testing.TB, enums []cppEnum) []byte {
	t.Helper()
	descriptions := map[string]string{
		"MagicEffect":       "identifies a visual effect displayed at a map position.",
		"ShootEffect":       "identifies a projectile animation between map positions.",
		"SpeakClasses":      "identifies how a speech message is delivered and displayed.",
		"MessageClasses":    "identifies how a text message is displayed by the client.",
		"MapMarks":          "identifies a minimap marker icon.",
		"FluidColors":       "identifies the color associated with a fluid.",
		"FluidTypes":        "identifies the fluid stored in a container or splash.",
		"ClientFluidTypes":  "identifies the fluid appearances encoded in client packets.",
		"Color":             "identifies a color used in client messages and effects.",
		"Icons":             "is a bitmask of status icons displayed by the client.",
		"WeaponType":        "classifies a weapon for combat and equipment rules.",
		"Ammo":              "identifies the ammunition a weapon requires or consumes.",
		"AmmoAction":        "determines what happens to ammunition after an attack.",
		"WieldInfo":         "is a bitmask of equip requirements shown in item descriptions.",
		"Skulls":            "identifies the player-versus-player skull shown by the client.",
		"PartyShields":      "identifies the party status icon shown for a player.",
		"GuildEmblems":      "identifies the guild war emblem shown for a player.",
		"Item":              "identifies item types with predefined IDs.",
		"PlayerFlags":       "identifies permission and restriction flags assigned to player groups.",
		"PlayerCustomFlags": "identifies additional privileges and restrictions assigned to player groups.",
		"DatabaseEngine":    "identifies a persistence backend.",
		"Encryption":        "identifies the password storage scheme.",
		"GuildLevel":        "identifies a guild member's rank.",
		"OperatingSystem":   "identifies the client platform reported at login.",
		"Channels":          "identifies chat channels with predefined IDs.",
		"ViolationAction":   "identifies an action available when handling a rule violation.",
		"RaceType":          "classifies a creature for hit effects and corpse fluids.",
		"CombatType":        "identifies the damage or healing kind of a combat effect.",
		"CombatParam":       "identifies a setting on a combat action.",
		"CallBackParam":     "identifies a callback slot on a combat action.",
		"ConditionParam":    "identifies a setting on a condition.",
		"BlockType":         "identifies what prevented a combat hit from dealing damage.",
		"Reflect":           "identifies the chance or strength of damage reflection.",
		"Increment":         "identifies a flat or percentage modifier to healing or combat values.",
		"Skills":            "identifies a trainable character skill.",
		"Stats":             "identifies a character attribute that conditions and equipment can modify.",
		"LossTypes":         "identifies what a player can lose on death.",
		"FormulaType":       "selects the formula for a combat damage or healing range.",
		"ConditionId":       "identifies the source slot of an active condition.",
		"PlayerSex":         "identifies the character sex used to select outfits.",
		"WarType":           "identifies a side in a guild war.",
		"ReturnValue":       "reports the outcome of a game action.",
	}
	var b strings.Builder
	b.WriteString("// SPDX-License-Identifier: GPL-3.0-or-later\n\n")
	b.WriteString("// Code generated by generate_test.go (go test ./internal/enums -run TestGeneratedMatchesSource -update); DO NOT EDIT.\n\n")
	b.WriteString("package enums\n")
	for _, e := range enums {
		tn := goTypeName(e.CName)
		description, ok := descriptions[tn]
		if !ok {
			t.Fatalf("missing documentation for enum %s", tn)
		}
		fmt.Fprintf(&b, "\n// %s %s\ntype %s %s\n\nconst (\n", tn, description, tn, underlying(e.CName))
		for _, en := range e.Entries {
			if en.Hex {
				fmt.Fprintf(&b, "\t%s %s = 0x%X\n", en.Name, tn, en.Value)
			} else {
				fmt.Fprintf(&b, "\t%s %s = %d\n", en.Name, tn, en.Value)
			}
		}
		b.WriteString(")\n")
	}
	src, err := format.Source([]byte(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	return src
}

func TestGeneratedMatchesSource(t *testing.T) {
	enums := parseEnums(t, srcDir(t))
	want := render(t, enums)
	if *update {
		if err := os.WriteFile("enums_gen.go", want, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile("enums_gen.go")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatal("enums_gen.go differs from the C++ source; run with -update")
	}
}

// TestSourceCounts checks source counts (66 ReturnValue constants in the matrix)
// and catches duplicate names across enums.
func TestSourceCounts(t *testing.T) {
	enums := parseEnums(t, srcDir(t))
	seen := map[string]string{}
	total := 0
	var names []string
	for _, e := range enums {
		names = append(names, e.CName)
		for _, en := range e.Entries {
			if prev, dup := seen[en.Name]; dup {
				t.Errorf("%s is repeated in %s and %s", en.Name, prev, e.CName)
			}
			seen[en.Name] = e.CName
			total++
		}
		if e.CName == "ReturnValue" {
			if len(e.Entries) != 66 {
				t.Errorf("ReturnValue has %d values, matrix lists 66", len(e.Entries))
			}
			for i, en := range e.Entries {
				if en.Value != int64(i) {
					t.Errorf("ReturnValue %s = %d, want %d", en.Name, en.Value, i)
				}
			}
		}
	}
	sort.Strings(names)
	t.Logf("%d enums, %d constants: %s", len(enums), total, strings.Join(names, " "))
}
