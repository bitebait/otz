// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/tools"
)

const (
	preflightDBTimeout = 5 * time.Second
	housePacketMin     = 16776192
)

type preflightCatalog struct {
	names     map[string]bool // true for a base table, false for a view
	foldNames bool
}

func (c preflightCatalog) key(name string) string {
	if c.foldNames {
		return tools.AsLowerCaseString(name)
	}
	return name
}

func (c preflightCatalog) required(name string) bool {
	switch c.key(name) {
	case "accounts", "players":
		return true
	}
	return false
}

func encryptionWarning(cfg *config.Config) string {
	switch tools.AsLowerCaseString(cfg.String(config.EncryptionType)) {
	case "plain", "md5", "sha1", "sha256", "sha512", "bcrypt":
		return ""
	}
	return "unknown encryptionType falls back to plain; set encryptionType to a supported value"
}

const mysqlSchemaImportHint = "For a new MySQL database, import schemas/mysql.sql into an empty database (never over an existing database)"

func (r *preflightReport) database(ctx context.Context, cfg *config.Config, engine string, sqliteErr error) preflightCatalog {
	mode := cfg.Number(config.Encryption)
	if warning := encryptionWarning(cfg); warning != "" {
		r.add(checkEncryption, "WARN", warning)
	}

	switch engine {
	case "sqlite":
		r.add(checkSQLMode, "SKIP", "applies to MySQL/MariaDB")
		r.add(checkPacket, "SKIP", "applies to MySQL/MariaDB")
	case "mysql":
	default:
		for _, group := range []int{checkDB, checkEncryption, checkSQLMode, checkPacket} {
			r.add(group, "SKIP", "unsupported database engine")
		}
		return preflightCatalog{}
	}

	ctx, cancel := context.WithTimeout(ctx, preflightDBTimeout)
	defer cancel()
	pool, problem := openPreflightDB(cfg, engine, sqliteErr)
	if problem != "" {
		r.add(checkDB, "ERROR", problem)
		r.skipDBChecks(engine)
		return preflightCatalog{}
	}
	defer pool.Close()
	conn, err := pool.Conn(ctx)
	if err == nil {
		defer conn.Close()
		err = conn.PingContext(ctx)
	}
	if err != nil {
		r.add(checkDB, "ERROR", preflightDBProblem(cfg, engine, err))
		r.skipDBChecks(engine)
		return preflightCatalog{}
	}

	catalog, err := readPreflightCatalog(ctx, conn, engine)
	if err != nil {
		detail := "cannot read table catalog"
		if engine == "sqlite" {
			detail += ". " + sqliteFileProblem(cfg, err)
		}
		r.add(checkDB, "ERROR", detail)
		r.add(checkEncryption, "SKIP", "database catalog unavailable")
	} else {
		r.requiredTables(catalog, engine)
		if auth := cfg.AuthModern(); auth.Bcrypt {
			r.bcryptEncryption(ctx, conn, catalog, engine, auth.LegacyType)
		} else {
			r.encryption(ctx, conn, catalog, mode)
		}
	}
	if engine == "mysql" {
		r.mysqlVariables(ctx, conn, cfg.Bool(config.HouseStorage))
	}
	return catalog
}

func (r *preflightReport) requiredTables(catalog preflightCatalog, engine string) {
	for _, required := range []string{"accounts", "players"} {
		if catalog.names[catalog.key(required)] {
			continue
		}
		detail := "required table " + required + " is absent"
		if engine == "mysql" {
			detail += ". " + mysqlSchemaImportHint + "."
		}
		r.add(checkDB, "ERROR", detail)
	}
}

func (r *preflightReport) skipDBChecks(engine string) {
	r.add(checkEncryption, "SKIP", "database unavailable")
	if engine == "mysql" {
		r.add(checkSQLMode, "SKIP", "database unavailable")
		r.add(checkPacket, "SKIP", "database unavailable")
	}
}

func openPreflightDB(cfg *config.Config, engine string, sqliteErr error) (*sql.DB, string) {
	if engine == "sqlite" {
		file := cfg.String(config.SqlFile)
		if sqliteErr != nil {
			return nil, sqliteFileProblem(cfg, sqliteErr)
		}
		abs, err := filepath.Abs(file)
		if err != nil {
			return nil, file + ": cannot resolve SQLite file"
		}
		actual, err := filepath.EvalSymlinks(abs)
		if err != nil {
			return nil, sqliteFileProblem(cfg, err)
		}
		// Immutable access never recovers a journal or opens a live WAL.
		paths := []string{file}
		if actual != abs {
			paths = append(paths, actual)
		}
		for _, path := range paths {
			if problem := preflightSQLiteJournal(path); problem != "" {
				return nil, problem
			}
		}
		pool, err := sql.Open("sqlite", "file:"+escapeSQLitePath(abs)+"?mode=ro&immutable=1")
		if err != nil {
			return nil, sqliteFileProblem(cfg, err)
		}
		return pool, ""
	}

	network, addr, err := db.ResolveMySQLEndpoint(cfg.String(config.SqlHost), int(cfg.Number(config.SqlPort)))
	if err != nil {
		return nil, err.Error()
	}
	m := mysql.NewConfig()
	m.User, m.Passwd, m.DBName = cfg.String(config.SqlUser), cfg.String(config.SqlPass), cfg.String(config.SqlDb)
	m.Net, m.Addr, m.Collation = network, addr, "latin1_swedish_ci"
	m.ReadTimeout = time.Duration(cfg.Number(config.MysqlReadTimeout)) * time.Second
	m.WriteTimeout = time.Duration(cfg.Number(config.MysqlWriteTimeout)) * time.Second
	m.Timeout = preflightDBTimeout
	m.Logger = log.New(io.Discard, "", 0)
	connector, err := mysql.NewConnector(m)
	if err != nil {
		return nil, "invalid MySQL connection settings"
	}
	return sql.OpenDB(connector), ""
}

func escapeSQLitePath(path string) string {
	return strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23").Replace(filepath.ToSlash(path))
}

func preflightSQLiteJournal(file string) string {
	for _, suffix := range []string{"-journal", "-wal"} {
		sidecar := file + suffix
		st, err := os.Stat(sidecar)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			continue
		case err != nil:
			return sidecar + ": cannot inspect SQLite journal"
		case !st.Mode().IsRegular() || st.Size() > 0:
			return sidecar + ": SQLite has a journal or WAL; stop the writer and check a clean database copy"
		}
	}
	return ""
}

func preflightDBProblem(cfg *config.Config, engine string, err error) string {
	if engine == "sqlite" {
		return sqliteFileProblem(cfg, err)
	}
	var dialectErr *mysql.MySQLError
	if errors.As(err, &dialectErr) {
		if dialectErr.Number == 2002 {
			return "cannot connect to local MySQL socket (error 2002); check that MySQL is running, set MYSQL_UNIX_PORT, or set sqlHost = \"127.0.0.1\" for TCP."
		}
		return fmt.Sprintf("cannot connect to selected MySQL database (error %d). Check sqlDatabase, sqlUser and sqlPass.", dialectErr.Number)
	}
	var dialErr *net.OpError
	if errors.As(err, &dialErr) && dialErr.Op == "dial" && dialErr.Net == "unix" {
		return fmt.Sprintf("cannot connect to MySQL socket %s (error 2002); check MYSQL_UNIX_PORT or set sqlHost=\"127.0.0.1\" for TCP", dialErr.Addr)
	}
	return "cannot connect to selected MySQL endpoint. Check sqlHost, sqlPort and whether MySQL is running."
}

func sqliteFileProblem(cfg *config.Config, err error) string {
	file := cfg.String(config.SqlFile)
	var codedError interface{ Code() int }
	var code int
	if errors.As(err, &codedError) {
		code = codedError.Code() & 0xff
	}
	switch {
	case file == "" || errors.Is(err, fs.ErrInvalid) || code == sqlite3.SQLITE_NOTADB || code == sqlite3.SQLITE_CORRUPT:
		return fmt.Sprintf("sqlFile %q is not a valid SQLite database file. Point sqlFile at a valid database or restore a backup.", file)
	case errors.Is(err, fs.ErrPermission) || code == sqlite3.SQLITE_PERM || code == sqlite3.SQLITE_READONLY:
		return fmt.Sprintf("Permission denied for SQLite sqlFile %q. Check sqlFile and file permissions for the server account.", file)
	case errors.Is(err, fs.ErrNotExist):
		detail := fmt.Sprintf("SQLite sqlFile %q is missing. Set sqlFile to your existing database or restore a backup.", file)
		configFile := cfg.String(config.ConfigFile)
		if _, err := os.Lstat(file); errors.Is(err, fs.ErrNotExist) && !strings.ContainsAny(file+configFile, "\r\n") {
			detail += " For a new database, "
			if filepath.Dir(file) != "." {
				detail += "ensure the parent directory exists and "
			}
			detail += "run "
			if runtime.GOOS == "windows" {
				detail += "in PowerShell: "
			}
			if configFile == config.DefaultFile {
				// The initializer has a different fallback when sqlFile is unset.
				switch cfg.Raw("sqlFile").(type) {
				case string, float64:
					configFile = ""
				}
			}
			detail += sqliteInitCommand(configFile, file, runtime.GOOS == "windows")
		}
		return detail
	default:
		return fmt.Sprintf("Cannot open SQLite sqlFile %q. Check sqlFile and file permissions.", file)
	}
}

func sqliteInitCommand(configFile, sqliteFile string, windows bool) string {
	program, relative := "./otz", "./"
	escape := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "$", `\$`, "`", "\\`")
	if windows {
		program, relative = `.\otz.exe`, `.\`
		escape = strings.NewReplacer("`", "``", `"`, "`\"", "$", "`$")
	}
	if configFile == "" {
		return program + " --init-sqlite"
	}
	if strings.HasPrefix(configFile, "-") {
		configFile = relative + configFile
	}
	return program + ` --config "` + escape.Replace(configFile) + `" --init-sqlite="` + escape.Replace(sqliteFile) + `"`
}

func readPreflightCatalog(ctx context.Context, conn *sql.Conn, engine string) (preflightCatalog, error) {
	query := "SELECT name, type = 'table' FROM sqlite_schema WHERE type IN ('table','view')"
	catalog := preflightCatalog{foldNames: true}
	if engine == "mysql" {
		query = "SELECT TABLE_NAME, TABLE_TYPE = 'BASE TABLE' FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE()"
		var lowerCase int
		if err := conn.QueryRowContext(ctx, "SELECT @@lower_case_table_names").Scan(&lowerCase); err != nil {
			return preflightCatalog{}, fmt.Errorf("read MySQL table name mode: %w", err)
		}
		catalog.foldNames = lowerCase != 0
	}
	rows, err := conn.QueryContext(ctx, query)
	if err != nil {
		return preflightCatalog{}, fmt.Errorf("query table catalog: %w", err)
	}
	defer rows.Close()
	catalog.names = make(map[string]bool)
	for rows.Next() {
		var name string
		var baseTable bool
		if err := rows.Scan(&name, &baseTable); err != nil {
			return preflightCatalog{}, fmt.Errorf("scan table catalog row: %w", err)
		}
		catalog.names[catalog.key(name)] = baseTable
	}
	if err := rows.Err(); err != nil {
		return preflightCatalog{}, fmt.Errorf("read table catalog: %w", err)
	}
	return catalog, nil
}

func (r *preflightReport) encryption(ctx context.Context, conn *sql.Conn, catalog preflightCatalog, mode int32) {
	names := [...]string{"plain", "md5", "sha1", "sha256", "sha512"}
	firstBoot := func() {
		r.add(checkEncryption, "OK", "first boot: no stored mode; configured "+names[mode])
	}
	if _, ok := catalog.names[catalog.key("server_config")]; !ok {
		firstBoot()
		return
	}
	var value string
	err := conn.QueryRowContext(ctx, "SELECT value FROM server_config WHERE config = ?", "encryption").Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		firstBoot()
		return
	}
	if err != nil {
		r.add(checkEncryption, "ERROR", "cannot read stored encryption mode")
		return
	}
	stored := tools.Atoi(value)
	switch {
	case stored == mode:
		r.add(checkEncryption, "OK", "configured and stored modes match: "+names[mode])
	case stored == config.EncryptionPlain:
		r.add(checkEncryption, "OK", "startup can convert plain to "+names[mode])
	case stored < 0 || stored >= int32(len(names)):
		r.add(checkEncryption, "ERROR", "stored encryption mode is invalid")
	default:
		r.add(checkEncryption, "ERROR", "cannot switch encryption from "+names[stored]+" to "+names[mode])
	}
}

func (r *preflightReport) bcryptEncryption(ctx context.Context, conn *sql.Conn, catalog preflightCatalog, engine, explicit string) {
	var stored string
	var found bool
	if catalog.names[catalog.key("server_config")] {
		err := conn.QueryRowContext(ctx, "SELECT value FROM server_config WHERE config = ?", "encryption").Scan(&stored)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			r.add(checkEncryption, "ERROR", "cannot read stored encryption mode")
			return
		}
		found = err == nil
	}
	mode, err := db.ResolveBcryptLegacy(explicit, stored, found)
	if err != nil {
		r.add(checkEncryption, "ERROR", err.Error())
		return
	}

	dialect := db.EngineSQLite
	if engine == "mysql" {
		dialect = db.EngineMySQL
	}
	var declared string
	err = conn.QueryRowContext(ctx, db.BcryptPasswordColumnQuery(dialect)).Scan(&declared)
	if err != nil || !db.BcryptPasswordColumnFits(declared) {
		r.add(checkEncryption, "ERROR", db.ErrBcryptPasswordColumn.Error())
		return
	}
	if mode == db.UnknownBcryptLegacy {
		r.add(checkEncryption, "WARN", "bcrypt enabled; legacy passwords require bcryptLegacyType or a stored encryption mode")
		return
	}
	r.add(checkEncryption, "OK", "bcrypt enabled with a known legacy mode")
}

func (r *preflightReport) mysqlVariables(ctx context.Context, conn *sql.Conn, houseStorage bool) {
	var mode string
	if err := conn.QueryRowContext(ctx, "SELECT @@SESSION.sql_mode").Scan(&mode); err != nil {
		r.add(checkSQLMode, "ERROR", "cannot read session SQL mode")
	} else {
		modes := strings.Split(mode, ",")
		slices.Sort(modes)
		if mode == "" {
			mode = "(empty)"
		} else {
			mode = strings.Join(modes, ",")
		}
		r.add(checkSQLMode, "OK", "session value: "+mode)
	}
	var packet int64
	if err := conn.QueryRowContext(ctx, "SELECT @@SESSION.max_allowed_packet").Scan(&packet); err != nil {
		r.add(checkPacket, "ERROR", "cannot read session packet limit")
	} else {
		r.packetLimit(packet, houseStorage)
	}
}

func (r *preflightReport) packetLimit(packet int64, houseStorage bool) {
	if warning := housePacketWarning(packet, houseStorage); warning != "" {
		r.add(checkPacket, "WARN", warning)
		return
	}
	r.add(checkPacket, "OK", fmt.Sprintf("%d bytes", packet))
}

func housePacketWarning(packet int64, houseStorage bool) string {
	if houseStorage && packet < housePacketMin {
		return fmt.Sprintf("%d bytes; house storage requires at least %d. Raise the server's max_allowed_packet and reconnect.", packet, housePacketMin)
	}
	return ""
}
