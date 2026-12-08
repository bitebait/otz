// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/bitebait/otz/internal/position"
)

// routeBook is the offline temple-to-stand walk. The loadgen does not search the map.
type routeBook struct {
	temple  position.Position
	byStand map[position.Position][]routeSegment
}

type routeSegment struct {
	fromZ     uint16
	waypoints []position.Position
}

type returnRoutesFile struct {
	MapSHA256 string            `json:"map_sha256"`
	Temple    tilePos           `json:"temple"`
	Routes    []returnRouteFile `json:"routes"`
}

type returnRouteFile struct {
	Stand    tilePos             `json:"stand"`
	Segments []returnSegmentFile `json:"segments"`
}

type returnSegmentFile struct {
	FromZ     uint16    `json:"from_z"`
	Waypoints []tilePos `json:"waypoints"`
}

func loadReturnRoutes(path string) (*routeBook, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var file returnRoutesFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, err
	}
	if len(file.Routes) == 0 {
		return nil, errors.New("return routes are empty")
	}
	book := &routeBook{
		temple:  position.New(file.Temple.X, file.Temple.Y, file.Temple.Z),
		byStand: make(map[position.Position][]routeSegment, len(file.Routes)),
	}
	for i, route := range file.Routes {
		stand := position.New(route.Stand.X, route.Stand.Y, route.Stand.Z)
		if _, dup := book.byStand[stand]; dup {
			return nil, fmt.Errorf("route %d repeats stand %v", i, stand)
		}
		if len(route.Segments) == 0 {
			return nil, fmt.Errorf("route %d has no segments", i)
		}
		segments := make([]routeSegment, 0, len(route.Segments))
		seenZ := make(map[uint16]bool, len(route.Segments))
		for j, segment := range route.Segments {
			if len(segment.Waypoints) == 0 {
				return nil, fmt.Errorf("route %d segment %d has no waypoints", i, j)
			}
			if seenZ[segment.FromZ] {
				return nil, fmt.Errorf("route %d repeats floor %d", i, segment.FromZ)
			}
			seenZ[segment.FromZ] = true
			points := make([]position.Position, len(segment.Waypoints))
			for k, wp := range segment.Waypoints {
				if wp.Z != segment.FromZ {
					return nil, fmt.Errorf("route %d segment %d waypoint %d is on floor %d", i, j, k, wp.Z)
				}
				points[k] = position.New(wp.X, wp.Y, wp.Z)
			}
			segments = append(segments, routeSegment{fromZ: segment.FromZ, waypoints: points})
		}
		book.byStand[stand] = segments
	}
	return book, nil
}

func (b *routeBook) segment(stand position.Position, floor uint16) (routeSegment, bool) {
	if b == nil {
		return routeSegment{}, false
	}
	for _, segment := range b.byStand[stand] {
		if segment.fromZ == floor {
			return segment, true
		}
	}
	return routeSegment{}, false
}

// nearestUnreached is the first waypoint still ahead on this floor.
// A login already standing on a waypoint starts at the next one.
func nearestUnreached(segment routeSegment, here position.Position) int {
	best, bestDist, found := 0, int(^uint(0)>>1), false
	for i, wp := range segment.waypoints {
		if wp.Z != here.Z {
			continue
		}
		dist := chebyshev(here, wp)
		if !found || dist < bestDist {
			best, bestDist, found = i, dist, true
		}
	}
	if !found {
		return len(segment.waypoints)
	}
	if bestDist == 0 {
		return best + 1
	}
	return best
}
