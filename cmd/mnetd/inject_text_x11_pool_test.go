//go:build linux

package main

import (
	"io"
	"os"
	"testing"
	"time"

	"fintex.au/mnet/internal/session"
	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

// x11TextClient is a focused X client that translates key presses the way a
// toolkit does: a keyboard-mapping change marks its map stale, and the next
// key press fetches the server's map as it is by then, lag later. A key typed
// from a keycode that is rebound before the client gets to it is therefore
// read as the wrong character, which is what real clients showed.
type x11TextClient struct {
	t        *testing.T
	conn     *xgb.Conn
	root     xproto.Window
	lag      time.Duration
	presses  chan xproto.Keysym
	finished chan struct{}
}

func startX11TextClient(t *testing.T, lag time.Duration) *x11TextClient {
	t.Helper()
	if os.Getenv("MNET_X11_CLEANUP_TEST") != "1" {
		t.Skip("requires explicitly disposable X display")
	}
	t.Setenv("MNET_TEXT_MODE", "keysym")
	conn, err := xgb.NewConn()
	if err != nil {
		t.Fatal(err)
	}
	setup := xproto.Setup(conn)
	screen := setup.DefaultScreen(conn)
	window, err := xproto.NewWindowId(conn)
	if err != nil {
		t.Fatal(err)
	}
	if err = xproto.CreateWindowChecked(conn, screen.RootDepth, window, screen.Root, 0, 0, 64, 64, 0, xproto.WindowClassInputOutput, screen.RootVisual, xproto.CwEventMask, []uint32{xproto.EventMaskKeyPress}).Check(); err != nil {
		t.Fatal(err)
	}
	if err = xproto.MapWindowChecked(conn, window).Check(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		attributes, err := xproto.GetWindowAttributes(conn, window).Reply()
		if err != nil {
			t.Fatal(err)
		}
		if attributes.MapState == xproto.MapStateViewable {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("client window never became viewable")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err = xproto.SetInputFocusChecked(conn, xproto.InputFocusPointerRoot, window, xproto.TimeCurrentTime).Check(); err != nil {
		t.Fatal(err)
	}
	c := &x11TextClient{t: t, conn: conn, root: screen.Root, lag: lag, presses: make(chan xproto.Keysym, 4096), finished: make(chan struct{})}
	fetch := func() *xproto.GetKeyboardMappingReply {
		mapping, err := xproto.GetKeyboardMapping(conn, setup.MinKeycode, byte(setup.MaxKeycode-setup.MinKeycode+1)).Reply()
		if err != nil {
			return nil
		}
		return mapping
	}
	mapping := fetch()
	if mapping == nil {
		t.Fatal("client could not read the keyboard mapping")
	}
	go func() {
		defer close(c.finished)
		stale := false
		for {
			event, eventErr := conn.WaitForEvent()
			if event == nil && eventErr == nil {
				return // connection closed
			}
			switch e := event.(type) {
			case xproto.MappingNotifyEvent:
				stale = true
			case xproto.KeyPressEvent:
				if stale {
					time.Sleep(c.lag)
					if fresh := fetch(); fresh != nil {
						mapping = fresh
					}
					stale = false
				}
				per := int(mapping.KeysymsPerKeycode)
				at := int(e.Detail-setup.MinKeycode) * per
				if sym := mapping.Keysyms[at]; sym == 0xffe1 || sym == 0xffe2 {
					continue // Shift itself
				}
				if e.State&xproto.ModMaskShift != 0 && per > 1 {
					at++
				}
				c.presses <- mapping.Keysyms[at]
			}
		}
	}()
	t.Cleanup(func() {
		conn.Close()
		<-c.finished
	})
	return c
}

// read returns the next want symbols the client translated, or what arrived
// before the wait ran out.
func (c *x11TextClient) read(want int, wait time.Duration) []xproto.Keysym {
	var got []xproto.Keysym
	deadline := time.After(wait)
	for len(got) < want {
		select {
		case sym := <-c.presses:
			got = append(got, sym)
		case <-deadline:
			return got
		}
	}
	return got
}

func (c *x11TextClient) spareKeycodes() int {
	c.t.Helper()
	// A second connection: the client's own is busy waiting for events.
	conn, err := xgb.NewConn()
	if err != nil {
		c.t.Fatal(err)
	}
	defer conn.Close()
	setup := xproto.Setup(conn)
	mapping, err := xproto.GetKeyboardMapping(conn, setup.MinKeycode, byte(setup.MaxKeycode-setup.MinKeycode+1)).Reply()
	if err != nil {
		c.t.Fatal(err)
	}
	per, free := int(mapping.KeysymsPerKeycode), 0
	for code := 0; code < len(mapping.Keysyms)/per; code++ {
		empty := true
		for _, sym := range mapping.Keysyms[code*per : (code+1)*per] {
			empty = empty && sym == 0
		}
		if empty {
			free++
		}
	}
	return free
}

func x11TextSymbols(text string) []xproto.Keysym {
	var want []xproto.Keysym
	for _, r := range text {
		want = append(want, keysymForRune(r))
	}
	return want
}

// Several different characters outside the layout in one text event were
// typed from one spare keycode, rebound for each with no pause. A client
// reads the keyboard map some time after the change that made it stale, so
// it saw the last binding for every one of them: "aé雪ßb" arrived as "aßßßb".
// Each distinct character now has its own keycode for as long as the event
// needs it, and a keycode is rebound only after what was typed from it has
// had time to be read.
func TestX11HeadlessTextTypesSeveralCharactersOutsideLayout(t *testing.T) {
	client := startX11TextClient(t, 20*time.Millisecond)
	spare := client.spareKeycodes()
	inject, err := newInjector()
	if err != nil {
		t.Fatal(err)
	}
	closed := false
	defer func() {
		if !closed {
			inject.(io.Closer).Close()
		}
	}()
	for _, text := range []string{
		"aé雪ßb",
		"雪é雪 ßé!",      // repeats reuse the keycodes already bound
		"→ж語ñ€ü",       // new characters displace bindings no longer needed
		"一二三四五六七八九十百千", // more distinct characters than keycodes held at once
	} {
		if err := inject.Inject(session.InputEvent{Kind: "key", Text: text}); err != nil {
			t.Fatalf("typing %q: %v", text, err)
		}
		want := x11TextSymbols(text)
		requireX11Symbols(t, text, client.read(len(want), 5*time.Second), want)
	}
	closed = true
	if err := inject.(io.Closer).Close(); err != nil {
		t.Fatal(err)
	}
	if after := client.spareKeycodes(); after != spare {
		t.Fatalf("spare keycodes: %d before the session, %d after it closed", spare, after)
	}
}

func x11DistinctText(n int) string {
	runes := make([]rune, n)
	for i := range runes {
		runes[i] = rune(0x4e00 + i)
	}
	return string(runes)
}

// Pacing holds the injector's lock, and Close needs that lock to release
// what the session holds. A text that is still waiting for clients must give
// way to Close at once and leave every spare keycode handed back.
func TestX11HeadlessTextCloseInterruptsPacing(t *testing.T) {
	client := startX11TextClient(t, 0)
	spare := client.spareKeycodes()
	if spare == 0 {
		t.Skip("display has no spare keycode")
	}
	inject, err := newInjector()
	if err != nil {
		t.Fatal(err)
	}
	// Enough waves for about three seconds of pacing.
	text := x11DistinctText(min(spare, maxTextKeys) * 20)
	typed := make(chan error, 1)
	go func() { typed <- inject.Inject(session.InputEvent{Kind: "key", Text: text}) }()
	if got := client.read(1, 2*time.Second); len(got) != 1 {
		t.Fatal("text never started")
	}
	time.Sleep(50 * time.Millisecond)
	start := time.Now()
	if err := inject.(io.Closer).Close(); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("Close waited %v behind paced text", took)
	}
	select {
	case err := <-typed:
		if err == nil {
			t.Fatal("interrupted text reported success")
		}
	case <-time.After(time.Second):
		t.Fatal("text kept typing after Close")
	}
	if after := client.spareKeycodes(); after != spare {
		t.Fatalf("spare keycodes: %d before the session, %d after it closed", spare, after)
	}
}

// One event may not hold the session's input for unbounded pacing. A text
// with more out-of-layout variety than the bound is refused whole: no key is
// typed and no keycode is taken.
func TestX11HeadlessTextRefusesUnboundedRebinding(t *testing.T) {
	client := startX11TextClient(t, 0)
	spare := client.spareKeycodes()
	if spare == 0 {
		t.Skip("display has no spare keycode")
	}
	inject, err := newInjector()
	if err != nil {
		t.Fatal(err)
	}
	defer inject.(io.Closer).Close()
	text := "ab" + x11DistinctText(min(spare, maxTextKeys)*maxTextWaves+1)
	start := time.Now()
	err = inject.Inject(session.InputEvent{Kind: "key", Text: text})
	if err == nil {
		t.Fatal("text past the rebinding bound was typed")
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("refusal took %v", took)
	}
	if got := client.read(1, 200*time.Millisecond); len(got) != 0 {
		t.Fatalf("refused text still typed %#x", got)
	}
	if after := client.spareKeycodes(); after != spare {
		t.Fatalf("refused text took %d spare keycode(s)", spare-after)
	}
}
