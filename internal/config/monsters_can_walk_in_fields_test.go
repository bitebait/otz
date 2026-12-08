// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"errors"
	"strings"
	"testing"
)

func TestConfig_MonstersCanWalkInFields(t *testing.T) {
	var nilCfg *Config
	if nilCfg.MonstersCanWalkInFields() || nilCfg.MonstersWalkFields() {
		t.Fatal("nil config enables a field-walk key")
	}
	for canonical, aliases := range configAliases {
		if canonical == "monstersCanWalkInFields" || canonical == "monsterWalkFields" {
			t.Fatalf("%s is a config alias", canonical)
		}
		for _, alias := range aliases {
			if alias == "monstersCanWalkInFields" || alias == "monsterWalkFields" {
				t.Fatalf("%s aliases %s", canonical, alias)
			}
		}
	}
	for _, tc := range []struct {
		name, lua string
		can, walk bool
	}{
		{name: "absent", can: false, walk: false},
		{name: "explicit false", lua: "monstersCanWalkInFields = false\n", can: false, walk: false},
		{name: "field key only", lua: "monstersCanWalkInFields = true\n", can: true, walk: false},
		{name: "other key only", lua: "monsterWalkFields = true\n", can: false, walk: true},
		{name: "both keys", lua: "monstersCanWalkInFields = true\nmonsterWalkFields = true\n", can: true, walk: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := Load(writeCfg(t, tc.lua))
			if err != nil {
				t.Fatal(err)
			}
			if cfg.MonstersCanWalkInFields() != tc.can || cfg.MonstersWalkFields() != tc.walk {
				t.Fatalf("can=%v walk=%v, want %v %v", cfg.MonstersCanWalkInFields(), cfg.MonstersWalkFields(), tc.can, tc.walk)
			}
			for _, finding := range Validate(cfg) {
				if finding.Key == "monstersCanWalkInFields" || finding.Key == "monsterWalkFields" {
					t.Fatalf("known key reported: %+v", finding)
				}
			}
		})
	}
}

func TestConfig_MonstersCanWalkInFieldsRejectsNonBoolean(t *testing.T) {
	path := writeCfg(t, "monstersCanWalkInFields = 1\n")
	cfg, err := Load(path)
	var loadErr *LoadError
	if cfg != nil || !errors.As(err, &loadErr) || !strings.Contains(loadErr.Detail(), "monstersCanWalkInFields") {
		detail := ""
		if loadErr != nil {
			detail = loadErr.Detail()
		}
		t.Fatalf("cfg=%v err=%v detail=%q", cfg != nil, err, detail)
	}
}
