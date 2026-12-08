// SPDX-License-Identifier: GPL-3.0-or-later
//go:build !windows

package db

import "net"

var mysqlSocketCandidates = [...]string{"/run/mysqld/mysqld.sock", "/var/run/mysqld/mysqld.sock", "/tmp/mysql.sock"}

// Go searches the known socket paths because it has no compiled MYSQL_UNIX_ADDR.
func mysqlEndpoint(host string, port int, lookupEnv func(string) (string, bool), exists func(string) bool) (network, addr string, err error) {
	if host != "" && host != "localhost" {
		return "tcp", net.JoinHostPort(host, mysqlTCPPort(port, lookupEnv)), nil
	}
	if p, _ := lookupEnv("MYSQL_UNIX_PORT"); p != "" {
		return "unix", p, nil
	}
	for _, p := range mysqlSocketCandidates {
		if exists(p) {
			return "unix", p, nil
		}
	}
	return "", "", mysqlSocketError(mysqlSocketCandidates[0], "2")
}
