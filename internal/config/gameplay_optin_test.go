// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"errors"
	"strings"
	"testing"
)

func TestGameplayOptInAntiPushDelay(t *testing.T) {
	for _, tc := range []struct {
		name, value string
		want        int32
		invalid     bool
	}{
		{name: "absent"},
		{name: "zero", value: "0"},
		{name: "positive", value: "250", want: 250},
		{name: "maximum", value: "2147483647", want: 2147483647},
		{name: "negative", value: "-1", invalid: true},
		{name: "overflow", value: "2147483648", invalid: true},
		{name: "fraction", value: "2.5", invalid: true},
		{name: "string", value: `"250"`, invalid: true},
		{name: "boolean", value: "true", invalid: true},
		{name: "nan", value: "0 / 0", invalid: true},
		{name: "infinity", value: "1 / 0", invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var body string
			if tc.value != "" {
				body = "antiPushDelay = " + tc.value
			}
			cfg, err := Load(writeCfg(t, body))
			if tc.invalid {
				var loadErr *LoadError
				if cfg != nil || !errors.As(err, &loadErr) || !strings.Contains(loadErr.Err.Error(), "antiPushDelay") {
					t.Fatalf("config = %v, error = %v, want antiPushDelay load error", cfg, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.GameplayOptIn().AntiPushDelay; got != tc.want {
				t.Errorf("AntiPushDelay = %d, want %d", got, tc.want)
			}
			if got := Validate(cfg); len(got) != 0 {
				t.Errorf("unexpected diagnostics: %+v", got)
			}
		})
	}
}

func TestGameplayOptInReload(t *testing.T) {
	path := writeCfg(t, "antiPushDelay = 250")
	first, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	holder := NewHolder(first)
	writeFile(t, path, "antiPushDelay = 600")
	reloaded, err := holder.Load().Reload()
	if err != nil {
		t.Fatal(err)
	}
	if holder.Load() != first || first.GameplayOptIn().AntiPushDelay != 250 || reloaded.GameplayOptIn().AntiPushDelay != 600 {
		t.Fatal("reload did not create an independent snapshot")
	}
	holder.Store(reloaded)
	writeFile(t, path, "antiPushDelay = false")
	if invalid, err := holder.Load().Reload(); err == nil || invalid != nil || holder.Load() != reloaded {
		t.Fatalf("invalid reload = %v, error = %v, current = %p", invalid, err, holder.Load())
	}
	writeFile(t, path, "")
	reset, err := holder.Load().Reload()
	if err != nil {
		t.Fatal(err)
	}
	if reset.GameplayOptIn().AntiPushDelay != 0 {
		t.Fatal("removing the option did not disable it")
	}
}
