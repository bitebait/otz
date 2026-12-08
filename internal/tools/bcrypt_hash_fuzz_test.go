// SPDX-License-Identifier: GPL-3.0-or-later

package tools

import (
	"strconv"
	"strings"
	"testing"
)

func FuzzCheckBcrypt(f *testing.F) {
	const password = "CaseSensitive"
	const cost4 = "$2y$04$abcdefghijklmnopqrstuutGiHpDfhHNI2kjB7ZTiSccjf4BBvoqy"
	const cost15 = "$2y$15$abcdefghijklmnopqrstuurccXEhBWzM9qOMmKPz1coT/GYMk0ngS"
	f.Add(password, cost4)
	f.Add("", cost4)
	f.Add(password, cost15)
	f.Add(strings.Repeat("x", 72), cost4)
	f.Add(strings.Repeat("x", 73), cost4)
	f.Add(password+"\x00", cost4)
	f.Add(password, "")
	f.Add(password, strings.Repeat("x", BcryptHashSize))

	f.Fuzz(func(t *testing.T, pass, hash string) {
		if len(pass) > 100 || len(hash) > 100 {
			t.Skip()
		}
		invalidPassword := len(pass) > 72 || strings.IndexByte(pass, 0) >= 0
		cost := 0
		var costErr error
		if len(hash) == BcryptHashSize {
			cost, costErr = strconv.Atoi(hash[4:6])
		}
		// Keep mutation fast on well-formed hashes with expensive allowed costs.
		if !invalidPassword && cost >= 8 && cost <= 14 {
			t.Skip()
		}
		got := CheckBcrypt(pass, hash)
		if got && (invalidPassword || len(hash) != BcryptHashSize || costErr != nil || cost < 4 || cost > 14) {
			t.Fatal("bcrypt accepted a password or hash outside its input limits")
		}
		if pass == password && hash == cost4 && !got {
			t.Fatal("bcrypt rejected the matching cost-4 fixture")
		}
	})
}
