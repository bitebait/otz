// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"testing"
	"time"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
)

func nameMissTestStore(t *testing.T, d db.Source) (*store, *dbtest.Spy, *time.Time) {
	t.Helper()
	now := testNow
	cfg := testConfig()
	cfg.Clock = func() time.Time { return now }
	spy := dbtest.NewSpy(d)
	s := New(spy, cfg)
	spy.Reset()
	return s, spy, &now
}

type nameMissQueryFault struct {
	db.Source
	err error
}

func (d *nameMissQueryFault) StoreQuery(q string, args ...any) (db.Result, error) {
	if d.err != nil {
		return nil, d.err
	}
	return d.Source.StoreQuery(q, args...)
}
