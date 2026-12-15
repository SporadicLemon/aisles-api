// Package learn ranks a shop's categories into walking order from the orders shoppers ticked
// them in. It is pure: no database and no clock but the now it is given.
//
// Each trip votes, for every pair of categories it visited, that the earlier one comes
// first. Votes are weighted by age (newer counts more) and capped per device (one phone
// cannot outvote a crowd), and the parent layout adds a weak vote for its own order so
// unseen pairs keep it. Categories are then ranked by Copeland score: how many others each
// beats head to head.
package learn

import (
	"math"
	"slices"
	"sort"
	"time"
)

// Step is one category and the seconds from the trip's first tick to its first tick.
type Step struct {
	Category string
	Seconds  int
}

// Trip is one shop at one store.
type Trip struct {
	Device string
	At     time.Time
	Steps  []Step
}

// Params tunes Order. Defaults is what the nightly job uses.
type Params struct {
	HalfLife         time.Duration // older trips count less: half as much every HalfLife
	PriorWeight      float64       // the parent order counts as this many trips for each pair
	MaxPerDevice     float64       // one device's trips count as at most this many
	MinCategories    int           // shorter trips are dropped
	MinSeconds       int           // trips finished faster were ticked at home
	RecentWindow     time.Duration // the window checked for a refit
	MinRecentTrips   int           // a refit needs this many recent trips...
	MinRecentDevices int           // ...from this many devices
	RefitAgreement   float64       // recent trips agreeing less than this with the full order mean a refit
}

// Defaults are the decided values (design §9).
var Defaults = Params{
	HalfLife:         60 * 24 * time.Hour,
	PriorWeight:      0.5,
	MaxPerDevice:     3,
	MinCategories:    4,
	MinSeconds:       60,
	RecentWindow:     14 * 24 * time.Hour,
	MinRecentTrips:   5,
	MinRecentDevices: 3,
	RefitAgreement:   0.5,
}

// Result is a learned order.
type Result struct {
	Ordering   []string // always a full permutation of prior
	Confidence float64  // share of observed pair weight the ordering agrees with, 0..1; 0 with no data
	Trips      int      // trips used after filtering
	Devices    int      // distinct devices among them
	Refit      bool     // true when only the recent window was used
}

// trip is a Trip reduced to prior positions.
type trip struct {
	device string
	at     time.Time
	cats   []int
}

// Order ranks prior's categories using trips. prior is the parent layout's full ordering.
func Order(trips []Trip, prior []string, now time.Time, p Params) Result {
	pos := make(map[string]int, len(prior))
	for i, c := range prior {
		pos[c] = i
	}
	kept := filter(trips, pos, p)
	full := fit(kept, prior, now, p)

	var recent []trip
	for _, t := range kept {
		if now.Sub(t.at) <= p.RecentWindow {
			recent = append(recent, t)
		}
	}
	if len(recent) >= p.MinRecentTrips && countDevices(recent) >= p.MinRecentDevices &&
		agreement(recent, full.Ordering, pos, now, p) < p.RefitAgreement {
		r := fit(recent, prior, now, p)
		r.Refit = true
		return r
	}
	return full
}

// filter drops unknown and repeated categories, then trips too short or too quick.
func filter(trips []Trip, pos map[string]int, p Params) []trip {
	var kept []trip
	for _, t := range trips {
		if len(t.Steps) == 0 || t.Steps[len(t.Steps)-1].Seconds < p.MinSeconds {
			continue
		}
		seen := make(map[int]bool, len(t.Steps))
		var cats []int
		for _, s := range t.Steps {
			if i, ok := pos[s.Category]; ok && !seen[i] {
				seen[i] = true
				cats = append(cats, i)
			}
		}
		if len(cats) >= p.MinCategories {
			kept = append(kept, trip{device: t.Device, at: t.At, cats: cats})
		}
	}
	return kept
}

// fit runs steps 2–5: weights, pairwise votes, Copeland ranking and confidence.
func fit(trips []trip, prior []string, now time.Time, p Params) Result {
	n := len(prior)
	weights := tripWeights(trips, now, p)

	obs := make([]float64, n*n) // obs[a*n+b]: weight of trips putting a before b
	for i, t := range trips {
		for x := range t.cats {
			for y := x + 1; y < len(t.cats); y++ {
				obs[t.cats[x]*n+t.cats[y]] += weights[i]
			}
		}
	}
	w := slices.Clone(obs)
	for a := range n {
		for b := a + 1; b < n; b++ {
			w[a*n+b] += p.PriorWeight
		}
	}

	score := make([]int, n)
	for a := range n {
		for b := range n {
			if a != b && w[a*n+b] > w[b*n+a] {
				score[a]++
			}
		}
	}
	idx := make([]int, n)
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(i, j int) bool { return score[idx[i]] > score[idx[j]] })

	ordering := make([]string, n)
	for i, c := range idx {
		ordering[i] = prior[c]
	}

	var agree, total float64
	for i, a := range idx {
		for _, b := range idx[i+1:] {
			agree += obs[a*n+b]
			total += obs[a*n+b] + obs[b*n+a]
		}
	}
	conf := 0.0
	if total > 0 {
		conf = agree / total
	}
	return Result{Ordering: ordering, Confidence: conf, Trips: len(trips), Devices: countDevices(trips)}
}

// tripWeights halves a trip's weight every HalfLife, then scales each device's weights so
// they sum to at most MaxPerDevice.
func tripWeights(trips []trip, now time.Time, p Params) []float64 {
	weights := make([]float64, len(trips))
	perDevice := make(map[string]float64)
	for i, t := range trips {
		age := max(0, now.Sub(t.at))
		weights[i] = math.Pow(0.5, float64(age)/float64(p.HalfLife))
		perDevice[t.device] += weights[i]
	}
	for i, t := range trips {
		if sum := perDevice[t.device]; sum > p.MaxPerDevice {
			weights[i] *= p.MaxPerDevice / sum
		}
	}
	return weights
}

// agreement is the share of the trips' pair weight that ordering puts the same way round,
// with trips weighted as in the fit (age, and the per-device cap), so one device cannot
// fake a refit. 1 when there are no pairs.
func agreement(trips []trip, ordering []string, pos map[string]int, now time.Time, p Params) float64 {
	rank := make([]int, len(ordering))
	for r, c := range ordering {
		rank[pos[c]] = r
	}
	weights := tripWeights(trips, now, p)
	var agree, total float64
	for i, t := range trips {
		for x := range t.cats {
			for y := x + 1; y < len(t.cats); y++ {
				total += weights[i]
				if rank[t.cats[x]] < rank[t.cats[y]] {
					agree += weights[i]
				}
			}
		}
	}
	if total == 0 {
		return 1
	}
	return agree / total
}

func countDevices(trips []trip) int {
	seen := make(map[string]bool)
	for _, t := range trips {
		seen[t.device] = true
	}
	return len(seen)
}
