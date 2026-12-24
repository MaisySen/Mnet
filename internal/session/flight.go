package session

import "time"

// flight keeps a host from running ahead of what the link delivers. Without
// it, a host makes pictures at its own pace and a slow link turns them into a
// queue: the viewer then watches a screen that is seconds old, and the delay
// only grows. With it, a picture is made only while few enough are on their
// way, and how many may be on their way follows how long the viewer takes to
// acknowledge them: a delay well above the shortest one seen lately means a
// queue is building, and the number is halved; otherwise it grows slowly.
//
// A host keeps one per screen stream and calls it from one goroutine at a
// time.
type flight struct {
	sent   []flightFrame // unacknowledged, oldest first
	window float64       // pictures allowed on their way
	base   time.Duration // shortest acknowledgement delay lately
	baseAt time.Time
	last   time.Duration // the latest acknowledgement delay
	cutAt  time.Time     // when the window was last halved
	// measured counts the acknowledgements whose delay was measured, so a
	// caller can tell whether base and last have news since it looked.
	measured int
	// keyed says that last was measured on a video keyframe, or on a unit sent
	// while one was on its way: such a delay is the keyframe's size, not a queue.
	keyed bool
}

type flightFrame struct {
	seq   uint32
	bytes int
	at    time.Time
	key   bool // a video keyframe
	// behind says that a keyframe was on its way when this was sent, so this
	// waited for it to cross.
	behind bool
}

const (
	flightStart = 2.0
	flightMax   = 8.0
	// flightQueueing is how much longer than the shortest delay an
	// acknowledgement may take before it counts as a queue.
	flightQueueing = 100 * time.Millisecond
	// flightBaseFor is how long the shortest delay is trusted, so that a path
	// that becomes slower for good is measured again.
	flightBaseFor = 10 * time.Second
	// flightLost gives up on a picture that is not acknowledged in this time.
	// The connection is reliable, so it happens only to a viewer that stopped
	// reading or acknowledging; one picture then goes at a time.
	flightLost = 3 * time.Second
)

// ready reports whether another picture may be made now.
func (f *flight) ready(now time.Time) bool {
	f.expire(now)
	return float64(len(f.sent)) < f.size()
}

func (f *flight) size() float64 {
	if f.window <= 0 {
		return flightStart
	}
	return f.window
}

// add records a picture handed to the connection.
func (f *flight) add(seq uint32, bytes int, now time.Time) {
	f.addVideo(seq, bytes, now, false)
}

// addVideo records a video unit handed to the connection, and whether it is a
// keyframe.
func (f *flight) addVideo(seq uint32, bytes int, now time.Time, key bool) {
	behind := false
	for _, fr := range f.sent {
		behind = behind || fr.key
	}
	f.sent = append(f.sent, flightFrame{seq: seq, bytes: bytes, at: now, key: key, behind: behind})
}

// ack takes an acknowledgement, which covers every earlier picture too.
// Sequence numbers are compared as serial numbers, so they may wrap.
func (f *flight) ack(seq uint32, now time.Time) {
	for len(f.sent) > 0 && int32(seq-f.sent[0].seq) >= 0 {
		fr := f.sent[0]
		f.sent[0] = flightFrame{}
		f.sent = f.sent[1:]
		if fr.seq == seq {
			f.observe(now.Sub(fr.at), now)
			f.keyed = fr.key || fr.behind
		}
	}
}

func (f *flight) observe(delay time.Duration, now time.Time) {
	if delay < 0 {
		delay = 0
	}
	f.window = f.size()
	if f.baseAt.IsZero() || delay <= f.base || now.Sub(f.baseAt) > flightBaseFor {
		f.base, f.baseAt = delay, now
	}
	f.last = delay
	f.measured++
	if delay-f.base > flightQueueing {
		// At most once per round trip: the pictures already on their way were
		// sent before the last cut and carry the same news.
		if now.Sub(f.cutAt) > f.base+flightQueueing {
			f.window = f.window / 2
			if f.window < 1 {
				f.window = 1
			}
			f.cutAt = now
		}
		return
	}
	if f.window += 1 / f.window; f.window > flightMax {
		f.window = flightMax
	}
}

func (f *flight) expire(now time.Time) {
	for len(f.sent) > 0 && now.Sub(f.sent[0].at) > flightLost {
		f.sent[0] = flightFrame{}
		f.sent = f.sent[1:]
		f.window = 1
	}
}

func (f *flight) inFlight() int { return len(f.sent) }

// oldest is when the oldest unacknowledged frame was sent.
func (f *flight) oldest() (time.Time, bool) {
	if len(f.sent) == 0 {
		return time.Time{}, false
	}
	return f.sent[0].at, true
}
