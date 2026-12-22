package session

import (
	"encoding/json"
	"io"
	"reflect"
	"sync"
	"sync/atomic"
	"time"
)

// TuneableCapturer is a capturer whose encode quality can follow
// path conditions. SetQuality takes a JPEG quality 20-90.
type TuneableCapturer interface {
	SetQuality(q int)
}

// qualityForRTT picks the JPEG quality band for the measured path.
// Generous on good paths, frugal once the round trip says the link
// is the bottleneck.
func qualityForRTT(rtt time.Duration) int {
	switch {
	case rtt <= 0:
		return 70 // no measurement yet: host default
	case rtt > 250*time.Millisecond:
		return 40
	case rtt > 120*time.Millisecond:
		return 55
	default:
		return 70
	}
}

// Capturer produces host screen frames. Platform implementations:
// Android MediaProjection, Linux X11.
type Capturer interface {
	// Capture returns one encoded frame (JPEG in v1) and whether the
	// screen changed since the last call.
	Capture() (img []byte, changed bool, err error)
	Geometry() (width, height int)
}

// Injector applies viewer input on the host. Platform
// implementations: Android accessibility, Linux XTEST.
type Injector interface {
	Inject(ev InputEvent) error
}

// FineScroller is an Injector that can turn the wheel by parts of a notch
// (InputEvent.Fine).
type FineScroller interface {
	Injector
	ScrollsFine() bool
}

// DeltaCapturer is a Capturer that can send dirty-rect tile deltas
// instead of full frames. A nil full with empty tiles means no change.
type DeltaCapturer interface {
	Capturer
	CaptureDelta() (full []byte, tiles []Tile, err error)
}

// Host runs the hosting side of one session: it streams the screen,
// applies input, relays chat and receives files. Handlers and the
// incoming-file directory can be set or changed at any time via the
// Set methods; they take effect on the next message or stream.
type Host struct {
	Mux      *Mux
	Cap      Capturer
	Inj      Injector
	FPS      int
	Incoming FileReceiver

	workerMu sync.Mutex
	hmu      sync.RWMutex
	onChat   func(ChatMessage)
	onFile   func(name string, size int64)

	control   *HostControl
	authorize func() bool
	byteRate  func() int
	screenV2  bool
	onStats   func(ScreenStats)
	fmu       sync.Mutex
	flight    flight        // version 2 pictures on their way; under fmu
	video     *videoGuard   // the started encoder; nil while the screen is pictures
	keyReq    chan struct{} // a viewer's request for a keyframe, for the video loop; one waits at most
	acking    atomic.Bool
	revoked   atomic.Bool
	rec       *Recorder // optional session recording tap
	stop      chan struct{}
	stopOnce  sync.Once
	wg        sync.WaitGroup
}

// SetOnChat sets the chat handler.
func (h *Host) SetOnChat(f func(ChatMessage)) {
	h.hmu.Lock()
	defer h.hmu.Unlock()
	h.onChat = f
}

// SetRecorder taps the screen stream into a recording. Call before
// or soon after ServeHost starts; frames recorded from that point.
func (h *Host) SetRecorder(r *Recorder) {
	h.hmu.Lock()
	h.rec = r
	h.hmu.Unlock()
}

// SetOnFile sets the received-file handler.
func (h *Host) SetOnFile(f func(name string, size int64)) {
	h.hmu.Lock()
	defer h.hmu.Unlock()
	h.onFile = f
}

// SetFileDir sets where incoming files land.
func (h *Host) SetFileDir(dir string) {
	h.hmu.Lock()
	defer h.hmu.Unlock()
	h.Incoming.Dir = dir
}

// ServeHost wires a mux (from Listen) to host duties and starts the
// screen loop. fps <= 0 defaults to 5; values above 240 are capped.
// HostOptions are installed before queued peer streams can be dispatched.
// Use these for startup configuration instead of racing the Set methods.
type HostOptions struct {
	// Control enables a separate input gate. NegotiateControl starts its wire
	// channel only after an explicitly capable hello; otherwise input stays off.
	Control          *HostControl
	NegotiateControl bool
	// Authorized optionally checks current known peer authorization.
	Authorized func() bool
	// ScreenBytesPerSecond optionally limits screen updates to an average
	// byte rate. It is asked before every update, so a session that moves
	// between the relay and a direct path follows it. Zero is no limit.
	ScreenBytesPerSecond func() int
	// LegacyScreen keeps JSON frames without acknowledgements even for a
	// viewer whose hello offered version 2 (for tests of older viewers).
	LegacyScreen bool
	// NoVideo keeps the screen in pictures even when the viewer decodes video
	// and the capturer can encode it.
	NoVideo bool
	// OnScreenStats, when set, hears how the screen stream went about every
	// five seconds while pictures are sent.
	OnScreenStats func(ScreenStats)
	// FileApprovalRequired opts into a local per-offer decision gate.
	// Default false retains legacy configured-directory policy.
	FileApprovalRequired bool
	FileApproval         *FileApprovalGate
	FileDir              string
	// FileQuota bounds what FileDir may hold across transfers and sessions.
	// Nil keeps only the per-file limit; share one value between sessions.
	FileQuota *ReceiveQuota
	OnChat    func(ChatMessage)
	OnFile    func(string, int64)
	Recorder  *Recorder
}

func ServeHost(m *Mux, cap Capturer, inj Injector, fps int) *Host {
	return ServeHostWithOptions(m, cap, inj, fps, HostOptions{})
}

func ServeHostWithOptions(m *Mux, cap Capturer, inj Injector, fps int, opts HostOptions) *Host {
	if fps <= 0 {
		fps = 5
	}
	// A local configuration error must not panic a capture goroutine through
	// time.NewTicker(0) or create an unbounded frame-production loop.
	if fps > 240 {
		fps = 240
	}
	h := &Host{
		Mux:  m,
		Cap:  cap,
		Inj:  inj,
		FPS:  fps,
		stop: make(chan struct{}),

		keyReq: make(chan struct{}, 1),
	}
	h.control = opts.Control
	h.authorize = opts.Authorized
	h.byteRate = opts.ScreenBytesPerSecond
	// Version 2 only for a viewer that offered it in its hello.
	h.screenV2 = m.viewerScreenV2 && !opts.LegacyScreen
	h.onStats = opts.OnScreenStats
	h.onChat = opts.OnChat
	h.onFile = opts.OnFile
	h.rec = opts.Recorder
	h.Incoming = FileReceiver{Mux: m, Dir: opts.FileDir, RequireApproval: opts.FileApprovalRequired, Approval: opts.FileApproval, Quota: opts.FileQuota, Authorized: h.allowed, OnDone: func(name string, size int64) {
		h.hmu.RLock()
		f := h.onFile
		h.hmu.RUnlock()
		if f != nil {
			f(name, size)
		}
	}}
	if !h.allowed() {
		return h
	}
	if h.authorize != nil {
		h.wg.Add(1)
		go h.watchAuthorization()
	}
	if cap == nil {
		m.Close()
		return h
	}
	w, hh := cap.Geometry()
	if !h.allowed() || !screenDimensionsAllowed(w, hh) {
		m.Close()
		return h
	}
	m.Keepalive(15*time.Second, 45*time.Second)
	m.OnStream(h.handleStream)
	if h.control != nil && opts.NegotiateControl {
		h.control.Start(m)
	}
	// Video for a viewer that decodes it, at the size the encoder chose;
	// pictures otherwise, or when the encoder does not start.
	open := ScreenOpen{Codec: "jpeg", Width: w, Height: hh, FPS: fps}
	vs, vrate, vw, vh := h.startVideo(cap, opts.NoVideo)
	switch {
	case vs != nil:
		open = ScreenOpen{Codec: videoCodec, Width: vw, Height: vh, FPS: fps, V2: true}
	case h.screenV2:
		_, deltas := cap.(DeltaCapturer)
		open.V2, open.Deltas = true, deltas
	}
	// Open the screen stream host-to-viewer with explicit geometry,
	// then mark it opened so screen frames don't trigger the
	// mux's implicit OPEN.
	if err := m.sendJSON(StreamScreen, msgOpen, PriScreen, open); err == nil {
		m.wmu.Lock()
		m.opened[StreamScreen] = true
		m.wmu.Unlock()
		h.wg.Add(1)
		if vs != nil {
			go h.videoLoop(vs, vrate)
		} else {
			go h.screenLoop()
		}
	} else {
		h.stopVideo() // no screen will run: release the encoder now
	}
	return h
}

func (h *Host) handleStream(s Stream) {
	if !h.allowed() {
		s.release()
		return
	}
	h.workerMu.Lock()
	defer h.workerMu.Unlock()
	select {
	case <-h.stop:
		return
	default:
	}
	if h.screenV2 && isScreenAckStream(s) {
		if h.acking.CompareAndSwap(false, true) {
			h.wg.Add(1)
			go h.ackLoop(s)
		} else {
			s.release()
		}
		return
	}
	switch {
	case s.ID == StreamInput:
		h.wg.Add(1)
		go h.inputLoop(s)
	case s.ID == StreamChat:
		h.wg.Add(1)
		go h.chatLoop(s)
	case s.ID >= StreamFile:
		h.wg.Add(1)
		h.hmu.RLock()
		receiver := h.Incoming
		h.hmu.RUnlock()
		go func() { defer h.wg.Done(); receiver.Handle(s) }()
	}
}

// SendChat sends a chat line from the host side.
func (h *Host) SendChat(from, text string) error {
	if !h.allowed() {
		return io.ErrClosedPipe
	}
	return h.Mux.SendJSON(StreamChat, PriChat, ChatMessage{From: from, Text: text, At: time.Now().Unix()})
}

func (h *Host) screenLoop() {
	// A hosted desktop session cannot remain healthy without screen production.
	// Close only the transport here; Stop owns capture cleanup and worker waits.
	defer h.Mux.Close()
	defer h.wg.Done()
	interval := time.Second / time.Duration(h.FPS)
	tick := time.NewTicker(interval)
	defer tick.Stop()
	dc, _ := h.Cap.(DeltaCapturer)
	tune, _ := h.Cap.(TuneableCapturer)
	adapt := time.NewTicker(time.Second)
	defer adapt.Stop()
	var seq uint32
	var pace pacer
	quality := screenQuality{}
	stats := ScreenStats{V2: h.screenV2, Codec: "jpeg"}
	statsFrom := time.Now()
	for {
		select {
		case <-h.stop:
			return
		case <-h.Mux.closed:
			return
		case now := <-adapt.C:
			if !h.allowed() {
				return
			}
			if tune != nil {
				stats.Quality = quality.next(h.Mux.RTT())
				tune.SetQuality(stats.Quality)
			}
			if now.Sub(statsFrom) >= screenStatsEvery {
				h.report(&stats, now.Sub(statsFrom))
				statsFrom = now
			}
			continue
		case <-tick.C:
		}
		if !h.allowed() {
			return
		}
		quality.ticks++
		rate := 0
		if h.byteRate != nil {
			rate = h.byteRate()
		}
		stats.Relayed = rate > 0
		// Both are asked before capturing, which uses up the latest picture:
		// a picture that has to wait would be an old one by the time it goes.
		if !pace.ready(time.Now(), rate) || !h.mayCapture() {
			quality.held++
			stats.Held++
			continue
		}
		captured := time.Now()
		var fr ScreenFrame
		if dc != nil {
			full, tiles, err := dc.CaptureDelta()
			if err != nil {
				return
			}
			if !h.allowed() {
				return
			}
			if full == nil && len(tiles) == 0 {
				continue
			}
			seq++
			// Periodic keyframe: late joiners and drift recovery.
			if seq%100 == 1 && full == nil {
				img, _, err := h.Cap.Capture()
				if err != nil {
					return
				}
				fr = ScreenFrame{Seq: seq, Full: true, Image: img}
			} else if full != nil {
				fr = ScreenFrame{Seq: seq, Full: true, Image: full}
			} else {
				fr = ScreenFrame{Seq: seq, Tiles: tiles}
			}
		} else {
			img, changed, err := h.Cap.Capture()
			if err != nil {
				return
			}
			if !changed {
				continue
			}
			seq++
			fr = ScreenFrame{Seq: seq, Full: true, Image: img}
		}
		if !h.allowed() {
			return
		}
		h.hmu.RLock()
		rec := h.rec
		h.hmu.RUnlock()
		if rec != nil {
			rec.OnFrame(fr)
		}
		var b []byte
		var err error
		if h.screenV2 {
			b, err = encodeScreenFrame(fr, captured)
		} else {
			b, err = json.Marshal(fr)
		}
		if err != nil {
			continue
		}
		if err := h.Mux.SendBytes(StreamScreen, PriScreen, b); err != nil {
			return
		}
		pace.sent(len(b))
		if h.screenV2 {
			h.fmu.Lock()
			h.flight.add(fr.Seq, len(b), time.Now())
			h.fmu.Unlock()
		}
		stats.Frames++
		stats.Bytes += len(b)
	}
}

// mayCapture reports whether the link has taken what was sent before. A
// version 2 viewer says what it has read; for an older one, only a picture
// still waiting in this side's queue is known.
func (h *Host) mayCapture() bool {
	if !h.screenV2 {
		return h.Mux.queuedAt(PriScreen) == 0
	}
	h.fmu.Lock()
	defer h.fmu.Unlock()
	return h.flight.ready(time.Now())
}

func (h *Host) ackLoop(s Stream) {
	defer h.wg.Done()
	defer s.release()
	for {
		f, err := s.Recv(0)
		if err != nil {
			return
		}
		if isScreenKeyRequest(f.Payload) {
			// The video loop is the only caller of the encoder; it takes the
			// request from here. One already waiting says the same.
			select {
			case h.keyReq <- struct{}{}:
			default:
			}
			continue
		}
		seq, ok := decodeScreenAck(f.Payload)
		if !ok {
			continue
		}
		h.fmu.Lock()
		h.flight.ack(seq, time.Now())
		h.fmu.Unlock()
	}
}

// report hands one period's figures to OnScreenStats and starts the next.
func (h *Host) report(stats *ScreenStats, period time.Duration) {
	if h.onStats != nil && (stats.Frames > 0 || stats.Held > 0 || stats.Dropped > 0) {
		out := *stats
		out.Period = period
		out.RTT = h.Mux.RTT()
		h.fmu.Lock()
		out.Window, out.InFlight = h.flight.size(), h.flight.inFlight()
		out.AckDelay, out.BaseDelay = h.flight.last, h.flight.base
		h.fmu.Unlock()
		h.onStats(out)
	}
	*stats = ScreenStats{Codec: stats.Codec, V2: stats.V2, Quality: stats.Quality, Bitrate: stats.Bitrate, Relayed: stats.Relayed}
}

func (h *Host) inputLoop(s Stream) {
	defer h.wg.Done()
	for {
		f, err := s.Recv(0) // block until close
		if err != nil {
			return
		}
		var ev InputEvent
		if err := json.Unmarshal(f.Payload, &ev); err != nil {
			continue
		}
		if !h.allowed() {
			return
		}
		if h.control != nil && !h.control.InputAllowed(ev) {
			continue
		}
		if h.Inj != nil {
			h.Inj.Inject(ev)
		}
	}
}

func (h *Host) chatLoop(s Stream) {
	defer h.wg.Done()
	for {
		f, err := s.Recv(0)
		if err != nil {
			return
		}
		if !h.allowed() {
			return
		}
		var m ChatMessage
		if err := json.Unmarshal(f.Payload, &m); err != nil {
			continue
		}
		h.hmu.RLock()
		cb := h.onChat
		h.hmu.RUnlock()
		if cb != nil {
			cb(m)
		}
	}
}

// Stop ends hosting and closes the session: the host side owns the
// connection it accepted.
func (h *Host) Stop() {
	h.stopOnce.Do(func() {
		h.workerMu.Lock()
		close(h.stop)
		h.workerMu.Unlock()
		h.Mux.Close()
		if h.control != nil {
			h.control.End()
		}
		h.stopVideo()
		if closer, ok := h.Cap.(io.Closer); ok {
			_ = closer.Close()
		}
		if closer, ok := h.Inj.(io.Closer); ok && !sameHostResource(h.Cap, h.Inj) {
			_ = closer.Close()
		}
		h.wg.Wait()
	})
}

// allowed is terminal after any known denial. It closes only the transport:
// worker-owned authorization checks must not wait for themselves via Stop.
func (h *Host) allowed() bool {
	terminal := func() bool {
		if h.revoked.Load() {
			return true
		}
		select {
		case <-h.stop:
			return true
		case <-h.Mux.Closed():
			return true
		default:
			return false
		}
	}
	if terminal() {
		return false
	}
	if h.authorize != nil && !h.authorize() {
		h.revoked.Store(true)
		h.Mux.Close()
		return false
	}
	// Authorization may finish after End/Stop or another known denial.
	// Its late true result cannot revive dispatch on the retired host.
	return !terminal()
}

func (h *Host) watchAuthorization() {
	defer h.wg.Done()
	ticker := time.NewTicker(time.Second / 8)
	defer ticker.Stop()
	for {
		if !h.allowed() {
			return
		}
		select {
		case <-h.stop:
			return
		case <-h.Mux.Closed():
			return
		case <-ticker.C:
		}
	}
}

// A backend may supply one object for capture and injection. Close comparable
// shared objects once, while leaving ordinary distinct owned closers separate.
func sameHostResource(a, b any) bool {
	t := reflect.TypeOf(a)
	return t != nil && t == reflect.TypeOf(b) && t.Comparable() && a == b
}
