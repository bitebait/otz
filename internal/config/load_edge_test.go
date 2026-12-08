// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"errors"
	"math"
	"strings"
	"testing"
)

func TestConfigLoadNumericEdges(t *testing.T) {
	for _, tc := range []struct {
		name, expr string
		want       int32
	}{
		{"negative", "-7.75", -7},
		{"max_int32", "2147483647", math.MaxInt32},
		{"positive_overflow", "2147483648", math.MinInt32},
		{"negative_overflow", "-2147483649", math.MinInt32},
		{"nan", "0 / 0", math.MinInt32},
		{"positive_infinity", "1 / 0", math.MinInt32},
		{"negative_infinity", "-1 / 0", math.MinInt32},
		{"numeric_string", "'-7.75'", -7},
		{"invalid_string", "'invalid'", 1000},
		{"invalid_boolean", "true", 1000},
		{"invalid_table", "{}", 1000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := Load(writeCfg(t, "maxPlayers = "+tc.expr))
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.Number(MaxPlayers); got != tc.want {
				t.Errorf("maxPlayers = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestConfigLoadInvalidLimitEdges(t *testing.T) {
	for _, key := range []string{"maxPacketsPerSecond", "maxConnectionsPerIP"} {
		for _, expr := range []string{
			"-1", "0.5", "2147483648", "9223372036854775808",
			"0 / 0", "1 / 0", "-1 / 0", "'42'", "true", "{}",
		} {
			t.Run(key+"="+expr, func(t *testing.T) {
				path := writeCfg(t, key+" = "+expr)
				cfg, err := Load(path)
				var loadErr *LoadError
				if cfg != nil || !errors.As(err, &loadErr) {
					t.Fatalf("load returned config=%t, error=%v (%T), want *LoadError", cfg != nil, err, err)
				}
				if loadErr.Path != path || !strings.HasPrefix(loadErr.Detail(), key+":") {
					t.Errorf("error path=%q detail=%q, want path %q and key %s", loadErr.Path, loadErr.Detail(), path, key)
				}
			})
		}
	}
}
