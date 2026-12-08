// SPDX-License-Identifier: GPL-3.0-or-later

package datapack_test

import (
	"bytes"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/script"
	"github.com/bitebait/otz/internal/tools"
)

func malformedXML(root string) []struct{ name, body, detail string } {
	return []struct{ name, body, detail string }{
		{"mismatched_tag", "<" + root + ">\n<entry></" + root + ">", "tag mismatch"},
		{"truncated", "<" + root + ">\n<entry/>", "Premature end"},
		{"duplicate_attribute", "<" + root + ">\n<entry id=\"1\" id=\"2\"/></" + root + ">", "Attribute id redefined"},
		{"unquoted_attribute", "<" + root + ">\n<entry id=1/></" + root + ">", "unquoted"},
	}
}

func writeEdgeXML(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name+".xml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func checkMalformedXML[T any](t *testing.T, root string, load func(string) (*T, []datapack.Warning, error)) {
	t.Helper()
	t.Run(root, func(t *testing.T) {
		for _, tc := range malformedXML(root) {
			t.Run(tc.name, func(t *testing.T) {
				path := writeEdgeXML(t, t.TempDir(), root, tc.body)
				data, warnings, err := load(path)
				var xmlErr *tools.XMLError
				if data != nil || !errors.As(err, &xmlErr) {
					t.Fatalf("load returned data=%t, error=%v (%T), want *tools.XMLError", data != nil, err, err)
				}
				if xmlErr.Path != path || xmlErr.Line != 2 || xmlErr.Col < 1 || !strings.Contains(xmlErr.Msg, tc.detail) {
					t.Errorf("diagnostic = %+v, want %q at %s:2", xmlErr, tc.detail, path)
				}
				if len(warnings) != 2 || warnings[1].Msg != tools.LastXMLError(err) {
					t.Errorf("warnings = %v, want loader warning and XML diagnostic", warnings)
				}
			})
		}
	})
}

func TestDatapackLoadMalformedXMLEdges(t *testing.T) {
	checkMalformedXML(t, "monsters", func(path string) (*datapack.Monsters, []datapack.Warning, error) {
		return datapack.LoadMonsters(path, nil)
	})
	checkMalformedXML(t, "npc", func(path string) (*datapack.NpcType, []datapack.Warning, error) {
		return datapack.LoadNpc(path, datapack.NpcOptions{})
	})
	checkMalformedXML(t, "raids", datapack.LoadRaids)
	checkMalformedXML(t, "stages", func(path string) (*datapack.Stages, []datapack.Warning, error) {
		return datapack.LoadStages(path, true, 0)
	})
	checkMalformedXML(t, "groups", datapack.LoadGroups)
	checkMalformedXML(t, "vocations", datapack.LoadVocations)
	checkMalformedXML(t, "outfits", datapack.LoadOutfits)
}

func TestDatapackLoadInvalidAttributeEdges(t *testing.T) {
	t.Run("monsters", func(t *testing.T) {
		dir := t.TempDir()
		path := writeEdgeXML(t, dir, "monsters", `<monsters><monster name="Edge" file="edge.xml"/></monsters>`)
		writeEdgeXML(t, dir, "edge", `<monster name="Edge" race="invalid"/>`)
		monsters, warnings, err := datapack.LoadMonsters(path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if mon := monsters.Get("Edge"); mon == nil || mon.Race != enums.RACE_BLOOD {
			t.Errorf("monster = %v, want default blood race", mon)
		}
		checkEdgeWarning(t, warnings, "Unknown race type invalid")
	})
	t.Run("raids", func(t *testing.T) {
		path := writeEdgeXML(t, t.TempDir(), "raids", `<raids><raid name="Edge" interval2="invalid"/></raids>`)
		raids, warnings, err := datapack.LoadRaids(path)
		if err != nil || raids.Len() != 0 {
			t.Fatalf("invalid interval should skip the raid: %v", err)
		}
		checkEdgeWarning(t, warnings, "interval2 tag missing or divided by 0 for raid Edge")
	})
	t.Run("stages", func(t *testing.T) {
		path := writeEdgeXML(t, t.TempDir(), "stages", `<stages><stage minlevel="1" maxlevel="2" multiplier="invalid"/></stages>`)
		stages, warnings, err := datapack.LoadStages(path, true, 0)
		if err != nil || len(warnings) != 0 {
			t.Fatalf("load stages: %v, warnings=%v", err, warnings)
		}
		if got := stages.Ranges(); len(got) != 1 || got[0] != (datapack.StageRange{Low: 1, High: 2, Mul: 0}) {
			t.Errorf("ranges = %v, want one stage with multiplier zero", got)
		}
	})
	t.Run("groups", func(t *testing.T) {
		path := writeEdgeXML(t, t.TempDir(), "groups", `<groups><group id="1" flags="invalid"/></groups>`)
		groups, warnings, err := datapack.LoadGroups(path)
		if err != nil || len(warnings) != 0 {
			t.Fatalf("load groups: %v, warnings=%v", err, warnings)
		}
		if group, ok := groups.Lookup(1); !ok || group.Flags != 0 {
			t.Errorf("group = %v, want flags zero", group)
		}
	})
	t.Run("vocations", func(t *testing.T) {
		path := writeEdgeXML(t, t.TempDir(), "vocations", `<vocations><vocation id="1" gainhp="invalid"/></vocations>`)
		vocations, warnings, err := datapack.LoadVocations(path)
		if err != nil || len(warnings) != 0 {
			t.Fatalf("load vocations: %v, warnings=%v", err, warnings)
		}
		if voc, ok := vocations.Lookup(1); !ok || voc.Gain[datapack.GainHealth] != 0 {
			t.Errorf("vocation = %v, want health gain zero", voc)
		}
	})
	t.Run("outfits", func(t *testing.T) {
		path := writeEdgeXML(t, t.TempDir(), "outfits", `<outfits><outfit id="1"><list looktype="128" gender="1" requirement="invalid"/></outfit></outfits>`)
		outfits, warnings, err := datapack.LoadOutfits(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := outfits.All(); len(got) != 1 || got[0].Requirement != datapack.RequirementBoth {
			t.Errorf("outfits = %v, want one outfit with default requirement", got)
		}
		checkEdgeWarning(t, warnings, "Unknown requirement tag value")
	})
}

func checkEdgeWarning(t *testing.T, warnings []datapack.Warning, detail string) {
	t.Helper()
	if len(warnings) != 1 || !strings.Contains(warnings[0].Msg, detail) {
		t.Errorf("warnings = %v, want one warning containing %q", warnings, detail)
	}
}

type eventXMLLoader interface {
	LoadFromXml() bool
	IsLoaded() bool
	Stats() script.EventStats
	Interface() *luavm.Interface
}

func TestEventLoadXMLEdges(t *testing.T) {
	for _, tc := range []struct {
		root, invalidEntry, warning string
		newLoader                   func(*script.Deps) eventXMLLoader
	}{
		{"actions", `<action itemid="100" function="invalid"/>`, `Function "invalid" does not exist`, func(d *script.Deps) eventXMLLoader { return script.NewActions(d) }},
		{"movements", `<movevent type="invalid"/>`, "Unknown event type", func(d *script.Deps) eventXMLLoader { return script.NewMoveEvents(d) }},
		{"creaturescripts", `<event name="edge" type="invalid"/>`, "No valid type for creature event", func(d *script.Deps) eventXMLLoader { return script.NewCreatureEvents(d) }},
		{"globalevents", `<globalevent name="edge" type="invalid"/>`, "No valid type", func(d *script.Deps) eventXMLLoader { return script.NewGlobalEvents(d) }},
		{"talkactions", `<talkaction default="invalid"/>`, "No words for TalkAction", func(d *script.Deps) eventXMLLoader { return script.NewTalkActions(d) }},
		{"spells", `<instant name="edge" default="invalid"/>`, "No words for TalkAction", func(d *script.Deps) eventXMLLoader { return script.NewSpells(d) }},
		{"weapons", `<melee function="default"/>`, "Weapon without id", func(d *script.Deps) eventXMLLoader { return script.NewWeapons(d) }},
	} {
		t.Run(tc.root, func(t *testing.T) {
			for _, bad := range malformedXML(tc.root) {
				t.Run(bad.name, func(t *testing.T) {
					loader, log := loadEventXMLFixture(t, tc.root, bad.body, tc.newLoader)
					if loader.LoadFromXml() || loader.IsLoaded() || loader.Stats() != (script.EventStats{}) {
						t.Errorf("malformed XML was accepted: %+v", loader.Stats())
					}
					if !strings.Contains(log.String(), "Cannot open "+tc.root+".xml file.") ||
						!strings.Contains(log.String(), "Line: 2, Info:") || !strings.Contains(log.String(), bad.detail) {
						t.Errorf("log = %q, want XML diagnostic for %s:2", log, tc.root)
					}
				})
			}
			t.Run("invalid_entry", func(t *testing.T) {
				loader, log := loadEventXMLFixture(t, tc.root, "<"+tc.root+">"+tc.invalidEntry+"</"+tc.root+">", tc.newLoader)
				if !loader.LoadFromXml() || !loader.IsLoaded() {
					t.Fatal("well-formed XML should load")
				}
				if stats := loader.Stats(); stats.Nodes != 1 || stats.Loaded != 0 || stats.Registered != 0 {
					t.Errorf("stats = %+v, want one rejected event", stats)
				}
				if !strings.Contains(log.String(), tc.warning) {
					t.Errorf("log = %q, want %q", log, tc.warning)
				}
			})
		})
	}
}

func xmlSyntaxCases(root string) []struct{ name, body, detail string } {
	return []struct{ name, body, detail string }{
		{"empty", "", "Document is empty"},
		{"truncated", "<" + root + `><entry id="1`, "unexpected EOF"},
		{"unclosed_tag", "<" + root + "><entry>", "Premature end of data in tag entry"},
		{"invalid_attribute", "<" + root + "><entry id=1/></" + root + ">", "unquoted"},
	}
}

func TestDatapackXMLSyntaxDiagnostics(t *testing.T) {
	checkXMLSyntax(t, "monsters", func(path string) (*datapack.Monsters, []datapack.Warning, error) {
		return datapack.LoadMonsters(path, nil)
	})
	checkXMLSyntax(t, "npc", func(path string) (*datapack.NpcType, []datapack.Warning, error) {
		return datapack.LoadNpc(path, datapack.NpcOptions{})
	})
	checkXMLSyntax(t, "raids", datapack.LoadRaids)
}

func checkXMLSyntax[T any](t *testing.T, root string, load func(string) (*T, []datapack.Warning, error)) {
	t.Helper()
	t.Run(root, func(t *testing.T) {
		for _, tc := range xmlSyntaxCases(root) {
			t.Run(tc.name, func(t *testing.T) {
				path := writeEdgeXML(t, t.TempDir(), root, tc.body)
				data, warnings, err := load(path)
				var xmlErr *tools.XMLError
				if data != nil || !errors.As(err, &xmlErr) {
					t.Fatalf("data=%t, error=%v (%T), want *tools.XMLError", data != nil, err, err)
				}
				if xmlErr.Path != path || xmlErr.Line != 1 || xmlErr.Col < 1 || !strings.Contains(xmlErr.Msg, tc.detail) {
					t.Errorf("XML diagnostic = %v, want %q at %s:1", xmlErr, tc.detail, path)
				}
				if len(warnings) != 2 || warnings[1].Msg != tools.LastXMLError(err) {
					t.Errorf("warnings = %v, want loader warning and XML diagnostic", warnings)
				}
			})
		}
	})
}

func TestDatapackXMLAttributeRanges(t *testing.T) {
	for _, value := range []string{"-1", "101"} {
		t.Run("monsters/staticattack="+value, func(t *testing.T) {
			dir := t.TempDir()
			path := writeEdgeXML(t, dir, "monsters", `<monsters><monster name="Edge" file="edge.xml"/></monsters>`)
			writeEdgeXML(t, dir, "edge", `<monster name="Edge"><flags><flag staticattack="`+value+`"/></flags></monster>`)
			monsters, warnings, err := datapack.LoadMonsters(path, nil)
			if err != nil || monsters == nil {
				t.Fatalf("load monsters: %v", err)
			}
			if mon := monsters.Get("Edge"); mon == nil || mon.StaticAttackChance != 0 {
				t.Errorf("monster = %v, want zero static attack chance", mon)
			}
			checkEdgeWarning(t, warnings, "staticattack lower than 0 or greater than 100")
		})
	}
	for _, value := range []string{"invalid", "4294967296"} {
		t.Run("npc/idleinterval="+value, func(t *testing.T) {
			path := writeEdgeXML(t, t.TempDir(), "edge", `<npc name="Edge"><interaction idleinterval="`+value+`"/></npc>`)
			npc, warnings, err := datapack.LoadNpc(path, datapack.NpcOptions{})
			if err != nil || npc == nil || npc.IdleInterval() != 0 {
				t.Fatalf("load NPC: %v, want zero idle interval", err)
			}
			checkEdgeWarning(t, warnings, "idleinterval is zero")
		})
	}
	for _, value := range []string{"-1", "2147483648"} {
		t.Run("raids/interval2="+value, func(t *testing.T) {
			path := writeEdgeXML(t, t.TempDir(), "raids", `<raids><raid name="Edge" interval2="`+value+`"/></raids>`)
			raids, warnings, err := datapack.LoadRaids(path)
			if err != nil || raids == nil || raids.Len() != 0 {
				t.Fatalf("load raids: %v, want raid with invalid interval skipped", err)
			}
			checkEdgeWarning(t, warnings, "interval2 tag missing or divided by 0 for raid Edge")
		})
	}
}

func TestEventXMLMalformedCases(t *testing.T) {
	for _, tc := range []struct {
		root, entry, warning string
		newLoader            func(*script.Deps) eventXMLLoader
		checkRange           func(*testing.T, eventXMLLoader)
	}{
		{
			root:      "spells",
			entry:     `<instant name="Edge" words="edge" function="levitate" level="2147483648" blocktype="invalid"/>`,
			warning:   `Blocktype "invalid" does not exist`,
			newLoader: func(d *script.Deps) eventXMLLoader { return script.NewSpells(d) },
			checkRange: func(t *testing.T, loader eventXMLLoader) {
				spell := loader.(*script.Spells).GetInstantSpellByWords("edge")
				if spell == nil || spell.Level() != math.MinInt32 || spell.BlockingSolid() || spell.BlockingCreature() {
					t.Error("expected spell with narrowed level and default blocking flags")
				}
			},
		},
		{
			root:      "movements",
			entry:     `<movevent type="stepin" function="onstepinfield" fromid="4294967296" toid="4294967296"/>`,
			warning:   `Malformed entry (from item: "4294967296", to item: "4294967296")`,
			newLoader: func(d *script.Deps) eventXMLLoader { return script.NewMoveEvents(d) },
			checkRange: func(t *testing.T, loader eventXMLLoader) {
				if events, _, _, _, _ := loader.(*script.MoveEvents).Counts(); events != 0 {
					t.Errorf("events = %d, want no events for the invalid range", events)
				}
			},
		},
	} {
		t.Run(tc.root, func(t *testing.T) {
			for _, bad := range xmlSyntaxCases(tc.root) {
				t.Run(bad.name, func(t *testing.T) {
					loader, log := loadEventXMLFixture(t, tc.root, bad.body, tc.newLoader)
					if loader.LoadFromXml() || loader.IsLoaded() || loader.Stats() != (script.EventStats{}) {
						t.Errorf("malformed XML was accepted: %+v", loader.Stats())
					}
					if !strings.Contains(log.String(), "Cannot open "+tc.root+".xml file.") ||
						!strings.Contains(log.String(), "Line: 1, Info:") || !strings.Contains(log.String(), bad.detail) {
						t.Errorf("log = %q, want XML diagnostic for %s:1", log, tc.root)
					}
				})
			}
			t.Run("outside_int32", func(t *testing.T) {
				loader, log := loadEventXMLFixture(t, tc.root, "<"+tc.root+">"+tc.entry+"</"+tc.root+">", tc.newLoader)
				if !loader.LoadFromXml() || !loader.IsLoaded() || loader.Stats().Nodes != 1 {
					t.Fatalf("expected document with one event, got %+v: %s", loader.Stats(), log)
				}
				if !strings.Contains(log.String(), tc.warning) {
					t.Errorf("log = %q, want %q", log, tc.warning)
				}
				tc.checkRange(t, loader)
			})
		})
	}
}

func loadEventXMLFixture(t *testing.T, root, body string, newLoader func(*script.Deps) eventXMLLoader) (eventXMLLoader, *bytes.Buffer) {
	t.Helper()
	dir := t.TempDir()
	for _, lib := range []string{filepath.Join(dir, "lib"), filepath.Join(dir, root, "lib")} {
		if err := os.MkdirAll(lib, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeEdgeXML(t, filepath.Join(dir, root), root, body)
	log := new(bytes.Buffer)
	stack := luavm.NewEnvStack(log)
	loader := newLoader(&script.Deps{
		DataDir: dir + string(os.PathSeparator),
		Stack:   stack,
		Binder:  script.NewBinder(script.BinderOptions{Stack: stack}),
	})
	t.Cleanup(loader.Interface().Close)
	return loader, log
}
