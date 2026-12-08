// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"errors"
	"strconv"
	"testing"
)

func FuzzConfigLoad(f *testing.F) {
	f.Add("7171", "127.0.0.1/32", uint16(100))
	f.Add("7171", "", uint16(14))
	f.Add("not a number", "invalid CIDR", uint16(100))
	f.Add("\xff", "\x00\n", uint16(100))
	f.Fuzz(func(t *testing.T, port, trusted string, length uint16) {
		if len(port)+len(trusted) > 4<<10 {
			t.Skip()
		}
		// Mutate literals and the cutoff without executing fuzzer-supplied Lua code.
		source := "loginPort = " + strconv.Quote(port) + "\nproxyTrustedCIDRs = " + strconv.Quote(trusted)
		path := writeCfg(t, source[:min(int(length), len(source))])
		cfg, err := Load(path)
		if err != nil {
			var loadErr *LoadError
			if !errors.As(err, &loadErr) || loadErr.Path != path || loadErr.Detail() == "" {
				t.Fatalf("expected a config diagnostic, got %v", err)
			}
		} else {
			if cfg == nil {
				t.Fatal("successful load without a config")
			}
			Validate(cfg)
		}
	})
}
