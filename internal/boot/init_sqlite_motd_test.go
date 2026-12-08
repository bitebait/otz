// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/config"
)

func TestInitSQLitePreservesSeededMOTDOnFirstBoot(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(filepath.Join("..", ".."))
	dbFile := filepath.Join(dir, defaultSQLiteFile)
	var out syncBuf
	if code := Main([]string{"--init-sqlite", dbFile}, nil, &out); code != 0 {
		t.Fatalf("init SQLite returned %d: %s", code, out.String())
	}

	template, err := os.ReadFile("config.lua.dist")
	if err != nil {
		t.Fatal(err)
	}
	settings := fmt.Sprintf("\nsqlType = 'sqlite'\nsqlFile = %q\nlogsDirectory = %q\n",
		filepath.ToSlash(dbFile), filepath.ToSlash(filepath.Join(dir, "logs")))
	cfgFile := filepath.Join(dir, "config.lua")
	if err := os.WriteFile(cfgFile, append(template, settings...), 0o600); err != nil {
		t.Fatal(err)
	}

	s, err := Boot(Options{
		Overrides:     config.Overrides{ConfigFile: cfgFile},
		Stdin:         strings.NewReader("y\n"),
		Stdout:        &out,
		ForceLoopback: true,
		listen: func(netip.AddrPort) (net.Listener, error) {
			return net.Listen("tcp4", "127.0.0.1:0")
		},
	})
	if err != nil {
		t.Fatalf("first boot: %v\n%s", err, out.String())
	}
	t.Cleanup(s.Close)

	const want = "Welcome to OTZ!"
	s.Queue.Initialize(func() {
		if id, text := s.Game.LoginMOTD(); id != 1 || text != want {
			t.Errorf("login MOTD = %d/%q, want 1/%q", id, text, want)
		}
	})
	rows, err := s.DB.StoreQuery("SELECT COUNT(*) AS count FROM server_motd")
	if err != nil {
		t.Fatal(err)
	}
	if rows == nil {
		t.Fatal("MOTD count query returned no result")
	}
	defer rows.Close()
	if got := rows.Int("count"); got != 1 {
		t.Errorf("server_motd contains %d rows, want 1", got)
	}
}
