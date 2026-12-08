// SPDX-License-Identifier: GPL-3.0-or-later

//go:build tfsdiff

package script

import (
	"os"
	"os/exec"
	"testing"

	"github.com/bitebait/otz/internal/tools"
)

func TestDiffRNGSharedSequence(t *testing.T) {
	const child = "TFS_TEST_DIFF_RNG_CHILD"
	if os.Getenv(child) != "1" {
		// The process-wide RNG reads its environment only once.
		cmd := exec.Command(os.Args[0], "-test.run=^TestDiffRNGSharedSequence$")
		cmd.Env = append(os.Environ(), child+"=1", "TFS_DIFF_RNG=seq:1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("isolated differential RNG test: %v\n%s", err, out)
		}
		return
	}

	f := newFixture(t)
	setTestPorts(f.d, newFakeHost(nil))
	NewScriptRuntime(f.d)
	first, second := f.d.newInterface("first"), f.d.newInterface("second")
	first.InitState()
	defer first.Close()
	t.Setenv("TFS_DIFF_RNG", "const:0.5")
	second.InitState()
	defer second.Close()

	if got := tools.RandomRange(1, 100, tools.DistroUniform); got != 57 {
		t.Fatalf("first Go draw = %d, want 57", got)
	}
	t.Run("SeedIgnored", func(t *testing.T) {
		if err := first.State().DoString(`
			assert(math.randomseed == diff_randomseed)
			assert(select('#', math.randomseed()) == 0)
			assert(select('#', math.randomseed({})) == 0)
		`); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("TruncatedBounds", func(t *testing.T) {
		if err := first.State().DoString(`
			assert(diff_random(2147483647.5, 2147483647.5) == 2147483647)
			assert(diff_random(-2147483648.5, -2147483648.5) == -2147483648)
			assert(not pcall(diff_random, 2147483648))
			assert(not pcall(diff_random, -2147483649, 1))
		`); err != nil {
			t.Fatal(err)
		}
	})
	if err := first.State().DoString(`
		assert(math.random == diff_random)
		assert(math.random(1) == 1)
		assert(not pcall(math.random, 0))
		assert(not pcall(math.random, 2, 1))
		math.randomseed(99)
		assert(math.random('100.9') == 75)
	`); err != nil {
		t.Fatal(err)
	}
	if err := second.State().DoString(`
		assert(math.randomseed == diff_randomseed)
		assert(select('#', math.randomseed({})) == 0)
		assert(math.random(-3, 6) == 6)
		assert(select('#', diff_rng_reset()) == 0)
		assert(math.random() == 0.5665615751722809)
	`); err != nil {
		t.Fatal(err)
	}
	if got := tools.RandomRange(1, 100, tools.DistroUniform); got != 75 {
		t.Fatalf("Go draw after Lua reset = %d, want 75", got)
	}
}
