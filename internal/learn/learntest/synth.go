// Package learntest makes synthetic trips for testing the learning algorithm. Only tests
// import it.
package learntest

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/SporadicLemon/aisles-api/internal/learn"
)

// Synth makes n trips through a shop whose true walking order is trueOrder, from devices
// devices (round robin), at times spread evenly at random over (now-spread, now]. Each trip
// visits a random 6–12-category subset in true order, then each adjacent pair is swapped
// with probability swapProb. Seconds rise by 20–120 per step.
func Synth(trueOrder []string, n, devices int, swapProb float64, rng *rand.Rand, now time.Time, spread time.Duration) []learn.Trip {
	trips := make([]learn.Trip, n)
	for i := range n {
		k := min(len(trueOrder), 6+rng.IntN(7))
		picks := rng.Perm(len(trueOrder))[:k]
		slices.Sort(picks)
		cats := make([]string, k)
		for j, p := range picks {
			cats[j] = trueOrder[p]
		}
		for j := 0; j+1 < k; j++ {
			if rng.Float64() < swapProb {
				cats[j], cats[j+1] = cats[j+1], cats[j]
			}
		}
		steps := make([]learn.Step, k)
		secs := 0
		for j, c := range cats {
			if j > 0 {
				secs += 20 + rng.IntN(101)
			}
			steps[j] = learn.Step{Category: c, Seconds: secs}
		}
		at := now
		if spread > 0 {
			at = now.Add(-time.Duration(rng.Int64N(int64(spread))))
		}
		trips[i] = learn.Trip{Device: fmt.Sprintf("device-%d", i%devices), At: at, Steps: steps}
	}
	return trips
}

// Kendall is the number of pairs a and b put in opposite orders, over the items in both.
func Kendall(a, b []string) int {
	pos := make(map[string]int, len(b))
	for i, x := range b {
		pos[x] = i
	}
	var common []int
	for _, x := range a {
		if p, ok := pos[x]; ok {
			common = append(common, p)
		}
	}
	d := 0
	for i := range common {
		for j := i + 1; j < len(common); j++ {
			if common[i] > common[j] {
				d++
			}
		}
	}
	return d
}

// Reverse returns a reversed copy of s.
func Reverse(s []string) []string {
	r := slices.Clone(s)
	slices.Reverse(r)
	return r
}

// Prefix gives each trip's device a prefix, so trips from separate Synth calls don't share
// devices.
func Prefix(trips []learn.Trip, prefix string) []learn.Trip {
	for i := range trips {
		trips[i].Device = prefix + trips[i].Device
	}
	return trips
}
