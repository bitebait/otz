// SPDX-License-Identifier: GPL-3.0-or-later

package tools

import (
	"strings"
	"testing"
)

func TestCheckBcrypt_Format(t *testing.T) {
	const password = "CaseSensitive"
	const fixture = "$2y$04$abcdefghijklmnopqrstuutGiHpDfhHNI2kjB7ZTiSccjf4BBvoqy"
	for _, version := range []string{"$2a", "$2b", "$2y"} {
		hash := version + fixture[3:]
		if !CheckBcrypt(password, hash) || CheckBcrypt("casesensitive", hash) {
			t.Errorf("invalid comparison for %s", version)
		}
	}
	for _, hash := range []string{
		"$2x" + fixture[3:], "$2y$15" + fixture[6:], "$2y$03" + fixture[6:],
		"$2y$+4" + fixture[6:], fixture + "x", fixture[:59], fixture[:50] + "\n" + fixture[51:],
		fixture[:28] + "v" + fixture[29:], fixture[:59] + "z",
	} {
		if CheckBcrypt(password, hash) {
			t.Errorf("accepted malformed hash %q", hash)
		}
	}
	for _, invalid := range []string{"CaseSensitive\x00", strings.Repeat("é", 37)} {
		if _, err := HashBcrypt(invalid); err == nil || CheckBcrypt(invalid, fixture) {
			t.Error("accepted an unrepresentable password")
		}
	}

	atLimit := strings.Repeat("é", 36)
	hash, err := HashBcrypt(atLimit)
	if err != nil || !strings.HasPrefix(hash, "$2a$12$") || !CheckBcrypt(atLimit, hash) || CheckBcrypt(atLimit+"x", hash) {
		t.Fatalf("cost-12 roundtrip for 72 bytes: %v", err)
	}
}
