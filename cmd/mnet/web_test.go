package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"net"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/h264"
	"fintex.au/mnet/internal/session"
)

// webHost is a device that shares its screen, over loopback. Its video units
// are what a test puts in units; its screen is one grey picture otherwise.
type webHost struct {
	t       *testing.T
	ln      net.Listener
	control *session.HostControl
	units   chan session.VideoUnit
	keys    atomic.Int32 // keyframes asked for
	noVideo bool
	via     string // where to dial instead, for a link of its own
	answer  func(session.Hello) (bool, string)

	mu     sync.Mutex
	hello  session.Hello
	inputs []session.InputEvent
	host   *session.Host
	up     chan struct{}
}

func (h *webHost) Capture() ([]byte, bool, error) {
	var b bytes.Buffer
	err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, 64, 48)), nil)
	return b.Bytes(), true, err
}
func (h *webHost) Geometry() (int, int) { return 64, 48 }
func (h *webHost) StartVideo(string, int) (int, int, error) {
	if h.noVideo {
		return 0, 0, errors.New("no encoder")
	}
	return 64, 48, nil
}
func (h *webHost) NextVideo(wait time.Duration) (session.VideoUnit, error) {
	select {
	case u := <-h.units:
		return u, nil
	case <-time.After(wait):
		return session.VideoUnit{}, nil
	}
}
func (h *webHost) SetBitrate(int)   {}
func (h *webHost) RequestKeyFrame() { h.keys.Add(1) }
func (h *webHost) StopVideo()       {}
func (h *webHost) Inject(ev session.InputEvent) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	ev.ControlSession, ev.ControlRequest, ev.Clock = "", "", 0
	h.inputs = append(h.inputs, ev)
	return nil
}

// send makes u the host's next unit.
func (h *webHost) send(u session.VideoUnit) {
	select {
	case h.units <- u:
	case <-time.After(5 * time.Second):
		h.t.Error("the host takes no unit")
	}
}
func (h *webHost) injected() []session.InputEvent {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]session.InputEvent(nil), h.inputs...)
}
func (h *webHost) end() {
	<-h.up // there has been a picture
	h.mu.Lock()
	defer h.mu.Unlock()
	h.host.Stop()
}

func startWebHost(t *testing.T, control *session.HostControl) *webHost {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	h := &webHost{t: t, ln: ln, control: control, units: make(chan session.VideoUnit), up: make(chan struct{})}
	t.Cleanup(func() { ln.Close() })
	return h
}

func (h *webHost) serve() {
	m, err := session.ListenAttended(h.ln, "desk", func(hello session.Hello, _ net.Addr) (bool, string) {
		h.mu.Lock()
		h.hello = hello
		h.mu.Unlock()
		if h.answer != nil {
			return h.answer(hello)
		}
		return true, ""
	})
	if err != nil {
		return
	}
	h.mu.Lock()
	h.host = session.ServeHostWithOptions(m, h, h, 30, session.HostOptions{Control: h.control, NegotiateControl: h.hello.ControlV1})
	h.mu.Unlock()
	close(h.up)
	h.t.Cleanup(h.host.Stop)
}

// webTestRun is one run of the command against h, with the page's address
// caught instead of opened.
type webTestRun struct {
	run    *webRun
	out    *webTestOutput
	url    chan string
	done   chan error
	denied atomic.Bool
	dials  atomic.Int32
	access atomic.Pointer[cliSessionAuthorization]
}

type webTestOutput struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *webTestOutput) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *webTestOutput) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

func startWebRun(t *testing.T, ctx context.Context, h *webHost, change func(*webRun)) *webTestRun {
	t.Helper()
	r := &webTestRun{out: &webTestOutput{}, url: make(chan string, 1), done: make(chan error, 1)}
	peer := daemon.SessionPeer{Name: "desk", IPv4: "127.0.0.1", PublicKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="}
	lookup := func() ([]daemon.SessionPeer, error) {
		if r.denied.Load() {
			return nil, nil
		}
		return []daemon.SessionPeer{peer}, nil
	}
	r.run = &webRun{selector: "desk", out: r.out, openWait: time.Minute, firstScreen: 15 * time.Second,
		prepare: func(context.Context) (*cliSessionAuthorization, string, error) {
			r.access.Store(&cliSessionAuthorization{peer: peer, lookup: lookup})
			return r.access.Load(), "laptop", nil
		},
		dial: func(ctx context.Context, a *cliSessionAuthorization, name string) (*session.Mux, error) {
			r.dials.Add(1)
			var d net.Dialer
			address := h.via
			if address == "" {
				address = h.ln.Addr().String()
			}
			conn, err := d.DialContext(ctx, "tcp4", address)
			if err != nil {
				return nil, err
			}
			m, err := dialAuthorizedCLIContextHello(ctx, conn, name, 10*time.Second, a.peer, a.lookup, a.helloFor())
			if err != nil {
				return nil, err
			}
			go a.watch(m)
			return m, nil
		},
		open: func(u string) (func(), error) { r.url <- u; return func() {}, nil },
	}
	if change != nil {
		change(r.run)
	}
	ctx, cancel := context.WithCancel(ctx)
	go func() { r.done <- r.run.run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-r.done:
		case <-time.After(5 * time.Second):
			t.Error("the command did not stop")
		}
	})
	return r
}

// wait is how the command ended.
func (r *webTestRun) wait(t *testing.T) error {
	t.Helper()
	select {
	case err := <-r.done:
		r.done <- err // for the cleanup
		return err
	case <-time.After(5 * time.Second):
		buf := make([]byte, 64<<10)
		t.Fatalf("the command goes on\n%s", buf[:runtime.Stack(buf, true)])
		return nil
	}
}

// webTestPage is the page, as far as the server can tell.
type webTestPage struct {
	t    *testing.T
	c    *websocket.Conn
	hold bool // confirm nothing
	rev  uint64

	blind, shown bool // it confirms units but shows none, and it has said that it shows one
}

type webSaid struct {
	T     string        `json:"t"`
	Peer  string        `json:"peer"`
	Text  string        `json:"text"`
	State string        `json:"state"`
	Rev   uint64        `json:"rev"`
	Can   *webAbilities `json:"can"`

	kind, flags byte // of a binary message
	seq         uint32
	data        []byte
}

func (r *webTestRun) page(t *testing.T, video bool) *webTestPage {
	t.Helper()
	var address string
	select {
	case address = <-r.url:
	case <-time.After(5 * time.Second):
		t.Fatal("no page address")
	}
	u, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	c, _, err := (&websocket.Dialer{Subprotocols: []string{webProtocol, u.Fragment}}).Dial("ws://"+u.Host+"/ws", map[string][]string{"Origin": {"http://" + u.Host}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	p := &webTestPage{t: t, c: c}
	p.say(map[string]any{"t": "hello", "video": video})
	return p
}

func (p *webTestPage) say(v any) {
	p.t.Helper()
	if err := p.c.WriteJSON(v); err != nil {
		p.t.Fatal(err)
	}
}

func (p *webTestPage) input(ev map[string]any) {
	p.t.Helper()
	p.say(map[string]any{"t": "input", "rev": p.rev, "e": ev})
}

func (p *webTestPage) next() (webSaid, error) {
	p.c.SetReadDeadline(time.Now().Add(5 * time.Second))
	kind, b, err := p.c.ReadMessage()
	if err != nil {
		return webSaid{}, err
	}
	if kind == websocket.BinaryMessage {
		if len(b) < webFrameHeader {
			p.t.Fatalf("a unit of %d bytes", len(b))
		}
		s := webSaid{T: "unit", kind: b[0], flags: b[1], seq: binary.BigEndian.Uint32(b[2:]), data: b[webFrameHeader:]}
		if !p.hold {
			p.say(map[string]any{"t": "ack", "seq": s.seq})
			if !p.blind && !p.shown {
				p.shown = true
				p.say(map[string]any{"t": "shown"})
			}
		}
		return s, nil
	}
	var s webSaid
	if err := json.Unmarshal(b, &s); err != nil {
		p.t.Fatal(err)
	}
	if s.T == "control" {
		p.rev = s.Rev
	}
	return s, nil
}

// until reads until want says so.
func (p *webTestPage) until(what string, want func(webSaid) bool) webSaid {
	p.t.Helper()
	for {
		s, err := p.next()
		if err != nil {
			p.t.Fatalf("waiting for %s: %v", what, err)
		}
		if want(s) {
			return s
		}
	}
}

func (p *webTestPage) state(state string) webSaid {
	p.t.Helper()
	return p.until("control "+state, func(s webSaid) bool { return s.T == "control" && s.State == state })
}

func (p *webTestPage) ending() string {
	p.t.Helper()
	return p.until("the end", func(s webSaid) bool { return s.T == "end" }).Text
}

func webEventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("never: " + what)
		}
	}
}

func webData(n byte, key bool) session.VideoUnit {
	return session.VideoUnit{Data: append([]byte{0, 0, 0, 1, 0x65}, bytes.Repeat([]byte{n}, 300<<10)...), Key: key}
}

// A phone's parameter set says nothing of reordering, and Chrome's hardware
// decoder then holds the last four pictures back.
func TestKeyframesSayThatNothingIsReordered(t *testing.T) {
	h := startWebHost(t, nil)
	go h.serve()
	r := startWebRun(t, context.Background(), h, nil)
	p := r.page(t, true)
	key := []byte("\x00\x00\x00\x01\x67\x64\x00\x32\xac\xb4\x02\x20\x09\x6f\x2e\x80\x00\x00\x00\x01\x68\xce\x38\x80\x00\x00\x00\x01\x65\x88\x84")
	want := h264.NoReorder(key)
	if bytes.Equal(want, key) {
		t.Fatal("nothing to say")
	}
	go h.send(session.VideoUnit{Data: key, Key: true})
	if got := p.until("the key", func(s webSaid) bool { return s.T == "unit" }); !bytes.Equal(got.data, want) {
		t.Fatalf("got %x", got.data)
	}
}

// Each unit is sent once the page has the one before it, so none waits in the
// bridge, and none is dropped however slow this computer is: a page that is
// behind for webLate loses units by design. The page confirms every third, so
// that several are on their way. What waits in order is in web_screen_test.go.
func TestUnitsRelayedInOrder(t *testing.T) {
	h := startWebHost(t, nil)
	go h.serve()
	r := startWebRun(t, context.Background(), h, nil)
	p := r.page(t, true)
	first := p.until("who is asked", func(s webSaid) bool { return s.T == "asking" })
	if first.Peer != "desk" {
		t.Fatalf("asking %q", first.Peer)
	}
	p.until("the answer", func(s webSaid) bool { return s.T == "joined" })
	for n := byte(1); n <= 20; n++ {
		p.hold = n%3 != 0
		h.send(webData(n, n == 1))
		s := p.until("a unit", func(s webSaid) bool { return s.T == "unit" })
		want := webData(n, false).Data
		if s.kind != webFrameVideo || s.seq != uint32(n) || (s.flags == 1) != (n == 1) || !bytes.Equal(s.data, want) {
			t.Fatalf("unit %d: kind %d flags %d seq %d, %d bytes", n, s.kind, s.flags, s.seq, len(s.data))
		}
	}
	still, _, _ := h.Capture()
	p.say(map[string]any{"t": "ack", "seq": 20})
	h.send(session.VideoUnit{Still: still})
	s := p.until("the still", func(s webSaid) bool { return s.T == "unit" })
	if s.kind != webFrameStill || s.seq != 21 || !bytes.Equal(s.data, still) {
		t.Fatalf("still: kind %d seq %d", s.kind, s.seq)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.hello.Codecs) != 1 || h.hello.Codecs[0] != "h264" || !h.hello.ControlV1 || h.hello.RequireAttendedView || h.hello.NodeName != "laptop" {
		t.Fatalf("hello %+v", h.hello)
	}
}

func TestPicturesWithoutVideo(t *testing.T) {
	for name, c := range map[string]struct{ noVideo, decodes, host bool }{"asked for": {true, true, false}, "browser cannot": {false, false, false}, "host cannot": {false, true, true}} {
		t.Run(name, func(t *testing.T) {
			h := startWebHost(t, nil)
			h.noVideo = c.host
			go h.serve()
			r := startWebRun(t, context.Background(), h, func(w *webRun) { w.noVideo = c.noVideo })
			p := r.page(t, c.decodes)
			for range 5 {
				s := p.until("a picture", func(s webSaid) bool { return s.T == "unit" })
				if _, err := jpeg.Decode(bytes.NewReader(s.data)); s.kind != webFrameStill || err != nil {
					t.Fatalf("kind %d: %v", s.kind, err)
				}
			}
			h.mu.Lock()
			defer h.mu.Unlock()
			if offered := len(h.hello.Codecs) > 0; offered != c.host {
				t.Fatalf("codecs offered: %v", h.hello.Codecs)
			}
		})
	}
}

// webDirect is a page on a bridge that the test can look into, joined to h.
func webDirect(t *testing.T, h *webHost) (*webBridge, *webTestPage) {
	t.Helper()
	s := startWebServer(t)
	page, _, err := webConnect(s, s.origin, "", webProtocol, webToken(t, s))
	if err != nil {
		t.Fatal(err)
	}
	conn, err := s.wait(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	b := newWebBridge(conn, func() bool { return true }, time.Minute)
	link, err := net.Dial("tcp4", h.ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	m, _, err := session.DialHello(link, "laptop", nil, session.Hello{Codecs: []string{"h264"}, ControlV1: h.control != nil})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		page.Close()
		b.close("")
		m.Close()
		b.join()
	})
	b.attach(m)
	p := &webTestPage{t: t, c: page}
	p.say(map[string]any{"t": "hello", "video": true})
	return b, p
}

// A page that stops confirming gets no more units, and goes on from a new
// keyframe once it has caught up. Its host is never held up.
//
// On a slow computer the host may drop units as well, and ask for a keyframe
// itself. It numbers only what it sends, so the test counts by the page's
// numbers, and answers whoever asks for a keyframe.
func TestSlowPageGoesOnFromAKeyframe(t *testing.T) {
	h := startWebHost(t, nil)
	go h.serve()
	b, p := webDirect(t, h)
	begun, answered := false, int32(0)
	send := func() {
		keys := h.keys.Load()
		h.send(session.VideoUnit{Data: []byte{0, 0, 0, 1, 0x65, 1, 2, 3}, Key: !begun || keys > answered})
		begun, answered = true, keys
	}
	// arrives sends units until one is there. The next goes only when a
	// keyframe is asked for, so that none waits in the bridge.
	arrives := func() webSaid {
		t.Helper()
		send()
		there, done := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(done)
			for {
				select {
				case <-there:
					return
				case <-time.After(5 * time.Millisecond):
					if h.keys.Load() > answered {
						send()
					}
				}
			}
		}()
		// Also when until ends the test: nothing may report to it afterwards.
		defer func() { close(there); <-done }()
		return p.until("a unit", func(s webSaid) bool { return s.T == "unit" })
	}
	p.hold = true
	last := uint32(0)
	for range webWindow {
		s := arrives()
		if s.seq != last+1 || last == 0 && s.flags != 1 {
			t.Fatalf("unit %d, key %d, after %d", s.seq, s.flags, last)
		}
		last = s.seq
	}

	dropped := func() (waiting, asked bool) {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.screen.waiting, b.screen.askNext.After(time.Now())
	}
	webEventually(t, "the bridge dropped what the page does not take", func() bool {
		send()
		waiting, _ := dropped()
		return waiting
	})
	for range 20 { // the host goes on, and nobody asks it for a keyframe
		send()
		time.Sleep(5 * time.Millisecond)
	}
	if waiting, asked := dropped(); !waiting || asked {
		t.Fatalf("the page is behind: video dropped %v, a keyframe asked for %v", waiting, asked)
	}

	p.hold = false
	p.say(map[string]any{"t": "ack", "seq": last})
	webEventually(t, "the page caught up", func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return len(b.screen.flight) == 0
	})
	h.send(session.VideoUnit{Data: []byte{0, 0, 0, 1, 0x65, 1, 2, 3}}) // of no use without its keyframe
	s := arrives()
	if s.flags != 1 || s.seq <= last+1 {
		t.Fatalf("went on from unit %d, key %d, after %d", s.seq, s.flags, last)
	}
	for range 20 {
		last = s.seq
		if s = arrives(); s.seq != last+1 {
			t.Fatalf("unit %d after %d", s.seq, last)
		}
	}
}

func TestLostDecoderGetsAKeyframe(t *testing.T) {
	h := startWebHost(t, nil)
	go h.serve()
	r := startWebRun(t, context.Background(), h, nil)
	p := r.page(t, true)
	h.send(webData(1, true))
	p.until("a unit", func(s webSaid) bool { return s.T == "unit" })
	p.say(map[string]any{"t": "key"})
	webEventually(t, "a keyframe was asked for", func() bool { return h.keys.Load() > 0 }) // and again each second
	h.send(webData(2, false))
	h.send(webData(3, true))
	if s := p.until("a unit", func(s webSaid) bool { return s.T == "unit" }); s.seq != 3 || s.flags != 1 {
		t.Fatalf("unit %d, key %d", s.seq, s.flags)
	}
}

func webControl(t *testing.T, h *webHost, allow bool) {
	t.Helper()
	webEventually(t, "control was asked for", func() bool { return h.control.Snapshot().State == "pending" })
	st := h.control.Snapshot()
	if err := h.control.Decide(st.Session, st.Request, allow); err != nil {
		t.Fatal(err)
	}
}

func TestInputFromPageReachesViewer(t *testing.T) {
	control := session.NewHostControl(nil)
	control.SetInputs([]string{"touch", "text"})
	h := startWebHost(t, control)
	go h.serve()
	r := startWebRun(t, context.Background(), h, nil)
	p := r.page(t, true)
	if s := p.state("available"); s.Can != nil {
		t.Fatalf("abilities before a grant: %+v", s.Can)
	}
	down := map[string]any{"kind": "pointer", "action": "down", "x": 1, "y": 2, "button": "left", "fw": 64, "fh": 48}
	p.input(down) // nobody allowed anything
	p.say(map[string]any{"t": "control", "on": true})
	p.state("pending")
	p.input(down)
	webControl(t, h, true)
	s := p.state("allowed")
	if s.Can == nil || s.Can.Press != "live" || !s.Can.Text {
		t.Fatalf("abilities %+v", s.Can)
	}
	p.rev-- // made under a status that is over
	p.input(down)
	p.rev++
	p.input(down)
	p.input(map[string]any{"kind": "pointer", "action": "up", "x": 3, "y": 4, "button": "left", "fw": 64, "fh": 48})
	p.input(map[string]any{"kind": "nav", "key": "back"}) // a computer has none
	p.input(map[string]any{"kind": "key", "text": "h\u00e9"})
	want := []session.InputEvent{
		{Kind: "pointer", Action: "down", X: 1, Y: 2, Button: "left", FW: 64, FH: 48},
		{Kind: "pointer", Action: "up", X: 3, Y: 4, Button: "left", FW: 64, FH: 48},
		{Kind: "key", Text: "h\u00e9"},
	}
	webEventually(t, "the input arrived", func() bool { return len(h.injected()) >= len(want) })
	// After the grant is taken back nothing goes on, even at the old revision.
	st := control.Snapshot()
	if err := control.Revoke(st.Session, st.Request); err != nil {
		t.Fatal(err)
	}
	p.input(map[string]any{"kind": "key", "text": "x"})
	if s := p.state("revoked"); s.Can != nil {
		t.Fatalf("abilities after the grant: %+v", s.Can)
	}
	p.input(map[string]any{"kind": "key", "text": "y"})
	p.say(map[string]any{"t": "end"})
	r.wait(t)
	got := h.injected()
	if len(got) != len(want) {
		t.Fatalf("injected %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("event %d: %+v, want %+v", i, got[i], want[i])
		}
	}
	if strings.Contains(r.out.String(), st.Session) {
		t.Fatal("the grant was printed")
	}
}

// webInjected fails the test unless exactly want was injected.
func webInjected(t *testing.T, got, want []session.InputEvent) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("injected\n%+v, want\n%+v", got, want)
	}
}

// An attended Linux host can allow the pointer alone as well. The page asks it
// for everything, as the phones do: its question names what that is, and the
// person there decides. The page gets a new chance after a no.
func TestHostWithPointerScopeIsAskedForEverything(t *testing.T) {
	h := startWebHost(t, session.NewHostControlWithPointerScope(nil))
	go h.serve()
	r := startWebRun(t, context.Background(), h, nil)
	p := r.page(t, true)
	p.state("available")
	for _, allow := range []bool{false, true} {
		p.say(map[string]any{"t": "control", "on": true})
		webEventually(t, "control was asked for", func() bool { return h.control.Snapshot().State == "pending" })
		if scope := h.control.Snapshot().Scope; scope != "" {
			t.Fatalf("asked for %q alone", scope)
		}
		if allow { // such a host says what it takes only now
			h.control.SetInputs([]string{"touch", "text", "keys"})
		}
		webControl(t, h, allow)
		if !allow {
			if s := p.state("declined"); s.Can != nil {
				t.Fatalf("abilities after a no: %+v", s.Can)
			}
		}
	}
	if s := p.state("allowed"); s.Can == nil || s.Can.Press != "live" || !s.Can.Right || !s.Can.Text || !s.Can.Tab || !s.Can.Shortcuts {
		t.Fatalf("abilities %+v", s.Can)
	}
	p.input(map[string]any{"kind": "pointer", "action": "down", "x": 1, "y": 2, "button": "left", "fw": 64, "fh": 48})
	p.input(map[string]any{"kind": "pointer", "action": "move", "x": 5, "y": 6, "button": "left", "fw": 64, "fh": 48})
	p.input(map[string]any{"kind": "pointer", "action": "up", "x": 5, "y": 6, "button": "left", "fw": 64, "fh": 48})
	p.input(map[string]any{"kind": "key", "text": "h\u00e9"})
	p.input(map[string]any{"kind": "key", "key": "s", "mods": []string{"ctrl"}})
	want := []session.InputEvent{
		{Kind: "pointer", Action: "down", X: 1, Y: 2, Button: "left", FW: 64, FH: 48},
		{Kind: "pointer", Action: "move", X: 5, Y: 6, Button: "left", FW: 64, FH: 48},
		{Kind: "pointer", Action: "up", X: 5, Y: 6, Button: "left", FW: 64, FH: 48},
		{Kind: "key", Text: "h\u00e9"},
		{Kind: "key", Key: "s", Mods: session.ModCtrl},
	}
	webEventually(t, "all of it arrived", func() bool { return len(h.injected()) >= len(want) })
	webInjected(t, h.injected(), want)
	p.say(map[string]any{"t": "control", "on": false})
	p.state("declined")
	webEventually(t, "the host took control back", func() bool { return h.control.Snapshot().State == "declined" })
}

// webEverything is all that a page can try, and more than ours would under
// any one grant.
func webEverything() []map[string]any {
	at := func(action, button string, more map[string]any) map[string]any {
		e := map[string]any{"kind": "pointer", "action": action, "x": 5, "y": 6}
		if button != "" {
			e["button"] = button
		}
		for k, v := range more {
			e[k] = v
		}
		return e
	}
	key := func(more map[string]any) map[string]any { more["kind"] = "key"; return more }
	return []map[string]any{
		at("move", "", nil),
		at("click", "left", nil), at("click", "right", nil), at("click", "middle", nil),
		at("click", "left", map[string]any{"mods": []string{"ctrl"}}),
		at("down", "left", nil), at("move", "left", nil), at("up", "left", nil),
		at("down", "left", nil), at("cancel", "left", nil),
		at("scroll", "", map[string]any{"dy": 1}), at("scroll", "", map[string]any{"dy": -1}),
		at("scroll", "", map[string]any{"dy": 3}), at("scroll", "", map[string]any{"dx": 1}),
		at("scroll", "", map[string]any{"dy": 1, "mods": []string{"ctrl"}}),
		key(map[string]any{"text": "a"}), key(map[string]any{"text": "\U0001F600"}),
		key(map[string]any{"key": "enter"}), key(map[string]any{"key": "backspace"}),
		key(map[string]any{"key": "left", "action": "down"}), key(map[string]any{"key": "left", "action": "up"}),
		key(map[string]any{"key": "s", "mods": []string{"ctrl"}}),
		{"kind": "nav", "key": "back"},
		at("click", "left", nil), // taken everywhere: all before it has been dealt with
	}
}

// webPointerAlone is what arrives of webEverything where only whole clicks,
// moves and single steps of the wheel are taken.
var webPointerAlone = []session.InputEvent{
	{Kind: "pointer", Action: "move", X: 5, Y: 6},
	{Kind: "pointer", Action: "click", X: 5, Y: 6, Button: "left"},
	{Kind: "pointer", Action: "click", X: 5, Y: 6, Button: "right"},
	{Kind: "pointer", Action: "click", X: 5, Y: 6, Button: "middle"},
	{Kind: "pointer", Action: "scroll", DY: 1},
	{Kind: "pointer", Action: "scroll", DY: -1},
	{Kind: "pointer", Action: "click", X: 5, Y: 6, Button: "left"},
}

// An attended host of Mnet 0.11 allows everything too, and then says nothing
// of what it takes. An event that it cannot do ends the session there: text
// that its keyboard layout does not have, a sideways or an empty scroll, a
// "cancel", and the release of a button that it let go of itself. Named keys do
// nothing. So it gets nothing of these, and nothing that can stay held. One
// case is left that ends the session: a click or a wheel step while the person
// there holds that same button down.
func TestAttendedHostOfElevenGetsWhatCannotEndTheSession(t *testing.T) {
	h := startWebHost(t, session.NewHostControlWithPointerScope(nil))
	go h.serve()
	r := startWebRun(t, context.Background(), h, nil)
	p := r.page(t, true)
	p.state("available")
	p.say(map[string]any{"t": "control", "on": true})
	webControl(t, h, true)
	s := p.state("allowed")
	if want := (webAbilities{Press: "only", Right: true, Hover: true, Wheel: 1, Steps: 1}); s.Can == nil || *s.Can != want {
		t.Fatalf("abilities %+v, want %+v", s.Can, want)
	}
	for _, e := range webEverything() {
		p.input(e)
	}
	webEventually(t, "what it takes arrived", func() bool { return len(h.injected()) >= len(webPointerAlone) })
	webInjected(t, h.injected(), webPointerAlone)
}

// The page asks no host for the pointer alone. A grant of that kind still
// gives it what it covers and nothing else, and the host refuses none of it.
func TestPageWorksUnderAPointerGrant(t *testing.T) {
	h := startWebHost(t, session.NewHostControlWithPointerScope(nil))
	go h.serve()
	b, p := webDirect(t, h)
	p.state("available")
	if err := b.control.RequestPointer(); err != nil {
		t.Fatal(err)
	}
	webControl(t, h, true)
	if s := p.state("allowed"); s.Can == nil || s.Can.Press != "only" || s.Can.Text {
		t.Fatalf("abilities %+v", s.Can)
	}
	if scope := h.control.Snapshot().Scope; scope != session.ControlScopePointer {
		t.Fatalf("scope %q", scope)
	}
	for _, e := range webEverything() {
		p.input(e)
	}
	webEventually(t, "what it covers arrived", func() bool { return len(h.injected()) >= len(webPointerAlone) })
	webInjected(t, h.injected(), webPointerAlone)
}

// webLink passes one connection on to h, and can stop doing so for a while
// with nobody told, as a bad network does.
type webLink struct{ hold sync.RWMutex }

func startWebLink(t *testing.T, h *webHost) *webLink {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	h.via = ln.Addr().String()
	l := &webLink{}
	pass := func(to, from net.Conn) {
		defer to.Close()
		b := make([]byte, 32<<10)
		for {
			n, err := from.Read(b)
			if err != nil {
				return
			}
			l.hold.RLock()
			_, err = to.Write(b[:n])
			l.hold.RUnlock()
			if err != nil {
				return
			}
		}
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		near, err := ln.Accept()
		if err != nil {
			return
		}
		far, err := net.Dial("tcp4", h.ln.Addr().String())
		if err != nil {
			near.Close()
			return
		}
		go pass(near, far)
		pass(far, near)
	}()
	return l
}

// What the pointer did while the link stood still is not played back when it
// goes on: that would move things long after the person did. Everything else
// arrives, in order.
func TestOnlyMovesAreDroppedWhileTheLinkStandsStill(t *testing.T) {
	at := func(action, button string, more ...any) map[string]any {
		e := map[string]any{"kind": "pointer", "action": action, "x": 63, "y": 2, "fw": 64, "fh": 48}
		if button != "" {
			e["button"] = button
		}
		for n := 0; n < len(more); n += 2 {
			e[more[n].(string)] = more[n+1]
		}
		return e
	}
	key := map[string]any{"kind": "key", "text": "a"}
	for _, c := range []struct {
		name   string
		inputs []string
		after  []map[string]any
		want   string
	}{
		{"computer", []string{"touch", "text"}, []map[string]any{at("up", "left"), at("down", "right"), at("up", "right"), at("scroll", "", "dy", 1),
			at("down", "left"), at("cancel", "left"), key}, "down up down up scroll down cancel a"},
		{"older phone", nil, []map[string]any{at("up", "left"), at("click", "left"), at("scroll", "", "dy", 1)}, "down up click scroll"},
	} {
		t.Run(c.name, func(t *testing.T) {
			control := session.NewHostControl(nil)
			control.SetInputs(c.inputs)
			h := startWebHost(t, control)
			link := startWebLink(t, h)
			go h.serve()
			r := startWebRun(t, context.Background(), h, func(w *webRun) { w.silent = time.Minute })
			p := r.page(t, true)
			p.state("available")
			p.say(map[string]any{"t": "control", "on": true})
			webControl(t, h, true)
			p.state("allowed")
			p.input(at("down", "left"))
			webEventually(t, "the press arrived", func() bool { return len(h.injected()) == 1 })

			const moves = 300
			link.hold.Lock()
			for n := range moves {
				p.input(at("move", "left", "x", n%60))
				time.Sleep(5 * time.Millisecond)
			}
			for _, e := range c.after {
				p.input(e)
			}
			time.Sleep(100 * time.Millisecond)
			link.hold.Unlock()

			heard := func() (others string, late int) {
				var words []string
				for _, ev := range h.injected() {
					if ev.Action == "move" {
						late++
					} else {
						words = append(words, ev.Action+ev.Text)
					}
				}
				return strings.Join(words, " "), late
			}
			webEventually(t, "all but the moves arrived", func() bool { others, _ := heard(); return len(others) >= len(c.want) })
			if others, late := heard(); others != c.want || late < 1 || late > moves/2 {
				t.Fatalf("%q with %d of %d moves, want %q", others, late, moves, c.want)
			}
			// And moves go through again, now that the link does.
			p.input(at("down", "left"))
			webEventually(t, "a new move arrived", func() bool {
				p.input(at("move", "left", "x", 33))
				got := h.injected()
				return got[len(got)-1].X == 33
			})
		})
	}
}

// Reading the page never waits for the session: only so is it noticed that
// the page is gone.
func TestPageIsReadWhileInputWaits(t *testing.T) {
	typed := map[string]any{"t": "input", "e": map[string]any{"kind": "key", "text": "a"}}
	repeat := map[string]any{"t": "input", "e": webKey("delete", "action", "down", "repeat", true)}
	for _, c := range []struct {
		name string
		wait map[string]any
		then func(*websocket.Conn)
		want error
	}{
		{"the page goes", typed, func(c *websocket.Conn) { c.Close() }, errWebPageGone},
		{"more than can wait", typed, func(c *websocket.Conn) {
			for range webTodoMost {
				_ = c.WriteJSON(typed)
			}
		}, errWebStuck},
		{"a key repeats for long", repeat, func(c *websocket.Conn) {
			for range webTodoMost {
				_ = c.WriteJSON(repeat)
			}
			c.Close()
		}, errWebPageGone},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := startWebServer(t)
			page, _, err := webConnect(s, s.origin, "", webProtocol, webToken(t, s))
			if err != nil {
				t.Fatal(err)
			}
			defer page.Close()
			conn, err := s.wait(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			b := newWebBridge(conn, func() bool { return true }, 0)
			b.mu.Lock() // the goroutine that sends input stands still
			_ = page.WriteJSON(map[string]any{"t": "hello"})
			for range webTodoMost {
				_ = page.WriteJSON(c.wait)
			}
			c.then(page)
			select {
			case <-b.over:
			case <-time.After(5 * time.Second):
				t.Error("not noticed")
			}
			b.mu.Unlock()
			b.close("")
			b.join()
			if b.why != c.want {
				t.Errorf("ended with %v, want %v", b.why, c.want)
			}
		})
	}
}

func webHolding(t *testing.T, silent time.Duration) (*webHost, *webTestRun, *webTestPage) {
	return webHoldingUntil(t, context.Background(), silent)
}

func webHoldingUntil(t *testing.T, ctx context.Context, silent time.Duration) (*webHost, *webTestRun, *webTestPage) {
	h, r, p := webPressing(t, ctx, silent)
	p.input(map[string]any{"kind": "pointer", "action": "move", "x": 7, "y": 8, "button": "left", "fw": 64, "fh": 48})
	webEventually(t, "the move arrived", func() bool { return len(h.injected()) == 2 })
	return h, r, p
}

func webPressing(t *testing.T, ctx context.Context, silent time.Duration) (*webHost, *webTestRun, *webTestPage) {
	t.Helper()
	control := session.NewHostControl(nil)
	control.SetInputs([]string{"touch", "text"})
	h := startWebHost(t, control)
	go h.serve()
	r := startWebRun(t, ctx, h, func(w *webRun) { w.silent = silent })
	p := r.page(t, true)
	p.state("available")
	p.say(map[string]any{"t": "control", "on": true})
	webControl(t, h, true)
	p.state("allowed")
	p.input(map[string]any{"kind": "pointer", "action": "down", "x": 1, "y": 2, "button": "left", "fw": 64, "fh": 48})
	webEventually(t, "the press arrived", func() bool { return len(h.injected()) >= 1 })
	return h, r, p
}

func webReleased(h *webHost) bool {
	got := h.injected()
	last := got[len(got)-1]
	return len(got) == 3 && last == session.InputEvent{Kind: "pointer", Action: "cancel", X: 7, Y: 8, Button: "left", FW: 64, FH: 48}
}

func TestHeldButtonIsReleasedWhenThePageGoes(t *testing.T) {
	h, r, p := webHolding(t, time.Minute)
	p.c.Close() // no goodbye: the tab crashed
	if err := r.wait(t); err != nil {
		t.Fatal(err)
	}
	webEventually(t, "the button was let go", func() bool { return webReleased(h) })
}

func TestHeldButtonIsReleasedWhenTheCommandIsStopped(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	h, r, _ := webHoldingUntil(t, ctx, time.Minute)
	stop() // Ctrl-C
	if err := r.wait(t); err != nil {
		t.Fatal(err)
	}
	webEventually(t, "the button was let go", func() bool { return webReleased(h) })
}

func TestHeldButtonIsReleasedWhenThePageFallsSilent(t *testing.T) {
	// One word and then nothing: however slow this computer is, the release
	// comes after it and nothing has to come in between in time.
	h, _, p := webPressing(t, context.Background(), 50*time.Millisecond)
	webEventually(t, "the button was let go", func() bool {
		got := h.injected()
		return len(got) == 2 && got[1] == session.InputEvent{Kind: "pointer", Action: "cancel", X: 1, Y: 2, Button: "left", FW: 64, FH: 48}
	})
	// A late word of the same press must not press again.
	p.input(map[string]any{"kind": "pointer", "action": "move", "x": 9, "y": 9, "button": "left", "fw": 64, "fh": 48})
	p.input(map[string]any{"kind": "key", "text": "a"})
	webEventually(t, "the key arrived", func() bool { got := h.injected(); return len(got) == 3 && got[2].Kind == "key" })
}

// The host may say its status again under a new revision while a button is
// down (SetInputs does). The page starts anew with it, so the press is over.
func TestHeldButtonIsReleasedUnderANewRevision(t *testing.T) {
	h, _, p := webHolding(t, time.Minute)
	h.control.SetInputs([]string{"touch"})
	p.state("allowed")
	webEventually(t, "the button was let go", func() bool { return webReleased(h) })
}

func TestHeldButtonIsReleasedBeforeControlIsGivenBack(t *testing.T) {
	h, _, p := webHolding(t, time.Minute)
	p.say(map[string]any{"t": "control", "on": false})
	p.state("declined")
	webEventually(t, "the button was let go", func() bool { return webReleased(h) })
}

// webKeyboard is a run whose page controls a computer that takes keys.
func webKeyboard(t *testing.T, ctx context.Context, silent time.Duration) (*webHost, *webTestRun, *webTestPage) {
	t.Helper()
	control := session.NewHostControl(nil)
	control.SetInputs([]string{"touch", "text", "keys"})
	h := startWebHost(t, control)
	go h.serve()
	r := startWebRun(t, ctx, h, func(w *webRun) { w.silent = silent })
	p := r.page(t, true)
	p.state("available")
	p.say(map[string]any{"t": "control", "on": true})
	webControl(t, h, true)
	p.state("allowed")
	return h, r, p
}

func webKey(name string, more ...any) map[string]any {
	e := map[string]any{"kind": "key", "key": name}
	for n := 0; n < len(more); n += 2 {
		e[more[n].(string)] = more[n+1]
	}
	return e
}

// webHeard is the keys that arrived, in a word each.
func webHeard(h *webHost) string {
	var out []string
	for _, ev := range h.injected() {
		word := ev.Action + ":" + ev.Key + ev.Text
		if ev.Mods != 0 {
			word = ev.Action + ":" + ev.Mods.String() + "+" + ev.Key
		}
		out = append(out, word)
	}
	return strings.Join(out, " ")
}

func webHears(t *testing.T, h *webHost, want string) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); webHeard(h) != want; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the host heard %q, want %q", webHeard(h), want)
		}
	}
}

func TestKeysFromPageReachTheHost(t *testing.T) {
	h, _, p := webKeyboard(t, context.Background(), time.Minute)
	p.input(webKey("left", "action", "down"))
	p.input(webKey("left", "action", "down", "repeat", true))
	p.input(webKey("left", "action", "up"))
	p.input(webKey("left", "action", "up")) // it is up already
	p.input(webKey("s", "mods", []string{"ctrl"}))
	p.input(webKey("tab", "mods", []string{"alt"}))
	p.input(webKey("meta"))
	// One key at a time: a page that forgets to lift one has it lifted.
	p.input(webKey("up", "action", "down"))
	p.input(webKey("end", "action", "down"))
	p.input(webKey("up", "action", "up"))
	p.input(webKey("end", "action", "down", "repeat", true))
	p.input(webKey("end", "action", "up"))
	p.input(map[string]any{"kind": "key", "text": "a"})
	webHears(t, h, "down:left down:left up:left :ctrl+s :alt+tab :meta down:up up:up down:end down:end up:end :a")
}

// Another key lifts the first, and not the button that is down as well.
func TestAnotherKeyLeavesTheButtonDown(t *testing.T) {
	h, _, p := webKeyboard(t, context.Background(), time.Minute)
	p.input(map[string]any{"kind": "pointer", "action": "down", "x": 1, "y": 2, "button": "left", "fw": 64, "fh": 48})
	p.input(webKey("up", "action", "down"))
	p.input(webKey("end", "action", "down"))
	p.input(webKey("end", "action", "up"))
	webHears(t, h, "down: down:up up:up down:end up:end")
}

// The modifiers of a drag go with its button, which is let go in the host's
// name when the page does not: a lift with modifiers would be refused.
func TestDragWithAModifierIsReleased(t *testing.T) {
	for _, button := range []string{"left", "right"} {
		h, _, p := webKeyboard(t, context.Background(), time.Minute)
		p.input(map[string]any{"kind": "pointer", "action": "down", "x": 1, "y": 2, "button": button, "mods": []string{"ctrl"}, "fw": 64, "fh": 48})
		webHears(t, h, "down:ctrl+")
		p.c.Close()
		want := map[string]string{"left": "down:ctrl+ cancel:", "right": "down:ctrl+ up:"}[button]
		webHears(t, h, want)
	}
}

func TestHeldKeyIsReleased(t *testing.T) {
	for _, c := range []struct {
		name   string
		silent time.Duration
		end    func(*webHost, *webTestPage, context.CancelFunc)
	}{
		{"the page goes", time.Minute, func(_ *webHost, p *webTestPage, _ context.CancelFunc) { p.c.Close() }},
		{"the command is stopped", time.Minute, func(_ *webHost, _ *webTestPage, stop context.CancelFunc) { stop() }},
		{"control is given back", time.Minute, func(_ *webHost, p *webTestPage, _ context.CancelFunc) {
			p.say(map[string]any{"t": "control", "on": false})
		}},
		{"a new revision", time.Minute, func(h *webHost, _ *webTestPage, _ context.CancelFunc) { h.control.SetInputs([]string{"touch", "keys"}) }},
		{"the page falls silent", 50 * time.Millisecond, func(*webHost, *webTestPage, context.CancelFunc) {}},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			h, _, p := webKeyboard(t, ctx, c.silent)
			p.input(webKey("left", "action", "down"))
			webEventually(t, "the press arrived", func() bool { return len(h.injected()) >= 1 })
			c.end(h, p, stop)
			webHears(t, h, "down:left up:left")
		})
	}
}

// A key can be silent while the mouse and typing are not, when its lift was lost. A late
// repeat of it does not press again.
func TestSilentKeyIsReleasedWhileTheMouseMoves(t *testing.T) {
	h, _, p := webKeyboard(t, context.Background(), 400*time.Millisecond)
	p.input(map[string]any{"kind": "pointer", "action": "down", "x": 1, "y": 2, "button": "left", "fw": 64, "fh": 48})
	p.input(webKey("left", "action", "down"))
	webEventually(t, "the key was let go and the button was not", func() bool {
		p.input(map[string]any{"kind": "pointer", "action": "move", "x": 1, "y": 2, "button": "left", "fw": 64, "fh": 48})
		p.input(map[string]any{"kind": "key", "text": "typed"})
		for _, ev := range h.injected() {
			if ev.Kind == "pointer" && ev.Action != "down" && ev.Action != "move" {
				t.Fatalf("the button too: %+v", ev)
			}
		}
		return strings.HasSuffix(webKeysOnly(h), "down:left up:left")
	})
	p.input(webKey("left", "action", "down", "repeat", true))
	p.input(map[string]any{"kind": "key", "text": "z"})
	webEventually(t, "what came after", func() bool { return strings.HasSuffix(webKeysOnly(h), ":z") })
	if got := webKeysOnly(h); got != "down:left up:left :z" {
		t.Fatalf("heard %q", got)
	}
}

func webKeysOnly(h *webHost) string {
	var out []string
	for _, ev := range h.injected() {
		if ev.Kind == "key" && ev.Text != "typed" {
			out = append(out, ev.Action+":"+ev.Key+ev.Text)
		}
	}
	return strings.Join(out, " ")
}

// Repeats of a key are not played back after a stall either: the text would
// go on being deleted long after the person let go. Its first press and its
// lift arrive, and so do shortcuts.
func TestRepeatsAreDroppedWhileTheLinkStandsStill(t *testing.T) {
	control := session.NewHostControl(nil)
	control.SetInputs([]string{"touch", "text", "keys"})
	h := startWebHost(t, control)
	link := startWebLink(t, h)
	go h.serve()
	r := startWebRun(t, context.Background(), h, func(w *webRun) { w.silent = time.Minute })
	p := r.page(t, true)
	p.state("available")
	p.say(map[string]any{"t": "control", "on": true})
	webControl(t, h, true)
	p.state("allowed")
	p.input(webKey("delete", "action", "down"))
	webEventually(t, "the press arrived", func() bool { return len(h.injected()) == 1 })
	const repeats = 300
	link.hold.Lock()
	for n := range repeats {
		if n%2 == 0 {
			p.input(webKey("delete", "action", "down", "repeat", true))
		} else {
			p.input(webKey("z", "mods", []string{"ctrl"}, "repeat", true))
		}
		time.Sleep(5 * time.Millisecond)
	}
	p.input(webKey("delete", "action", "up"))
	p.input(webKey("s", "mods", []string{"ctrl"}))
	time.Sleep(100 * time.Millisecond)
	link.hold.Unlock()
	webEventually(t, "the rest arrived", func() bool { return strings.HasSuffix(webHeard(h), "up:delete :ctrl+s") })
	if n := len(h.injected()) - 3; n > repeats/2 {
		t.Fatalf("%d of %d repeats were played back", n, repeats)
	}
}

// From the moment access is gone nothing passes, though the connection may
// still take a while to close.
func TestNothingPassesWithoutAccess(t *testing.T) {
	h, r, p := webHolding(t, time.Minute)
	h.send(webData(1, true))
	p.until("a unit", func(s webSaid) bool { return s.T == "unit" })
	r.access.Load().denied.Store(true)
	p.input(map[string]any{"kind": "key", "text": "a"})
	h.send(webData(2, false))
	if text := p.until("the end", func(s webSaid) bool { return s.T != "control" }); text.T != "end" {
		t.Fatalf("the page still got a %s", text.T)
	}
	for _, ev := range h.injected() {
		if ev.Kind == "key" {
			t.Fatalf("typed without access: %+v", ev)
		}
	}
}

// Whatever a page says that this one never does ends the session, before
// anybody is asked if it is the first word.
func TestStrangeWordsEndThePage(t *testing.T) {
	for name, words := range map[string]string{
		"input before hello": `{"t":"input","e":{"kind":"key","text":"a"}}`,
		"unknown":            `{"t":"sudo"}`,
		"not JSON":           `hello`,
		"too long":           `{"t":"hello","x":"` + strings.Repeat("a", webMessageMost) + `"}`,
	} {
		t.Run(name, func(t *testing.T) {
			h := startWebHost(t, nil)
			r := startWebRun(t, context.Background(), h, nil)
			u, err := url.Parse(<-r.url)
			if err != nil {
				t.Fatal(err)
			}
			c, _, err := (&websocket.Dialer{Subprotocols: []string{webProtocol, u.Fragment}}).Dial("ws://"+u.Host+"/ws", map[string][]string{"Origin": {"http://" + u.Host}})
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			_ = c.WriteMessage(websocket.TextMessage, []byte(words))
			_ = r.wait(t)
			if r.dials.Load() != 0 {
				t.Fatal("the device was asked")
			}
		})
	}
}

func TestServerExitsWhenPageCloses(t *testing.T) {
	h := startWebHost(t, nil)
	go h.serve()
	r := startWebRun(t, context.Background(), h, nil)
	p := r.page(t, true)
	h.send(webData(1, true))
	p.until("a unit", func(s webSaid) bool { return s.T == "unit" })
	p.c.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
	p.c.Close()
	if err := r.wait(t); err != nil {
		t.Fatalf("closing the page is no error: %v", err)
	}
	h.mu.Lock()
	m := h.host.Mux
	h.mu.Unlock()
	select {
	case <-m.Closed():
	case <-time.After(5 * time.Second):
		t.Fatal("the session goes on without its page")
	}
	if c, err := net.DialTimeout("tcp4", strings.TrimPrefix(p.c.RemoteAddr().String(), "http://"), time.Second); err == nil {
		c.Close()
		t.Fatal("the server goes on without its page")
	}
	if r.dials.Load() != 1 {
		t.Fatalf("%d attempts", r.dials.Load())
	}
}

// Closing the page while someone is still being asked withdraws the question.
func TestPageClosedWhileAsking(t *testing.T) {
	h := startWebHost(t, nil)
	asked, withdrawn := make(chan struct{}), make(chan struct{})
	h.answer = func(session.Hello) (bool, string) { close(asked); <-withdrawn; return false, "late" }
	defer close(withdrawn)
	go h.serve()
	r := startWebRun(t, context.Background(), h, nil)
	p := r.page(t, true)
	select {
	case <-asked:
	case <-time.After(5 * time.Second):
		t.Fatal("nobody was asked")
	}
	p.c.Close()
	if err := r.wait(t); err != nil {
		t.Fatal(err)
	}
}

func TestEndings(t *testing.T) {
	for _, c := range []struct {
		name   string
		host   func(*webHost)
		change func(*webRun)
		during func(*webHost, *webTestRun, *webTestPage)
		want   string
		failed bool
	}{
		{name: "refused", host: func(h *webHost) {
			h.answer = func(session.Hello) (bool, string) { return false, "viewing was not allowed\x1b[2J" }
		}, want: "desk said no: viewing was not allowed?[2J", failed: true},
		{name: "refused without a word", host: func(h *webHost) {
			h.answer = func(session.Hello) (bool, string) { return false, "" }
		}, want: "desk said no.", failed: true},
		{name: "not sharing", host: func(h *webHost) { h.ln.Close() }, want: "desk is not sharing its screen", failed: true},
		{name: "ended there", during: func(h *webHost, _ *webTestRun, _ *webTestPage) { h.end() }, want: "desk ended the session."},
		{name: "no longer allowed", during: func(_ *webHost, r *webTestRun, _ *webTestPage) { r.denied.Store(true) }, want: "may no longer view desk", failed: true},
		{name: "no picture", change: func(w *webRun) { w.firstScreen = 50 * time.Millisecond }, want: "No picture came from desk", failed: true},
		{name: "cannot decode", during: func(_ *webHost, _ *webTestRun, p *webTestPage) { p.say(map[string]any{"t": "nodecode"}) }, want: "mnet session web desk --no-video", failed: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := startWebHost(t, nil)
			if c.host != nil {
				c.host(h)
			}
			go h.serve()
			r := startWebRun(t, context.Background(), h, c.change)
			p := r.page(t, true)
			if c.during != nil {
				h.send(webData(1, true))
				p.until("a unit", func(s webSaid) bool { return s.T == "unit" })
				c.during(h, r, p)
			}
			text := p.ending()
			if !strings.Contains(text, c.want) {
				t.Errorf("the page says %q, want %q", text, c.want)
			}
			err := r.wait(t)
			if (err != nil) != c.failed || err != nil && err.Error() != text {
				t.Errorf("the command ended with %v; the page said %q", err, text)
			}
			if r.dials.Load() != 1 {
				t.Errorf("%d attempts", r.dials.Load())
			}
		})
	}
}

// Units that come are no picture yet: a page that can make none of them does
// not wait for ever.
func TestOnlyAPictureShownEndsTheWaitForIt(t *testing.T) {
	const wait = time.Second
	start := func(t *testing.T, blind bool) (*webHost, *webTestRun, *webTestPage) {
		h := startWebHost(t, nil)
		go h.serve()
		r := startWebRun(t, context.Background(), h, func(w *webRun) { w.firstScreen = wait })
		p := r.page(t, true)
		p.blind = blind
		h.send(webData(1, true))
		p.until("a unit", func(s webSaid) bool { return s.T == "unit" })
		return h, r, p
	}
	t.Run("none", func(t *testing.T) {
		_, r, p := start(t, true)
		if text := p.ending(); !strings.Contains(text, "mnet session web desk --no-video") {
			t.Errorf("the page says %q", text)
		}
		if err := r.wait(t); err == nil {
			t.Error("no picture is no error")
		}
	})
	t.Run("one", func(t *testing.T) {
		h, _, p := start(t, false)
		time.Sleep(wait + 300*time.Millisecond)
		h.send(webData(2, false))
		p.until("the next unit", func(s webSaid) bool { return s.T == "unit" })
	})
}

func TestCtrlCTellsThePage(t *testing.T) {
	h := startWebHost(t, nil)
	go h.serve()
	ctx, cancel := context.WithCancel(context.Background())
	r := startWebRun(t, ctx, h, nil)
	p := r.page(t, true)
	p.until("the answer", func(s webSaid) bool { return s.T == "joined" })
	cancel()
	if text := p.ending(); !strings.Contains(text, "stopped on this computer") {
		t.Fatalf("the page says %q", text)
	}
	if err := r.wait(t); err != nil {
		t.Fatal(err)
	}
}

func TestPageThatNeverComes(t *testing.T) {
	h := startWebHost(t, nil)
	r := startWebRun(t, context.Background(), h, func(w *webRun) { w.openWait = 50 * time.Millisecond })
	if err := r.wait(t); !errors.Is(err, errWebNotOpened) {
		t.Fatal(err)
	}
	if r.dials.Load() != 0 {
		t.Fatal("the other device was asked with no page to show it on")
	}
}

// The address is printed whether or not a browser opens, and the terminal says
// so when none does.
func TestAddressIsAlwaysPrinted(t *testing.T) {
	for name, open := range map[string]func(string) (func(), error){
		"opens":     func(string) (func(), error) { return func() {}, nil },
		"fails":     func(string) (func(), error) { return func() {}, errors.New("no browser") },
		"not asked": nil,
	} {
		t.Run(name, func(t *testing.T) {
			h := startWebHost(t, nil)
			r := startWebRun(t, context.Background(), h, func(w *webRun) { w.open = open })
			webEventually(t, "the address, and the way out", func() bool {
				said := r.out.String()
				return strings.Contains(said, "http://127.0.0.1:") && strings.Contains(said, "/#") && (open == nil || strings.Contains(said, "open the address yourself") || strings.Contains(said, "Open the address yourself"))
			})
		})
	}
}

func TestWebOptions(t *testing.T) {
	for args, want := range map[string]webOptions{
		"desk":                       {peer: "desk"},
		"desk --no-video":            {peer: "desk", noVideo: true},
		"--no-open desk":             {peer: "desk", noOpen: true},
		"desk --no-video --no-open":  {peer: "desk", noVideo: true, noOpen: true},
		"":                           {},
		"--no-video":                 {},
		"desk phone":                 {},
		"desk --no-video --no-video": {},
		"desk --video":               {},
	} {
		got, err := parseWebOptions(strings.Fields(args))
		if (err == nil) != (want.peer != "") || err == nil && got != want {
			t.Errorf("%q: %+v %v", args, got, err)
		}
		if err != nil && !strings.Contains(err.Error(), "usage: mnet session web") {
			t.Errorf("%q: %v", args, err)
		}
	}
}
