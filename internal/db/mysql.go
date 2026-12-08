// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/go-sql-driver/mysql"
)

const mysqlSocketHint = `Check the MySQL service and set MYSQL_UNIX_PORT to its socket path, or set sqlHost="127.0.0.1" to use TCP.`

func mysqlSocketError(path, reason string) *mysql.MySQLError {
	return &mysql.MySQLError{Number: 2002,
		Message: fmt.Sprintf("Can't connect to local MySQL server through socket '%s' (%s). %s", path, reason, mysqlSocketHint)}
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// ResolveMySQLEndpoint selects the transport and address without opening a connection.
func ResolveMySQLEndpoint(host string, port int) (network, addr string, err error) {
	return mysqlEndpoint(host, port, os.LookupEnv, fileExists)
}

// mysqlTCPPort chooses SQL_PORT, then MYSQL_TCP_PORT, then 3306.
// The config port is int32 and the environment uses (uint)atoi. libmysqlclient
// formats the chosen value as signed decimal. getaddrinfo rejects negative values
// and truncates the others to 16 bits, even when the result is zero.
func mysqlTCPPort(sqlPort int, lookupEnv func(string) (string, bool)) string {
	var p uint32
	if explicit := int32(sqlPort); explicit != 0 {
		p = uint32(explicit)
	} else {
		p = 3306
		if value, ok := lookupEnv("MYSQL_TCP_PORT"); ok {
			p = uint32(int32(atoll(value)))
		}
	}
	if int32(p) >= 0 {
		p = uint32(uint16(p))
	}
	return strconv.FormatInt(int64(int32(p)), 10)
}

// The pool replaces dropped connections. Keepalive pings it when idle.
func openMySQL(o Options) (Handle, error) {
	log := o.logger()
	collation := o.Collation
	if collation == "" {
		collation = "latin1_swedish_ci"
	}
	if !safeCollation(collation) {
		return nil, fmt.Errorf("db: collation %q not supported (escape is byte-wise: use latin1, ascii or utf8)", collation)
	}
	cfg := mysql.NewConfig()
	cfg.User, cfg.Passwd, cfg.DBName = o.User, o.Pass, o.Name
	network, addr, err := ResolveMySQLEndpoint(o.Host, o.Port)
	if err != nil {
		(&mysqlDialect{}).logError(log, "", err, "Failed connecting to database - MYSQL ERROR: ")
		return nil, fmt.Errorf("db: connect to MySQL: %w", err)
	}
	cfg.Net, cfg.Addr = network, addr
	cfg.Collation = collation
	cfg.ReadTimeout, cfg.WriteTimeout = o.ReadTimeout, o.WriteTimeout
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		return nil, fmt.Errorf("db: mysql config: %w", err)
	}
	bootstrap := sql.OpenDB(connector)
	var mode string
	err = bootstrap.QueryRow("SELECT @@SESSION.sql_mode").Scan(&mode)
	bootstrap.Close()
	if err != nil {
		return nil, mysqlConnectError(log, network, addr, err)
	}

	d := pinMySQLEscapeMode(cfg, mode)
	connector, err = mysql.NewConnector(cfg)
	if err != nil {
		return nil, fmt.Errorf("db: mysql config: %w", err)
	}
	pool := sql.OpenDB(connector)
	n := o.EffectiveMaxConns()
	pool.SetMaxOpenConns(n)
	pool.SetMaxIdleConns(n)
	pool.SetConnMaxIdleTime(3 * time.Minute)

	if err := pool.Ping(); err != nil {
		pool.Close()
		return nil, mysqlConnectError(log, network, addr, err)
	}
	c := newCore(d, pool, &o)

	if o.HouseStorage {
		c.warnMaxAllowedPacket()
	}
	c.startKeepAlive(o.KeepAlive)
	return c, nil
}

func mysqlConnectError(log *slog.Logger, network, addr string, err error) error {
	var dialErr *net.OpError
	if network == "unix" && errors.As(err, &dialErr) && dialErr.Op == "dial" {
		err = mysqlSocketError(addr, dialErr.Err.Error())
	}
	(&mysqlDialect{}).logError(log, "", err, "Failed connecting to database - MYSQL ERROR: ")
	return fmt.Errorf("db: connect to MySQL: %w", err)
}

func pinMySQLEscapeMode(cfg *mysql.Config, mode string) *mysqlDialect {
	// The connector applies the server's comma-separated mode names on every connection.
	cfg.Params = map[string]string{"sql_mode": "'" + mode + "'"}
	d := &mysqlDialect{}
	d.noBackslash.Store(slices.Contains(strings.Split(mode, ","), "NO_BACKSLASH_ESCAPES"))
	return d
}

func (c *core) warnMaxAllowedPacket() {
	res, err := c.StoreQuery("SHOW variables LIKE 'max_allowed_packet';")
	if err != nil || res == nil {
		return
	}
	defer res.Close()
	if res.Int("Value") < 16776192 {
		c.log.Warn("> WARNING: max_allowed_packet might be set too low for binary map storage.\n" +
			"Use the following query to raise max_allow_packet: SET GLOBAL max_allowed_packet = 16776192;")
	}
}

func safeCollation(c string) bool {
	for _, p := range []string{"latin1_", "ascii_", "utf8_", "utf8mb3_", "utf8mb4_"} {
		if strings.HasPrefix(c, p) {
			return true
		}
	}
	return false
}

type mysqlDialect struct{ noBackslash atomic.Bool }

func (*mysqlDialect) engine() Engine         { return EngineMySQL }
func (*mysqlDialect) resultName() string     { return "MySQLResult" }
func (*mysqlDialect) stringComparer() string { return "= " }
func (*mysqlDialect) updateLimiter() string  { return " LIMIT 1;" }
func (*mysqlDialect) multiInsert() bool      { return true }

// Leave multiStatements disabled so the server rejects stacked statements.
func (*mysqlDialect) prepare(q string) (string, error) { return q, nil }

func (d *mysqlDialect) logError(log *slog.Logger, q string, err error, prefix ...string) {
	var num uint16
	var me *mysql.MySQLError
	msg := err.Error()
	if errors.As(err, &me) {
		num, msg = me.Number, me.Message
	}
	if len(prefix) > 0 {
		log.Error(prefix[0] + msg + " (" + strconv.Itoa(int(num)) + ")")
		return
	}
	log.Error("mysql_real_query(): " + q + " - MYSQL ERROR: " + msg + " (" + strconv.Itoa(int(num)) + ")")
}

func (d *mysqlDialect) escapeString(s string) string { return escapeMySQL(s, d.noBackslash.Load()) }
func (d *mysqlDialect) escapeBlob(b []byte) string   { return escapeMySQL(b, d.noBackslash.Load()) }

func escapeMySQL[T ~string | ~[]byte](s T, noBackslash bool) string {
	if len(s) == 0 {
		return "''"
	}
	prefix := byte('\\')
	if noBackslash {
		prefix = '\''
	}
	size := len(s) + 2
	for i := 0; i < len(s); i++ {
		if mysqlEscapeSuffix(s[i], noBackslash) != 0 {
			size++
		}
	}
	var b strings.Builder
	b.Grow(size)
	b.WriteByte('\'')
	for i := 0; i < len(s); i++ {
		c := s[i]
		if escaped := mysqlEscapeSuffix(c, noBackslash); escaped != 0 {
			b.WriteByte(prefix)
			c = escaped
		}
		b.WriteByte(c)
	}
	b.WriteByte('\'')
	return b.String()
}

func mysqlEscapeSuffix(c byte, noBackslash bool) byte {
	if noBackslash && c != '\'' {
		return 0
	}
	switch c {
	case 0:
		return '0'
	case '\n':
		return 'n'
	case '\r':
		return 'r'
	case '\\', '\'', '"':
		return c
	case 0x1a:
		return 'Z'
	}
	return 0
}
