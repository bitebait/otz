// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
)

func gen(t *testing.T, base *Config, n int) *Config {
	t.Helper()
	c, err := base.WithNumber(MaxPlayers, int32(n))
	if err != nil {
		t.Fatal(err)
	}
	if c, err = c.WithString(ServerName, strconv.Itoa(n)); err != nil {
		t.Fatal(err)
	}
	if c, err = c.WithBool(AccountManager, n%2 == 0); err != nil {
		t.Fatal(err)
	}
	return c
}

func consistent(c *Config) bool {
	n := int(c.Number(MaxPlayers))
	return c.String(ServerName) == strconv.Itoa(n) && c.Bool(AccountManager) == (n%2 == 0)
}

func TestHolderConcurrentLoadStore(t *testing.T) {
	base, err := Load(writeCfg(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	const gens = 2000
	cfgs := make([]*Config, gens)
	for i := range cfgs {
		cfgs[i] = gen(t, base, i+1)
	}
	h := NewHolder(cfgs[0])

	var wg, started sync.WaitGroup
	var reads atomic.Int64
	stop := make(chan struct{})
	bad := make(chan string, 8)
	for r := 0; r < 6; r++ {
		wg.Add(1)
		started.Add(1)
		go func() {
			defer wg.Done()
			started.Done()
			last := int32(0)
			for {
				select {
				case <-stop:
					return
				default:
				}
				c := h.Load()
				reads.Add(1)
				if c == nil {
					bad <- "Load returned nil"
					return
				}
				if !consistent(c) {
					bad <- "mixed value: " + c.String(ServerName)
					return
				}

				if n := c.Number(MaxPlayers); n < last {
					bad <- "Generation decreased: " + strconv.Itoa(int(n))
					return
				} else {
					last = n
				}
				runtime.Gosched()
			}
		}()
	}
	started.Wait()
	for _, c := range cfgs {
		h.Store(c)
		runtime.Gosched()
	}
	close(stop)
	wg.Wait()
	select {
	case m := <-bad:
		t.Fatal(m)
	default:
	}
	if reads.Load() == 0 {
		t.Error("No reader ran")
	}
	if got := h.Load(); got != cfgs[gens-1] {
		t.Errorf("Final Load did not return the last stored configuration")
	}
}

func TestHolderNeverNil(t *testing.T) {
	c, err := Load(writeCfg(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	h := NewHolder(c)
	h.Store(nil)
	if h.Load() != c {
		t.Error("Store(nil) changed the value")
	}
	defer func() {
		if recover() == nil {
			t.Error("NewHolder(nil) did not fail")
		}
	}()
	NewHolder(nil)
}

func TestHolderReloadFlow(t *testing.T) {
	path := writeCfg(t, "rateExperience = 2\nmapName = \"a.otbm\"\n")
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	h := NewHolder(c)

	writeFile(t, path, "rateExperience = 9\nmapName = \"b.otbm\"\n")
	nc, err := h.Load().Reload()
	if err != nil {
		t.Fatal(err)
	}
	if h.Load().Double(RateExperience) != 2 {
		t.Error("Reload changed the holder before Store")
	}
	h.Store(nc)
	if h.Load().Double(RateExperience) != 9 || h.Load().String(MapName) != "a.otbm" {
		t.Errorf("after Store: rate=%v map=%q", h.Load().Double(RateExperience), h.Load().String(MapName))
	}

	writeFile(t, path, "rateExperience = = 1\n")
	if nc, err = h.Load().Reload(); err == nil || nc != nil {
		t.Fatalf("Reload with an invalid file: %v %v", nc, err)
	}
	if h.Load().Double(RateExperience) != 9 {
		t.Error("failed load changed the current value")
	}
}

func TestHolder_ReloadUnderReaders(t *testing.T) {
	const readers, lastGeneration = 4, 12
	const originalMap = "original.otbm"
	luaSource := func(generation int32, mapName string) string {
		return fmt.Sprintf("serverName = 'world-%d'\nmaxPlayers = %d\nrateExperience = %d.5\nmapName = %q\nreloadGeneration = %d\n",
			generation, generation, generation, mapName, generation)
	}
	matches := func(c *Config, generation int32) bool {
		return c != nil &&
			c.Number(MaxPlayers) == generation &&
			c.String(ServerName) == fmt.Sprintf("world-%d", generation) &&
			c.Double(RateExperience) == float64(generation)+0.5 &&
			c.String(MapName) == originalMap &&
			c.Raw("reloadGeneration") == float64(generation)
	}

	path := writeCfgDisk(t, luaSource(1, originalMap))
	initial, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	h := NewHolder(initial)
	if !matches(initial, 1) {
		t.Fatal("inconsistent initial load")
	}

	ready := make(chan struct{}, readers)
	results := make(chan error, readers)
	published := make(chan struct{})
	stop := t.Context().Done()
	var wg sync.WaitGroup
	t.Cleanup(wg.Wait)
	for reader := range readers {
		wg.Go(func() {
			first := h.Load()
			ready <- struct{}{}
			if first != initial {
				results <- fmt.Errorf("reader %d: unexpected initial configuration", reader)
				return
			}
			var last int32
			for {
				select {
				case <-stop:
					return
				case <-published:
					if matches(h.Load(), lastGeneration) {
						results <- nil
					} else {
						results <- fmt.Errorf("reader %d: did not observe the final configuration after publication", reader)
					}
					return
				default:
				}
				snapshot := h.Load()
				if snapshot == nil {
					results <- fmt.Errorf("reader %d: missing configuration", reader)
					return
				}
				generation := snapshot.Number(MaxPlayers)
				if generation < 1 || generation > lastGeneration || generation < last || !matches(snapshot, generation) {
					results <- fmt.Errorf("reader %d: inconsistent generation %d after %d", reader, generation, last)
					return
				}
				last = generation
				runtime.Gosched()
			}
		})
	}
	for range readers {
		<-ready
	}

	publish := func(generation int32) {
		t.Helper()
		previous := h.Load()
		writeFile(t, path, luaSource(generation, "second.otbm"))
		next, err := previous.Reload()
		if err != nil {
			t.Fatal(err)
		}
		if !matches(next, generation) || h.Load() != previous || !matches(previous, generation-1) {
			t.Fatalf("reloading generation %d modified the published state or produced an inconsistent copy", generation)
		}
		h.Store(next)
		if h.Load() != next {
			t.Fatalf("generation %d was not published", generation)
		}
	}

	publish(2)
	lastGood := h.Load()
	assertFailure := func(t *testing.T) {
		t.Helper()
		next, err := lastGood.Reload()
		var loadErr *LoadError
		if next != nil || !errors.As(err, &loadErr) || loadErr.Path != path {
			t.Fatalf("invalid reload: result=%v, error=%v", next, err)
		}
		if h.Load() != lastGood || !matches(lastGood, 2) {
			t.Fatal("Invalid reload modified the last valid configuration")
		}
	}

	t.Run("syntax error", func(t *testing.T) {
		writeFile(t, path, luaSource(99, "falha.otbm")+"maxPlayers =\n")
		assertFailure(t)
	})
	t.Run("missing file", func(t *testing.T) {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		assertFailure(t)
	})
	for generation := int32(3); generation <= lastGeneration; generation++ {
		publish(generation)
	}
	close(published)

	for range readers {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	if !matches(initial, 1) || !matches(lastGood, 2) {
		t.Fatal("Later publications modified copies already delivered to readers")
	}
}
