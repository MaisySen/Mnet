package session

import (
	"testing"
	"time"
)

func TestVideoRateStartsAtTwoMegabitsOrTheRelayCap(t *testing.T) {
	r := newVideoRate(0)
	if got := r.current(); got != 2_000_000 {
		t.Fatalf("no cap: got %d, want 2000000", got)
	}
	c := newVideoRate(850_000)
	if got := c.current(); got != 850_000 {
		t.Fatalf("cap 850000: got %d, want 850000", got)
	}
}

func TestVideoRelayCap(t *testing.T) {
	if got := videoRelayCap(0); got != 0 {
		t.Fatalf("got %d, want 0", got)
	}
	if got := videoRelayCap(125_000); got != 850_000 {
		t.Fatalf("got %d, want 850000", got)
	}
}

func TestVideoRateCutsOnQueueing(t *testing.T) {
	r := newVideoRate(0)
	t0 := time.Unix(1000, 0)
	bps, apply := r.observe(t0, 200*time.Millisecond, 0)
	if bps != 1_400_000 || !apply {
		t.Fatalf("first cut: got %d, %v", bps, apply)
	}
	bps, _ = r.observe(t0.Add(100*time.Millisecond), 200*time.Millisecond, 0)
	if bps != 1_400_000 {
		t.Fatalf("cut again after 100 ms: got %d", bps)
	}
	bps, apply = r.observe(t0.Add(600*time.Millisecond), 200*time.Millisecond, 0)
	if bps != 980_000 || !apply {
		t.Fatalf("cut after 600 ms: got %d, %v", bps, apply)
	}
}

func TestVideoRateClimbsWhenClear(t *testing.T) {
	r := newVideoRate(0)
	t0 := time.Unix(1000, 0)
	r.observe(t0, 200*time.Millisecond, 0) // 1,400,000
	r.cur = 1_000_000
	r.lastApplied = 1_000_000
	now := t0.Add(2 * time.Second)
	want := 1_000_000
	for i := 0; i < 3; i++ {
		want = want * 108 / 100
		bps, apply := r.observe(now, 20*time.Millisecond, 0)
		if bps != want || !apply {
			t.Fatalf("step %d: got %d, %v, want %d", i, bps, apply, want)
		}
		if bps2, _ := r.observe(now.Add(200*time.Millisecond), 20*time.Millisecond, 0); bps2 != want {
			t.Fatalf("step %d: raised after 200 ms: %d", i, bps2)
		}
		now = now.Add(time.Second)
	}
	for i := 0; i < 100; i++ {
		r.observe(now, 20*time.Millisecond, 0)
		now = now.Add(time.Second)
	}
	if got := r.current(); got != videoMaxBitrate {
		t.Fatalf("got %d, want max %d", got, videoMaxBitrate)
	}
}

func TestVideoRateRespectsRelayCap(t *testing.T) {
	r := newVideoRate(850_000)
	now := time.Unix(1000, 0)
	for i := 0; i < 50; i++ {
		if bps, _ := r.observe(now, 10*time.Millisecond, 850_000); bps > 850_000 {
			t.Fatalf("above cap: %d", bps)
		}
		now = now.Add(time.Second)
	}

	r = newVideoRate(0)
	r.cur = 4_000_000
	r.lastApplied = 4_000_000
	bps, apply := r.observe(now, 100*time.Millisecond, 850_000)
	if bps > 850_000 || !apply {
		t.Fatalf("cap appearing: got %d, %v", bps, apply)
	}
}

func TestVideoRateAppliesOnlyFivePercentMoves(t *testing.T) {
	r := newVideoRate(0)
	r.cur = 1_000_000
	r.lastApplied = 1_000_000
	now := time.Unix(1000, 0)
	// 1,000,000 -> 1,080,000 is 8%: applied.
	if bps, apply := r.observe(now, 10*time.Millisecond, 0); bps != 1_080_000 || !apply {
		t.Fatalf("got %d, %v", bps, apply)
	}
	// A cap that trims by under 5% is not applied.
	if bps, apply := r.observe(now.Add(100*time.Millisecond), 100*time.Millisecond, 1_050_000); bps != 1_050_000 || apply {
		t.Fatalf("small trim: got %d, %v", bps, apply)
	}
}

func TestVideoRateFloor(t *testing.T) {
	r := newVideoRate(0)
	now := time.Unix(1000, 0)
	for i := 0; i < 50; i++ {
		if bps, _ := r.observe(now, time.Second, 0); bps < videoMinBitrate {
			t.Fatalf("below floor: %d", bps)
		}
		now = now.Add(time.Second)
	}
	for i := 0; i < 20; i++ {
		if bps := r.halve(now); bps < videoMinBitrate {
			t.Fatalf("halve below floor: %d", bps)
		}
		now = now.Add(time.Second)
	}
	if got := r.current(); got != videoMinBitrate {
		t.Fatalf("got %d, want %d", got, videoMinBitrate)
	}
}

// A drop to a keyframe halves the rate. One clear acknowledgement straight
// after it must not climb back at once: the halving counts as a change, and
// the next raise waits its usual second.
func TestVideoRateHalveHoldsOffTheNextRaise(t *testing.T) {
	r := newVideoRate(0)
	now := time.Unix(1000, 0)
	if bps := r.halve(now); bps != 1_000_000 {
		t.Fatalf("halve from 2000000: got %d, want 1000000", bps)
	}
	if bps, apply := r.observe(now.Add(20*time.Millisecond), 20*time.Millisecond, 0); bps != 1_000_000 || apply {
		t.Fatalf("clear ack 20 ms after halving: got %d, %v, want 1000000 unapplied", bps, apply)
	}
	if bps, _ := r.observe(now.Add(900*time.Millisecond), 20*time.Millisecond, 0); bps != 1_000_000 {
		t.Fatalf("clear ack 900 ms after halving raised to %d", bps)
	}
	if bps, apply := r.observe(now.Add(time.Second), 20*time.Millisecond, 0); bps != 1_080_000 || !apply {
		t.Fatalf("clear ack a second after halving: got %d, %v, want 1080000 applied", bps, apply)
	}
}

// A relay cap that appears while no acknowledgements arrive (a stalled link
// that moved to the relay) still holds the rate down at once, and never
// raises it.
func TestVideoRateLimitAppliesACapAtOnce(t *testing.T) {
	r := newVideoRate(0)
	if bps, apply := r.limit(850_000); bps != 850_000 || !apply {
		t.Fatalf("cap appearing: got %d, %v, want 850000 applied", bps, apply)
	}
	if bps, apply := r.limit(850_000); bps != 850_000 || apply {
		t.Fatalf("same cap again: got %d, %v, want 850000 unapplied", bps, apply)
	}
	if bps, apply := r.limit(0); bps != 850_000 || apply {
		t.Fatalf("cap gone: got %d, %v; limit must not raise", bps, apply)
	}
}

// A cap always takes effect, even when it trims the rate by less than the 5%
// that other changes must make: the encoder must not stay above it.
func TestVideoRateLimitAppliesASmallTrimToTheCap(t *testing.T) {
	r := newVideoRate(0)
	r.cur, r.lastApplied = 880_000, 880_000
	if bps, apply := r.limit(850_000); bps > 850_000 || !apply {
		t.Fatalf("cap 3%% under the applied rate: got %d, %v, want at most 850000 applied", bps, apply)
	}
	if bps, apply := r.limit(850_000); bps != 850_000 || apply {
		t.Fatalf("same cap again: got %d, %v, want 850000 unapplied", bps, apply)
	}
}
