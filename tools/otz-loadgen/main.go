// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"

	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/testclient"
)

type account struct {
	name, password, character string
}

func main() {
	// Stop runs after the report is written. NotifyContext keeps the signals
	// captured until then, so a second signal does not restore the default disposition.
	ctx, stop := signal.NotifyContext(context.Background(), stopSignals()...)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "queue-profile" {
		return runQueueProfile(ctx, args[1:], stdout, stderr)
	}
	if len(args) > 0 && args[0] == "resilience" {
		return runResilience(ctx, args[1:], stdout, stderr)
	}
	o, err := parseOptions(args, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		return 2
	}
	accounts, err := readAccounts(o.accounts, o.bots)
	if err != nil {
		fmt.Fprintln(stderr, "--accounts:", err)
		return 2
	}
	catalog, _, err := items.Load(filepath.Join(o.data, "items", "items.otb"), filepath.Join(o.data, "items", "items.xml"), items.Options{SkipItemsVersion: o.skipItemsVersion})
	if err != nil {
		fmt.Fprintln(stderr, "--data:", err)
		return 2
	}
	info := func(cid uint16) testclient.ItemKind {
		if it := catalog.ByClientID(int32(cid)); it != nil {
			return testclient.ItemKind{HasCount: it.Stackable || it.IsSplash() || it.IsFluidContainer(),
				Ground: it.IsGroundTile(), OnTop: it.AlwaysOnTop}
		}
		return testclient.ItemKind{}
	}
	var output any
	var complete bool
	if o.realistic {
		ops, err := opsAccount(o, accounts)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		if o.returnRoutesPath != "" {
			routes, err := loadReturnRoutes(o.returnRoutesPath)
			if err != nil {
				fmt.Fprintln(stderr, "--return-routes:", err)
				return 2
			}
			o.returnRoutes = routes
		}
		summary := runRealistic(ctx, o, accounts, ops, info, catalog)
		output, complete = summary, summary.Complete
	} else {
		summary := runRound(ctx, o, accounts, info)
		output, complete = summary, summary.Complete
	}
	if err := json.NewEncoder(stdout).Encode(output); err != nil {
		fmt.Fprintln(stderr, "write report:", err)
		return 1
	}
	if !complete {
		return 1
	}
	return 0
}

func readAccounts(path string, n int) ([]account, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := csv.NewReader(f)
	r.FieldsPerRecord = 3
	header, err := r.Read()
	if err != nil || header[0] != "account" || header[1] != "password" || header[2] != "character" {
		return nil, errors.New("expected header account,password,character")
	}
	accounts := make([]account, 0, n)
	names, characters := make(map[string]bool, n), make(map[string]bool, n)
	for i := 0; i < n; i++ {
		row, err := r.Read()
		if err != nil {
			return nil, fmt.Errorf("missing or malformed record %d", i+1)
		}
		a := account{row[0], row[1], row[2]}
		name, char := strings.ToLower(a.name), strings.ToLower(a.character)
		// The game RSA block has 24 bytes of fixed fields including string lengths.
		if name == "" || char == "" || a.password == "" || len(name)+len(a.password)+len(a.character) > 104 ||
			strings.ContainsRune(a.name+a.character+a.password, 0) || names[name] || characters[char] {
			return nil, fmt.Errorf("invalid or duplicate account or character in record %d", i+1)
		}
		names[name], characters[char] = true, true
		accounts = append(accounts, a)
	}
	return accounts, nil
}
