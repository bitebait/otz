// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"math"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"
)

func TestObservability_Defaults(t *testing.T) {
	for _, settings := range []string{"", `slowScriptThresholdMs = 0; slowTickThresholdMs = 0; metricsListen = ""; enablePprof = false`} {
		cfg, err := Load(writeCfg(t, settings))
		if err != nil {
			t.Fatal(err)
		}
		if got := cfg.Observability(); got != (Observability{}) {
			t.Fatalf("defaults = %+v", got)
		}
		if diagnostics := Validate(cfg); len(diagnostics) != 0 {
			t.Fatalf("unexpected diagnostics: %v", diagnostics)
		}
	}
}

func TestObservability_ReloadKeepsStartupSettings(t *testing.T) {
	path := writeCfg(t, `
slowScriptThresholdMs = 2147483647
slowTickThresholdMs = 25
metricsListen = "[::1]:9090"
enablePprof = true
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	want := Observability{time.Duration(math.MaxInt32) * time.Millisecond, 25 * time.Millisecond, netip.MustParseAddrPort("[::1]:9090"), true}
	if got := cfg.Observability(); got != want {
		t.Fatalf("observability = %+v, want %+v", got, want)
	}
	if err := os.WriteFile(path, []byte(`metricsListen = "192.0.2.1:65535"`), 0o600); err != nil {
		t.Fatal(err)
	}
	reloaded, err := cfg.Reload()
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.Observability(); got != want {
		t.Fatalf("reload changed startup settings to %+v", got)
	}
	next, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := next.Observability(); got != (Observability{MetricsListen: netip.MustParseAddrPort("192.0.2.1:65535")}) {
		t.Fatalf("next boot settings = %+v", got)
	}
}

func TestObservability_RejectsInvalidValues(t *testing.T) {
	for _, input := range []string{
		`slowScriptThresholdMs = -1`,
		`slowScriptThresholdMs = 2147483648`,
		`slowTickThresholdMs = 1.25`,
		`slowTickThresholdMs = 0/0`,
		`slowTickThresholdMs = 1/0`,
		`slowTickThresholdMs = "2"`,
		`slowTickThresholdMs = function() end`,
		`metricsListen = 9090`,
		`metricsListen = "localhost:9090"`,
		`metricsListen = ":9090"`,
		`metricsListen = "0.0.0.0:9090"`,
		`metricsListen = "[::]:9090"`,
		`metricsListen = "[::ffff:0.0.0.0]:9090"`,
		`metricsListen = "224.0.0.1:9090"`,
		`metricsListen = "127.0.0.1:0"`,
		`metricsListen = "[::1]:65536"`,
		`enablePprof = "yes"`,
	} {
		t.Run(input, func(t *testing.T) {
			key, _, _ := strings.Cut(input, " ")
			if cfg, err := Load(writeCfg(t, input)); cfg != nil || err == nil || !strings.HasPrefix(err.Error(), key+": ") {
				t.Fatalf("Load() = %v, %v, want error naming %s", cfg, err, key)
			}
		})
	}
}
