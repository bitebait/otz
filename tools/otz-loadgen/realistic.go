// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"math"
	"math/rand"
	"sort"
	"sync"
	"time"

	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/testclient"
)

type profile string

const (
	hunter   profile = "hunter"
	merchant profile = "merchant"
	social   profile = "social"
	churn    profile = "churn"
)

func mixProfiles(size int, seed int64) []profile {
	profiles := []profile{hunter, merchant, social, churn}
	weights := []int{40, 20, 15, 25}
	counts, order := make([]int, len(weights)), []int{0, 1, 2, 3}
	remaining := size
	for i, w := range weights {
		counts[i] = size * w / 100
		remaining -= counts[i]
	}
	sort.SliceStable(order, func(i, j int) bool {
		return size*weights[order[i]]%100 > size*weights[order[j]]%100
	})
	for _, i := range order[:remaining] {
		counts[i]++
	}
	mix := make([]profile, 0, size)
	for i, p := range profiles {
		for range counts[i] {
			mix = append(mix, p)
		}
	}
	rand.New(rand.NewSource(seed)).Shuffle(size, func(i, j int) { mix[i], mix[j] = mix[j], mix[i] })
	return mix
}

func population(o options, elapsed time.Duration) int {
	n := o.bots
	if o.diurnal {
		phase := float64(elapsed) / float64(o.duration)
		level := 0.25 + 0.75*(1-math.Cos(2*math.Pi*phase))/2
		n = max(1, int(math.Round(float64(n)*level)))
	} else if o.burstSize > 0 {
		n = max(1, n-o.burstSize)
	}
	if o.burstSize > 0 && elapsed%o.burstEvery < min(o.burstEvery/2, time.Duration(2*o.burstSize)*time.Second/time.Duration(o.ramp)) {
		n = min(o.bots, n+o.burstSize)
	}
	return n
}

func randomDuration(rng *rand.Rand, low, high time.Duration) time.Duration {
	if low == high {
		return low
	}
	return low + time.Duration(rng.Int63n(int64(high-low)+1))
}

type realisticRun struct {
	options
	start           time.Time
	pacer           *round
	catalog         *items.Catalog
	mu              sync.Mutex
	result          realisticReport
	latency         map[time.Duration]int
	actionLatency   map[string]map[time.Duration]int
	samples, active int
	admitted        map[int]bool
	saveSendMu      sync.Mutex
	saveMu          sync.Mutex
	saveStart       time.Time
	saveUntil       time.Time
	scheduledSave   saveWindow
	sources         *sourceLoad
	sourceIndex     map[string]int
	// now and wait are the admission clock. Nil uses the wall clock.
	// Both are set together so a late timer cannot cross the half-backoff cutoff.
	now  func() time.Time
	wait func(time.Duration) (<-chan time.Time, func())
}

func runRealistic(parent context.Context, o options, accounts []account, ops *account, info testclient.ItemInfo, catalog *items.Catalog) realisticReport {
	now := time.Now()
	ctx, cancel := context.WithDeadline(parent, now.Add(o.duration))
	defer cancel()
	r := &realisticRun{options: o, start: now, catalog: catalog, admitted: make(map[int]bool), latency: make(map[time.Duration]int),
		actionLatency: make(map[string]map[time.Duration]int),
		pacer:         &round{options: o, ctx: ctx, items: info, grants: make(chan struct{})},
		result: realisticReport{report: report{Seed: o.seed, Requested: o.bots, MinActive: o.bots,
			Actions: make(map[string]actionCount), Failures: make(map[string]int)},
			Profiles: make(map[profile]int), Conservation: ledger{NetNPCItems: make(stock), LootItems: make(stock), DeathLosses: make(stock)}, LatencyMS: make(map[string]float64)}}
	if o.ipCount > 0 {
		r.sources = newSourceLoad()
		r.sourceIndex = make(map[string]int, len(accounts))
		for i, a := range accounts {
			r.sourceIndex[a.name] = i
		}
	}
	paced := make(chan struct{})
	go func() { defer close(paced); r.pacer.openSlots() }()
	var groups [][]*realPlayer
	partners := make(map[profile]*realPlayer)
	for i, p := range mixProfiles(len(accounts), o.seed) {
		r.result.Profiles[p]++
		player := &realPlayer{r: r, account: accounts[i], index: i, profile: p, rng: rand.New(rand.NewSource(o.seed + int64(i) + 1))}
		if p == merchant || p == social {
			if peer := partners[p]; peer != nil {
				groups = append(groups, []*realPlayer{peer, player})
				delete(partners, p)
				continue
			}
			partners[p] = player
		} else {
			groups = append(groups, []*realPlayer{player})
		}
	}
	for _, player := range partners {
		groups = append(groups, []*realPlayer{player})
	}
	var workers sync.WaitGroup
	for _, group := range groups {
		workers.Go(func() { r.group(ctx, group) })
	}
	if ops != nil {
		workers.Go(func() { r.operate(ctx, *ops, opsKeepalive) })
	}
	workers.Wait()
	<-paced
	return r.completeRun(parent, ops != nil)
}
