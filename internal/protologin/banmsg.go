// SPDX-License-Identifier: GPL-3.0-or-later

package protologin

import (
	"strings"
	"time"

	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/tools"
)

// banText takes the resolved administrator name and formats the r3777 login refusal.
func banText(ban persist.BanRecord, adminName string, now time.Time) string {
	deletion := ban.Expires < 0
	var sb strings.Builder
	sb.WriteString("Your account has been ")
	if deletion {
		sb.WriteString("deleted")
	} else {
		sb.WriteString("banished")
	}
	sb.WriteString(" at:\n")
	sb.WriteString(tools.FormatDateEx(int64(ban.Added), tools.DefaultDateFormat, now))
	sb.WriteString(" by: ")
	sb.WriteString(adminName)
	sb.WriteString(",\nfor the following reason:\n")
	sb.WriteString(tools.GetReason(int32(ban.Reason)))
	sb.WriteString(".\nThe action taken was:\n")
	sb.WriteString(tools.GetAction(ban.Action, false))
	sb.WriteString(".\nThe comment given was:\n")
	sb.WriteString(ban.Comment)
	sb.WriteString(".\nYour ")
	if deletion {
		sb.WriteString("account won't be undeleted")
		sb.WriteString(".")
	} else {
		sb.WriteString("banishment will be lifted at:\n")
		sb.WriteString(tools.FormatDateEx(int64(ban.Expires), tools.DefaultDateFormat, now))
	}
	sb.WriteString(".")
	return sb.String()
}
