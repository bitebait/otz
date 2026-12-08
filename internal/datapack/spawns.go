// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"slices"
	"strconv"
	"strings"

	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

const (
	// Minimum spawn interval in milliseconds.
	MinSpawnInterval = 1000
	// The original default spawn interval is 60 seconds.
	defaultSpawnInterval = 60000
)

// SpawnMonster describes a monster placement, facing direction, and respawn interval.
type SpawnMonster struct {
	Name       string
	Pos        position.Position
	Direction  position.Direction
	IntervalMS uint32
}

// SpawnNpc describes an NPC placement, facing direction, and movement radius.
type SpawnNpc struct {
	Name      string
	Pos       position.Position
	Direction position.Direction
	Radius    int32
}

// Spawn groups the monster and NPC placements around one map position.
type Spawn struct {
	Source   string
	Center   position.Position
	Radius   int32
	Monsters []SpawnMonster
	Npcs     []SpawnNpc
}

// Spawns keeps the spawn areas in load order.
type Spawns struct {
	List []*Spawn
}

// SpawnOptions carries earlier spawn areas to retain when loading a file.
type SpawnOptions struct {
	Prior *Spawns
}

// ResolvedSpawn contains the validated monster placements for one area.
type ResolvedSpawn struct {
	Source     string
	Center     position.Position
	Radius     int32
	IntervalMS uint32
	Blocks     []ResolvedSpawnBlock
}

// ResolvedSpawnBlock contains the position, creature, and timing for one validated placement.
type ResolvedSpawnBlock struct {
	SpawnID    uint32
	Name       string
	Pos        position.Position
	Direction  position.Direction
	IntervalMS uint32
}

// Resolve rejects placements without map tiles or known monster types and reports warnings.
func (s *Spawns) Resolve(hasTile func(position.Position) bool, hasMonster func(name string) bool) ([]ResolvedSpawn, []Warning) {
	var w warner
	out := make([]ResolvedSpawn, 0, len(s.List))
	for _, sp := range s.List {
		rs := ResolvedSpawn{Source: sp.Source, Center: sp.Center, Radius: sp.Radius, IntervalMS: defaultSpawnInterval}
		for _, m := range sp.Monsters {
			if !hasTile(m.Pos) {
				w.warn("[Spawn::addMonster] NULL tile at spawn position (%s)", m.Pos)
				continue
			}
			if !hasMonster(m.Name) {
				w.warn("[Spawn::addMonster] Cannot find \"%s\"", m.Name)
				continue
			}
			if m.IntervalMS < rs.IntervalMS {
				rs.IntervalMS = m.IntervalMS
			}
			rs.Blocks = append(rs.Blocks, ResolvedSpawnBlock{SpawnID: uint32(len(rs.Blocks)) + 1, Name: m.Name, Pos: m.Pos,
				Direction: m.Direction, IntervalMS: m.IntervalMS})
		}
		out = append(out, rs)
	}
	return out, w.list
}

// LoadSpawns reads spawn areas from an XML file using the default loader.
func LoadSpawns(path string) (*Spawns, []Warning, error) {
	return LoadSpawnsWith(path, SpawnOptions{})
}

// LoadSpawnsWith appends file entries even when their centers match prior entries.
func LoadSpawnsWith(path string, opt SpawnOptions) (*Spawns, []Warning, error) {
	return XMLLoader(nil).LoadSpawnsWith(path, opt)
}

// LoadSpawnsWith reads spawn areas with the supplied XML loader and appends them to the prior list.
func (load XMLLoader) LoadSpawnsWith(path string, opt SpawnOptions) (*Spawns, []Warning, error) {
	w := warner{xml: load}
	root, err := w.openDoc(path,
		"[Warning - Spawns::loadFromXml] Cannot open spawns file.",
		"[Error - Spawns::loadFromXml] Malformed spawns file.", "spawns")
	if err != nil {
		return nil, w.list, err
	}
	out := &Spawns{}
	if opt.Prior != nil {
		out.List = slices.Clone(opt.Prior.List)
	}
	for _, n := range root.Children {
		if sp := parseSpawnNode(n, path, &w); sp != nil {
			out.List = append(out.List, sp)
		}
	}
	return out, w.list, nil
}

// ParseSpawnNode reads a single spawn definition and associates its diagnostics with the source.
func ParseSpawnNode(node *tools.XMLNode, source string) (*Spawn, []Warning) {
	var w warner
	sp := parseSpawnNode(node, source, &w)
	return sp, w.list
}

// WithSpawn returns a new list and the areas displaced when replacing a matching center.
func (s *Spawns) WithSpawn(sp *Spawn, replace bool) (*Spawns, []*Spawn) {
	if sp == nil {
		return s, nil
	}
	out := &Spawns{}
	var removed []*Spawn
	if s != nil {
		for _, old := range s.List {
			if replace && old.Center == sp.Center {
				removed = append(removed, old)
			} else {
				out.List = append(out.List, old)
			}
		}
	}
	out.List = append(out.List, sp)
	return out, removed
}

func parseSpawnNode(p *tools.XMLNode, source string, w *warner) *Spawn {
	if p.Name != "spawn" {
		return nil
	}
	var center position.Position
	if s, ok := p.ReadString("centerpos"); !ok {
		x, ok := p.ReadInteger("centerx")
		if !ok {
			return nil
		}
		center.X = uint16(x)
		y, ok := p.ReadInteger("centery")
		if !ok {
			return nil
		}
		center.Y = uint16(y)
		z, ok := p.ReadInteger("centerz")
		if !ok {
			return nil
		}
		center.Z = uint16(z)
	} else {
		v := tools.VectorAtoi(tools.ExplodeString(s, ","))
		if len(v) < 3 {
			return nil
		}
		center = position.Position{X: uint16(v[0]), Y: uint16(v[1]), Z: uint16(v[2])}
	}
	radius, ok := p.ReadInteger("radius")
	if !ok {
		return nil
	}
	sp := &Spawn{Source: source, Center: center, Radius: radius}

	place := func(n *tools.XMLNode) position.Position {
		pp := center
		if v, ok := n.ReadInteger("x"); ok {
			pp.X += uint16(v)
		}
		if v, ok := n.ReadInteger("y"); ok {
			pp.Y += uint16(v)
		}
		if v, ok := n.ReadInteger("z"); ok {
			pp.Z = uint16(v)
		}
		return pp
	}
	direction := func(n *tools.XMLNode) position.Direction {

		raw, _ := n.Prop("direction")
		d, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil || d < int(position.NORTH) || d > int(position.WEST) {
			return position.NORTH
		}
		return position.Direction(d)
	}

	for _, t := range p.Children {
		switch t.Name {
		case "monster":
			name, ok := t.ReadString("name")
			if !ok {
				continue
			}
			interval := int32(MinSpawnInterval / 1000)
			if v, ok := vocIntAlt(t, "spawntime", "interval"); ok {
				if v <= interval {
					w.warn("[Warning - Spawns::loadFromXml] %s %s spawntime cannot be less than %d seconds.", name, center, interval)
					continue
				}
				interval = v
			}
			// Multiply XML seconds in int32 before converting milliseconds to uint32.

			interval *= 1000
			sp.Monsters = append(sp.Monsters, SpawnMonster{Name: name, Pos: place(t), Direction: direction(t), IntervalMS: uint32(interval)})
		case "npc":
			name, ok := t.ReadString("name")
			if !ok {
				continue
			}
			sp.Npcs = append(sp.Npcs, SpawnNpc{Name: name, Pos: place(t), Direction: direction(t), Radius: radius})
		}
	}
	return sp
}
