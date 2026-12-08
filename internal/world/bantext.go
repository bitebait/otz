// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"time"

	"github.com/bitebait/otz/internal/enums"
)

func formatDateEx(t int64) string {
	if t == 0 {
		t = time.Now().Unix()
	}
	return time.Unix(t, 0).Format("02 Jan 2006, 15:04:05")
}

var banReasons = [...]string{
	"Offensive Name", "Invalid Name Format", "Unsuitable Name", "Name Inciting Rule Violation",
	"Offensive Statement", "Spamming", "Illegal Advertising", "Off-Topic Public Statement",
	"Non-English Public Statement", "Inciting Rule Violation", "Bug Abuse", "Game Weakness Abuse",
	"Using Unofficial Software to Play", "Hacking", "Multi-Clienting", "Account Trading or Sharing",
	"Threatening Gamemaster", "Pretending to Have Influence on Rule Enforcement",
	"False Report to Gamemaster", "Destructive Behaviour", "Excessive Unjustified Player Killing",
}

func getReason(id int32) string {
	if id >= 0 && int(id) < len(banReasons) {
		return banReasons[id]
	}
	return "Unknown Reason"
}

func getAction(a enums.ViolationAction, ipBanishment bool) string {
	action := "Unknown"
	switch a {
	case enums.ACTION_NOTATION:
		action = "Notation"
	case enums.ACTION_NAMEREPORT:
		action = "Name Report"
	case enums.ACTION_BANISHMENT:
		action = "Banishment"
	case enums.ACTION_BANREPORT:
		action = "Name Report + Banishment"
	case enums.ACTION_BANFINAL:
		action = "Banishment + Final Warning"
	case enums.ACTION_BANREPORTFINAL:
		action = "Name Report + Banishment + Final Warning"
	case enums.ACTION_STATEMENT:
		action = "Statement Report"
	case enums.ACTION_DELETION:
		action = "Deletion"
	case enums.ACTION_NAMELOCK:
		action = "Name Lock"
	case 9:
		action = "Name Lock + Banishment"
	case 10:
		action = "Name Lock + Banishment + Final Warning"
	}
	if ipBanishment {
		action += " + IP Banishment"
	}
	return action
}
