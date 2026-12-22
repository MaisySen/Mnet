package session

import (
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"image/draw"
	"image/jpeg"
	"sync"
	"time"

	"fintex.au/mnet/internal/h264"
)

// Viewer runs the viewing side of one session: it receives screen
// frames and chat, and sends input. Handlers can be attached or
// replaced at any time via the Set methods, which suits UI code that
// opens its screen after the session starts.
type Viewer struct {
	Mux     *Mux
	control *ViewerControl
	present *ViewerPresence
	began   time.Time

	vmu     sync.RWMutex
	onFrame func(ScreenFrame)
	onVideo func(ScreenFrame)
	onChat  func(ChatMessage)
	geo     ScreenOpen
	keyAck  uint32 // the open ack channel of a video screen; 0 when there is none

	frameMu sync.Mutex
	base    *image.RGBA // last full frame, for delta compositing
}

// SetOnFrame sets the screen-frame handler. Calls are serial per screen stream.
// Slow handlers receive the latest completed frame, not every intermediate one.
// Wire frames are always decoded in order before display updates are coalesced.
// A handler must eventually return; closing the mux cannot interrupt user code.
func (v *Viewer) SetOnFrame(f func(ScreenFrame)) {
	v.vmu.Lock()
	defer v.vmu.Unlock()
	v.onFrame = f
}

// SetOnChat sets the chat handler.
func (v *Viewer) SetOnChat(f func(ChatMessage)) {
	v.vmu.Lock()
	defer v.vmu.Unlock()
	v.onChat = f
}

// ConnectViewer wires a mux (from Dial) to viewer duties. The host
// opens the screen stream after the handshake, so handlers must be
// registered before it arrives: ConnectViewer installs them and
// returns immediately.
// ViewerOptions installs callbacks before dispatching already queued streams.
type ViewerOptions struct {
	Control *ViewerControl
	// Presence, when set, lets the viewer say that it is away, back or done.
	Presence *ViewerPresence
	OnFrame  func(ScreenFrame)
	// OnVideo receives every H.264 unit of a video screen, in order, from the
	// first keyframe, on the screen-loop goroutine. Keyframes say that no picture
	// is reordered (h264.NoReorder), so that a decoder holds none back. It is
	// never coalesced: a slow handler slows receiving, which the host sees as
	// acknowledgement delay. Still pictures inside a video stream go to OnFrame.
	// Without it, video is dropped.
	OnVideo func(ScreenFrame)
	OnChat  func(ChatMessage)
}

func ConnectViewer(m *Mux) *Viewer {
	return ConnectViewerWithOptions(m, ViewerOptions{})
}

func ConnectViewerWithOptions(m *Mux, opts ViewerOptions) *Viewer {
	m.Keepalive(15*time.Second, 45*time.Second)
	v := &Viewer{Mux: m, began: time.Now(), onFrame: opts.OnFrame, onVideo: opts.OnVideo, onChat: opts.OnChat, control: opts.Control, present: opts.Presence}
	m.OnStream(v.handleStream)
	return v
}

// Geometry returns the host screen description once the screen stream
// has opened; nil before that.
func (v *Viewer) Geometry() *ScreenOpen {
	v.vmu.RLock()
	defer v.vmu.RUnlock()
	if v.geo.Codec == "" {
		return nil
	}
	g := v.geo
	return &g
}

func (v *Viewer) handleStream(s Stream) {
	if isControlStream(s) {
		if v.control != nil {
			go v.control.Handle(s)
		} else {
			s.release()
		}
		return
	}
	if isPresenceStream(s) {
		if v.present != nil {
			go v.present.handle(s)
		} else {
			s.release()
		}
		return
	}
	switch {
	case s.ID == StreamScreen:
		v.vmu.Lock()
		json.Unmarshal(s.OpenJSON, &v.geo)
		geo := v.geo
		v.vmu.Unlock()
		go v.screenLoop(s, geo)
	case s.ID == StreamChat:
		go v.chatLoop(s)
	case s.ID >= StreamFile:
		// Viewers can receive files too (host-initiated send).
		fr := FileReceiver{Mux: v.Mux}
		go fr.Handle(s)
	}
}

// RequestKeyFrame asks the host for a keyframe, for a viewer whose decoder has
// lost the picture. It fails when the screen is not version 2 video. It never
// waits for room: a request that cannot be sent now is made good by the next.
func (v *Viewer) RequestKeyFrame() error {
	// Held across the send: the screen loop clears keyAck under this lock before
	// it releases the channel, so a request never goes out on a released id,
	// which would open a new stream at the host instead.
	v.vmu.RLock()
	defer v.vmu.RUnlock()
	if v.keyAck == 0 {
		return errors.New("session: the screen is not video")
	}
	return v.Mux.sendWithWait(v.keyAck, msgData, PriInteractive, encodeScreenKeyRequest(), false)
}

// SendInput sends one input event to the host; the stream is opened
// implicitly on the first event.
func (v *Viewer) SendInput(ev InputEvent) error {
	if v.control != nil {
		if err := v.control.BindInput(&ev); err != nil {
			return err
		}
	}
	return v.sendInput(ev)
}

// sendInput is the only way input leaves. A host can so tell apart what the
// person did slowly and what the network held up.
func (v *Viewer) sendInput(ev InputEvent) error {
	ev.Clock = ViewerTime(time.Since(v.began).Milliseconds() + 1)
	return v.Mux.SendJSON(StreamInput, PriInteractive, ev)
}

// SendChat sends a chat line from the viewer side.
func (v *Viewer) SendChat(from, text string) error {
	return v.Mux.SendJSON(StreamChat, PriChat, ChatMessage{From: from, Text: text, At: time.Now().Unix()})
}

func (v *Viewer) screenLoop(s Stream, geo ScreenOpen) {
	// Keep rendering callbacks off the wire decoder. Only completed full images
	// may be coalesced: dropping an incoming delta would corrupt the next image.
	// One running callback and one pending image bound retained display work.
	pending := make(chan ScreenFrame, 1)
	defer close(pending)
	go func() {
		for fr := range pending {
			select {
			case <-s.Mux.closed:
				return
			default:
			}
			v.vmu.RLock()
			cb := v.onFrame
			v.vmu.RUnlock()
			if cb != nil {
				cb(fr)
			}
		}
	}()
	defer func() {
		v.frameMu.Lock()
		v.base = nil
		v.frameMu.Unlock()
	}()
	// A version 2 host waits for acknowledgements before it sends more. They
	// never wait for room: a later one covers one that could not be sent.
	ack := uint32(0)
	acking := false
	if geo.V2 {
		if st, err := v.Mux.open(PriInteractive, screenAckOpen{Kind: screenAckKind}, false); err == nil {
			ack, acking = st.ID, true
			defer st.release()
			if geo.Codec == "h264" {
				v.vmu.Lock()
				v.keyAck = ack
				v.vmu.Unlock()
				defer func() {
					v.vmu.Lock()
					if v.keyAck == ack {
						v.keyAck = 0
					}
					v.vmu.Unlock()
				}()
			}
		}
	}
	video := geo.Codec == "h264"
	keySeen := false // video only: a delta is useless until a keyframe has arrived
	// A video frame that could not be read leaves the picture broken until the
	// next keyframe, which may be the encoder's periodic one, seconds away. The
	// viewer asks for one then, and again each videoKeyAgain while none comes;
	// before the first keyframe it does not, as the host starts with one.
	lost := false
	var askedAt time.Time
	askKey := func() {
		if !video || !acking || (!askedAt.IsZero() && time.Since(askedAt) < videoKeyAgain) {
			return
		}
		if v.Mux.sendWithWait(ack, msgData, PriInteractive, encodeScreenKeyRequest(), false) == nil {
			askedAt = time.Now()
		}
	}
	for {
		f, err := s.Recv(0)
		if err != nil {
			return
		}
		var fr ScreenFrame
		if geo.V2 {
			fr, _, err = decodeScreenFrame(f.Payload)
		} else {
			err = json.Unmarshal(f.Payload, &fr)
		}
		if err != nil {
			v.frameMu.Lock()
			v.base = nil // A missing wire frame breaks the delta chain too.
			v.frameMu.Unlock()
			keySeen = false
			if video {
				lost = true
				askKey()
			}
			continue
		}
		if acking {
			_ = v.Mux.sendWithWait(ack, msgData, PriInteractive, encodeScreenAck(fr.Seq), false)
		}
		if video {
			// Units and stills share one ordered, synchronous path: a still shows
			// until the next keyframe, so it must not arrive after later video.
			var cb func(ScreenFrame)
			v.vmu.RLock()
			if len(fr.Video) > 0 {
				cb = v.onVideo
			} else {
				cb = v.onFrame
			}
			v.vmu.RUnlock()
			if len(fr.Video) > 0 {
				keySeen = keySeen || fr.Key
				lost = lost && !fr.Key
				if !keySeen {
					if lost {
						askKey()
					}
					continue
				}
			} else if !v.resolveFrame(&fr, true) {
				continue
			}
			select {
			case <-s.Mux.closed:
				return
			default:
			}
			if cb != nil {
				if fr.Key {
					fr.Video = h264.NoReorder(fr.Video)
				}
				cb(fr)
			}
			continue
		}
		if !v.resolveFrame(&fr, geo.V2 && !geo.Deltas) {
			continue // delta with no base yet: wait for a keyframe
		}
		select {
		case pending <- fr:
		default:
			// The single producer replaces an obsolete completed image. The
			// consumer may already have taken it, so the receive is optional.
			select {
			case <-pending:
			default:
			}
			pending <- fr
		}
	}
}

// resolveFrame turns delta frames into full frames: composites tiles
// onto the stored base and re-encodes, so OnFrame always delivers a
// complete JPEG. Returns false when the frame must be skipped. With
// passThrough the host sends no deltas: a full picture is checked against the
// size limits from its header and handed on undecoded, since the
// application decodes it anyway.
func (v *Viewer) resolveFrame(fr *ScreenFrame, passThrough bool) bool {
	v.frameMu.Lock()
	defer v.frameMu.Unlock()
	if passThrough {
		if !fr.Full || len(fr.Tiles) != 0 {
			return false
		}
		_, err := screenJPEGConfig(fr.Image)
		return err == nil
	}
	if fr.Full || len(fr.Tiles) == 0 {
		img, err := decodeScreenJPEG(fr.Image)
		if err != nil {
			v.base = nil // Deltas after a broken keyframe cannot use an older base.
			return false
		}
		v.base = imageToRGBA(img)
		return true
	}
	if v.base == nil {
		return false
	}
	merged, err := CompositeTiles(v.base, fr.Tiles)
	if err != nil {
		v.base = nil // A missed delta also breaks the following delta chain.
		return false
	}
	v.base = merged
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, merged, &jpeg.Options{Quality: 80}); err != nil {
		return false
	}
	fr.Full = true
	fr.Image = buf.Bytes()
	fr.Tiles = nil
	return true
}

func imageToRGBA(src image.Image) *image.RGBA {
	if rgba, ok := src.(*image.RGBA); ok {
		return rgba
	}
	b := src.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	// Standard bulk conversion avoids allocating a boxed color at every
	// decoded JPEG pixel. Src preserves alpha without compositing over a base.
	draw.Draw(out, out.Bounds(), src, b.Min, draw.Src)
	return out
}

func (v *Viewer) chatLoop(s Stream) {
	for {
		f, err := s.Recv(0)
		if err != nil {
			return
		}
		var m ChatMessage
		if err := json.Unmarshal(f.Payload, &m); err != nil {
			continue
		}
		v.vmu.RLock()
		cb := v.onChat
		v.vmu.RUnlock()
		if cb != nil {
			cb(m)
		}
	}
}

// SendInputFor cannot rebind a queued native event to a newer grant revision.
// Authority can still be withdrawn after dispatch; the host checks again.
func (v *Viewer) SendInputFor(expected ControlStatus, ev InputEvent) error {
	if v.control == nil {
		return errors.New("exact control unavailable")
	}
	if err := v.control.bindInputFor(expected, &ev); err != nil {
		return err
	}
	return v.sendInput(ev)
}
