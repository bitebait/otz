// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"slices"
	"testing"
)

func TestValidateConfigKeys(t *testing.T) {
	path := writeCfg(t, `
newPlayerDefaultTownId = 7
newPlayerTownId = 19
fragsLimit = 321
rateSpawnMin, rateSpawnMax = 3, 5
houseDataStorage = "relational"
loginMessage = "Welcome"
proxyProtocol = true
proxyTrustedCIDRs = "127.0.0.1/32"
loginPor = 1000
sqlHots = "typo"
zUnknownDatapackKey = true
local localOnly = 0
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []KeyDiagnostic{
		{Key: "fragsLimit", Kind: "legacy", Suggestion: "fragsFirstLimit"},
		{Key: "loginPor", Kind: "unknown", Suggestion: "loginPort"},
		{Key: "newPlayerTownId", Kind: "legacy", Suggestion: "newPlayerDefaultTownId"},
		{Key: "sqlHots", Kind: "unknown", Suggestion: "sqlHost"},
		{Key: "zUnknownDatapackKey", Kind: "unknown"},
	}
	for range 3 {
		if got := Validate(cfg); !slices.Equal(got, want) {
			t.Fatalf("Validate = %#v, want %#v", got, want)
		}
	}
	if cfg.Number(DefaultTownId) != 7 || cfg.Number(FragsFirstLimit) != 321 {
		t.Fatal("validation changed loaded values or alias precedence")
	}
}

func TestValidateConfigAmbiguousSuggestion(t *testing.T) {
	if got := closestConfigKey("rateF", map[string]bool{"rateX": true, "rateY": true, "rateXYZ": true}); got != "" {
		t.Fatalf("ambiguous suggestion = %q", got)
	}
}

func TestValidateConfigDist(t *testing.T) {
	cfg, err := Load(refFile(t, "config.lua.dist"))
	if err != nil {
		t.Fatal(err)
	}
	want := []KeyDiagnostic{{Key: "truncateLogsOnStartup", Kind: "unknown", Suggestion: "truncateLogOnStartup"}}
	if got := Validate(cfg); !slices.Equal(got, want) {
		t.Fatalf("Validate original config = %#v, want %#v", got, want)
	}
}
