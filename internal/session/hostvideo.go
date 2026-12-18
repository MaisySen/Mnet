package session

import "time"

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
type VideoSource interface {
	// StartVideo starts the encoder at bitrate bits a second and returns the
	// size of the video.
	StartVideo(codec string, bitrate int) (width, height int, err error)
	// NextVideo returns the next unit, waiting at most about wait for it. An
	// empty unit means none came in time; an error ends the screen.
	NextVideo(wait time.Duration) (VideoUnit, error)
	// SetBitrate asks the encoder for a new bitrate in bits a second.
	SetBitrate(bitrate int)
	// RequestKeyFrame asks for a keyframe as soon as the encoder can make one.
	RequestKeyFrame()
	// StopVideo releases the encoder. A host calls it once, after a successful
	// StartVideo, and it may come while NextVideo waits: NextVideo should then
	// return promptly, with an error or an empty unit.
	StopVideo()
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
)

// startVideo starts the capturer's encoder for a viewer that decodes video.
// It returns nil, and the screen stays in pictures, when the viewer or the
// capturer cannot do video, the host was asked not to, or the encoder does
// not start at a size a screen may have.
func (h *Host) startVideo(cap Capturer, noVideo bool) (vs VideoSource, rate videoRate, width, height int) {
	vs, ok := cap.(VideoSource)
	if !ok || noVideo || !h.screenV2 || !h.Mux.viewerOffers(videoCodec) {
		return nil, videoRate{}, 0, 0
	}
	rate = newVideoRate(videoRelayCap(h.relayRate()))
	width, height, err := vs.StartVideo(videoCodec, rate.current())
	if err != nil {
		return nil, videoRate{}, 0, 0
	}
	if !screenDimensionsAllowed(width, height) {
		vs.StopVideo()
		return nil, videoRate{}, 0, 0
	}
	h.video = vs
	return vs, rate, width, height
}

// stopVideo releases the encoder once, whichever of Stop and the video loop
// comes first.
func (h *Host) stopVideo() {
	if h.video != nil {
		h.videoOnce.Do(h.video.StopVideo)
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
// acknowledgement delay lately, or when the relay's allowance is spent. Then
// the loop halves the bitrate and sends no video until every frame sent is
// acknowledged and a second's worth of allowance is saved again, so nothing
// more queues behind the backlog and the keyframe fits; it then asks for one
// keyframe and goes on from it. At the start it waits for a keyframe the same
// way, without the halving.
//
// Stills go whenever they come: they need no keyframe. The flight keeps the
// books on every frame but never holds one back, since a video unit cannot be
// made again later as a picture can.
func (h *Host) videoLoop(vs VideoSource, rate videoRate) {
	// An encoder that fails ends the session, as a failed capture does.
	defer h.Mux.Close()
	defer h.wg.Done()
	defer h.stopVideo()
	var (
		seq      uint32
		pace     pacer
		waiting  = true // discarding video until a keyframe may go
		asked    bool   // a keyframe was asked for while waiting
		measured int    // the flight's acknowledgements already looked at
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
		h.flight.add(seq, len(b), time.Now())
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
		u, err := vs.NextVideo(videoWait)
		if err != nil {
			return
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
		oldest, unacked := h.flight.oldest()
		late := unacked && now.Sub(oldest) > h.flight.base+videoLate
		h.fmu.Unlock()
		paced := pace.ready(now, relay)
		// Just out of the red is not enough: the keyframe asked for next would
		// spend the allowance again, and only keyframes would ever go.
		caughtUp := !unacked && pace.banked(now, relay, relay)

		// The bitrate: within the relay cap at all times, following the
		// acknowledgements when there are new ones, halved when the link is
		// behind. The encoder hears at most one change per unit.
		bps, apply := rate.limit(relayCap)
		if fresh {
			if b, ok := rate.observe(now, queueing, relayCap); ok {
				bps, apply = b, true
			}
		}
		if !waiting && (late || !paced) {
			waiting, asked = true, false
			bps, apply = rate.halve(now), true
		}
		if apply {
			vs.SetBitrate(bps)
		}

		switch {
		case len(u.Still) > 0:
			fr := ScreenFrame{Full: true, Image: u.Still}
			if !h.allowed() {
				return
			}
			h.hmu.RLock()
			rec := h.rec
			h.hmu.RUnlock()
			if rec != nil {
				rec.OnFrame(fr) // the recording is pictures: stills only
			}
			if _, ok := send(fr, now); !ok {
				return
			}
		case len(u.Data) > 0:
			if waiting && caughtUp && u.Key {
				waiting = false
			}
			if waiting {
				stats.Dropped++
				if u.Key {
					asked = false // that was the one asked for: ask again once caught up
				}
				if caughtUp && !asked {
					vs.RequestKeyFrame()
					asked = true
				}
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
				vs.SetBitrate(rate.halve(now))
			}
		default:
			// Nothing came in time. A loop that has caught up after a drop
			// asks for its keyframe now; at the start the first unit decides.
			if waiting && caughtUp && !asked && seq > 0 {
				vs.RequestKeyFrame()
				asked = true
			}
		}

		stats.Bitrate = rate.current()
		if now.Sub(statsFrom) >= screenStatsEvery {
			h.report(&stats, now.Sub(statsFrom))
			statsFrom = now
		}
	}
}
