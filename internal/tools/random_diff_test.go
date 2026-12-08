// SPDX-License-Identifier: GPL-3.0-or-later

//go:build tfsdiff

package tools

import (
	"bytes"
	"io"
	"math"
	"slices"
	"testing"
)

func TestDiffRNGConstants(t *testing.T) {
	for _, tc := range []struct {
		setting string
		unit    float64
		uniform int32
		normal  int32
		square  int32
		shuffle []int
	}{
		{"const:0", 0, -4, -4, 4, []int{3, 0, 1, 2}},
		{"const:0.5", 0.5, 0, 0, -2, []int{0, 2, 3, 1}},
		{"const:0.999999", 0.999999, 4, 3, -4, []int{0, 1, 2, 3}},
	} {
		t.Run(tc.setting, func(t *testing.T) {
			var trace bytes.Buffer
			r := mustDiffRNG(t, tc.setting, &trace)
			for _, draw := range []struct {
				kind Distribution
				want int32
			}{
				{DistroUniform, tc.uniform},
				{DistroNormal, tc.normal},
				{DistroSquare, tc.square},
			} {
				if got, ok := r.Range(4, -4, draw.kind); !ok || got != draw.want {
					t.Errorf("distribution %d with reversed bounds: (%d, %t), want %d", draw.kind, got, ok, draw.want)
				}
			}
			if got, ok := r.LuaFloat64(); !ok || got != tc.unit {
				t.Errorf("Lua unit draw: (%g, %t), want %g", got, ok, tc.unit)
			}
			if got, ok := r.LuaRange(-4, 4); !ok || got != tc.uniform {
				t.Errorf("Lua integer draw: (%d, %t), want %d", got, ok, tc.uniform)
			}
			items := []int{0, 1, 2, 3}
			if !r.Shuffle(len(items), func(i, j int) { items[i], items[j] = items[j], items[i] }) || !slices.Equal(items, tc.shuffle) {
				t.Errorf("shuffle: %v, want %v", items, tc.shuffle)
			}
			if trace.Len() != 0 {
				t.Errorf("constant mode emitted a trace: %q", trace.String())
			}
		})
	}

	r := mustDiffRNG(t, "const:0.5", nil)
	if got, ok := r.Range(math.MinInt32, math.MaxInt32, DistroUniform); !ok || got != 0 {
		t.Errorf("full-width uniform draw: (%d, %t), want 0", got, ok)
	}
	if got, ok := r.Range(-1, 0, DistroNormal); !ok || got != -1 {
		t.Errorf("negative normal draw: (%d, %t), want -1", got, ok)
	}
}

func TestDiffRNGSequence(t *testing.T) {
	const want = "TFS_DIFF_RNG\t0\tlua\t0\t1\t0.5665615751722809\n" +
		"TFS_DIFF_RNG\t1\tuniform\t-4\t4\t2\n" +
		"TFS_DIFF_RNG\t2\tnormal\t-4\t4\t3\n" +
		"TFS_DIFF_RNG\t3\tsquare\t-4\t4\t-2\n" +
		"TFS_DIFF_RNG\t4\tlua\t-4\t4\t-1\n" +
		"TFS_DIFF_RNG\t5\tshuffle\t0\t1\t1\n" +
		"TFS_DIFF_RNG\t6\tshuffle\t0\t2\t2\n"

	for _, seed := range []string{"seq:1", "seq:0001"} {
		var trace bytes.Buffer
		r := mustDiffRNG(t, seed, &trace)
		if got, ok := r.Range(5, 5, DistroUniform); !ok || got != 5 {
			t.Errorf("fixed range: (%d, %t), want 5", got, ok)
		}
		if got, ok := r.LuaRange(7, 7); !ok || got != 7 {
			t.Errorf("fixed Lua range: (%d, %t), want 7", got, ok)
		}
		r.Shuffle(0, nil)
		r.Shuffle(1, nil)
		r.LuaFloat64()
		r.Range(-4, 4, DistroUniform)
		r.Range(-4, 4, DistroNormal)
		r.Range(-4, 4, DistroSquare)
		r.LuaRange(-4, 4)
		r.Shuffle(3, func(int, int) {})
		if got := trace.String(); got != want {
			t.Errorf("%s trace:\n%s\nwant:\n%s", seed, got, want)
		}
	}

	r := mustDiffRNG(t, "seq:18446744073709551615", nil)
	if got, ok := r.LuaFloat64(); !ok || got == 0.5665615751722809 || got < 0 || got >= 1 {
		t.Errorf("first draw with a different seed: (%g, %t)", got, ok)
	}
}

func TestDiffRNGSequenceVectors(t *testing.T) {
	r := mustDiffRNG(t, "seq:1", nil)
	for _, tc := range []struct {
		name string
		kind Distribution
		want [16]int32
	}{
		{"uniform", DistroUniform, [16]int32{1, 2, 4, -1, -1, 2, 3, 0, -2, 3, -1, 1, 0, 0, -1, -3}},
		{"normal", DistroNormal, [16]int32{0, 1, 3, -1, -1, 2, 3, 0, -2, 2, -1, 0, -1, 0, -1, -3}},
		{"square", DistroSquare, [16]int32{-3, -3, -4, -2, -2, -3, -4, -2, -1, -4, -2, -3, -2, -2, -2, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r.Reset()
			for k, want := range tc.want {
				if got, ok := r.Range(-4, 4, tc.kind); !ok || got != want {
					t.Errorf("draw %d = (%d, %t), want %d", k, got, ok, want)
				}
			}
		})
	}

	t.Run("shuffle", func(t *testing.T) {
		r.Reset()
		want := []int{1, 2, 3, 2, 2, 5, 7, 4, 2, 8, 4, 7, 6, 7, 6, 2}
		var got []int
		ok := r.Shuffle(len(want)+1, func(i, j int) {
			if i != len(got)+1 {
				t.Errorf("draw %d swaps index %d, want %d", len(got), i, len(got)+1)
			}
			got = append(got, j)
		})
		if !ok || !slices.Equal(got, want) {
			t.Errorf("shuffle indices = (%v, %t), want %v", got, ok, want)
		}
	})

	t.Run("lua", func(t *testing.T) {
		r.Reset()
		want := [...]float64{
			0.5665615751722809, 0.7457817572627011, 0.9710027535867962, 0.4443592170557721,
			0.44426470082635805, 0.762894391911761, 0.877348686764173, 0.5230671798509814,
			0.28550868439696664, 0.7939966056623056, 0.4041421690502257, 0.6054203689753291,
			0.4549379074702896, 0.5300789975015889, 0.43596539982472504, 0.16703498914055104,
		}
		for k, want := range want {
			if got, ok := r.LuaFloat64(); !ok || got != want {
				t.Errorf("draw %d = (%g, %t), want %g", k, got, ok, want)
			}
		}
	})
}

func TestDiffRNGNativeAndInvalid(t *testing.T) {
	for _, tc := range []struct {
		setting string
		rounds  uint64
	}{
		{"", 0},
		{"stat:2000", 2000},
		{"stat:004000", 4000},
	} {
		var trace bytes.Buffer
		r := mustDiffRNG(t, tc.setting, &trace)
		_, rangeHandled := r.Range(0, 2, DistroUniform)
		_, floatHandled := r.LuaFloat64()
		_, luaHandled := r.LuaRange(1, 2)
		if r.Enabled() || rangeHandled || floatHandled || luaHandled || r.Shuffle(2, nil) || trace.Len() != 0 {
			t.Errorf("%q intercepted a native draw", tc.setting)
		}
		if got := r.StatRounds(); got != tc.rounds {
			t.Errorf("%q rounds = %d, want %d", tc.setting, got, tc.rounds)
		}
	}

	for _, setting := range []string{"const:1", "const:0.50", "seq:", "seq:+1", "seq:-1", "seq:1_0", "seq:18446744073709551616", "stat:1999", "stat:2000 ", "other:42"} {
		if _, err := NewDiffRNG(setting, nil); err == nil {
			t.Errorf("accepted invalid setting %q", setting)
		}
	}
}

func mustDiffRNG(t *testing.T, setting string, trace io.Writer) *DiffRNG {
	t.Helper()
	r, err := NewDiffRNG(setting, trace)
	if err != nil {
		t.Fatal(err)
	}
	return r
}
