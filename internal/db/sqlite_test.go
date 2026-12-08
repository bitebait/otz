// SPDX-License-Identifier: GPL-3.0-or-later

package db

import "testing"

func TestSQLiteDoubledQuoteWithBacktick(t *testing.T) {
	d, _, _ := newSQLite(t, false)
	r, err := d.StoreQuery("SELECT 'it''s `text` with ''two'' quotes' AS `value`, 'a''' AS `ending`")
	if err != nil || r == nil {
		t.Fatalf("store query: %v", err)
	}
	defer r.Close()
	if text, ending := r.String("value"), r.String("ending"); text != "it's `text` with 'two' quotes" || ending != "a'" {
		t.Fatalf("string contents changed: %q, %q", text, ending)
	}
}
