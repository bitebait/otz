// SPDX-License-Identifier: GPL-3.0-or-later

package tools

import "github.com/bitebait/otz/internal/enums"

var reasons = [...]string{
	"Offensive Name", "Invalid Name Format", "Unsuitable Name", "Name Inciting Rule Violation",
	"Offensive Statement", "Spamming", "Illegal Advertising", "Off-Topic Public Statement",
	"Non-English Public Statement", "Inciting Rule Violation", "Bug Abuse", "Game Weakness Abuse",
	"Using Unofficial Software to Play", "Hacking", "Multi-Clienting", "Account Trading or Sharing",
	"Threatening Gamemaster", "Pretending to Have Influence on Rule Enforcement",
	"False Report to Gamemaster", "Destructive Behaviour", "Excessive Unjustified Player Killing",
}

// GetReason returns the display text for a rule violation reason number.
func GetReason(reasonID int32) string {
	if reasonID >= 0 && int(reasonID) < len(reasons) {
		return reasons[reasonID]
	}
	return "Unknown Reason"
}

// GetAction names a moderation action and includes IP banishment when applicable.
func GetAction(actionID enums.ViolationAction, ipBanishment bool) string {
	action := "Unknown"
	switch actionID {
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
	case enums.ACTION_BANLOCK:
		action = "Name Lock + Banishment"
	case enums.ACTION_BANLOCKFINAL:
		action = "Name Lock + Banishment + Final Warning"
	}
	if ipBanishment {
		action += " + IP Banishment"
	}
	return action
}
