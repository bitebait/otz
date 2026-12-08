// SPDX-License-Identifier: GPL-3.0-or-later

package luavm

import "testing"

func TestOSDateTableFormat(t *testing.T) {
	in, _ := newTestInterface(t, "")
	for _, prefix := range []string{"", "!"} {
		for _, suffix := range []string{"", `\000`, `\000suffix`} {
			format := prefix + "*t" + suffix
			if got := evalString(t, in, `type(os.date("`+format+`", 0))`); got != "table" {
				t.Errorf("os.date(%q) returned %q, want a table", format, got)
			}
		}
		if got := evalString(t, in, `os.date("`+prefix+`*t suffix", 0)`); got != "*t suffix" {
			t.Errorf("os.date(%q) = %q, quero %q", prefix+"*t suffix", got, "*t suffix")
		}
	}
	if got := evalString(t, in, `os.date("!%Y\000%H", 0)`); got != "1970" {
		t.Errorf("os.date with a NUL-terminated year format = %q, want 1970", got)
	}
}
