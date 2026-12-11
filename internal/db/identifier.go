// SPDX-License-Identifier: GPL-3.0-or-later

package db

import "strings"

// quoteIdentifier wraps a MySQL identifier in backticks, doubling embedded
// backticks so a name read from the server cannot end the quoted form.
func quoteIdentifier(name string) string {
	return "`" + strings.ReplaceAll(name, "`", "``") + "`"
}
