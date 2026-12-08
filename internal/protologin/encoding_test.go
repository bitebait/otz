// SPDX-License-Identifier: GPL-3.0-or-later

package protologin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/tools"
)

func TestLoginProtocolClientEncoding(t *testing.T) {
	const (
		character = "Jos\u00e9"
		server    = "S\u00e3o"
		motdText  = "A\u00e7\u00e3o \u2014 mundo"
	)
	long := strings.Repeat("\u00e7", 5000)
	for _, tc := range []struct {
		name              string
		latin1            bool
		motd              string
		wantMotd          string
		wantLabel         string
		wantServerInError string
		wantName          string
	}{
		{name: "latin1 message", latin1: true, motd: motdText, wantMotd: "7\nA\xe7\xe3o - mundo", wantLabel: "S\xe3o", wantServerInError: "A\xe7\xe3o", wantName: "Jos\xe9"},
		{name: "raw message", latin1: false, motd: motdText, wantMotd: "7\n" + motdText, wantLabel: server, wantServerInError: "A\u00e7\u00e3o", wantName: character},
		{name: "latin1 limit", latin1: true, motd: long, wantMotd: "7\n" + strings.Repeat("\xe7", 5000), wantLabel: "S\xe3o", wantServerInError: "A\xe7\xe3o", wantName: "Jos\xe9"},
		{name: "raw limit", latin1: false, motd: long, wantMotd: ("7\n" + long)[:8192], wantLabel: server, wantServerInError: "A\u00e7\u00e3o", wantName: character},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mode := "raw"
			if tc.latin1 {
				mode = "latin1"
			}
			st := newStore(
				sha1Acc(2, "acc", "secret", character),
				persist.Account{Number: 3, Name: "empty", Password: tools.Encrypt("pw", enums.ENCRYPTION_SHA1, false)},
			)
			e := newEnv(t, st, nil)
			e.board.SetMotdID(7)
			cfg := loginEncodingConfig(t, mode)
			cfg, err := cfg.WithString(config.ServerName, server)
			if err != nil {
				t.Fatal(err)
			}
			cfg, err = cfg.WithString(config.Motd, tc.motd)
			if err != nil {
				t.Fatal(err)
			}
			cfg, err = cfg.WithString(config.Url, "http://example.org")
			if err != nil {
				t.Fatal(err)
			}
			cfg, err = cfg.WithString(config.Ip, "192.0.2.1")
			if err != nil {
				t.Fatal(err)
			}
			cfg, err = cfg.WithNumber(config.GamePort, 7172)
			if err != nil {
				t.Fatal(err)
			}
			cfg, err = cfg.WithNumber(config.Encryption, config.EncryptionSHA1)
			if err != nil {
				t.Fatal(err)
			}
			cfg, err = cfg.WithBool(config.AccountManager, false)
			if err != nil {
				t.Fatal(err)
			}
			e.cfg.Store(cfg)

			got := decodeLogin(t, dialSend(t, e, loginPacket(0x01, 860, "acc", "secret", true)))
			if len(got) == 0 || got[0] != 0x14 {
				t.Fatalf("list opcode = %x", got)
			}
			motd, list := splitLoginString(t, got[1:])
			if motd != tc.wantMotd {
				t.Fatalf("MOTD = %q (len %d), want len %d", motd, len(motd), len(tc.wantMotd))
			}
			if list[0] != 0x64 || list[1] != 1 {
				t.Fatalf("character list = %x", list[:2])
			}
			name, rest := splitLoginString(t, list[2:])
			label, _ := splitLoginString(t, rest)
			if name != tc.wantName {
				t.Fatalf("character name = %q, want %q", name, tc.wantName)
			}
			if label != tc.wantLabel {
				t.Fatalf("world label = %q, want %q", label, tc.wantLabel)
			}

			errCfg, err := cfg.WithString(config.ServerName, "A\u00e7\u00e3o")
			if err != nil {
				t.Fatal(err)
			}
			e.cfg.Store(errCfg)
			refusal := decodeLogin(t, dialSend(t, e, loginPacket(0x01, 860, "empty", "pw", true)))
			if refusal[0] != 0x0A {
				t.Fatalf("refusal opcode = %#x", refusal[0])
			}
			text, _ := splitLoginString(t, refusal[1:])
			if !strings.Contains(text, tc.wantServerInError) || (tc.latin1 && strings.Contains(text, "A\u00e7\u00e3o")) || (!tc.latin1 && strings.Contains(text, "A\xe7\xe3o")) {
				t.Fatalf("refusal = %q", text)
			}
		})
	}
}

func loginEncodingConfig(t *testing.T, mode string) *config.Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.lua")
	if err := os.WriteFile(path, []byte("clientEncoding = \""+mode+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func splitLoginString(t *testing.T, b []byte) (string, []byte) {
	t.Helper()
	if len(b) < 2 {
		t.Fatalf("short field %x", b)
	}
	n := int(b[0]) | int(b[1])<<8
	if 2+n > len(b) {
		t.Fatalf("string length %d exceeds %d", n, len(b)-2)
	}
	return string(b[2 : 2+n]), b[2+n:]
}

func TestLoginListOmitsUnusableNames(t *testing.T) {
	const refusalText = "This client cannot select these names. Update the client or use the compatible mode."
	for _, tc := range []struct {
		name   string
		mode   string
		chars  []string
		want   []string
		refuse bool
	}{
		{name: "latin1 projects", mode: "latin1", chars: []string{"Jos\u00e9"}, want: []string{"Jos\xe9"}},
		{name: "raw keeps stored bytes", mode: "raw", chars: []string{"Jos\u00e9", "\u65e5"}, want: []string{"Jos\u00e9", "\u65e5"}},
		{name: "drops an unrepresentable row", mode: "latin1", chars: []string{"\u65e5", "Bob"}, want: []string{"Bob"}},
		{name: "drops a colliding pair", mode: "latin1", chars: []string{"\xc9loi", "\u00c9loi", "Bob"}, want: []string{"Bob"}},
		{name: "refuses when nothing remains", mode: "latin1", chars: []string{"\u65e5"}, refuse: true},
		{name: "keeps a legacy byte", mode: "latin1", chars: []string{"\xe9loi"}, want: []string{"\xe9loi"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			names, refusal := loginCharacterNames(t, tc.mode, tc.chars...)
			if tc.refuse {
				if refusal != refusalText {
					t.Fatalf("refusal = %q", refusal)
				}
				return
			}
			if refusal != "" {
				t.Fatalf("unexpected refusal %q", refusal)
			}
			if strings.Join(names, "\n") != strings.Join(tc.want, "\n") {
				t.Fatalf("names = %#v, want %#v", names, tc.want)
			}
		})
	}
}

func loginCharacterNames(t *testing.T, mode string, chars ...string) (names []string, refusal string) {
	t.Helper()
	e := newEnv(t, newStore(sha1Acc(2, "acc", "secret", chars...)), nil)
	cfg := loginEncodingConfig(t, mode)
	var err error
	cfg, err = cfg.WithString(config.ServerName, "S")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err = cfg.WithString(config.Motd, "Hi")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err = cfg.WithString(config.Url, "http://example.org")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err = cfg.WithString(config.Ip, "192.0.2.1")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err = cfg.WithNumber(config.GamePort, 7172)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err = cfg.WithNumber(config.Encryption, config.EncryptionSHA1)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err = cfg.WithBool(config.AccountManager, false)
	if err != nil {
		t.Fatal(err)
	}
	e.cfg.Store(cfg)
	got := decodeLogin(t, dialSend(t, e, loginPacket(0x01, 860, "acc", "secret", true)))
	if len(got) == 0 {
		t.Fatal("empty login reply")
	}
	if got[0] == 0x0A {
		text, _ := splitLoginString(t, got[1:])
		return nil, text
	}
	if got[0] != 0x14 {
		t.Fatalf("login opcode = %#x", got[0])
	}
	_, list := splitLoginString(t, got[1:])
	if len(list) < 2 || list[0] != 0x64 {
		t.Fatalf("character list = %x", list)
	}
	rest := list[2:]
	for i := 0; i < int(list[1]); i++ {
		var name string
		name, rest = splitLoginString(t, rest)
		_, rest = splitLoginString(t, rest)
		if len(rest) < 6 {
			t.Fatalf("short entry %x", rest)
		}
		rest = rest[6:]
		names = append(names, name)
	}
	return names, ""
}
