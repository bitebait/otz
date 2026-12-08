// SPDX-License-Identifier: GPL-3.0-or-later
//go:build !windows

package db

import (
	"errors"
	"net"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
)

func TestMySQLEndpoint(t *testing.T) {
	env := func(kv map[string]string) func(string) (string, bool) {
		return func(k string) (string, bool) { v, ok := kv[k]; return v, ok }
	}
	has := func(paths ...string) func(string) bool {
		return func(p string) bool {
			for _, x := range paths {
				if x == p {
					return true
				}
			}
			return false
		}
	}
	cases := []struct {
		name     string
		host     string
		env      map[string]string
		exists   []string
		wantNet  string
		wantAddr string
		wantErr  bool
	}{
		{"TCP by IP", "127.0.0.1", nil, nil, "tcp", "127.0.0.1:3307", false},
		{"TCP by hostname", "db.interno", nil, []string{"/tmp/mysql.sock"}, "tcp", "db.interno:3307", false},
		{"localhost with MYSQL_UNIX_PORT", "localhost", map[string]string{"MYSQL_UNIX_PORT": "/x/y.sock"}, nil, "unix", "/x/y.sock", false},
		{"MYSQL_UNIX_PORT applies even if the file is absent", "localhost", map[string]string{"MYSQL_UNIX_PORT": "/nao/existe.sock"}, []string{"/tmp/mysql.sock"}, "unix", "/nao/existe.sock", false},
		{"first socket candidate", "localhost", nil, []string{"/run/mysqld/mysqld.sock", "/tmp/mysql.sock"}, "unix", "/run/mysqld/mysqld.sock", false},
		{"second socket candidate", "localhost", nil, []string{"/var/run/mysqld/mysqld.sock", "/tmp/mysql.sock"}, "unix", "/var/run/mysqld/mysqld.sock", false},
		{"third socket candidate", "localhost", nil, []string{"/tmp/mysql.sock"}, "unix", "/tmp/mysql.sock", false},
		{"empty host uses localhost", "", nil, []string{"/tmp/mysql.sock"}, "unix", "/tmp/mysql.sock", false},
		{"missing Unix socket returns an error without falling back to TCP", "localhost", nil, nil, "", "", true},
		{"libmysqlclient matches localhost case-sensitively", "LOCALHOST", nil, []string{"/tmp/mysql.sock"}, "tcp", "LOCALHOST:3307", false},
		{"a socket path given as the host uses TCP", "/tmp/mysql.sock", nil, []string{"/tmp/mysql.sock"}, "tcp", "/tmp/mysql.sock:3307", false},
	}
	for _, c := range cases {
		n, a, err := mysqlEndpoint(c.host, 3307, env(c.env), has(c.exists...))
		if (err != nil) != c.wantErr || n != c.wantNet || a != c.wantAddr {
			t.Errorf("%s: (%q, %q, %v), want (%q, %q, err=%v)", c.name, n, a, err, c.wantNet, c.wantAddr, c.wantErr)
		}
		if c.wantErr {
			if me, ok := err.(*mysql.MySQLError); !ok || me.Number != 2002 || !strings.Contains(me.Message, "Can't connect to local MySQL server through socket") || !strings.Contains(me.Message, mysqlSocketHint) {
				t.Errorf("%s: error = %v, want libmysqlclient error 2002", c.name, err)
			}
		}
	}
}

func TestMySQLLocalhostNeverFallsBackToTCP(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("loopback is unavailable: %v", err)
	}
	defer ln.Close()
	var accepted atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			accepted.Add(1)
			c.Close()
		}
	}()
	socket := filepath.Join(t.TempDir(), "nao-existe.sock")
	t.Setenv("MYSQL_UNIX_PORT", socket)
	log, lb := newLogger()
	_, err = Open(Options{Type: "mysql", Host: "localhost", Port: ln.Addr().(*net.TCPAddr).Port, User: "x", Logger: log, ReadTimeout: time.Second, WriteTimeout: time.Second})
	ln.Close()
	<-done
	var socketErr *mysql.MySQLError
	if !errors.As(err, &socketErr) || socketErr.Number != 2002 || !strings.Contains(socketErr.Message, socket) || !strings.Contains(socketErr.Message, mysqlSocketHint) {
		t.Fatalf("Open without a socket should report how to configure it: %v", err)
	}
	if n := accepted.Load(); n != 0 {
		t.Errorf("got %d TCP connections, want 0 because libmysqlclient uses the Unix socket for localhost", n)
	}
	if !strings.Contains(lb.String(), "Failed connecting to database - MYSQL ERROR:") {
		t.Errorf("log is missing the original message:\n%s", lb.String())
	}
}
