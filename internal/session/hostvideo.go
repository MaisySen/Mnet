package session

import (
	"errors"
	"sync"
	"time"
)

// VideoUnit is what a VideoSource hands over: one encoded access unit (Data,
// Annex-B, with Key set when decoding can start there) or a still JPEG
// (Still) for the viewer to show until the next keyframe, such as a notice
// that the screen is off. At most one of Data and Still is set; neither means
// nothing was ready in time.
type VideoUnit struct {
	Data  []byte
	Key   bool
	Still []byte
}

// VideoSource is a Capturer that can also encode the screen as video. A host
// uses it only for a viewer whose hello lists the codec, and keeps to the
// Capturer's pictures when StartVideo fails.
//
// A host never makes two calls at once, though they may come from different
// goroutines. After a successful StartVideo it calls StopVideo exactly once,
// after any NextVideo in progress has returned, and nothing at all after that:
// an encoder released in StopVideo is never called again.
type VideoSource interface {
	// StartVideo starts the encoder at bitrate bits a second and returns the
	// size of the video.
	StartVideo(codec string, bitrate int) (width, height int, err error)
	// NextVideo returns the next unit, waiting for it no longer than about
	// wait, since StopVideo waits for it to return. An empty unit means none
	// came in time; an error ends the screen.
	NextVideo(wait time.Duration) (VideoUnit, error)
	// SetBitrate asks the encoder for a new bitrate in bits a second.
	SetBitrate(bitrate int)
	// RequestKeyFrame asks for a keyframe as soon as the encoder can make one.
	RequestKeyFrame()
	// StopVideo releases the encoder.
	StopVideo()
}

// videoGuard passes a host's calls on to its VideoSource, one at a time, until
// StopVideo, and none after it: a released encoder must not be called again
// (on Android that throws). StopVideo waits for a NextVideo in progress, which
// returns within about its wait; the host then discards its unit.
type videoGuard struct {
	mu      sync.Mutex
	src     VideoSource
	stopped bool
}

var errVideoStopped = errors.New("session: video stopped")

func (g *videoGuard) NextVideo(wait time.Duration) (VideoUnit, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.stopped {
		return VideoUnit{}, errVideoStopped
	}
	return g.src.NextVideo(wait)
}

func (g *videoGuard) SetBitrate(bitrate int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.stopped {
		g.src.SetBitrate(bitrate)
	}
}

func (g *videoGuard) RequestKeyFrame() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.stopped {
		g.src.RequestKeyFrame()
	}
}

// StopVideo releases the encoder the first time; later calls do nothing.
func (g *videoGuard) StopVideo() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.stopped {
		g.stopped = true
		g.src.StopVideo()
	}
}

const (
	// videoCodec is the one codec a host sends. Viewers list it in lowercase.
	videoCodec = "h264"
	// videoWait is how long the video loop waits for a unit before it looks
	// at the link and the session again.
	videoWait = 100 * time.Millisecond
	// videoLate is how much longer than the shortest acknowledgement delay the
	// oldest unacknowledged frame may wait before the link counts as behind.
	videoLate = 400 * time.Millisecond
	// videoFirstAck is how long a frame may wait instead while nothing sent
	// since the start, or since the last drop, has been acknowledged: the
	// shortest delay known then says nothing about a distant viewer, whose
	// first keyframe alone can take longer than videoLate to reach it.
	videoFirstAck = 2 * time.Second
	// videoKeyAgain is how long a host waits for a keyframe it asked for
	// before it asks again, for an encoder that missed the request.
	videoKeyAgain = time.Second
	// videoKeyAsk is the least time between two keyframes a viewer's requests
	// bring: a viewer whose decoder keeps failing must not turn the encoder
	// into a stream of keyframes.
	videoKeyAsk = 500 * time.Millisecond
)

// startVideo starts the capturer's encoder for a viewer that decodes video.
// It returns nil, and the screen stays in pictures, when the viewer or the
// capturer cannot do video, the host was asked not to or records the session
// (a recording is pictures), or the encoder does not start at a size a screen
// may have.
func (h *Host) startVideo(cap Capturer, noVideo bool) (g *videoGuard, rate videoRate, width, height int) {
	vs, ok := cap.(VideoSource)
	h.hmu.RLock()
	recording := h.rec != nil
	h.hmu.RUnlock()
	if !ok || noVideo || recording || !h.screenV2 || !h.Mux.viewerOffers(videoCodec) {
		return nil, videoRate{}, 0, 0
	}
	rate = newVideoRate(videoRelayCap(h.relayRate()))
	width, height, err := vs.StartVideo(videoCodec, rate.current())
	if err != nil {
		return nil, videoRate{}, 0, 0
	}
	g = &videoGuard{src: vs}
	if !screenDimensionsAllowed(width, height) {
		g.StopVideo()
		return nil, videoRate{}, 0, 0
	}
	h.video = g
	return g, rate, width, height
}

// stopVideo releases the encoder once, whichever of Stop and the video loop
// comes first.
func (h *Host) stopVideo() {
	if h.video != nil {
		h.video.StopVideo()
	}
}

// relayRate is the relay's allowance in bytes a second, or 0 on a direct path.
func (h *Host) relayRate() int {
	if h.byteRate == nil {
		return 0
	}
	return h.byteRate()
}

// videoLoop sends the encoder's units in the order they come and never skips
// one, except to let the link catch up. The link is behind when the oldest
// unacknowledged frame has waited videoLate longer than the shortest
// acknowledgement delay lately (videoFirstAck until something sent since the
// start or the last drop is acknowledged), or when the relay's allowance is
// spent. Then the loop halves the bitrate and sends no video until every frame
// sent is acknowledged and a second's worth of allowance is saved again, so
// nothing more queues behind the backlog and the keyframe fits; it then asks
// for a keyframe, again each videoKeyAgain until one comes, and goes on from
// it. At the start it waits for a keyframe the same way, without the halving.
//
// The halving is the one cut a drop makes. While the loop waits, the
// acknowledgements are of what went before and still tell of the old queue:
// they keep the books but do not move the bitrate.
//
// Stills go whenever they come: they need no keyframe. The flight keeps the
// books on every frame but never holds one back, since a video unit cannot be
// made again later as a picture can.
func (h *Host) videoLoop(vs *videoGuard, rate videoRate) {
	defer h.wg.Done()
	defer h.stopVideo()
	// An encoder that fails ends the session, as a failed capture does. The
	// connection closes first: with the video gone, a position from the viewer
	// would be taken for one in a picture.
	defer h.Mux.Close()
	var (
		seq          uint32
		pace         pacer
		waiting      = true    // discarding video until a keyframe may go
		asked        bool      // a keyframe was asked for while waiting
		askedAt      time.Time // when it was last asked for
		viewerAsked  time.Time // when a viewer's request last reached the source
		pendingKey   bool      // a viewer's request waits for the gap since viewerAsked to pass
		measured     int       // the flight's acknowledgements already looked at
		measuredFrom int       // the count when the start or the last drop's resume began
	)
	stats := ScreenStats{V2: true, Codec: videoCodec, Bitrate: rate.current()}
	statsFrom := time.Now()
	// send hands one frame to the connection. ok is false when the session is
	// over; sent is false when the frame cannot be put on the wire.
	send := func(fr ScreenFrame, now time.Time) (sent, ok bool) {
		if !h.allowed() {
			return false, false
		}
		fr.Seq = seq + 1
		b, err := encodeScreenFrame(fr, now)
		if err != nil {
			return false, true
		}
		if err := h.Mux.SendBytes(StreamScreen, PriScreen, b); err != nil {
			return false, false
		}
		seq = fr.Seq
		pace.sent(len(b))
		h.fmu.Lock()
		h.flight.addVideo(seq, len(b), time.Now(), fr.Key)
		h.fmu.Unlock()
		stats.Frames++
		stats.Bytes += len(b)
		return true, true
	}
	for {
		select {
		case <-h.stop:
			return
		case <-h.Mux.closed:
			return
		default:
		}
		if !h.allowed() {
			return
		}
		called := time.Now()
		u, err := vs.NextVideo(videoWait)
		if err != nil {
			return
		}
		// A source with nothing to give may say so at once, as a phone does
		// while its viewer is away: the rest of the wait is waited out here,
		// so that the loop never spins on it.
		if len(u.Data) == 0 && len(u.Still) == 0 {
			if rest := videoWait - time.Since(called); rest > 0 {
				idle := time.NewTimer(rest)
				select {
				case <-h.stop:
					idle.Stop()
					return
				case <-h.Mux.closed:
					idle.Stop()
					return
				case <-idle.C:
				}
			}
		}
		now := time.Now()
		relay := h.relayRate()
		relayCap := videoRelayCap(relay)
		stats.Relayed = relay > 0

		// What the link says.
		h.fmu.Lock()
		h.flight.expire(now) // bounds the books when a viewer stops acknowledging
		fresh := h.flight.measured != measured
		measured = h.flight.measured
		queueing := h.flight.last - h.flight.base
		keyed := h.flight.keyed
		oldest, unacked := h.flight.oldest()
		patience := h.flight.base + videoLate
		if measured == measuredFrom && patience < videoFirstAck {
			patience = videoFirstAck
		}
		late := unacked && now.Sub(oldest) > patience
		h.fmu.Unlock()
		paced := pace.ready(now, relay)
		// Just out of the red is not enough: the keyframe asked for next would
		// spend the allowance again, and only keyframes would ever go.
		caughtUp := !unacked && pace.banked(now, relay, relay)
		drop := !waiting && (late || !paced)

		// The bitrate: within the relay cap at all times, following new
		// acknowledgements of what was sent since the last drop, halved when
		// the link is behind. The encoder hears at most one change per unit.
		// A keyframe takes longer to cross than the units around it, and the
		// units sent behind it wait for it: the delay measured on those is the
		// keyframe's size, not a queue, so it may raise the rate but never cut
		// it. A link that is really behind still shows as lateness, and drops.
		bps, apply := rate.limit(relayCap)
		if fresh && !waiting && !drop && !(keyed && queueing > videoQueueingLow) {
			if b, ok := rate.observe(now, queueing, relayCap); ok {
				bps, apply = b, true
			}
		}
		if drop {
			waiting, asked = true, false
			bps, apply = rate.halve(now), true
		}

		// What to do with the unit. askKey: once caught up, a waiting loop asks
		// for its keyframe, and again each videoKeyAgain until one comes; at
		// the start, only once the first unit shows it is not one.
		askKey := false
		mayAsk := func() bool {
			return caughtUp && (!asked || now.Sub(askedAt) >= videoKeyAgain)
		}
		switch {
		case len(u.Still) > 0:
			fr := ScreenFrame{Full: true, Image: u.Still}
			sent, ok := send(fr, now)
			if !ok {
				return
			}
			h.hmu.RLock()
			rec := h.rec
			h.hmu.RUnlock()
			if sent && rec != nil {
				fr.Seq = seq
				rec.OnFrame(fr) // the recording is pictures: stills only
			}
		case len(u.Data) > 0:
			if waiting && caughtUp && u.Key {
				waiting = false
				measuredFrom = measured
			}
			if waiting {
				stats.Dropped++
				if u.Key {
					asked = false // that was the one asked for: ask again once caught up
				}
				askKey = mayAsk()
				break
			}
			sent, ok := send(ScreenFrame{Video: u.Data, Key: u.Key}, now)
			if !ok {
				return
			}
			if !sent {
				// Too large for a frame: the units after it cannot be decoded
				// without it, and the bitrate was too high for one to fit.
				stats.Dropped++
				waiting, asked = true, false
				bps, apply = rate.halve(now), true
			}
		default:
			// Nothing came in time.
			askKey = waiting && (seq > 0 || asked) && mayAsk()
		}
		// The bitrate first, so that a keyframe asked for comes at it.
		if apply {
			vs.SetBitrate(bps)
		}
		if askKey {
			vs.RequestKeyFrame()
			asked, askedAt = true, now
		}
		// A viewer's request. While the loop waits it asks for itself, and what
		// comes then starts the viewer afresh, so the request is only taken off.
		select {
		case <-h.keyReq:
			pendingKey = true
		default:
		}
		if waiting {
			pendingKey = false // the wait asks for itself, and what ends it starts the viewer afresh
		} else if pendingKey && !askKey && now.Sub(viewerAsked) >= videoKeyAsk {
			// A request that came too soon after the last waits for the gap rather than
			// being lost: the viewer asks once per loss and the clocks differ.
			vs.RequestKeyFrame()
			viewerAsked, pendingKey = now, false
		}

		stats.Bitrate = rate.current()
		if now.Sub(statsFrom) >= screenStatsEvery {
			h.report(&stats, now.Sub(statsFrom))
			statsFrom = now
		}
	}
}
