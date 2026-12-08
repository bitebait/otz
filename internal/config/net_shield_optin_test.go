// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"os"
	"testing"
)

func TestNetworkShieldOptIn(t *testing.T) {
	for _, tt := range []struct {
		body string
		want NetworkShieldOptIn
	}{
		{"", NetworkShieldOptIn{}},
		{"loginBlockSameProtocol = false; enforceOutfitColorMax = false", NetworkShieldOptIn{}},
		{"loginBlockSameProtocol = true", NetworkShieldOptIn{LoginBlockSameProtocol: true}},
		{"enforceOutfitColorMax = true", NetworkShieldOptIn{EnforceOutfitColorMax: true}},
	} {
		path := writeCfg(t, tt.body)
		c, err := Load(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := c.NetworkShieldOptIn(); got != tt.want {
			t.Fatalf("%q: got %+v, want %+v", tt.body, got, tt.want)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		reloaded, err := c.Reload()
		if err != nil {
			t.Fatal(err)
		}
		if got := reloaded.NetworkShieldOptIn(); got != (NetworkShieldOptIn{}) {
			t.Fatalf("reload without keys: got %+v", got)
		}
	}
}
