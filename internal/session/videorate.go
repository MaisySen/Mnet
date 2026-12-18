package session

import "time"

// videoRate chooses the bitrate a phone's video encoder is asked for. It
// follows the link the way flight does: a queue building up means the encoder
// is making more than the link carries, so the rate is cut; a clear link lets
// it climb slowly. When the path goes through the relay, the rate also stays
// within the share of the relay's allowance that video may use, so that the
// relay does not have to drop pictures.
//
// A host keeps one per video stream and calls it from one goroutine at a
// time. It does no I/O and takes the time as an argument.
type videoRate struct {
	cur         int       // the rate to ask for now
	lastApplied int       // the rate last handed to the encoder
	cutAt       time.Time // when the rate was last cut
	raisedAt    time.Time // when the rate was last raised
}

const (
	videoStartBitrate = 2_000_000
	videoMinBitrate   = 150_000
	videoMaxBitrate   = 12_000_000
	// videoRelayShare is the part of the relay's allowance that video may use,
	// leaving the rest for pictures, audio and everything else on the link.
	videoRelayShare = 0.85
	// videoQueueingHigh is how much queueing counts as a queue building, and
	// videoQueueingLow how little counts as a clear link.
	videoQueueingHigh = 150 * time.Millisecond
	videoQueueingLow  = 50 * time.Millisecond
	// videoCutEvery and videoRaiseEvery space the changes, so that a cut has
	// time to show in the next acknowledgements before another is made.
	videoCutEvery   = 500 * time.Millisecond
	videoRaiseEvery = time.Second
	// A cut keeps 70 percent; a raise adds 8 percent.
	videoCutPercent   = 70
	videoRaisePercent = 108
	// videoApplyPercent is how far the rate must move from the one last given
	// to the encoder before it is told, because a change costs a hiccup.
	videoApplyPercent = 5
)

// videoRelayCap turns the relay's allowance in bytes per second into the
// bits per second that video may use. Zero means there is no allowance to
// keep to, because the session has a direct path.
func videoRelayCap(bytesPerSecond int) int {
	if bytesPerSecond <= 0 {
		return 0
	}
	return int(float64(bytesPerSecond*8) * videoRelayShare)
}

// newVideoRate starts at the usual rate, or at the relay cap if that is lower.
// relayCap is in bits per second and 0 means none.
func newVideoRate(relayCap int) videoRate {
	r := videoRate{cur: videoStartBitrate}
	r.cur = r.clamp(r.cur, relayCap)
	r.lastApplied = r.cur
	return r
}

// clamp keeps a rate between the floor and the ceiling, which is the relay
// cap if there is one. The floor wins over a cap below it.
func (r *videoRate) clamp(bps, relayCap int) int {
	top := videoMaxBitrate
	if relayCap > 0 && relayCap < top {
		top = relayCap
	}
	if bps > top {
		bps = top
	}
	if bps < videoMinBitrate {
		bps = videoMinBitrate
	}
	return bps
}

// observe is called after each acknowledgement with the queueing delay (the
// latest acknowledgement delay minus the shortest lately) and the relay cap.
// It returns the rate to use, and whether it differs enough from the one last
// applied that the encoder should be told.
func (r *videoRate) observe(now time.Time, queueing time.Duration, relayCap int) (bps int, apply bool) {
	switch {
	case queueing > videoQueueingHigh && (r.cutAt.IsZero() || now.Sub(r.cutAt) >= videoCutEvery):
		r.cur = r.cur * videoCutPercent / 100
		r.cutAt = now
	case queueing < videoQueueingLow && (r.raisedAt.IsZero() || now.Sub(r.raisedAt) >= videoRaiseEvery):
		r.cur = r.cur * videoRaisePercent / 100
		r.raisedAt = now
	}
	// A cap that is lower than the rate forces it down at once, however
	// recently it was cut.
	r.cur = r.clamp(r.cur, relayCap)
	return r.cur, r.moved()
}

// halve cuts the rate in half because the host fell back to a keyframe: the
// link was behind. It counts as a cut, and as a change the next raise waits a
// second after, so that one clear acknowledgement cannot undo it. The caller
// applies the result whatever its size.
func (r *videoRate) halve(now time.Time) (bps int) {
	r.cur = r.cur / 2
	if r.cur < videoMinBitrate {
		r.cur = videoMinBitrate
	}
	r.cutAt = now
	r.raisedAt = now
	r.lastApplied = r.cur
	return r.cur
}

// limit holds the rate within relayCap between acknowledgements, for a cap
// that appears while none arrive. It never raises the rate. A cap below the
// rate last given to the encoder is always applied, however small the trim:
// the encoder must not stay above it.
func (r *videoRate) limit(relayCap int) (bps int, apply bool) {
	if top := r.clamp(r.cur, relayCap); top < r.cur {
		r.cur = top
	}
	if r.cur < r.lastApplied {
		r.lastApplied = r.cur
		return r.cur, true
	}
	return r.cur, r.moved()
}

// current is the rate the controller wants right now.
func (r *videoRate) current() int { return r.cur }

// moved reports whether the rate is far enough from the last applied one to
// be worth applying, and if so records it as applied.
func (r *videoRate) moved() bool {
	diff := r.cur - r.lastApplied
	if diff < 0 {
		diff = -diff
	}
	if diff*100 < r.lastApplied*videoApplyPercent {
		return false
	}
	r.lastApplied = r.cur
	return true
}
