// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"strings"
	"testing"
)

func TestStorageKeyConversionAndValidation(t *testing.T) {
	for _, tc := range []struct {
		name    string
		key     StorageKey
		value   uint32
		numeric bool
		valid   bool
	}{
		{"zero", "0", 0, true, true},
		{"one", "1", 1, true, true},
		{"max uint32", "4294967295", 4294967295, true, true},
		{"leading zero", "01", 0, false, true},
		{"negative sign", "-1", 0, false, true},
		{"positive sign", "+1", 0, false, true},
		{"uint32 overflow", "4294967296", 0, false, true},
		{"surrounding spaces", " 1 ", 0, false, true},
		{"empty", "", 0, false, false},
		{"embedded null", "a\x00b", 0, false, false},
		{"invalid UTF-8", "\xff", 0, false, false},
		{"at rune limit", StorageKey(strings.Repeat("\U0001F511", 32)), 0, false, true},
		{"above rune limit", StorageKey(strings.Repeat("\U0001F511", 33)), 0, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n, numeric := tc.key.Uint32()
			if numeric != tc.numeric || numeric && (n != tc.value || NumericStorageKey(n) != tc.key) || tc.key.Valid() != tc.valid {
				t.Errorf("key %q: number %d, numeric %t, valid %t", tc.key, n, numeric, tc.key.Valid())
			}
		})
	}
}
