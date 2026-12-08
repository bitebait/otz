// SPDX-License-Identifier: GPL-3.0-or-later

package db

import "testing"

func TestMySQLEndpoint(t *testing.T) {
	for _, tc := range []struct {
		host string
		port int
		addr string
	}{
		{"localhost", 3307, "127.0.0.1:3307"},
		{"localhost", 0, "127.0.0.1:3308"},
		{"", 3307, "127.0.0.1:3307"},
		{"db.internal", 3307, "db.internal:3307"},
		{"::1", 3307, "[::1]:3307"},
	} {
		lookupEnv := func(name string) (string, bool) {
			if name != "MYSQL_TCP_PORT" {
				t.Fatalf("unexpected environment lookup: %s", name)
			}
			return "3308", true
		}
		network, addr, err := mysqlEndpoint(tc.host, tc.port, lookupEnv, nil)
		if err != nil || network != "tcp" || addr != tc.addr {
			t.Errorf("mysqlEndpoint(%q, %d) = (%q, %q, %v), want (tcp, %q, nil)", tc.host, tc.port, network, addr, err, tc.addr)
		}
	}
}
