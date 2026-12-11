// SPDX-License-Identifier: GPL-3.0-or-later

package db

import "fmt"

// SchemaDiagnostics returns a source whose schema statements leave logging to the caller.
func SchemaDiagnostics(d Source) Source {
	if c, ok := d.(*core); ok {
		return schemaDiagnostics{Source: d, core: c}
	}
	return d
}

type schemaDiagnostics struct {
	Source
	core *core
}

// StoreQuery returns schema read errors to the caller for diagnosis.
func (d schemaDiagnostics) StoreQuery(q string, args ...any) (Result, error) {
	r := connRunner{core: d.core}
	defer r.release()
	result, _, err := d.core.tryStore(d.core.ctx, &r, q, args)
	return result, err
}

// Query executes schema DDL and returns any error to the caller for diagnosis.
func (d schemaDiagnostics) Query(q string) error {
	p, err := d.core.prepare(q)
	if err != nil {
		return err
	}
	r := connRunner{core: d.core}
	defer r.release()
	if _, err := r.ExecContext(d.core.ctx, p); err != nil {
		return fmt.Errorf("db: execute schema statement: %w", err)
	}
	return nil
}

// ColumnType reads column metadata through the schema query path.
func (d schemaDiagnostics) ColumnType(table, column string) (string, error) {
	return columnType(d, d.Engine(), table, column)
}

func tableExists(d sqlStatements, engine Engine, name string) bool {
	var q string
	switch engine {
	case EngineSQLite:
		q = "SELECT `name` FROM `sqlite_master` WHERE `type` = 'table' AND `name` = ?"
	case EngineMySQL:
		q = "SELECT `table_name` FROM `information_schema`.`tables` WHERE `table_schema` = DATABASE() AND `table_name` = ?"
	default:
		return false
	}
	r, err := d.StoreQuery(q, name)
	if err != nil || r == nil {
		return false
	}
	r.Close()
	return true
}

// ColumnType reads type metadata for a column in the current schema.
func (c *core) ColumnType(table, column string) (string, error) {
	return columnType(coreStatements{c}, c.Engine(), table, column)
}

func columnType(d sqlStatements, engine Engine, table, column string) (string, error) {
	var q string
	switch engine {
	case EngineSQLite:
		q = "SELECT `type` AS `declared_type` FROM pragma_table_info(?) WHERE `name` = ? COLLATE NOCASE"
	case EngineMySQL:
		q = "SELECT `data_type` AS `declared_type` FROM `information_schema`.`columns` WHERE `table_schema` = DATABASE() AND `table_name` = ? AND `column_name` = ?"
	}
	r, err := d.StoreQuery(q, table, column)
	if err != nil || r == nil {
		return "", err
	}
	defer r.Close()
	return r.String("declared_type"), nil
}
