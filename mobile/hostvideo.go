package mobile

import (
	"log"
	"sync"
	"time"
)

// The app's encoder, as each connection of a host run reaches it through its
// own guard (authorizedHostCallbacks). The app has one encoder, and its
// StartVideo releases whatever an earlier one started.

const (
	// videoAsk is how often a keyframe is asked for again while none has come.
	videoAsk = time.Second
	// videoFirstKey is how long after StartVideo the encoder has to make its
	// first keyframe, the viewer's time away not counted. One that makes none
	// ends the screen, and the session's later connections get pictures
	// (hostedSession.noVideo): a viewer that comes back sees the screen, if
	// not as video. A still counts as an answer too: the screen is off, and
	// video waits for it to come on.
	videoFirstKey = 3 * time.Second
	// videoAwayLook is how often a paused wait looks whether the viewer is back.
	videoAwayLook = 20 * time.Millisecond
)

// badAppUnit makes parseAppUnit fail, which ends the screen.
var badAppUnit = []byte{0}

// videoOwner is the connection of a host run whose video the app's encoder
// is: the one whose StartVideo reached the app last and started it. A
// connection that is not the owner has no encoder left, a newer start released
// it, so none of its calls reach the app. Above all its StopVideo, which comes
// late when it ends slowly, would release the newer connection's encoder and
// end that screen too.
//
// mu is held across every call to the app's encoder, so that the check and the
// call are one step. It is never taken under sessMu, nor sessMu under it.
type videoOwner struct {
	mu    sync.Mutex
	owner *authorizedHostCallbacks
}

// toApp makes call, a call to the app's encoder, when this connection owns it,
// and reports whether it did. Without a run (tests of access alone) it always
// does.
func (c *authorizedHostCallbacks) toApp(call func()) bool {
	if c.video == nil {
		call()
		return true
	}
	c.video.mu.Lock()
	defer c.video.mu.Unlock()
	if c.video.owner != c {
		return false
	}
	call()
	return true
}

// StartVideo makes this connection the encoder's owner. Whether the app starts
// one or not, what ran before is released, so no earlier connection may reach
// the encoder after this.
func (c *authorizedHostCallbacks) StartVideo(codec string, bitrate int) string {
	if !c.access.allowed() {
		return ""
	}
	var size string
	if c.video == nil {
		size = c.HostCallbacks.StartVideo(codec, bitrate)
	} else {
		c.video.mu.Lock()
		size = c.HostCallbacks.StartVideo(codec, bitrate)
		c.video.owner = nil
		if size != "" {
			c.video.owner = c
		}
		c.video.mu.Unlock()
	}
	if size != "" {
		c.vmu.Lock()
		c.vkeyDue = time.Now().Add(videoFirstKey)
		c.vmu.Unlock()
	}
	return size
}

func (c *authorizedHostCallbacks) SetVideoBitrate(bitrate int) {
	if c.access.allowed() {
		c.toApp(func() { c.HostCallbacks.SetVideoBitrate(bitrate) })
	}
}

func (c *authorizedHostCallbacks) RequestKeyFrame() {
	if c.access.allowed() {
		c.toApp(c.HostCallbacks.RequestKeyFrame)
	}
}

// StopVideo reaches the app from the owner, also after authorization ended:
// the encoder it started must be released. Then nobody owns it. A connection
// whose encoder a newer start already released leaves the newer one alone.
func (c *authorizedHostCallbacks) StopVideo() {
	if c.video == nil {
		c.HostCallbacks.StopVideo()
		return
	}
	c.video.mu.Lock()
	defer c.video.mu.Unlock()
	if c.video.owner == c {
		c.HostCallbacks.StopVideo()
		c.video.owner = nil
	}
}

// NextVideo mirrors Capture. While the viewer is away it asks the encoder for
// nothing and waits out waitMs, so that the engine's loop does not spin. After
// a pause it asks for a keyframe and drops delta units until one arrives,
// since the viewer never saw the references they depend on; it drops them at
// once, in the same call, so that a keyframe behind them is not held up.
func (c *authorizedHostCallbacks) NextVideo(waitMs int) []byte {
	if !c.access.allowed() {
		return badAppUnit
	}
	until := time.Now().Add(time.Duration(waitMs) * time.Millisecond)
	if c.away() {
		c.awayWait(until)
		return nil
	}
	c.vmu.Lock()
	back := c.vpaused
	if back {
		c.vpaused, c.vwaitKey = false, true
		c.vlastAsk = time.Now()
		// The time away was not the encoder's: its first keyframe is waited
		// for afresh.
		if !c.vkeyDue.IsZero() {
			c.vkeyDue = time.Now().Add(videoFirstKey)
		}
	}
	c.vmu.Unlock()
	if back && !c.toApp(c.HostCallbacks.RequestKeyFrame) {
		return badAppUnit
	}
	for {
		ms := int(time.Until(until) / time.Millisecond)
		if ms < 1 {
			ms = 1
		}
		var unit []byte
		if !c.toApp(func() { unit = c.HostCallbacks.NextVideo(ms) }) {
			// A newer connection started video: this screen is over.
			return badAppUnit
		}
		// Do not publish a unit whose platform call outlived authorization.
		if !c.access.allowed() {
			return badAppUnit
		}
		if c.conn != nil {
			s := c.conn.session
			sessMu.Lock()
			over := s.over || s.live != c.conn
			sessMu.Unlock()
			if over {
				return badAppUnit
			}
			if c.away() {
				return nil
			}
		}
		if c.firstKeyLate(unit) {
			return badAppUnit
		}
		c.vmu.Lock()
		if !c.vwaitKey {
			c.vmu.Unlock()
			return unit
		}
		if isDeltaAppUnit(unit) || len(unit) == 0 {
			ask := time.Since(c.vlastAsk) >= videoAsk
			if ask {
				c.vlastAsk = time.Now()
			}
			c.vmu.Unlock()
			if ask && !c.toApp(c.HostCallbacks.RequestKeyFrame) {
				return badAppUnit
			}
			if len(unit) > 0 && time.Now().Before(until) {
				continue // the next unit may be the keyframe
			}
			return nil
		}
		if isKeyAppUnit(unit) {
			c.vwaitKey = false
		}
		c.vmu.Unlock()
		return unit
	}
}

// away reports a viewer whose app is in the background, and notes it for when
// it is back.
func (c *authorizedHostCallbacks) away() bool {
	if c.conn == nil || !c.conn.paused.Load() {
		return false
	}
	c.vmu.Lock()
	c.vpaused = true
	c.vmu.Unlock()
	return true
}

// awayWait waits until about until while the viewer is away. It ends early
// when the viewer is back or the connection ends.
func (c *authorizedHostCallbacks) awayWait(until time.Time) {
	var closed <-chan struct{}
	if c.access.mux != nil {
		closed = c.access.mux.Closed()
	}
	look := time.NewTicker(videoAwayLook)
	defer look.Stop()
	for c.conn.paused.Load() && time.Now().Before(until) {
		select {
		case <-closed:
			return
		case <-look.C:
		}
	}
}

// firstKeyLate reports an encoder that has made neither a keyframe nor a still
// by vkeyDue. The session is then marked, so that its later connections get
// pictures; the connection is not marked broken, so its viewer can come back.
// Measured on what the app hands over, not on what the viewer acknowledges: a
// keyframe the link takes long to carry is on time.
func (c *authorizedHostCallbacks) firstKeyLate(unit []byte) bool {
	c.vmu.Lock()
	defer c.vmu.Unlock()
	if c.vkeyDue.IsZero() {
		return false
	}
	if isKeyAppUnit(unit) || isStillAppUnit(unit) {
		c.vkeyDue = time.Time{}
		return false
	}
	if time.Now().Before(c.vkeyDue) {
		return false
	}
	c.vkeyDue = time.Time{}
	if c.conn != nil {
		c.conn.session.noVideo.Store(true)
	}
	log.Print("session: the encoder made no keyframe in time; the session goes on as pictures")
	return true
}
