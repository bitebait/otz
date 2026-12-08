// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"net/netip"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestProductionConfig(t *testing.T) {
	cfg, err := Load(filepath.Join("..", "..", "deploy", "config.production.lua"))
	if err != nil {
		t.Fatal(err)
	}
	if diagnostics := Validate(cfg); len(diagnostics) != 0 {
		t.Errorf("production config diagnostics = %+v, want none", diagnostics)
	}

	shield := cfg.NetworkShield()
	if shield.MaxPacketsPerSecond != 40 || shield.MaxConnectionsPerIP != 10 || shield.MaxConnections != 512 ||
		shield.FirstPacketTimeoutMs != 5000 || shield.ReadTimeoutMs != 30000 || shield.WriteTimeoutMs != 10000 ||
		shield.ProxyProtocol {
		t.Errorf("network shield = %+v", shield)
	}
	wantNet := NetworkShieldOptIn{LoginBlockSameProtocol: true, EnforceOutfitColorMax: true}
	if got := cfg.NetworkShieldOptIn(); got != wantNet {
		t.Errorf("network opt-ins = %+v, want %+v", got, wantNet)
	}
	wantWorld := WorldShield{
		AccountManagerMaxAccountsPerIP: 5,
		AccountManagerWindowSeconds:    3600,
		InviteExhaustMs:                2000,
		ReservedNamePatterns:           "Game Master,Community Manager,Support",
	}
	if got := cfg.WorldShield(); got != wantWorld {
		t.Errorf("world shield = %+v, want %+v", got, wantWorld)
	}
	for _, key := range []NumberKey{TileLimit, ProtectionTileLimit, HouseTileLimit} {
		if got := cfg.Number(key); got != 64 {
			t.Errorf("tile limit key %d = %d, want 64", key, got)
		}
	}

	if !cfg.Bool(AccountManager) {
		t.Error("account manager is disabled")
	}
	gameplay := cfg.AutoLoot()
	wantForbiddenNames := []string{"gamemaster", "community manager", "administrator"}
	if !slices.Equal(gameplay.ForbiddenNames, wantForbiddenNames) {
		t.Errorf("forbidden names = %q, want %q", gameplay.ForbiddenNames, wantForbiddenNames)
	}
	if !gameplay.RejectMonsterNames {
		t.Error("monster names are allowed")
	}
	wantAuth := AuthModern{Bcrypt: true, UpgradeOnLogin: true}
	if got := cfg.AuthModern(); got != wantAuth {
		t.Errorf("authentication = %+v, want %+v", got, wantAuth)
	}
	wantObs := Observability{
		SlowScriptThreshold: 50 * time.Millisecond,
		SlowTickThreshold:   50 * time.Millisecond,
		MetricsListen:       netip.MustParseAddrPort("127.0.0.1:9090"),
	}
	if got := cfg.Observability(); got != wantObs {
		t.Errorf("observability = %+v, want %+v", got, wantObs)
	}
}
