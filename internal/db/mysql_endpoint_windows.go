// SPDX-License-Identifier: GPL-3.0-or-later

package db

import "net"

func mysqlEndpoint(host string, port int, lookupEnv func(string) (string, bool), _ func(string) bool) (network, addr string, err error) {
	if host == "" || host == "localhost" {
		host = "127.0.0.1"
	}
	return "tcp", net.JoinHostPort(host, mysqlTCPPort(port, lookupEnv)), nil
}
