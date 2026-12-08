// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/config"
)

func TestDefaultMotdMatchesAcrossDatabaseSeeds(t *testing.T) {
	const want = "Welcome to OTZ!"
	seed := regexp.MustCompile(`(?im)^[\t ]*INSERT\s+INTO\s+["\x60]?server_motd["\x60]?\s+VALUES\s*\(\s*\d+\s*,\s*(?:\d+\s*,\s*)?'([^;]*)'\s*\)\s*;`)
	for _, tc := range []struct {
		name string
		path string
	}{
		{name: "MySQL schema", path: "../../schemas/mysql.sql"},
		{name: "SQLite schema", path: "../../schemas/sqlite.sql"},
		{name: "legacy migration"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var statements string
			if tc.path == "" {
				d := &fakeDB{engine: EngineMySQL}
				NewManager(d, ManagerConfig{}, quiet).migrate0()
				statements = strings.Join(d.queries, "\n")
			} else {
				data, err := os.ReadFile(tc.path)
				if err != nil {
					t.Fatal(err)
				}
				statements = string(data)
			}
			matches := seed.FindAllStringSubmatch(statements, -1)
			if len(matches) != 1 {
				t.Fatalf("found %d MOTD inserts, want 1", len(matches))
			}
			if got := matches[0][1]; got != want {
				t.Errorf("default MOTD = %q, want %q", got, want)
			}
		})
	}
	t.Run("configuration template", func(t *testing.T) {
		cfg, err := config.Load(filepath.Join("..", "..", "config.lua.dist"))
		if err != nil {
			t.Fatal(err)
		}
		if got := cfg.String(config.Motd); got != want {
			t.Errorf("default MOTD = %q, want %q", got, want)
		}
	})
}
