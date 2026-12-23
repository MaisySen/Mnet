package main

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"fintex.au/mnet/internal/session"
)

// A unit goes to the page as one binary message: the kind, 1 for a keyframe
// and otherwise 0, the sequence number (4 bytes), and the unit's own bytes.
// Everything else, both ways, is JSON with its name in "t".
const (
	webFrameHeader = 6
	webFrameVideo  = 1 // an Annex-B access unit
	webFrameStill  = 2 // a JPEG picture
)

const (
	// Input that waits for the goroutine that sends it. From webMovesMost on
	// moves and a key's repeats are dropped, as they are while the link stands
	// still. Nothing else is, as long as the session goes on: when webTodoMost
	// wait it ends with errWebStuck, since reading the page must never wait, and
	// what waits then is discarded.
	webMovesMost = 32
	webTodoMost  = 256
	// webSilent is how long the page may say nothing of a button or a key it
	// holds. It repeats a button every second, and a key as the keyboard does.
	webSilent = 3 * time.Second
	// webWriteWait bounds one write to a browser on this same computer.
	webWriteWait = 10 * time.Second
)

var (
	errWebPageGone = errors.New("the page was closed")
	errWebNoDecode = errors.New("the browser cannot decode the video")
	errWebStuck    = errors.New("the session takes no input any more")
	errWebProtocol = errors.New("the page said something it never says")
)

// webRequest is one message from the page.
type webRequest struct {
	T     string   `json:"t"`
	Video bool     `json:"video"` // hello: the browser decodes H.264
	Seq   uint32   `json:"seq"`   // ack: this unit and all before it were taken
	On    bool     `json:"on"`    // control: ask for it, or give it back
	Rev   uint64   `json:"rev"`   // input: the status it was made under
	E     webInput `json:"e"`
}

// webBridge joins the page to one session: units to the page, input back.
//
// One goroutine reads the page, one writes to it and one sends input, so a
// slow link never holds up the picture and a slow page never holds up the
// session. Every event goes out under the grant the page was looking at when
// the person made it, never a later one, and a button or a key that is down is
// let go when the page goes, falls silent or gets a new grant.
type webBridge struct {
	conn    *websocket.Conn
	allowed func() bool // the device is still one this computer may view
	silent  time.Duration

	hello chan bool     // whether the browser decodes video, once
	first chan struct{} // closed when the page has a picture to draw
	over  chan struct{} // closed when the page is gone or done; why says which
	todo  chan webRequest
	news  chan struct{} // the grant changed
	wake  chan struct{} // the writer has something to do
	wrote chan struct{} // closed when the writer is done
	freed chan struct{} // closed when no more input goes out
	joins sync.WaitGroup

	showing sync.Once
	ending  sync.Once
	why     error

	mu      sync.Mutex
	screen  webScreen
	words   [][]byte // to the page, before any unit
	status  []byte   // the newest control status, likewise
	last    bool     // nothing follows words
	viewer  *session.Viewer
	control *session.ViewerControl
	grant   session.ControlStatus // the status the page was last told
	rev     uint64
	can     *webAbilities

	// Of the goroutine that sends input.
	button, key webHeld
}

// webHeld is what the page holds down: one button, or one key.
type webHeld struct {
	down  *session.InputEvent // nil when nothing is; a button is where it was last
	can   *webAbilities       // what it was pressed under
	rev   uint64
	heard time.Time
}

func newWebBridge(conn *websocket.Conn, allowed func() bool, silent time.Duration) *webBridge {
	if silent <= 0 {
		silent = webSilent
	}
	b := &webBridge{conn: conn, allowed: allowed, silent: silent,
		hello: make(chan bool, 1), first: make(chan struct{}), over: make(chan struct{}),
		todo: make(chan webRequest, webTodoMost), news: make(chan struct{}, 1), wake: make(chan struct{}, 1), wrote: make(chan struct{}), freed: make(chan struct{})}
	b.joins.Add(3)
	go b.read()
	go b.write()
	go b.work()
	return b
}

// end notes why the page is done. The first reason stands.
func (b *webBridge) end(why error) {
	b.ending.Do(func() {
		b.why = why
		close(b.over)
	})
}

// close lets go of what is held, says text to the page if it is still there,
// and waits until nothing of the page is left. The session must still be open,
// so that the release can go out.
func (b *webBridge) close(text string) {
	b.end(nil)
	late := time.After(time.Second)
	select {
	case <-b.freed:
	case <-late: // a stalled link: the host lets go when it is closed
	}
	if text != "" {
		b.mu.Lock()
		b.words = append(b.words, webJSON(map[string]any{"t": "end", "text": text}))
		b.last = true
		b.mu.Unlock()
		nudge(b.wake)
		select {
		case <-b.wrote:
		case <-late:
		}
	}
	b.conn.Close()
	b.mu.Lock()
	b.last = true
	b.mu.Unlock()
	nudge(b.wake)
}

// join waits for the bridge's goroutines. Input may wait for a stalled link:
// close the session first.
func (b *webBridge) join() { b.joins.Wait() }

func nudge(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

func webJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // strings, numbers and booleans of this file
	}
	return b
}

func (b *webBridge) tell(v any) {
	b.mu.Lock()
	b.words = append(b.words, webJSON(v))
	b.mu.Unlock()
	nudge(b.wake)
}

// attach shows the session on m and takes input for it.
func (b *webBridge) attach(m *session.Mux) {
	control := session.NewViewerControl(b.onControl)
	b.mu.Lock()
	b.control = control
	b.mu.Unlock()
	v := session.ConnectViewerWithOptions(m, session.ViewerOptions{Control: control, OnFrame: b.onScreen, OnVideo: b.onScreen})
	b.mu.Lock()
	b.viewer = v
	b.mu.Unlock()
}

// onScreen never waits: for video it runs on the goroutine that receives.
func (b *webBridge) onScreen(fr session.ScreenFrame) {
	if !b.allowed() {
		return
	}
	b.mu.Lock()
	b.screen.push(fr, time.Now())
	b.mu.Unlock()
	nudge(b.wake)
}

// sentVideo reports whether there has been video for the page.
func (b *webBridge) sentVideo() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.screen.video
}

// onControl tells the page what it may do now. The grant itself stays here:
// the page gets a number to say which status an event was made under.
func (b *webBridge) onControl(st session.ControlStatus) {
	b.mu.Lock()
	b.rev++
	b.grant, b.can = st, webAbilitiesFor(st)
	b.status = webJSON(map[string]any{"t": "control", "state": st.State, "reason": st.Reason, "rev": b.rev, "can": b.can})
	b.mu.Unlock()
	nudge(b.news)
	nudge(b.wake)
}

func (b *webBridge) read() {
	defer b.joins.Done()
	defer b.end(errWebPageGone)
	greeted := false
	for {
		kind, data, err := b.conn.ReadMessage()
		if err != nil {
			return
		}
		var r webRequest
		if kind != websocket.TextMessage || json.Unmarshal(data, &r) != nil {
			b.end(errWebProtocol)
			return
		}
		if !greeted && r.T != "hello" {
			b.end(errWebProtocol)
			return
		}
		switch r.T {
		case "hello":
			if !greeted {
				greeted = true
				b.hello <- r.Video
			}
		case "ack":
			b.mu.Lock()
			b.screen.ack(r.Seq)
			b.mu.Unlock()
			nudge(b.wake)
		case "key":
			b.mu.Lock()
			b.screen.lost(time.Now())
			b.mu.Unlock()
			nudge(b.wake)
		case "shown":
			b.showing.Do(func() { close(b.first) })
		case "input", "control":
			if r.T == "input" && r.E.late() && len(b.todo) >= webMovesMost {
				continue
			}
			select {
			case b.todo <- r:
			default:
				b.end(errWebStuck)
				return
			}
		case "nodecode":
			b.end(errWebNoDecode)
			return
		case "end":
			b.end(nil)
			return
		default:
			b.end(errWebProtocol)
			return
		}
	}
}

// write sends what there is, words first, and asks the host for a keyframe
// when the page needs one.
func (b *webBridge) write() {
	defer b.joins.Done()
	defer close(b.wrote)
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		b.mu.Lock()
		now := time.Now()
		var word []byte
		var fr session.ScreenFrame
		var unit, ask bool
		var again time.Duration
		viewer, last := b.viewer, b.last
		switch {
		case len(b.words) > 0:
			word, b.words = b.words[0], b.words[1:]
		case last:
		case b.status != nil:
			word, b.status = b.status, nil
		default:
			fr, unit = b.screen.next()
			ask, again = b.screen.askKey(now)
		}
		b.mu.Unlock()
		if ask && viewer != nil {
			_ = viewer.RequestKeyFrame() // one that cannot go now is made good by the next
		}
		b.conn.SetWriteDeadline(now.Add(webWriteWait))
		var err error
		switch {
		case word != nil:
			err = b.conn.WriteMessage(websocket.TextMessage, word)
		case unit:
			err = b.writeUnit(fr)
		case last:
			_ = b.conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
			return
		default:
			if again <= 0 {
				again = time.Hour
			}
			timer.Reset(again)
			select {
			case <-b.wake:
			case <-timer.C:
			}
			continue
		}
		if err != nil {
			b.end(errWebPageGone)
			return
		}
	}
}

func (b *webBridge) writeUnit(fr session.ScreenFrame) error {
	head, body := [webFrameHeader]byte{webFrameStill}, fr.Image
	if len(fr.Video) > 0 {
		head[0], body = webFrameVideo, fr.Video
		if fr.Key {
			head[1] = 1
		}
	}
	binary.BigEndian.PutUint32(head[2:], fr.Seq)
	w, err := b.conn.NextWriter(websocket.BinaryMessage)
	if err != nil {
		return err
	}
	if _, err = w.Write(head[:]); err == nil {
		_, err = w.Write(body)
	}
	if err != nil {
		return err
	}
	return w.Close()
}

// work sends input and control requests, in the page's order.
func (b *webBridge) work() {
	defer b.joins.Done()
	defer close(b.freed)
	tick := time.NewTicker(max(b.silent/3, 10*time.Millisecond))
	defer tick.Stop()
	for {
		select {
		case <-b.over:
			b.letGo()
			return
		case <-b.news:
			b.mu.Lock()
			rev := b.rev
			b.mu.Unlock()
			b.letGoIf(func(h *webHeld) bool { return h.rev != rev })
		case now := <-tick.C:
			b.letGoIf(func(h *webHeld) bool { return now.Sub(h.heard) > b.silent })
		case r := <-b.todo:
			if r.T == "control" {
				b.askControl(r.On)
			} else {
				b.input(r)
			}
		}
	}
}

func (b *webBridge) askControl(on bool) {
	b.mu.Lock()
	control := b.control
	b.mu.Unlock()
	if control == nil || !b.allowed() {
		return
	}
	if on {
		// Everything, also from a host that can allow the pointer alone: its
		// question names what is asked for, and the person there decides.
		_ = control.Request()
		return
	}
	if b.button.down != nil || b.key.down != nil {
		b.letGo()
		// It goes on another stream than the word that control is over, and
		// the host must not hear that first.
		time.Sleep(webFlush)
	}
	_ = control.Withdraw()
}

func (b *webBridge) input(r webRequest) {
	b.mu.Lock()
	viewer, grant, can, rev := b.viewer, b.grant, b.can, b.rev
	b.mu.Unlock()
	if viewer == nil || r.Rev != rev || !b.allowed() {
		return
	}
	ev, ok := r.E.event(can)
	if !ok {
		return
	}
	b.letGoIf(func(h *webHeld) bool { return h.rev != rev })
	held, more := &b.button, ev.Button != "" && ev.Action != "down" && ev.Action != "click"
	if ev.Kind == "key" {
		held, more = &b.key, ev.Action == "up" || ev.Action == "down" && r.E.Repeat
		if held.down != nil && ev.Action != "" && held.down.Key != ev.Key {
			if more {
				return // of a key that was let go for another
			}
			b.letGoIf(func(h *webHeld) bool { return h == held })
		}
	}
	if more && held.down == nil {
		return // of a press that was let go already
	}
	if ev.Kind == "pointer" || ev.Action != "" {
		held.heard = time.Now()
	}
	// Played back when the link goes on, moves would move things long after the
	// person did, and repeats would go on deleting. The next one says enough.
	if stalled := viewer.Mux.Stalled(); stalled && r.E.late() {
		return
	}
	if viewer.SendInputFor(grant, ev) != nil {
		return // the grant ended a moment ago, or the session did
	}
	switch ev.Action {
	case "down":
		held.down, held.can, held.rev = &ev, can, rev
	case "up", "cancel":
		held.down = nil
	case "move":
		if held.down != nil {
			held.down.X, held.down.Y, held.down.FW, held.down.FH = ev.X, ev.Y, ev.FW, ev.FH
		}
	}
}

// letGo releases the button and the key that are down.
func (b *webBridge) letGo() { b.letGoIf(func(*webHeld) bool { return true }) }

// letGoIf releases those of them that it says. Under a grant that ended it
// does nothing: the host lets go by itself then, and would not listen.
func (b *webBridge) letGoIf(due func(*webHeld) bool) {
	for _, h := range []*webHeld{&b.key, &b.button} {
		if h.down == nil || !due(h) {
			continue
		}
		down := *h.down
		h.down = nil
		b.mu.Lock()
		viewer, grant := b.viewer, b.grant
		b.mu.Unlock()
		_ = viewer.SendInputFor(grant, h.can.release(down))
	}
}
