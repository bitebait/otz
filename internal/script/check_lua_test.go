// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckLuaSyntax(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{
			name: "valid sources are never run",
			files: map[string]string{
				"data/lib/startup.lua":                   "\ufeff#!/usr/bin/lua\nerror('library ran')",
				"data/actions/actions.xml":               `<actions><action event="script" value="nested/switch.lua"/></actions>`,
				"data/actions/scripts/nested/switch.lua": `error("script ran")`,
				"data/actions/scripts/unused.lua":        `not valid Lua +`,
				"mods/disabled.xml":                      `<mod name="disabled" enabled="no"><action script="missing.lua"/></mod>`,
			},
		},
		{
			name: "unexpected comma in a shared library",
			files: map[string]string{
				"data/lib/constants.lua": "local other = 1\nlocal value = 0,\nlocal nextValue = 1\n",
			},
			want: "data/lib/constants.lua:3:",
		},
		{
			name: "repeated attribute references report one compiler error",
			files: map[string]string{
				"data/actions/actions.xml": `<actions>
<action script="switch.lua"/>
<action event="SCRIPT" value="switch.lua"/>
<action event="function" script="missing.lua" value="increaseItemId"/>
<talkaction script="unregistered.lua"/>
</actions>`,
				"data/actions/scripts/switch.lua": "\nbreak\n",
			},
			want: "data/actions/scripts/switch.lua:2:",
		},
		{
			name: "unexpected end of a registered file",
			files: map[string]string{
				"data/actions/actions.xml":        `<actions><action script="switch.lua"/></actions>`,
				"data/actions/scripts/switch.lua": "function onUse()\n  return true\n",
			},
			want: "data/actions/scripts/switch.lua:3:",
		},
		{
			name: "inline script uses its XML source line",
			files: map[string]string{
				"data/actions/actions.xml": `<actions>
<action script="cdata"><![CDATA[
local value = ,
]]></action>
</actions>`,
			},
			want: "data/actions/actions.xml:3:",
		},
		{
			name: "missing file points to the XML registration",
			files: map[string]string{
				"data/movements/movements.xml": `<movements>
<movement event="script" value="missing.lua"/>
</movements>`,
			},
			want: "data/movements/movements.xml:2:",
		},
		{
			name: "enabled mod script",
			files: map[string]string{
				"mods/active.xml":         `<mod name="active" enabled="yes"><action script="switch.lua"/></mod>`,
				"mods/scripts/switch.lua": "local value = ,",
			},
			want: "mods/scripts/switch.lua:1:",
		},
		{
			name: "NPC directory ignores XML indexes",
			files: map[string]string{
				"data/npc/npcs.xml":     `<npcs><npc script="missing.lua"/></npcs>`,
				"data/npc/metadata.xml": `<metadata script="missing.lua"/>`,
			},
		},
		{
			name: "invalid NPC XML still reports an error",
			files: map[string]string{
				"data/npc/guide.xml": "",
			},
			want: "data/npc/guide.xml:1:",
		},
		{
			name: "mod NPC root is still required",
			files: map[string]string{
				"mods/npc/index.xml": `<npcs/>`,
			},
			want: "mods/npc/index.xml:1:",
		},
		{
			name: "NPC script",
			files: map[string]string{
				"data/npc/guide.xml":         `<npc name="Guide" script="|DATA|/guide.lua"/>`,
				"data/npc/scripts/guide.lua": "local value = ,",
			},
			want: "data/npc/scripts/guide.lua:1:",
		},
		{
			name: "registered raid script",
			files: map[string]string{
				"data/raids/raids.xml":           `<raids><raid name="Example" interval2="60"/></raids>`,
				"data/raids/Example.xml":         `<raid><script delay="500" file="example.lua"/></raid>`,
				"data/raids/scripts/example.lua": "local value = ,",
			},
			want: "data/raids/scripts/example.lua:1:",
		},
		{
			name: "registered monster spell script",
			files: map[string]string{
				"data/monster/monsters.xml":       `<monsters><monster name="Example" file="example.xml"/></monsters>`,
				"data/monster/example.xml":        `<monster><attacks><attack script="example.lua"/></attacks></monster>`,
				"data/spells/scripts/example.lua": "local value = ,",
			},
			want: "data/spells/scripts/example.lua:1:",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			for name, source := range tt.files {
				path := filepath.Join(root, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				writeFile(t, path, source)
			}
			errs := CheckLuaSyntax(filepath.Join(root, "data"), filepath.Join(root, "mods"))
			if tt.want == "" {
				if len(errs) != 0 {
					t.Fatalf("unexpected diagnostics: %v", errs)
				}
				return
			}
			want := filepath.Join(root, filepath.FromSlash(tt.want))
			if len(errs) != 1 || !strings.HasPrefix(errs[0].Error(), want) {
				t.Fatalf("diagnostics = %v, want a single diagnostic starting with %q", errs, want)
			}
		})
	}
}
