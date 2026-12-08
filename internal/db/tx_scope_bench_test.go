// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func BenchmarkDBTxScope(b *testing.B) {
	b.Run("sqlite", func(b *testing.B) {
		file := filepath.Join(b.TempDir(), "bench.s3db")
		if err := os.WriteFile(file, nil, 0600); err != nil {
			b.Fatal(err)
		}
		c := openScopeBenchDB(b, Options{Type: "sqlite", File: file})

		benchmarkScopePaths(b, c)

		c.acquire = 2 * time.Millisecond
		b.Run("pool-timeout", func(b *testing.B) {
			holdScopeBenchTx(b, c)
			benchmarkScopeConn(b, c.NewScope().(*scope), ErrBusy)
		})
	})
	b.Run("mysql", func(b *testing.B) {
		spec := os.Getenv("TFS3777_MYSQL_TEST")
		if spec == "" {
			b.Skip("configure TFS3777_MYSQL_TEST with Disposable MariaDB in loopback")
		}
		at, slash := strings.LastIndexByte(spec, '@'), strings.LastIndexByte(spec, '/')
		if at < 0 || slash <= at {
			b.Fatal("Invalid TFS3777_MYSQL_TEST")
		}
		host, portText, err := net.SplitHostPort(spec[at+1 : slash])
		port, portErr := strconv.Atoi(portText)
		if err != nil || host != "127.0.0.1" || portErr != nil || port < 1 || port > 65535 {
			b.Fatal("the benchmark MySQL requires 127.0.0.1 and explicit port")
		}
		user, pass, _ := strings.Cut(spec[:at], ":")
		c := openScopeBenchDB(b, Options{Type: "mysql", Host: host, Port: port, User: user, Pass: pass,
			Name: spec[slash+1:], MaxConns: 2, ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second})
		benchmarkScopePaths(b, c)
	})
}

func openScopeBenchDB(b *testing.B, o Options) *core {
	b.Helper()
	o.AcquireTimeout = 5 * time.Second
	h, err := Open(o)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		if err := h.Close(); err != nil {
			b.Error(err)
		}
	})
	return h.(*core)
}

func benchmarkScopePaths(b *testing.B, c *core) {
	b.Run("guard-no-tx", func(b *testing.B) {
		benchmarkScopeConn(b, c.NewScope().(*scope), nil)
	})
	b.Run("guard-own-tx", func(b *testing.B) {
		s := c.NewScope().(*scope)
		tx, err := s.Begin()
		if err != nil {
			b.Fatal(err)
		}
		b.Cleanup(func() {
			if err := tx.Rollback(); err != nil {
				b.Error(err)
			}
		})
		benchmarkScopeConn(b, s, ErrTxScope)
	})
	b.Run("guard-other-tx", func(b *testing.B) {
		if c.Engine() == EngineSQLite {
			// Leave an extra pool slot so this case measures borrowing without waiting.
			c.pool.SetMaxOpenConns(2)
			c.pool.SetMaxIdleConns(2)
			b.Cleanup(func() { c.pool.SetMaxOpenConns(1) })
		}
		holdScopeBenchTx(b, c)
		// Warm the second connection before measuring.
		s := c.NewScope().(*scope)
		benchScopeAcquire(b, s, nil)
		benchmarkScopeConn(b, s, nil)
	})
	for _, finish := range []struct {
		name string
		run  func(Tx) error
	}{
		{"begin-commit", Tx.Commit},
		{"begin-rollback", Tx.Rollback},
	} {
		b.Run(finish.name, func(b *testing.B) {
			for b.Loop() {
				tx, err := c.NewScope().Begin()
				if err != nil {
					b.Fatal(err)
				}
				if err := finish.run(tx); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func holdScopeBenchTx(b *testing.B, c *core) {
	b.Helper()
	started := make(chan error, 1)
	stop := make(chan struct{})
	finished := make(chan error, 1)
	go func() {
		tx, err := c.NewScope().Begin()
		started <- err
		if err == nil {
			<-stop
			finished <- tx.Rollback()
		}
	}()
	if err := <-started; err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		close(stop)
		if err := <-finished; err != nil {
			b.Error(err)
		}
	})
}

func benchmarkScopeConn(b *testing.B, s *scope, want error) {
	for b.Loop() {
		benchScopeAcquire(b, s, want)
	}
}

// Measures scope admission and connection borrowing without executing SQL.
func benchScopeAcquire(b *testing.B, s *scope, want error) {
	err := s.startSQL()
	if err == nil {
		defer s.endSQL()
		cn, acquireErr := s.c.conn()
		err = acquireErr
		if cn != nil {
			if closeErr := cn.Close(); closeErr != nil {
				b.Fatal(closeErr)
			}
		}
	}
	if !errors.Is(err, want) {
		b.Fatalf("conn: error %v, expected %v", err, want)
	}
}
