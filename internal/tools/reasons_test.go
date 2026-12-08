// SPDX-License-Identifier: GPL-3.0-or-later

package tools

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
)

const reasonsOracle = `r	-2	Unknown Reason
r	-1	Unknown Reason
r	0	Offensive Name
r	1	Invalid Name Format
r	2	Unsuitable Name
r	3	Name Inciting Rule Violation
r	4	Offensive Statement
r	5	Spamming
r	6	Illegal Advertising
r	7	Off-Topic Public Statement
r	8	Non-English Public Statement
r	9	Inciting Rule Violation
r	10	Bug Abuse
r	11	Game Weakness Abuse
r	12	Using Unofficial Software to Play
r	13	Hacking
r	14	Multi-Clienting
r	15	Account Trading or Sharing
r	16	Threatening Gamemaster
r	17	Pretending to Have Influence on Rule Enforcement
r	18	False Report to Gamemaster
r	19	Destructive Behaviour
r	20	Excessive Unjustified Player Killing
r	21	Unknown Reason
r	22	Unknown Reason
r	23	Unknown Reason
r	24	Unknown Reason
a	-1	0	Unknown
a	-1	1	Unknown + IP Banishment
a	0	0	Notation
a	0	1	Notation + IP Banishment
a	1	0	Name Report
a	1	1	Name Report + IP Banishment
a	2	0	Banishment
a	2	1	Banishment + IP Banishment
a	3	0	Name Report + Banishment
a	3	1	Name Report + Banishment + IP Banishment
a	4	0	Banishment + Final Warning
a	4	1	Banishment + Final Warning + IP Banishment
a	5	0	Name Report + Banishment + Final Warning
a	5	1	Name Report + Banishment + Final Warning + IP Banishment
a	6	0	Statement Report
a	6	1	Statement Report + IP Banishment
a	7	0	Deletion
a	7	1	Deletion + IP Banishment
a	8	0	Name Lock
a	8	1	Name Lock + IP Banishment
a	9	0	Name Lock + Banishment
a	9	1	Name Lock + Banishment + IP Banishment
a	10	0	Name Lock + Banishment + Final Warning
a	10	1	Name Lock + Banishment + Final Warning + IP Banishment
a	11	0	Unknown
a	11	1	Unknown + IP Banishment
a	12	0	Unknown
a	12	1	Unknown + IP Banishment
a	13	0	Unknown
a	13	1	Unknown + IP Banishment
`

func TestGetReasonAndActionMatchOriginal(t *testing.T) {
	nr, na := 0, 0
	for _, line := range strings.Split(strings.TrimSpace(reasonsOracle), "\n") {
		f := strings.Split(line, "\t")
		switch f[0] {
		case "r":
			id, _ := strconv.Atoi(f[1])
			if got := GetReason(int32(id)); got != f[2] {
				t.Errorf("GetReason(%d) = %q, original %q", id, got, f[2])
			}
			nr++
		case "a":
			id, _ := strconv.Atoi(f[1])
			if got := GetAction(enums.ViolationAction(id), f[2] == "1"); got != f[3] {
				t.Errorf("GetAction(%d, %s) = %q, original %q", id, f[2], got, f[3])
			}
			na++
		default:
			t.Fatalf("line %q", line)
		}
	}
	if nr != 27 || na != 30 {
		t.Errorf("oracle: %d reasons, %d actions", nr, na)
	}
}

func TestFormatDateExDefaultAndClock(t *testing.T) {
	withZone(t, "America/Sao_Paulo")
	const when = 1763823785
	if got := FormatDateEx(when, DefaultDateFormat, time.Time{}); got != "22 Nov 2025, 12:03:05" {
		t.Errorf("default: %q", got)
	}

	now := time.Unix(when+3600, 0)
	if got := FormatDateEx(0, DefaultDateFormat, now); got != "22 Nov 2025, 13:03:05" {
		t.Errorf("t == 0 with a clock: %q", got)
	}
	if got := FormatDateEx(0, "%Y", time.Time{}); len(got) != 4 || got < "2025" {
		t.Errorf("t == 0 without a clock: %q", got)
	}

	if got := FormatDateEx(1<<62+5, DefaultDateFormat, time.Time{}); got != "UNIX Time: 5" {
		t.Errorf("outside struct tm range: %q", got)
	}
	if got := FormatDateEx(-(1<<62)-7, DefaultDateFormat, time.Time{}); got != "UNIX Time: -7" {
		t.Errorf("outside struct tm range (negative): %q", got)
	}

	if got := FormatDateEx(when, "%A, %B %e, %Y %H:%M:%S", time.Time{}); got != "Saturday, November 22, " {
		t.Errorf("overflow: %q", got)
	}
}
