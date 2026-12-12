// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"path/filepath"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/tools"
)

func formulaCatalog(t *testing.T) *items.Catalog {
	t.Helper()
	itemDir := filepath.Join("..", "..", "data", "items")
	catalog, _, err := items.Load(filepath.Join(itemDir, "items.otb"),
		filepath.Join("testdata", "formula_items.xml"), items.Options{
			SkipItemsVersion:  true,
			RandomizationPath: filepath.Join(itemDir, "randomization.xml"),
		})
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func formulaGame(t *testing.T, cfg string) *Game {
	t.Helper()
	g := NewGame(formulaCatalog(t), nil)
	g.Config = testConfig(t, combatCfg+cfg)
	clockAt(g, 10_000)
	return g
}

func formulaScenario(t *testing.T, cfg string, players ...cfx) (*scenario, map[string]*recClient) {
	t.Helper()
	vocations, _, err := datapack.LoadVocations(filepath.Join("testdata", "formula_vocations.xml"))
	if err != nil {
		t.Fatal(err)
	}
	s, clients := combatScenario(t, cfg, players...)
	s.must(func() {
		g := s.g
		clockAt(g, 10_000)
		g.Vocations = vocations
		g.CombatRandom = func(lo, _ int32, _ tools.Distribution) int32 { return lo }
		for _, f := range players {
			p := s.pl(f.name)
			p.setVocation(uint32(f.voc))
			p.secure = SECUREMODE_OFF
			clients[f.name].verbose = true
		}
	})
	return s, clients
}
