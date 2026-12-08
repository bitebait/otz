// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestChatCastStartup(t *testing.T) {
	for _, body := range []string{"", `antiAdvertising=false; antiAdvertisingList="test"`,
		`antiAdvertising=true; antiAdvertisingList=" , , "`} {
		cfg, err := Load(writeCfg(t, body))
		if err != nil {
			t.Fatal(err)
		}
		c := cfg.ChatCast()
		if !c.ShadowMute || c.StableModeration || c.ExpBonusPercent != 0 || c.MaxViewers != 0 ||
			c.ChatIntervalMS != 0 || c.BlocksSpeech("test") {
			t.Fatalf("default chat and cast behavior: %+v", c)
		}
	}
	path := writeCfg(t, `antiAdvertising=true; antiAdvertisingList="  A+B ,a+b,, Promoção,";
antiAdvertisingShadowMute=false; castExpBonusPercent=100; castMaxViewers=255; castStableModeration=true; castChatIntervalMs=60000`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	c := cfg.ChatCast()
	if c.ShadowMute || c.ExpBonusPercent != 100 || c.MaxViewers != 255 || !c.StableModeration || c.ChatIntervalMS != 60000 {
		t.Fatalf("configured chat and cast behavior: %+v", c)
	}
	if !slices.Equal(c.advertising, []string{"a+b", "promoção"}) || !c.BlocksSpeech("try a+B today") ||
		!c.BlocksSpeech("PROMO\xC7\xC3O") || c.BlocksSpeech("try aaaB today") {
		t.Fatalf("literal case-insensitive terms: %q", c.advertising)
	}
	if err := os.WriteFile(path, []byte(`castMaxViewers=256`), 0o600); err != nil {
		t.Fatal(err)
	}
	reloaded, err := cfg.Reload()
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.ChatCast(); got.MaxViewers != 255 || !got.BlocksSpeech("a+b") {
		t.Fatalf("reload changed startup options: %+v", got)
	}
}

func TestChatCastRejectsInvalidStartupValues(t *testing.T) {
	for _, tc := range []struct{ key, value string }{
		{"antiAdvertising", `"yes"`},
		{"antiAdvertisingList", `{}`},
		{"antiAdvertisingShadowMute", `0`},
		{"castExpBonusPercent", `101`},
		{"castMaxViewers", `256`},
		{"castMaxViewers", `-1`},
		{"castMaxViewers", `1.5`},
		{"castMaxViewers", `"10"`},
		{"castStableModeration", `1`},
		{"castChatIntervalMs", `60001`},
		{"castChatIntervalMs", `0/0`},
	} {
		t.Run(tc.key+"="+tc.value, func(t *testing.T) {
			_, err := Load(writeCfg(t, "antiAdvertising=true\n"+tc.key+"="+tc.value))
			var le *LoadError
			if !errors.As(err, &le) || !strings.Contains(le.Detail(), tc.key+":") {
				t.Fatalf("expected a startup error naming %s, got %v", tc.key, err)
			}
		})
	}
}
