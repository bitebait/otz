// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestScanSQLTables(t *testing.T) {
	root := t.TempDir()
	dataDir, modsDir := filepath.Join(root, "data"), filepath.Join(root, "mods")
	luaPath := filepath.Join(dataDir, "nested", "queries.lua")
	modPath := filepath.Join(modsDir, "enabled.xml")
	writeSQLScanFixture(t, luaPath, strings.ReplaceAll(`-- db.query("SELECT * FROM LuaComment")
--[=[ db.query("DELETE FROM LongComment") ]=]
local message = "db.query('SELECT * FROM LuaString')"
other.db.query("SELECT * FROM NotTheDatabase")
local result = { function()
  return db.getResult("SELECT extract(YEAR FROM Timestamp), 'FROM SqlString' FROM ~Players~ JOIN Guilds g ON g.id=1")
end }
db.executeQuery("INSERT OR IGNORE INTO Reports(id) VALUES (" .. reportID .. ")")
db["storeQuery"]("UPDATE ~History~ SET n = " .. n)
db.query("DELETE /* FROM SqlComment */ FROM records; SELECT 1 FROM records -- JOIN SqlComment")
db.query("SELECT 1 FROM " .. db.escapeString(name) .. " JOIN Permanent ON 1")
db.query("SELECT 1 FROM prefix_" .. suffix)
db.query("SELECT 1 FROM ~" .. name .. "~")
db.query("SELECT 1 FROM " .. "main.~Accounts~")
db.query [=[SELECT * FROM LongLiteral]=]
db.query("INSERT INTO Reports(id) VALUES (1) ON DUPLICATE KEY UPDATE column_name=1")
`, "~", "\x60"))
	writeSQLScanFixture(t, modPath, `<mod enabled="yes">
 <action><![CDATA[
  -- db.query("SELECT 1 FROM CDataComment")
  db.query("SELECT 1 FROM CDataTable")
 ]]></action>
 <lib>db.storeQuery("SELECT 1 FROM TextTable WHERE n &lt; 2")</lib>
 <!-- db.query("SELECT 1 FROM XMLComment") -->
 <event><![CDATA[db.query("DELETE FROM SameLine")]]></event>
</mod>`)
	writeSQLScanFixture(t, filepath.Join(modsDir, "off.xml"), `<mod enabled="no"><lib>db.query("SELECT * FROM Disabled")</lib></mod>`)
	writeSQLScanFixture(t, filepath.Join(modsDir, "nested", "ignored.xml"), `<mod enabled="yes"><lib>db.query("SELECT * FROM NestedMod")</lib></mod>`)
	writeSQLScanFixture(t, filepath.Join(dataDir, "ignored.txt"), `db.query("SELECT * FROM NotLua")`)

	luaFile, modFile := sqlScanRelativePath(t, luaPath), sqlScanRelativePath(t, modPath)
	want := []SQLTableRef{
		{Table: "Guilds", File: luaFile, Line: 6},
		{Table: "Players", File: luaFile, Line: 6},
		{Table: "Reports", File: luaFile, Line: 8},
		{Table: "History", File: luaFile, Line: 9},
		{Table: "records", File: luaFile, Line: 10},
		{Table: "Permanent", File: luaFile, Line: 11},
		{Table: "Accounts", File: luaFile, Line: 14},
		{Table: "LongLiteral", File: luaFile, Line: 15},
		{Table: "Reports", File: luaFile, Line: 16},
		{Table: "CDataTable", File: modFile, Line: 4},
		{Table: "TextTable", File: modFile, Line: 6},
		{Table: "SameLine", File: modFile, Line: 8},
	}
	for range 2 {
		got, err := ScanSQLTables(dataDir, modsDir)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("ScanSQLTables = %#v, %v, want %#v", got, err, want)
		}
	}
}

func TestScanSQLTablesPartialErrors(t *testing.T) {
	root := t.TempDir()
	dataDir, modsDir := filepath.Join(root, "data"), filepath.Join(root, "mods")
	badMod := filepath.Join(modsDir, "a-bad.xml")
	goodMod := filepath.Join(modsDir, "b-good.xml")
	luaFile := filepath.Join(dataDir, "queries.lua")
	writeSQLScanFixture(t, luaFile, `db.query("SELECT * FROM LuaTable")`)
	writeSQLScanFixture(t, badMod, `<mod enabled="yes"><lib></mod>`)
	writeSQLScanFixture(t, goodMod, `<mod enabled="1"><lib>db.query("SELECT * FROM ModTable")</lib></mod>`)
	want := []SQLTableRef{
		{Table: "LuaTable", File: sqlScanRelativePath(t, luaFile), Line: 1},
		{Table: "ModTable", File: sqlScanRelativePath(t, goodMod), Line: 1},
	}
	got, err := ScanSQLTables(dataDir, modsDir)
	if err == nil || !strings.Contains(err.Error(), badMod) || !slices.Equal(got, want) {
		t.Fatalf("ScanSQLTables with malformed mod = %#v, %v", got, err)
	}
	missing := filepath.Join(root, "missing")
	got, err = ScanSQLTables(missing, modsDir)
	if err == nil || !strings.Contains(err.Error(), missing) || !slices.Equal(got, want[1:]) {
		t.Fatalf("ScanSQLTables with missing data = %#v, %v", got, err)
	}
	got, err = ScanSQLTables(dataDir, missing)
	if err == nil || !strings.Contains(err.Error(), missing) || !slices.Equal(got, want[:1]) {
		t.Fatalf("ScanSQLTables with missing mods = %#v, %v", got, err)
	}
}

func TestScanSQLTablesOriginalDatapack(t *testing.T) {
	needRef(t)
	path := filepath.Join(refData, "talkactions", "scripts", "reports.lua")
	got, err := ScanSQLTables(refData, filepath.Join(refRoot, "mods"))
	if err != nil {
		t.Fatal(err)
	}
	file := sqlScanRelativePath(t, path)
	for _, table := range []string{"players", "server_reports"} {
		want := SQLTableRef{Table: table, File: file, Line: 8}
		if !slices.Contains(got, want) {
			t.Errorf("missing original table reference %#v", want)
		}
	}
}

func writeSQLScanFixture(t *testing.T, path, source string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
}

func sqlScanRelativePath(t *testing.T, path string) string {
	t.Helper()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(cwd, abs)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.ToSlash(rel)
}

func FuzzDatapackSQLSources(f *testing.F) {
	f.Add(uint16(1), uint8(0), true)
	f.Add(uint16(2), uint8(1), false)
	f.Add(uint16(3), uint8(2), true)
	f.Fuzz(func(t *testing.T, id uint16, variant uint8, enabled bool) {
		root := t.TempDir()
		dataDir, modsDir := filepath.Join(root, "data"), filepath.Join(root, "mods")
		luaPath, modPath := filepath.Join(dataDir, "query.lua"), filepath.Join(modsDir, "sample.xml")
		table := fmt.Sprintf("Table_%d", id)
		scope := `db.query("SELECT * FROM " .. "` + table + `")`
		switch variant % 3 {
		case 1:
			scope = `db.query("SELECT * FROM " .. dynamicName)`
		case 2:
			scope = `other.query("SELECT * FROM ` + table + `")`
		}
		fuzzDatapackWrite(t, luaPath, "-- db.query(\"SELECT * FROM Ignored\")\n"+scope+"\n")
		fuzzDatapackWrite(t, modPath, fmt.Sprintf(`<mod enabled="%t"><action><![CDATA[
db.storeQuery("SELECT * FROM Mod_%d")
]]></action></mod>`, enabled, id))
		var want []SQLTableRef
		if variant%3 == 0 {
			want = append(want, SQLTableRef{Table: table, File: sqlScanRelativePath(t, luaPath), Line: 2})
		}
		if enabled {
			want = append(want, SQLTableRef{Table: fmt.Sprintf("Mod_%d", id), File: sqlScanRelativePath(t, modPath), Line: 2})
		}
		for range 2 {
			got, err := ScanSQLTables(dataDir, modsDir)
			if err != nil || !slices.Equal(got, want) {
				t.Fatalf("wrong SQL inventory: %v, %v, want %v", got, err, want)
			}
		}
	})
}

func FuzzLiteralSQLTables(f *testing.F) {
	for _, seed := range []struct {
		query  string
		tables []string
	}{
		{"SELECT * FROM (SELECT * FROM inner_table) q JOIN outer_table ON 1", []string{"inner_table", "outer_table"}},
		{"INSERT INTO \"journal\" VALUES ('FROM ignore_me'); UPDATE LOW_PRIORITY accounts SET n = 1", []string{"journal", "accounts"}},
		{"SELECT 1 FROM /* skipped */ `table`", []string{"table"}},
		{"DELETE # comment\nFROM entries", []string{"entries"}},
	} {
		if got := literalSQLTables(seed.query); !slices.Equal(got, seed.tables) {
			f.Fatalf("literalSQLTables(%q) = %v, want %v", seed.query, got, seed.tables)
		}
		f.Add(seed.query, uint16(1), uint8(0))
	}
	f.Fuzz(func(t *testing.T, raw string, id uint16, variant uint8) {
		if len(raw) > 1024 {
			t.Skip()
		}
		matches := literalSQLTables(raw)
		if !slices.Equal(matches, literalSQLTables(raw)) {
			t.Fatal("non-deterministic SQL tokens")
		}
		for _, table := range matches {
			if table == "" || strings.ContainsRune(table, 0) {
				t.Fatalf("invalid literal table name: %q", table)
			}
		}
		first, second := fmt.Sprintf("Items_%d", id), fmt.Sprintf("History_%d", id)
		gap := []string{" ", " /* FROM skipped */ ", "\n\t"}[variant%3]
		query := "SeLeCt * FROM" + gap + "main.\"" + first + "\" JOIN (SELECT * FROM " + second + ") h ON 1"
		want := []string{first, second}
		if got := literalSQLTables(query); !slices.Equal(got, want) {
			t.Fatalf("wrong table tokens: %v, want %v", got, want)
		}
		query = "INSERT INTO" + gap + first + " VALUES (1); UPDATE IGNORE" + gap + second + " SET n = 1"
		if got := literalSQLTables(query); !slices.Equal(got, want) {
			t.Fatalf("wrong write statement tokens: %v, want %v", got, want)
		}
	})
}
