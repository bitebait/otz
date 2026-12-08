// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"strings"

	"github.com/bitebait/otz/internal/db"
)

type missingPlayerAccount struct{ db.Source }

func (d missingPlayerAccount) StoreQuery(q string, args ...any) (db.Result, error) {
	if strings.Contains(q, " FROM `accounts` WHERE `id`") {
		return nil, nil
	}
	return d.Source.StoreQuery(q, args...)
}
