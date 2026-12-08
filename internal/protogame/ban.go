// SPDX-License-Identifier: GPL-3.0-or-later

package protogame

import (
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/tools"
)

func (s *Session) banText(b persist.BanRecord) string {
	deletion := b.Expires < 0
	name := "Automatic "
	if b.AdminID == 0 {
		if deletion {
			name += "deletion"
		} else {
			name += "banishment"
		}
	} else if n, ok := s.d.Store.GetNameByGUID(b.AdminID, true); ok {
		name = n
	}

	now := s.d.Now()
	what, lifted := "banished", "banishment will be lifted at:\n"
	end := tools.FormatDateEx(int64(b.Expires), tools.DefaultDateFormat, now)
	if deletion {
		what, lifted, end = "deleted", "account won't be undeleted", "."
	}
	return "Your account has been " + what + " at:\n" + tools.FormatDateEx(int64(b.Added), tools.DefaultDateFormat, now) +
		" by: " + name + ",\nfor the following reason:\n" + tools.GetReason(int32(b.Reason)) +
		".\nThe action taken was:\n" + tools.GetAction(b.Action, false) +
		".\nThe comment given was:\n" + b.Comment + ".\nYour " + lifted + end + "."
}
