// SPDX-License-Identifier: GPL-3.0-or-later

//go:build tfsdiff

package tools

import (
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
)

type diffMode uint8

const (
	diffNative diffMode = iota
	diffConstant
	diffSequence
)

// DiffRNG supplies the shared lab draws for the Go and C++ differential runs.
type DiffRNG struct {
	mode     diffMode
	constant float64
	seed     uint64
	rounds   uint64
	trace    io.Writer

	mu   sync.Mutex
	next uint64
}

var loadDiffRNG = sync.OnceValues(func() (*DiffRNG, error) {
	return NewDiffRNG(os.Getenv("TFS_DIFF_RNG"), os.Stderr)
})

// DiffRNGFromEnv reads the lab setting once and shares the sequence across callers.
func DiffRNGFromEnv() (*DiffRNG, error) { return loadDiffRNG() }

// NewDiffRNG parses a lab setting and writes sequence traces to trace, if supplied.
func NewDiffRNG(setting string, trace io.Writer) (*DiffRNG, error) {
	r := &DiffRNG{trace: trace}
	switch setting {
	case "":
		return r, nil
	case "const:0":
		r.mode = diffConstant
		return r, nil
	case "const:0.5":
		r.mode, r.constant = diffConstant, 0.5
		return r, nil
	case "const:0.999999":
		r.mode, r.constant = diffConstant, 0.999999
		return r, nil
	}

	mode, digits, _ := strings.Cut(setting, ":")
	n, err := strconv.ParseUint(digits, 10, 64)
	if err == nil {
		switch {
		case mode == "seq":
			r.mode, r.seed = diffSequence, n
			return r, nil
		case mode == "stat" && n >= 2000:
			r.rounds = n
			return r, nil
		}
	}
	return nil, fmt.Errorf("invalid TFS_DIFF_RNG %q: use const:0, const:0.5, const:0.999999, seq:<uint64> or stat:<N> with N >= 2000", setting)
}

// Enabled reports whether to substitute lab draws for the caller's native RNG.
func (r *DiffRNG) Enabled() bool { return r.mode != diffNative }

// IsSequence reports whether the RNG supplies a deterministic sequence.
func (r *DiffRNG) IsSequence() bool { return r.mode == diffSequence }

// StatRounds reports the harness sample count in stat mode and zero otherwise.
func (r *DiffRNG) StatRounds() uint64 { return r.rounds }

// Reset restarts the sequence after scenario setup.
func (r *DiffRNG) Reset() {
	r.mu.Lock()
	r.next = 0
	r.mu.Unlock()
}

func diffRange(lo, hi int32, kind Distribution) (int32, bool) {
	r, err := DiffRNGFromEnv()
	if err != nil {
		return 0, false
	}
	return r.Range(lo, hi, kind)
}

// Range returns a lab draw and whether the caller should use it.
func (r *DiffRNG) Range(lo, hi int32, kind Distribution) (int32, bool) {
	if !r.Enabled() {
		return 0, false
	}
	if lo > hi {
		lo, hi = hi, lo
	}
	primitive := "square"
	switch kind {
	case DistroUniform:
		primitive = "uniform"
	case DistroNormal:
		primitive = "normal"
	}
	return r.integer(primitive, lo, hi), true
}

// Shuffle runs forward Fisher–Yates in lab mode and reports whether it handled the shuffle.
func (r *DiffRNG) Shuffle(n int, swap func(i, j int)) bool {
	if !r.Enabled() {
		return false
	}
	for i := 1; i < n; i++ {
		j := r.draw("shuffle", 0, int64(i), false)
		swap(i, int(j))
	}
	return true
}

// LuaFloat64 handles the zero-argument Lua draw in lab mode.
func (r *DiffRNG) LuaFloat64() (float64, bool) {
	if !r.Enabled() {
		return 0, false
	}
	return r.draw("lua", 0, 1, true), true
}

// LuaRange handles a Lua integer draw in lab mode after the caller validates lo <= hi.
func (r *DiffRNG) LuaRange(lo, hi int32) (int32, bool) {
	if !r.Enabled() {
		return 0, false
	}
	return r.integer("lua", lo, hi), true
}

func (r *DiffRNG) integer(primitive string, lo, hi int32) int32 {
	if lo == hi {
		return lo
	}
	return int32(r.draw(primitive, int64(lo), int64(hi), false))
}

func (r *DiffRNG) draw(primitive string, lo, hi int64, unitInterval bool) float64 {
	u := r.constant
	var index uint64
	if r.mode == diffSequence {
		r.mu.Lock()
		defer r.mu.Unlock()
		index = r.next
		r.next++
		bits := r.seed + 0x9e3779b97f4a7c15*(index+1)
		bits = (bits ^ (bits >> 30)) * 0xbf58476d1ce4e5b9
		bits = (bits ^ (bits >> 27)) * 0x94d049bb133111eb
		bits ^= bits >> 31
		u = float64(bits>>11) / (1 << 53)
	}

	value := u
	if !unitInterval {
		width := float64(hi) - float64(lo)
		switch primitive {
		case "normal":
			value = float64(lo) + math.Floor(width*u)
		case "square":
			value = float64(lo) + math.Floor(width*(1-math.Sqrt(u)))
		default:
			value = min(float64(hi), float64(lo)+math.Floor((width+1)*u))
		}
	}
	if r.mode == diffSequence && r.trace != nil {
		fmt.Fprintf(r.trace, "TFS_DIFF_RNG\t%d\t%s\t%d\t%d\t%.17g\n", index, primitive, lo, hi, value)
	}
	return value
}
