// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"github.com/bitebait/otz/internal/tools"
)

// Later stage ranges override earlier ranges at overlapping levels.

// StageRange defines an inclusive level interval and its experience factor.
type StageRange struct {
	Low, High int32
	Mul       float32
}

// Stages holds experience multipliers for the configured world.
type Stages struct {
	ranges         []StageRange
	lastStageLevel uint32
}

// LastStageLevel returns the level at which the open-ended stage starts, or zero if none exists.
func (s *Stages) LastStageLevel() uint32 { return s.lastStageLevel }

// Ranges returns a copy of the experience ranges in definition order.
func (s *Stages) Ranges() []StageRange { return append([]StageRange(nil), s.ranges...) }

// Multiplier uses the last range matching the level and returns zero if none matches.
func (s *Stages) Multiplier(level int32) float32 {
	for i := len(s.ranges) - 1; i >= 0; i-- {
		if r := s.ranges[i]; level >= r.Low && level <= r.High {
			return r.Mul
		}
	}
	return 0
}

// ExperienceStage applies the divider and uses the final stage for levels at or above its start.
func (s *Stages) ExperienceStage(level uint32, divider float64) float64 {
	if s.lastStageLevel != 0 && level >= s.lastStageLevel {
		return float64(s.Multiplier(int32(s.lastStageLevel))) * divider
	}
	return float64(s.Multiplier(int32(level))) * divider
}

func (s *Stages) assign(lo, hi int32, mul float32) {
	s.ranges = append(s.ranges, StageRange{Low: lo, High: hi, Mul: mul})
}

// LoadStages reads experience stages for the requested world when stages are enabled.
func LoadStages(path string, enabled bool, worldID int32) (*Stages, []Warning, error) {
	return XMLLoader(nil).LoadStages(path, enabled, worldID)
}

// LoadStages reads stages with the supplied XML loader and skips the file when stages are disabled.
func (load XMLLoader) LoadStages(path string, enabled bool, worldID int32) (*Stages, []Warning, error) {
	out := &Stages{}
	if !enabled {
		return out, nil, nil
	}
	w := warner{xml: load}
	root, err := w.openDoc(path,
		"[Warning - Game::loadExperienceStages] Cannot load stages file.",
		"[Error - Game::loadExperienceStages] Malformed stages file", "stages")
	if err != nil {
		return nil, w.list, err
	}

	// Missing bounds carry over from the previous stage.
	var low, high int32
	for _, q := range root.Children {
		if q.Name == "world" {
			if s, ok := q.ReadString("id"); ok {
				found := false
				for _, id := range tools.ParseIntegerVec(s) {
					if id == worldID {
						found = true
						break
					}
				}
				if !found {
					continue
				}
			}
			defMul := float32(1.0)
			if v, ok := q.ReadFloat("multiplier"); ok {
				defMul = v
			}
			for _, p := range q.Children {
				if p.Name != "stage" {
					continue
				}
				low = 1
				if v, ok := vocIntAlt(p, "minlevel", "minLevel"); ok {
					low = v
				}
				high = 0
				if v, ok := vocIntAlt(p, "maxlevel", "maxLevel"); ok {
					high = v
				} else {
					out.lastStageLevel = uint32(low)
				}
				mul := float32(1.0)
				if v, ok := p.ReadFloat("multiplier"); ok {
					mul = v
				}
				mul *= defMul
				if out.lastStageLevel != 0 && out.lastStageLevel == uint32(low) {
					out.assign(int32(out.lastStageLevel), int32(out.lastStageLevel), mul)
				} else {
					out.assign(low, high, mul)
				}
			}
		}

		if q.Name == "stage" {
			low = 1
			if v, ok := q.ReadInteger("minlevel"); ok {
				low = v
			} else {
				high = 0
			}
			if v, ok := q.ReadInteger("maxlevel"); ok {
				high = v
			} else {
				out.lastStageLevel = uint32(low)
			}
			mul := float32(1.0)
			if v, ok := q.ReadFloat("multiplier"); ok {
				mul = v
			}
			if out.lastStageLevel != 0 && out.lastStageLevel == uint32(low) {
				out.assign(int32(out.lastStageLevel), int32(out.lastStageLevel), mul)
			} else {
				out.assign(low, high, mul)
			}
		}
	}
	return out, w.list, nil
}
