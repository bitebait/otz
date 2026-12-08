// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/bitebait/otz/internal/position"
)

func TestReturnRouteFileReadsTheStandSegments(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "routes.json")
	body := []byte(`{
		"map_sha256": "9945eaff",
		"temple": {"x": 160, "y": 54, "z": 7},
		"routes": [{
			"stand": {"x": 112, "y": 60, "z": 8},
			"segments": [
				{"from_z": 7, "waypoints": [{"x": 160, "y": 54, "z": 7}, {"x": 108, "y": 61, "z": 7}]},
				{"from_z": 8, "waypoints": [{"x": 112, "y": 60, "z": 8}]}
			]
		}]
	}`)
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	book, err := loadReturnRoutes(path)
	if err != nil {
		t.Fatal(err)
	}
	stand := position.New(112, 60, 8)
	segment, ok := book.segment(stand, 7)
	if book.temple != position.New(160, 54, 7) || !ok || len(segment.waypoints) != 2 ||
		segment.waypoints[1] != position.New(108, 61, 7) {
		t.Fatalf("book temple=%v segment=%+v", book.temple, segment)
	}
	here := position.New(160, 54, 7)
	if got := nearestUnreached(segment, here); got != 1 {
		t.Fatalf("cursor %d", got)
	}
}

func TestReturnRouteFileRejectsABrokenRoute(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "routes.json")
	body := []byte(`{"routes":[{"stand":{"x":1,"y":2,"z":8},"segments":[{"from_z":7,"waypoints":[{"x":1,"y":2,"z":8}]}]}]}`)
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadReturnRoutes(path); err == nil {
		t.Fatal("a waypoint on another floor was accepted")
	}
}

func TestReturnRoutesFlagRequiresRealistic(t *testing.T) {
	args := []string{
		"--login", "127.0.0.1:7171", "--bots", "1", "--accounts", "a.csv", "--data", "data",
		"--duration", "1s", "--timeout", "1s", "--return-routes", "routes.json",
	}
	if _, err := parseOptions(args, io.Discard); err == nil {
		t.Fatal("routes without realistic were accepted")
	}
	args = append([]string{"--realistic"}, args...)
	got, err := parseOptions(args, io.Discard)
	if err != nil || got.returnRoutesPath != "routes.json" {
		t.Fatalf("flag: %v %+v", err, got.returnRoutesPath)
	}
}
