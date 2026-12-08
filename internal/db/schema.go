// SPDX-License-Identifier: GPL-3.0-or-later

package db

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
	var q string
	switch c.Engine() {
	case EngineSQLite:
		q = "SELECT `type` AS `declared_type` FROM pragma_table_info(?) WHERE `name` = ? COLLATE NOCASE"
	case EngineMySQL:
		q = "SELECT `data_type` AS `declared_type` FROM `information_schema`.`columns` WHERE `table_schema` = DATABASE() AND `table_name` = ? AND `column_name` = ?"
	}
	r, err := (coreStatements{c}).StoreQuery(q, table, column)
	if err != nil || r == nil {
		return "", err
	}
	defer r.Close()
	return r.String("declared_type"), nil
}
