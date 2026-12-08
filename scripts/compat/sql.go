package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var (
	reCreateTable = regexp.MustCompile("(?i)^CREATE TABLE\\s+(?:IF NOT EXISTS\\s+)?[`\"]?(\\w+)[`\"]?")
	reColumn      = regexp.MustCompile("^\\s*[`\"](\\w+)[`\"]\\s+\\w+")
	reOtherDDL    = regexp.MustCompile("(?i)^(CREATE\\s+(?:UNIQUE\\s+)?(?:INDEX|TRIGGER)|ALTER TABLE)\\s+(?:IF NOT EXISTS\\s+)?[`\"]?(\\w+)")
	reDBVersion   = regexp.MustCompile(`(?i)db_version'\s*,\s*(\d+)`)
)

type sqlTable struct {
	line int
	cols []string
}

func parseSchema(root, rel string) (map[string]*sqlTable, []string, string, error) {
	f, err := readLines(root, rel)
	if err != nil {
		return nil, nil, "", err
	}
	tabs := map[string]*sqlTable{}
	var other []string
	ver := ""
	var cur *sqlTable
	for i, l := range f.Lines {
		if m := reCreateTable.FindStringSubmatch(l); m != nil {
			cur = &sqlTable{line: i + 1}
			tabs[m[1]] = cur
			continue
		}
		if m := reDBVersion.FindStringSubmatch(l); m != nil {
			ver = m[1]
		}
		if cur != nil {
			if strings.HasPrefix(strings.TrimSpace(l), ")") {
				cur = nil
				continue
			}
			if m := reColumn.FindStringSubmatch(l); m != nil {
				cur.cols = append(cur.cols, m[1])
			}
			continue
		}
		if m := reOtherDDL.FindStringSubmatch(l); m != nil {
			other = append(other, strings.ToUpper(strings.Fields(m[1])[len(strings.Fields(m[1]))-1])+" "+m[2]+" ("+loc(rel, i+1)+")")
		}
	}
	return tabs, other, ver, nil
}

const sqlSchemaObjectsNote = "Indexes, triggers, and ALTER outside CREATE TABLE"

func buildSQL(root string) (*Section, error) {
	my, myOther, myVer, err := parseSchema(root, "schemas/mysql.sql")
	if err != nil {
		return nil, err
	}
	sq, sqOther, sqVer, err := parseSchema(root, "schemas/sqlite.sql")
	if err != nil {
		return nil, err
	}
	s := &Section{ID: "sql", Title: "SQL tables (schemas/mysql.sql and schemas/sqlite.sql)", Owner: "Database",
		Source: "schemas/*.sql", Unit: "table",
		Header: []string{"Table", "MySQL columns", "SQLite columns", "MySQL", "SQLite", "Column differences", "Area", "Status"}}
	names := map[string]bool{}
	for k := range my {
		names[k] = true
	}
	for k := range sq {
		names[k] = true
	}
	for _, n := range sortedKeys(names) {
		a, b := my[n], sq[n]
		ca, cb, la, lb, diff := "—", "—", "—", "—", ""
		if a != nil {
			ca, la = strconv.Itoa(len(a.cols)), loc("schemas/mysql.sql", a.line)
		}
		if b != nil {
			cb, lb = strconv.Itoa(len(b.cols)), loc("schemas/sqlite.sql", b.line)
		}
		if a != nil && b != nil {
			ma, mb := map[string]bool{}, map[string]bool{}
			for _, c := range a.cols {
				ma[c] = true
			}
			for _, c := range b.cols {
				mb[c] = true
			}
			var d []string
			for _, c := range a.cols {
				if !mb[c] {
					d = append(d, "MySQL only: "+c)
				}
			}
			for _, c := range b.cols {
				if !ma[c] {
					d = append(d, "SQLite only: "+c)
				}
			}
			diff = strings.Join(d, "; ")
		} else {
			diff = "table present in only one schema"
		}
		if diff == "" {
			diff = "—"
		}
		s.add(n, n, ca, cb, la, lb, diff, "Database")
	}
	s.Notes = append(s.Notes,
		"Go status reflects DDL or SQL usage in internal/persist. Observed usage covers individual operations and does not establish schema parity.",
		fmt.Sprintf("%d tables in MySQL, %d in SQLite; db_version in schemas: mysql=%s sqlite=%s.", len(my), len(sq), myVer, sqVer),
		fmt.Sprintf(sqlSchemaObjectsNote+" — MySQL: %d, SQLite: %d: %s | %s", len(myOther), len(sqOther), strings.Join(myOther, ", "), strings.Join(sqOther, ", ")),
		"SQLite name lookups (D232): `accountNameLookup` uses `sqliteLikeLiteral` to escape `\\`, `%`, and `_` for `LIKE` queries. `LoadPlayer` and game login use the player name resolver. On SQLite it selects candidates using ASCII case-insensitive equality, then matches stored name bytes with supported ASCII case equivalence and rejects ambiguous matches (D355). Game login selects an active character in the account and world and binds admission to its GUID. r3777 checks the character name byte for byte during credential verification and later loads it with SQL `LIKE` without `ESCAPE` (`src/iologindata.cpp:232–272,380–391`, `src/databasesqlite.cpp:149–169`).",
		"The `players.conditions` header requires TYPE, ID, TICKS, BUFF, and SUBID in that order. An invalid header ends the read and the next save omits the remaining data. EOF between tags following a complete value and duplicate body TICKS were verified only for ATTRIBUTES. The second TICKS replaces 1000 with 2000 ms, and both cases save as a canonical blob. With more than 7 skills or 5 stats, the record stays opaque and reads resume after END (D52). `src/condition.cpp:57–66,93–100,235–274,338–346,371–421`, `src/iologindata.cpp:449–462,849–864` ↔ `internal/world/condition_blob.go:23–56,64–98,125–174,276–317`, `internal/world.Test.*ConditionBlobHeader`, `internal/world.Test.*ConditionAttributesEOFAndBodyTicks`, `internal/world.Test.*ConditionBlobAttributeVectors`.")
	return s, nil
}
