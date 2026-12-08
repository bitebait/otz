// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"math"
	"testing"
)

func TestHighscoreIntervalMSAfterReload(t *testing.T) {
	stock, err := Load(refFile(t, "config.lua.dist"))
	if err != nil {
		t.Fatal(err)
	}
	if ms := stock.HighscoreIntervalMS(); ms != 3600000 {
		t.Fatalf("config.lua.dist: %d ms", ms)
	}
	path := writeCfgDisk(t, `updateHighscoresAfterMinutes = 60`)
	initial, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if ms := initial.HighscoreIntervalMS(); ms != 3600000 {
		t.Fatalf("60 minutes: %d ms", ms)
	}
	holder := NewHolder(initial)
	for _, tc := range []struct {
		minutes string
		ms      uint32
	}{
		{"0", 0}, {"2", 120000}, {"-1", 0},
		{"35791", 2147460000}, {"35792", 2147520000},
		{"71582", 4294920000}, {"71583", math.MaxUint32},
		{"2147483647", math.MaxUint32},
	} {
		writeFile(t, path, "updateHighscoresAfterMinutes = "+tc.minutes)
		updated, err := holder.Load().Reload()
		if err != nil {
			t.Fatal(err)
		}
		holder.Store(updated)
		if ms := holder.Load().HighscoreIntervalMS(); ms != tc.ms {
			t.Errorf("%s minutes: %d ms, want %d", tc.minutes, ms, tc.ms)
		}
	}
	if initial.HighscoreIntervalMS() != 3600000 {
		t.Fatal("The initial configuration was modified")
	}
}
