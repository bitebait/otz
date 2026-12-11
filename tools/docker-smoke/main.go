// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
)

const (
	loginAddress = "127.0.0.1:7171"
	character    = "Smoke Tester"
	packetWait   = 10 * time.Second
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) != 1 || (args[0] != "move" && args[0] != "verify") {
		return errors.New("usage: docker-smoke move|verify")
	}
	account, password := os.Getenv("OTZ_SMOKE_ACCOUNT"), os.Getenv("OTZ_SMOKE_PASSWORD")
	if account == "" || password == "" {
		return errors.New("missing smoke account credentials")
	}
	game, err := enterWorld(account, password)
	if err != nil {
		return err
	}
	defer game.Close()

	start := position.Position{X: 50, Y: 50, Z: 7}
	moved := position.Position{X: 51, Y: 50, Z: 7}
	if args[0] == "verify" {
		if game.V.Pos != moved {
			return fmt.Errorf("position after restart is %+v, want %+v", game.V.Pos, moved)
		}
		fmt.Println("persisted position verified")
		return nil
	}

	if game.V.Pos != start {
		return fmt.Errorf("initial position is %+v, want %+v", game.V.Pos, start)
	}
	if err := game.Move(position.EAST); err != nil {
		return fmt.Errorf("send walk packet: %w", err)
	}
	_, err = game.Wait(func(event testclient.Event) bool {
		return event.Op == 0x6D && event.Old == start && event.Pos == moved && game.V.Pos == moved
	}, packetWait)
	if err != nil {
		return fmt.Errorf("confirm walk to %+v: %w", moved, err)
	}
	fmt.Println("walk confirmed")
	if err := game.ExpectClosed(60 * time.Second); err != nil {
		return fmt.Errorf("wait for server shutdown: %w", err)
	}
	return nil
}

func enterWorld(account, password string) (*testclient.Game, error) {
	catalog, _, err := items.Load(filepath.Join("data", "items", "items.otb"), filepath.Join("data", "items", "items.xml"), items.Options{})
	if err != nil {
		return nil, fmt.Errorf("load starter items: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	reply, err := waitForLogin(ctx, testclient.LoginParams{Account: account, Password: password, Timeout: packetWait})
	if err != nil {
		return nil, fmt.Errorf("read character list: %w", err)
	}
	if reply.Refusal != nil {
		return nil, fmt.Errorf("character list refused: %w", reply.Refusal)
	}
	var selected testclient.Char
	for _, entry := range reply.Chars {
		if entry.Name == character {
			selected = entry
			break
		}
	}
	const loopback = 127 | 1<<24
	if selected.Name == "" || selected.IP != loopback || selected.Port != 7172 {
		return nil, fmt.Errorf("character list missing %q at 127.0.0.1:7172", character)
	}
	fmt.Println("character list verified")

	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(int(selected.Port)))
	game, err := testclient.DialGameContext(ctx, address, testclient.GameParams{
		Account: account, Password: password, Character: selected.Name, Timeout: packetWait,
		Items: func(clientID uint16) testclient.ItemKind {
			item := catalog.ByClientID(int32(clientID))
			return testclient.ItemKind{
				HasCount: item.Stackable || item.IsSplash() || item.IsFluidContainer(),
				Ground:   item.IsGroundTile(),
				OnTop:    item.AlwaysOnTop,
			}
		},
	})
	if err != nil {
		return nil, fmt.Errorf("connect to game: %w", err)
	}
	if _, err := game.WaitOp(0x0A, packetWait); err != nil {
		game.Close()
		return nil, fmt.Errorf("enter world: %w", err)
	}
	if _, err := game.WaitOp(0x64, packetWait); err != nil {
		game.Close()
		return nil, fmt.Errorf("receive initial map: %w", err)
	}
	fmt.Println("world entry verified")
	return game, nil
}

func waitForLogin(ctx context.Context, params testclient.LoginParams) (*testclient.LoginReply, error) {
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		reply, err := testclient.LoginContext(ctx, loginAddress, params)
		if !errors.Is(err, syscall.ECONNREFUSED) {
			return reply, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-tick.C:
		}
	}
}
