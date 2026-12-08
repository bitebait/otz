// SPDX-License-Identifier: GPL-3.0-or-later

package db

import "strings"

// Insert batches rows on MySQL and writes one row at a time on SQLite.
type Insert struct {
	db    DB
	multi bool
	rows  uint32
	query string
	buf   strings.Builder
}

// NewInsert selects a batching strategy based on the backend's multi-row support.
func NewInsert(d DB) *Insert { return &Insert{db: d, multi: d.MultiInsert()} }

// SetQuery sets the SQL prefix and discards any previously buffered tuples.
func (i *Insert) SetQuery(q string) {
	i.query, i.rows = q, 0
	i.buf.Reset()
}

// AddRow takes an escaped tuple body without parentheses.
func (i *Insert) AddRow(row string) error {
	if !i.multi {
		return i.db.Query(i.query + "(" + row + ")")
	}
	if i.buf.Len() > 8192 {
		if err := i.Execute(); err != nil {
			return err
		}
	}
	if i.buf.Len() == 0 {
		i.buf.Grow(len(row) + 2)
	} else {
		i.buf.WriteByte(',')
	}
	i.buf.WriteByte('(')
	i.buf.WriteString(row)
	i.buf.WriteByte(')')
	i.rows++
	return nil
}

// Execute flushes pending tuples in one statement on engines that batch inserts.
func (i *Insert) Execute() error {
	if !i.multi || i.buf.Len() == 0 || i.rows == 0 {
		return nil
	}
	i.rows = 0
	err := i.db.Query(i.query + i.buf.String())
	i.buf.Reset()
	return err
}
