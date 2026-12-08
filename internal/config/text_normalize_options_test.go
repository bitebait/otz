// SPDX-License-Identifier: GPL-3.0-or-later

package config

import "testing"

func TestWorldShieldConfigOptions(t *testing.T) {
	path := writeCfgDisk(t, "")
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.WorldShield(); got != (WorldShield{AccountManagerWindowSeconds: 3600}) {
		t.Fatalf("default world shield = %+v", got)
	}

	writeFile(t, path, `
accountManagerMaxAccountsPerIP = 3
accountManagerWindowSeconds = 120
inviteExhaustMs = 250
reservedNamePatterns = "Game Master, Support"
antiAdvertisingNormalize = true
`)
	active, err := c.Reload()
	if err != nil {
		t.Fatal(err)
	}
	want := WorldShield{
		AccountManagerMaxAccountsPerIP: 3,
		AccountManagerWindowSeconds:    120,
		InviteExhaustMs:                250,
		ReservedNamePatterns:           "Game Master, Support",
		AntiAdvertisingNormalize:       true,
	}
	if got := active.WorldShield(); got != want {
		t.Fatalf("enabled world shield = %+v, want %+v", got, want)
	}
	writeFile(t, path, "")
	disabled, err := active.Reload()
	if err != nil {
		t.Fatal(err)
	}
	if got, defaults := disabled.WorldShield(), c.WorldShield(); got != defaults {
		t.Fatalf("world shield after removing options = %+v, want %+v", got, defaults)
	}
}

func TestWorldShieldConfigRejectsInvalidValues(t *testing.T) {
	for _, option := range []string{
		"accountManagerMaxAccountsPerIP = -1",
		"accountManagerWindowSeconds = 0",
		"inviteExhaustMs = 0.5",
		"reservedNamePatterns = true",
		"antiAdvertisingNormalize = 'true'",
	} {
		t.Run(option, func(t *testing.T) {
			if _, err := Load(writeCfg(t, option+"\n")); err == nil {
				t.Fatal("invalid shield setting was accepted")
			}
		})
	}
}
