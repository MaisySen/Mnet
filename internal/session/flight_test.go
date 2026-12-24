package session

import (
	"testing"
	"time"
)

func TestFlightStartsWithTwoPictures(t *testing.T) {
	var f flight
	now := time.Unix(100, 0)
	if !f.ready(now) {
		t.Fatal("an idle flight must be ready")
	}
	f.add(1, 1000, now)
	if !f.ready(now) {
		t.Fatal("a second picture may go before the first is acknowledged")
	}
	f.add(2, 1000, now)
	if f.ready(now) {
		t.Fatal("a third picture went with nothing acknowledged")
	}
	f.ack(2, now.Add(50*time.Millisecond)) // covers 1 too
	if f.inFlight() != 0 || !f.ready(now.Add(50*time.Millisecond)) {
		t.Fatalf("a cumulative ack left %d in flight", f.inFlight())
	}
}

func TestFlightGrowsWhileDelaysStayShort(t *testing.T) {
	var f flight
	now := time.Unix(100, 0)
	for seq := uint32(1); seq <= 200; seq++ {
		f.add(seq, 1000, now)
		now = now.Add(40 * time.Millisecond)
		f.ack(seq, now)
	}
	if f.size() != flightMax {
		t.Fatalf("window %v after steady short delays, want %v", f.size(), flightMax)
	}
}

func TestFlightHalvesOnceAQueueBuilds(t *testing.T) {
	f := flight{window: 8}
	now := time.Unix(100, 0)
	f.add(1, 1000, now)
	f.ack(1, now.Add(40*time.Millisecond)) // the base delay
	now = now.Add(time.Second)
	for seq := uint32(2); seq <= 5; seq++ {
		f.add(seq, 1000, now)
	}
	// Four acknowledgements in one round trip, each 300 ms late: one cut.
	for seq := uint32(2); seq <= 5; seq++ {
		f.ack(seq, now.Add(300*time.Millisecond))
	}
	if w := f.size(); w < 4 || w > 4.5 {
		t.Fatalf("window %v after one queued round trip, want about 4", w)
	}
	// Still queued a round trip later: cut again, never below one.
	later := now.Add(time.Second)
	for i := 0; i < 5; i++ { // well inside the time the base delay is trusted
		f.add(uint32(10+i), 1000, later)
		f.ack(uint32(10+i), later.Add(400*time.Millisecond))
		later = later.Add(time.Second)
	}
	if f.size() != 1 {
		t.Fatalf("window %v while always queued, want 1", f.size())
	}
}

func TestFlightGivesUpOnPicturesNeverAcknowledged(t *testing.T) {
	var f flight
	now := time.Unix(100, 0)
	f.add(1, 1000, now)
	f.add(2, 1000, now)
	if f.ready(now.Add(time.Second)) {
		t.Fatal("ready with a full window")
	}
	if !f.ready(now.Add(flightLost + time.Millisecond)) {
		t.Fatal("a viewer that stopped acknowledging stops the screen for good")
	}
	if f.size() != 1 {
		t.Fatalf("window %v after a loss, want 1", f.size())
	}
}

func TestFlightSequenceNumbersWrap(t *testing.T) {
	var f flight
	now := time.Unix(100, 0)
	f.add(0xffffffff, 1000, now)
	f.add(0, 1000, now)
	f.ack(0, now.Add(10*time.Millisecond))
	if f.inFlight() != 0 {
		t.Fatalf("ack after wrap left %d in flight", f.inFlight())
	}
	f.add(1, 1000, now)
	f.ack(0xfffffff0, now) // an old, repeated acknowledgement
	if f.inFlight() != 1 {
		t.Fatal("an old acknowledgement removed a newer picture")
	}
}

func TestScreenQualityFollowsHeldPictures(t *testing.T) {
	var q screenQuality
	if got := q.next(0); got != 70 {
		t.Fatalf("first quality %d, want the RTT band's 70", got)
	}
	q.ticks, q.held = 10, 8
	if got := q.next(0); got != 60 {
		t.Fatalf("quality %d with most pictures held, want 60", got)
	}
	for i := 0; i < 10; i++ {
		q.ticks, q.held = 10, 10
		q.next(0)
	}
	if q.q != qualityLowest {
		t.Fatalf("quality %d, want the floor %d", q.q, qualityLowest)
	}
	for i := 0; i < 20; i++ {
		q.ticks, q.held = 10, 0
		q.next(0)
	}
	if q.q != 70 {
		t.Fatalf("quality %d after recovering, want 70", q.q)
	}
	q.ticks, q.held = 10, 0
	if got := q.next(time.Second); got != 40 {
		t.Fatalf("quality %d on a slow round trip, want at most 40", got)
	}
}

// Video keeps flight's bookkeeping without its window: it needs when the
// oldest unacknowledged frame went, and whether new acknowledgements came.
func TestFlightOldestAndMeasuredAcks(t *testing.T) {
	var f flight
	now := time.Unix(100, 0)
	if _, ok := f.oldest(); ok {
		t.Fatal("an empty flight has an oldest frame")
	}
	f.add(1, 1000, now)
	f.add(2, 1000, now.Add(10*time.Millisecond))
	if at, ok := f.oldest(); !ok || !at.Equal(now) {
		t.Fatalf("oldest %v %v, want %v", at, ok, now)
	}
	if f.measured != 0 {
		t.Fatalf("%d acknowledgements measured before any", f.measured)
	}
	f.ack(1, now.Add(50*time.Millisecond))
	if at, ok := f.oldest(); !ok || !at.Equal(now.Add(10*time.Millisecond)) {
		t.Fatalf("oldest after ack %v %v", at, ok)
	}
	f.ack(2, now.Add(60*time.Millisecond))
	if f.measured != 2 {
		t.Fatalf("%d acknowledgements measured, want 2", f.measured)
	}
	if _, ok := f.oldest(); ok {
		t.Fatal("oldest frame left after every one was acknowledged")
	}
}

// A delay measured on a keyframe, or on a unit that waited behind one, is
// marked: it tells of the keyframe's size, not of a queue.
func TestFlightMarksDelaysAKeyframeCaused(t *testing.T) {
	var f flight
	now := time.Unix(100, 0)
	f.addVideo(1, 40_000, now, true)
	f.addVideo(2, 2_000, now.Add(30*time.Millisecond), false)
	f.ack(1, now.Add(300*time.Millisecond))
	if !f.keyed {
		t.Fatal("a keyframe's delay is not marked")
	}
	f.ack(2, now.Add(310*time.Millisecond))
	if !f.keyed {
		t.Fatal("the delay of a unit sent behind a keyframe is not marked")
	}
	f.addVideo(3, 2_000, now.Add(320*time.Millisecond), false)
	f.ack(3, now.Add(400*time.Millisecond))
	if f.keyed {
		t.Fatal("a unit sent after the keyframe arrived is marked")
	}
	f.add(4, 1000, now.Add(410*time.Millisecond))
	f.ack(4, now.Add(450*time.Millisecond))
	if f.keyed || f.measured != 4 {
		t.Fatalf("a picture: keyed %v, %d measured", f.keyed, f.measured)
	}
}
