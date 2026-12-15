package learn_test

import (
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/SporadicLemon/aisles-api/internal/learn"
	. "github.com/SporadicLemon/aisles-api/internal/learn/learntest" //nolint:revive // test helpers read better unqualified
)

var (
	now   = time.Date(2026, 12, 15, 2, 30, 0, 0, time.UTC)
	day   = 24 * time.Hour
	prior = []string{
		"produce", "bakery", "meat_fish", "deli", "chilled_dairy", "ready_meals", "free_from", "cupboard", "world_foods",
		"breakfast", "snacks", "drinks", "alcohol", "frozen", "household", "health_beauty", "baby", "pet",
	}
)

func rng(seed uint64) *rand.Rand { return rand.New(rand.NewPCG(seed, 99)) }

// shuffled is a fixed true order unlike prior.
func shuffled(seed uint64) []string {
	s := slices.Clone(prior)
	rng(seed).Shuffle(len(s), func(i, j int) { s[i], s[j] = s[j], s[i] })
	return s
}

func trip(device string, at time.Time, cats ...string) learn.Trip {
	t := learn.Trip{Device: device, At: at}
	for i, c := range cats {
		t.Steps = append(t.Steps, learn.Step{Category: c, Seconds: i * 60})
	}
	return t
}

func TestNoTripsReturnsPrior(t *testing.T) {
	t.Parallel()
	r := learn.Order(nil, prior, now, learn.Defaults)
	if !slices.Equal(r.Ordering, prior) || r.Confidence != 0 || r.Trips != 0 || r.Devices != 0 || r.Refit {
		t.Fatalf("%+v", r)
	}
}

func TestConvergesToTrueOrder(t *testing.T) {
	t.Parallel()
	truth := shuffled(1)
	r := learn.Order(Synth(truth, 40, 10, 0.15, rng(2), now, 30*day), prior, now, learn.Defaults)
	if d := Kendall(r.Ordering, truth); d > 2 || r.Confidence < 0.8 {
		t.Fatalf("distance %d, confidence %.2f\n got %v\nwant %v", d, r.Confidence, r.Ordering, truth)
	}
	if r.Trips != 40 || r.Devices != 10 || r.Refit {
		t.Fatalf("trips %d devices %d refit %v", r.Trips, r.Devices, r.Refit)
	}
}

func TestShortAndHomeTicksDropped(t *testing.T) {
	t.Parallel()
	short := trip("a", now, "frozen", "bakery", "produce")
	home := learn.Trip{Device: "b", At: now, Steps: []learn.Step{
		{"frozen", 0}, {"bakery", 5}, {"produce", 10}, {"deli", 20}, {"pet", 30},
	}}
	if r := learn.Order([]learn.Trip{short, home}, prior, now, learn.Defaults); r.Trips != 0 || !slices.Equal(r.Ordering, prior) {
		t.Fatalf("%+v", r)
	}
}

func TestUnknownCategoryStepsIgnored(t *testing.T) {
	t.Parallel()
	trips := make([]learn.Trip, 0, 6)
	for i := range 6 {
		trips = append(trips, trip(string(rune('a'+i)), now, "pet", "made_up", "baby", "health_beauty", "household"))
	}
	// Three known categories and an unknown one: too short once the unknown is dropped.
	trips = append(trips, trip("z", now, "pet", "made_up", "baby", "household"))
	r := learn.Order(trips, prior, now, learn.Defaults)
	if r.Trips != 6 || slices.Contains(r.Ordering, "made_up") || slices.Index(r.Ordering, "pet") > slices.Index(r.Ordering, "household") {
		t.Fatalf("%+v", r)
	}
}

func TestFewBadDevicesCannotScramble(t *testing.T) {
	t.Parallel()
	truth := shuffled(3)
	trips := Prefix(Synth(truth, 40, 20, 0.1, rng(4), now, 20*day), "honest-")
	trips = append(trips, Prefix(Synth(Reverse(truth), 15, 3, 0, rng(5), now, 20*day), "bad-")...)
	if d := Kendall(learn.Order(trips, prior, now, learn.Defaults).Ordering, truth); d > 2 {
		t.Fatalf("distance %d", d)
	}
}

func TestOneDeviceIsCapped(t *testing.T) {
	t.Parallel()
	truth := shuffled(6)
	trips := Prefix(Synth(Reverse(truth), 50, 1, 0, rng(7), now, 5*day), "spam-")
	trips = append(trips, Prefix(Synth(truth, 10, 10, 0, rng(8), now, 5*day), "honest-")...)
	// Measured: cap 1 -> 11 swaps from the truth, 3 -> 43, 6 -> 61, 10 -> 103, none -> 153.
	// Ten one-off honest trips leave many pairs with one vote or none, so even a capped
	// spammer decides some; 50 fails any cap of 6 or more.
	if d := Kendall(learn.Order(trips, prior, now, learn.Defaults).Ordering, truth); d > 50 {
		t.Fatalf("the spamming device moved the order %d swaps from the truth", d)
	}
}

func TestOldTripsFade(t *testing.T) {
	t.Parallel()
	a, b := shuffled(9), shuffled(10)
	trips := Prefix(Synth(a, 30, 10, 0, rng(11), now.Add(-200*day), 5*day), "old-")
	trips = append(trips, Prefix(Synth(b, 10, 5, 0, rng(12), now, day), "new-")...)
	r := learn.Order(trips, prior, now, learn.Defaults)
	if Kendall(r.Ordering, b) >= Kendall(r.Ordering, a) {
		t.Fatalf("old order still wins: %v", r.Ordering)
	}
}

func TestRefitTakesOverQuickly(t *testing.T) {
	t.Parallel()
	a := shuffled(13)
	b := Reverse(a) // a refit that moves most aisles; an unrelated shuffle agrees with A by chance half the time
	b[0], b[5] = b[5], b[0]
	// A over the 15–60 days before now; the shop is refitted to B ten days ago.
	trips := Prefix(Synth(a, 40, 10, 0.1, rng(15), now.Add(-15*day), 45*day), "a-")
	trips = append(trips, Prefix(Synth(b, 8, 4, 0.1, rng(16), now, 10*day), "b-")...)
	r := learn.Order(trips, prior, now, learn.Defaults)
	// Eight trips can't cover all 153 pairs; unseen pairs fall back to the prior, so "B"
	// means within 8 swaps of B and far from A.
	toA, toB := Kendall(r.Ordering, a), Kendall(r.Ordering, b)
	if !r.Refit || toB > 8 || toB*4 > toA || r.Trips != 8 || r.Devices != 4 {
		t.Fatalf("refit %v trips %d devices %d distance to A %d, to B %d", r.Refit, r.Trips, r.Devices, toA, toB)
	}
}

// One device spamming a contrary order, helped by two one-trip devices, must not count as a
// refit: the refit check honours the per-device cap like the fit does.
func TestSpammerCannotForceARefit(t *testing.T) {
	t.Parallel()
	a := shuffled(22)
	trips := Prefix(Synth(a, 40, 10, 0.1, rng(23), now.Add(-15*day), 45*day), "old-")
	trips = append(trips, Prefix(Synth(a, 8, 4, 0.1, rng(24), now, 10*day), "recent-")...)
	trips = append(trips, Prefix(Synth(Reverse(a), 50, 1, 0, rng(25), now, 10*day), "spam-")...)
	trips = append(trips, Prefix(Synth(Reverse(a), 2, 2, 0, rng(26), now, 10*day), "sybil-")...)
	r := learn.Order(trips, prior, now, learn.Defaults)
	if r.Refit || Kendall(r.Ordering, a) > 4 {
		t.Fatalf("refit %v, distance to A %d", r.Refit, Kendall(r.Ordering, a))
	}
}

func TestNoRefitOnNoise(t *testing.T) {
	t.Parallel()
	a := shuffled(17)
	trips := Prefix(Synth(a, 40, 10, 0.1, rng(18), now.Add(-15*day), 45*day), "a-")
	trips = append(trips, Prefix(Synth(a, 8, 4, 0.3, rng(19), now, 10*day), "noisy-")...)
	if r := learn.Order(trips, prior, now, learn.Defaults); r.Refit || r.Trips != 48 {
		t.Fatalf("refit %v trips %d", r.Refit, r.Trips)
	}
}

func TestUnseenCategoriesKeepPriorOrder(t *testing.T) {
	t.Parallel()
	seen := shuffled(20)[:0]
	for _, c := range shuffled(20) {
		if !slices.Contains([]string{"household", "health_beauty", "baby", "pet"}, c) {
			seen = append(seen, c)
		}
	}
	r := learn.Order(Synth(seen, 30, 10, 0.1, rng(21), now, 10*day), prior, now, learn.Defaults)
	var unseen []string
	for _, c := range r.Ordering {
		if slices.Contains([]string{"household", "health_beauty", "baby", "pet"}, c) {
			unseen = append(unseen, c)
		}
	}
	if !slices.Equal(unseen, []string{"household", "health_beauty", "baby", "pet"}) {
		t.Fatalf("unseen categories reordered: %v", r.Ordering)
	}
}

func TestOrderingIsAlwaysAPermutation(t *testing.T) {
	t.Parallel()
	want := slices.Sorted(slices.Values(prior))
	for seed := range uint64(200) {
		g := rng(seed)
		trips := Synth(shuffled(seed), g.IntN(30), 1+g.IntN(8), g.Float64(), g, now, time.Duration(1+g.IntN(90))*day)
		if got := slices.Sorted(slices.Values(learn.Order(trips, prior, now, learn.Defaults).Ordering)); !slices.Equal(got, want) {
			t.Fatalf("seed %d: %v", seed, got)
		}
	}
}
