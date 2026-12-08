// SPDX-License-Identifier: GPL-3.0-or-later

package db

import "testing"

func TestOptionsEffectiveMaxConns(t *testing.T) {
	for _, c := range []struct {
		name string
		opts Options
		want int
	}{
		{"sqlite ignores MaxConns", Options{Type: "sqlite", MaxConns: 9}, 1},
		{"sqlite is case-insensitive", Options{Type: "SQLite"}, 1},
		{"mysql default", Options{Type: "mysql"}, 4},
		{"mysql negative", Options{Type: "mysql", MaxConns: -3}, 4},
		{"mysql explicit", Options{Type: "mysql", MaxConns: 7}, 7},
		{"mysql one", Options{Type: "mysql", MaxConns: 1}, 1},
	} {
		if got := c.opts.EffectiveMaxConns(); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}
