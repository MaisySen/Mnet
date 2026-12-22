package winscreen

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"fintex.au/mnet/internal/ffvideo"
	"fintex.au/mnet/internal/session"
)

// windowsPixel is where Windows puts a normalized absolute coordinate on
// the virtual desktop: n times its size over 65536, from its origin.
func windowsPixel(n int32, origin, size int) int {
	return origin + int(int64(n)*int64(size)>>16)
}

func TestMapPictureToScreen(t *testing.T) {
	// Pictures are the size the video would be, so one injector frame size
	// serves both: checked against the arguments ffvideo gives ffmpeg.
	if maxLongSide != ffvideo.MaxLongSide {
		t.Fatalf("long side %d, video uses %d", maxLongSide, ffvideo.MaxLongSide)
	}
	for _, c := range []struct{ w, h, fw, fh int }{
		{3840, 2160, 1920, 1080}, {2560, 1600, 1920, 1200}, {2560, 1440, 1920, 1080},
		{1920, 1080, 1920, 1080}, {1080, 1920, 1080, 1920}, {2160, 3840, 1080, 1920},
		{1366, 768, 1366, 768}, {1365, 767, 1364, 766}, {3440, 1440, 1920, 802},
		{5120, 1440, 1920, 540}, {3000, 2000, 1920, 1280}, {1, 1, 0, 0}, {2, 2, 2, 2},
	} {
		if fw, fh := frameSize(c.w, c.h); fw != c.fw || fh != c.fh {
			t.Errorf("picture for %dx%d is %dx%d, want %dx%d", c.w, c.h, fw, fh, c.fw, c.fh)
		}
	}
	for _, s := range [][2]int{{3840, 2160}, {2560, 1440}, {1365, 767}, {3440, 1440}, {1600, 900}, {2736, 1824}, {1281, 1023}, {7680, 4320}} {
		fw, fh := frameSize(s[0], s[1])
		args := strings.Join(ffvideo.Args("windows", "libx264", s[0], s[1], 2_000_000, ""), " ")
		if want := fmt.Sprintf("scale=%d:%d:", fw, fh); !strings.Contains(args, want) {
			t.Errorf("%dx%d: picture %dx%d, video args %q", s[0], s[1], fw, fh, args)
		}
	}

	// A 2560x1440 primary monitor sent as a 1920x1080 picture, alone and
	// with a 1920x1080 monitor to its left and one above it to the right.
	alone := screen{w: 2560, h: 1440, vx: 0, vy: 0, vw: 2560, vh: 1440}
	left := screen{w: 2560, h: 1440, vx: -1920, vy: 0, vw: 4480, vh: 1440}
	above := screen{w: 2560, h: 1440, vx: 0, vy: -1080, vw: 4480, vh: 2520}
	for _, s := range []screen{alone, left, above} {
		for _, c := range []struct{ x, y, sx, sy int }{
			{0, 0, 0, 0}, {1919, 1079, 2559, 1439}, {960, 540, 1280, 720}, {3, 2, 4, 3},
		} {
			ev := session.InputEvent{Kind: "pointer", Action: "move", X: c.x, Y: c.y}
			nx, ny, err := pointerTarget(ev, 1920, 1080, s)
			if err != nil {
				t.Fatalf("%+v: (%d,%d): %v", s, c.x, c.y, err)
			}
			if gx, gy := windowsPixel(nx, s.vx, s.vw), windowsPixel(ny, s.vy, s.vh); gx != c.sx || gy != c.sy {
				t.Errorf("%+v: picture (%d,%d) landed on (%d,%d), want (%d,%d)", s, c.x, c.y, gx, gy, c.sx, c.sy)
			}
		}
	}
	// Every pixel of the monitor survives the trip through 0..65535, and
	// the numbers stay in range, whatever the desktop's origin.
	for _, s := range []screen{alone, left, above, {w: 1365, h: 767, vx: -3841, vy: -7, vw: 5206, vh: 2167}} {
		for px := 0; px < s.w; px++ {
			n := normalize(px, s.vx, s.vw)
			if n < 0 || n > 65535 || windowsPixel(n, s.vx, s.vw) != px {
				t.Fatalf("%+v: pixel %d normalized to %d lands on %d", s, px, n, windowsPixel(n, s.vx, s.vw))
			}
		}
		for py := 0; py < s.h; py++ {
			n := normalize(py, s.vy, s.vh)
			if n < 0 || n > 65535 || windowsPixel(n, s.vy, s.vh) != py {
				t.Fatalf("%+v: row %d normalized to %d lands on %d", s, py, n, windowsPixel(n, s.vy, s.vh))
			}
		}
	}

	// A press outside the picture is refused rather than landing somewhere
	// the viewer did not point; a move or release is held at the edge, so
	// a held button is always let go.
	for _, c := range []struct {
		name    string
		action  string
		x, y    int
		sx, sy  int
		refused bool
	}{
		{"click right of picture", "click", 1920, 5, 0, 0, true},
		{"click left of picture", "click", -1, 5, 0, 0, true},
		{"down below picture", "down", 5, 1080, 0, 0, true},
		{"down far away", "down", math.MaxInt, math.MinInt, 0, 0, true},
		{"move past right edge", "move", 5000, 10, 2559, 14, false},
		{"move negative", "move", -5, -7, 0, 0, false},
		{"up far away", "up", math.MaxInt, math.MinInt, 2559, 0, false},
		{"click last pixel", "click", 1919, 1079, 2559, 1439, false},
	} {
		nx, ny, err := pointerTarget(session.InputEvent{Kind: "pointer", Action: c.action, X: c.x, Y: c.y}, 1920, 1080, left)
		if c.refused {
			if err == nil {
				t.Errorf("%s: accepted as (%d,%d)", c.name, nx, ny)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if gx, gy := windowsPixel(nx, left.vx, left.vw), windowsPixel(ny, left.vy, left.vh); gx != c.sx || gy != c.sy {
			t.Errorf("%s: landed on (%d,%d), want (%d,%d)", c.name, gx, gy, c.sx, c.sy)
		}
	}

	// A desktop that does not hold the primary monitor, or a picture of no
	// size, is refused instead of guessed at.
	for _, bad := range []screen{{}, {w: 100, h: 100, vx: 1, vy: 0, vw: 200, vh: 100}, {w: 100, h: 100, vx: 0, vy: 0, vw: 50, vh: 100}} {
		if _, _, err := pointerTarget(session.InputEvent{Kind: "pointer", Action: "move"}, 100, 100, bad); err == nil {
			t.Errorf("screen %+v accepted", bad)
		}
	}
	if _, err := newController(0, 1080, fixedScreen(alone), (&recorder{}).send); err == nil {
		t.Error("a picture of no width accepted")
	}

	// Moves, presses and clicks through the controller.
	r := &recorder{}
	c := mustController(t, 1920, 1080, alone, r)
	mustInject(t, c, session.InputEvent{Kind: "pointer", Action: "move", X: 960, Y: 540})
	mustInject(t, c, session.InputEvent{Kind: "pointer", Action: "click", Button: "right", X: 3, Y: 2})
	nx, ny := normalize(1280, 0, 2560), normalize(720, 0, 1440)
	cx, cy := normalize(4, 0, 2560), normalize(3, 0, 1440)
	want := []action{
		{mouse: true, x: nx, y: ny, flags: mouseMove | mouseAbsolute | mouseVirtualDesk},
		{mouse: true, x: cx, y: cy, flags: mouseMove | mouseAbsolute | mouseVirtualDesk | mouseRightDown},
		{mouse: true, flags: mouseRightUp},
	}
	if !reflect.DeepEqual(r.all(), want) {
		t.Errorf("sent %+v\nwant %+v", r.all(), want)
	}
	if err := c.inject(session.InputEvent{Kind: "pointer", Action: "click", Button: "back", X: 3, Y: 2}); err == nil {
		t.Error("an unknown button was pressed")
	}

	// The wheel turns where the pointer is, one notch per step: up is
	// forward (as X11 turns DY<0 into button 4), and steps are bounded.
	r = &recorder{}
	c = mustController(t, 1920, 1080, alone, r)
	mustInject(t, c, session.InputEvent{Kind: "pointer", Action: "scroll", DY: -1})
	mustInject(t, c, session.InputEvent{Kind: "pointer", Action: "scroll", DY: 2, DX: -1})
	mustInject(t, c, session.InputEvent{Kind: "pointer", Action: "scroll", DY: math.MaxInt})
	want = []action{
		{mouse: true, flags: mouseWheel, data: 120},
		{mouse: true, flags: mouseWheel, data: -240},
		{mouse: true, flags: mouseHWheel, data: -120},
		{mouse: true, flags: mouseWheel, data: -maxScrollSteps * 120},
	}
	if !reflect.DeepEqual(r.all(), want) {
		t.Errorf("scroll sent %+v\nwant %+v", r.all(), want)
	}
}

func TestHeldButtonsReleasedOnClose(t *testing.T) {
	s := screen{w: 1920, h: 1080, vw: 1920, vh: 1080}
	r := &recorder{}
	c := mustController(t, 1920, 1080, s, r)
	mustInject(t, c, session.InputEvent{Kind: "pointer", Action: "down", Button: "left", X: 10, Y: 10})
	mustInject(t, c, session.InputEvent{Kind: "pointer", Action: "down", Button: "middle", X: 10, Y: 10})
	mustInject(t, c, session.InputEvent{Kind: "pointer", Action: "down", Button: "right", X: 10, Y: 10})
	mustInject(t, c, session.InputEvent{Kind: "pointer", Action: "up", Button: "right", X: 10, Y: 10})
	mustInject(t, c, session.InputEvent{Kind: "key", Action: "down", Text: "q"})
	r.reset()
	if err := c.close(); err != nil {
		t.Fatal(err)
	}
	want := []action{
		{char: 'q', flags: keyUnicode | keyUp},
		{mouse: true, flags: mouseLeftUp},
		{mouse: true, flags: mouseMiddleUp},
	}
	if !reflect.DeepEqual(r.all(), want) {
		t.Errorf("close sent %+v\nwant %+v", r.all(), want)
	}
	r.reset()
	if err := c.inject(session.InputEvent{Kind: "pointer", Action: "move", X: 1, Y: 1}); !errors.Is(err, errClosed) {
		t.Errorf("input after close: %v", err)
	}
	if err := c.close(); err != nil {
		t.Errorf("second close: %v", err)
	}
	if err := c.releaseAll(); err != nil {
		t.Errorf("release after close: %v", err)
	}
	if got := r.all(); len(got) != 0 {
		t.Errorf("sent after close: %+v", got)
	}

	// A revoke releases without ending the injector.
	r = &recorder{}
	c = mustController(t, 1920, 1080, s, r)
	mustInject(t, c, session.InputEvent{Kind: "pointer", Action: "down", X: 1, Y: 1})
	r.reset()
	if err := c.releaseAll(); err != nil {
		t.Fatal(err)
	}
	if err := c.releaseAll(); err != nil {
		t.Fatal(err)
	}
	if want := []action{{mouse: true, flags: mouseLeftUp}}; !reflect.DeepEqual(r.all(), want) {
		t.Errorf("release sent %+v, want %+v", r.all(), want)
	}
	mustInject(t, c, session.InputEvent{Kind: "pointer", Action: "move", X: 1, Y: 1})

	// Windows may take only part of a batch: what it took is what is held.
	// A click whose release did not get through is released on close.
	r = &recorder{limit: 1}
	c = mustController(t, 1920, 1080, s, r)
	if err := c.inject(session.InputEvent{Kind: "pointer", Action: "click", X: 1, Y: 1}); err == nil {
		t.Error("a half-sent click reported success")
	}
	r.limit = 0
	r.reset()
	_ = c.close()
	if want := []action{{mouse: true, flags: mouseLeftUp}}; !reflect.DeepEqual(r.all(), want) {
		t.Errorf("close after half a click sent %+v, want %+v", r.all(), want)
	}

	// Nothing gets through at all: nothing is held, and the error says so.
	r = &recorder{limit: -1}
	c = mustController(t, 1920, 1080, s, r)
	if err := c.inject(session.InputEvent{Kind: "pointer", Action: "down", X: 1, Y: 1}); err == nil {
		t.Error("a refused press reported success")
	}
	r.limit = 0
	r.reset()
	_ = c.close()
	if got := r.all(); len(got) != 0 {
		t.Errorf("close released what was never pressed: %+v", got)
	}

	// An up outside the picture still lets go.
	r = &recorder{}
	c = mustController(t, 1920, 1080, s, r)
	mustInject(t, c, session.InputEvent{Kind: "pointer", Action: "down", X: 1, Y: 1})
	mustInject(t, c, session.InputEvent{Kind: "pointer", Action: "up", X: -50, Y: 99999})
	r.reset()
	_ = c.close()
	if got := r.all(); len(got) != 0 {
		t.Errorf("close released a button already let go: %+v", got)
	}

	// A close whose releases Windows refused (the secure desktop in front)
	// keeps them held, and a later release or close sends them again.
	r = &recorder{}
	c = mustController(t, 1920, 1080, s, r)
	mustInject(t, c, session.InputEvent{Kind: "pointer", Action: "down", X: 1, Y: 1})
	mustInject(t, c, session.InputEvent{Kind: "key", Action: "down", Text: "q"})
	r.reset()
	r.limit = -1
	if err := c.close(); err == nil {
		t.Error("a refused release reported success")
	}
	if err := c.inject(session.InputEvent{Kind: "pointer", Action: "move", X: 1, Y: 1}); !errors.Is(err, errClosed) {
		t.Errorf("input after a failed close: %v", err)
	}
	r.limit = 0
	r.reset()
	if err := c.releaseAll(); err != nil {
		t.Fatal(err)
	}
	releases := []action{{char: 'q', flags: keyUnicode | keyUp}, {mouse: true, flags: mouseLeftUp}}
	if !reflect.DeepEqual(r.all(), releases) {
		t.Errorf("release after a failed close sent %+v, want %+v", r.all(), releases)
	}
	r.reset()
	if err := c.releaseAll(); err != nil || len(r.all()) != 0 {
		t.Errorf("second release: %v, %+v", err, r.all())
	}
	// The same through a second close.
	c = mustController(t, 1920, 1080, s, r)
	mustInject(t, c, session.InputEvent{Kind: "pointer", Action: "down", Button: "middle", X: 1, Y: 1})
	r.limit = 1
	r.reset()
	mustInject(t, c, session.InputEvent{Kind: "key", Action: "down", Text: "q"})
	r.limit = -1
	_ = c.close()
	r.limit = 0
	r.reset()
	if err := c.close(); err != nil {
		t.Fatal(err)
	}
	releases = []action{{char: 'q', flags: keyUnicode | keyUp}, {mouse: true, flags: mouseMiddleUp}}
	if !reflect.DeepEqual(r.all(), releases) {
		t.Errorf("second close sent %+v, want %+v", r.all(), releases)
	}
}

// A host whose user swapped the mouse buttons has the viewer's left button
// as its primary one: SendInput sends physical buttons, so left and right
// are swapped before sending. What is held is the physical button, so the
// release is right however the setting changes.
func TestSwappedButtons(t *testing.T) {
	desk := screen{w: 1920, h: 1080, vw: 1920, vh: 1080, swap: true}
	r := &recorder{}
	c, err := newController(1920, 1080, func() (screen, error) { return desk, nil }, r.send)
	if err != nil {
		t.Fatal(err)
	}
	at := func(flags uint32) action {
		return action{mouse: true, x: normalize(1, 0, 1920), y: normalize(1, 0, 1080), flags: mouseMove | mouseAbsolute | mouseVirtualDesk | flags}
	}
	for _, step := range []struct {
		ev   session.InputEvent
		want []action
	}{
		{session.InputEvent{Kind: "pointer", Action: "click", X: 1, Y: 1}, []action{at(mouseRightDown), {mouse: true, flags: mouseRightUp}}},
		{session.InputEvent{Kind: "pointer", Action: "click", Button: "left", X: 1, Y: 1}, []action{at(mouseRightDown), {mouse: true, flags: mouseRightUp}}},
		{session.InputEvent{Kind: "pointer", Action: "click", Button: "right", X: 1, Y: 1}, []action{at(mouseLeftDown), {mouse: true, flags: mouseLeftUp}}},
		{session.InputEvent{Kind: "pointer", Action: "click", Button: "middle", X: 1, Y: 1}, []action{at(mouseMiddleDown), {mouse: true, flags: mouseMiddleUp}}},
		{session.InputEvent{Kind: "pointer", Action: "down", Button: "left", X: 1, Y: 1}, []action{at(mouseRightDown)}},
		{session.InputEvent{Kind: "pointer", Action: "move", X: 1, Y: 1}, []action{at(0)}},
	} {
		r.reset()
		mustInject(t, c, step.ev)
		if !reflect.DeepEqual(r.all(), step.want) {
			t.Errorf("%+v sent %+v\nwant %+v", step.ev, r.all(), step.want)
		}
	}
	// The user unswaps the buttons while the viewer holds its left one,
	// which is the physical right: the release is still the right.
	desk.swap = false
	r.reset()
	_ = c.close()
	if want := []action{{mouse: true, flags: mouseRightUp}}; !reflect.DeepEqual(r.all(), want) {
		t.Errorf("close sent %+v, want %+v", r.all(), want)
	}
}

func TestUnicodeTextEvents(t *testing.T) {
	r := &recorder{}
	c := mustController(t, 1920, 1080, screen{w: 1920, h: 1080, vw: 1920, vh: 1080}, r)
	mustInject(t, c, session.InputEvent{Kind: "key", Text: "hé\U0001F600"})
	want := []action{
		{char: 'h', flags: keyUnicode}, {char: 'h', flags: keyUnicode | keyUp},
		{char: 0xe9, flags: keyUnicode}, {char: 0xe9, flags: keyUnicode | keyUp},
		{char: 0xd83d, flags: keyUnicode}, {char: 0xd83d, flags: keyUnicode | keyUp},
		{char: 0xde00, flags: keyUnicode}, {char: 0xde00, flags: keyUnicode | keyUp},
	}
	if !reflect.DeepEqual(r.all(), want) {
		t.Errorf("sent %+v\nwant %+v", r.all(), want)
	}
	if n := len(r.batches); n != 1 {
		t.Errorf("one text event took %d SendInput calls", n)
	}

	// Up to the cap is typed; one more character and nothing is.
	r.reset()
	long := strings.Repeat("\U0001F600", maxTextRunes)
	mustInject(t, c, session.InputEvent{Kind: "key", Text: long})
	if got := len(r.all()); got != maxTextRunes*4 {
		t.Errorf("%d characters gave %d entries", maxTextRunes, got)
	}
	r.reset()
	if err := c.inject(session.InputEvent{Kind: "key", Text: long + "a"}); err == nil {
		t.Error("text past the cap accepted")
	}
	if got := r.all(); len(got) != 0 {
		t.Errorf("text past the cap typed %d entries", len(got))
	}

	// Other control characters are not typed.
	r.reset()
	mustInject(t, c, session.InputEvent{Kind: "key", Text: "\x03\x1b\x7f\u0085"})
	if got := r.all(); len(got) != 0 {
		t.Errorf("control characters typed: %+v", got)
	}

	// A key held down is held until its up, and only one down is sent.
	r.reset()
	mustInject(t, c, session.InputEvent{Kind: "key", Action: "down", Text: "a"})
	mustInject(t, c, session.InputEvent{Kind: "key", Action: "down", Text: "a"})
	mustInject(t, c, session.InputEvent{Kind: "key", Action: "up", Text: "a"})
	mustInject(t, c, session.InputEvent{Kind: "key", Action: "up", Text: "a"})
	want = []action{{char: 'a', flags: keyUnicode}, {char: 'a', flags: keyUnicode | keyUp}}
	if !reflect.DeepEqual(r.all(), want) {
		t.Errorf("held key sent %+v\nwant %+v", r.all(), want)
	}
	if err := c.inject(session.InputEvent{Kind: "key", Action: "scroll", Text: "a"}); err == nil {
		t.Error("an unknown key action accepted")
	}
	if err := c.inject(session.InputEvent{Kind: "wheel"}); err == nil {
		t.Error("an unknown kind accepted")
	}
	// Held keys are bounded.
	r.reset()
	var many strings.Builder
	for i := 0; i <= maxHeldKeys; i++ {
		many.WriteRune(rune(0x4e00 + i))
	}
	if err := c.inject(session.InputEvent{Kind: "key", Action: "down", Text: many.String()}); err == nil {
		t.Error("more held keys than the bound accepted")
	}
	if got := r.all(); len(got) != 0 {
		t.Errorf("over-bound hold sent %+v", got)
	}

	// A partly sent text leaves its last pressed key held; close lets go.
	r = &recorder{limit: 3}
	c = mustController(t, 1920, 1080, screen{w: 1920, h: 1080, vw: 1920, vh: 1080}, r)
	if err := c.inject(session.InputEvent{Kind: "key", Text: "ab"}); err == nil {
		t.Error("half-typed text reported success")
	}
	r.limit = 0
	r.reset()
	_ = c.close()
	if want := []action{{char: 'b', flags: keyUnicode | keyUp}}; !reflect.DeepEqual(r.all(), want) {
		t.Errorf("close after half-typed text sent %+v, want %+v", r.all(), want)
	}
}

func TestEnterBackspaceKeys(t *testing.T) {
	enter := []action{{vk: vkReturn}, {vk: vkReturn, flags: keyUp}}
	back := []action{{vk: vkBack}, {vk: vkBack, flags: keyUp}}
	tab := []action{{vk: vkTab}, {vk: vkTab, flags: keyUp}}
	a := []action{{char: 'a', flags: keyUnicode}, {char: 'a', flags: keyUnicode | keyUp}}
	b := []action{{char: 'b', flags: keyUnicode}, {char: 'b', flags: keyUnicode | keyUp}}
	cat := func(parts ...[]action) []action {
		var out []action
		for _, p := range parts {
			out = append(out, p...)
		}
		return out
	}
	for _, c := range []struct {
		text string
		want []action
	}{
		{"\n", enter},
		{"\r", enter},
		{"\r\n", enter},
		{"\n\n", cat(enter, enter)},
		{"\r\r", cat(enter, enter)},
		{"\b", back},
		{"\t", tab},
		{"a\nb", cat(a, enter, b)},
		{"a\bb\r\n", cat(a, back, b, enter)},
	} {
		r := &recorder{}
		ctl := mustController(t, 1920, 1080, screen{w: 1920, h: 1080, vw: 1920, vh: 1080}, r)
		mustInject(t, ctl, session.InputEvent{Kind: "key", Text: c.text})
		if !reflect.DeepEqual(r.all(), c.want) {
			t.Errorf("%q sent %+v\nwant %+v", c.text, r.all(), c.want)
		}
	}

	// Enter held down is a held key, released on close.
	r := &recorder{}
	ctl := mustController(t, 1920, 1080, screen{w: 1920, h: 1080, vw: 1920, vh: 1080}, r)
	mustInject(t, ctl, session.InputEvent{Kind: "key", Action: "down", Text: "\n"})
	r.reset()
	_ = ctl.close()
	if want := []action{{vk: vkReturn, flags: keyUp}}; !reflect.DeepEqual(r.all(), want) {
		t.Errorf("close sent %+v, want %+v", r.all(), want)
	}
}

// Parts of a notch go as they are, with the same most as whole ones.
func TestFineScroll(t *testing.T) {
	r := &recorder{}
	ctl := mustController(t, 1920, 1080, screen{w: 1920, h: 1080, vw: 1920, vh: 1080}, r)
	for _, c := range []struct {
		dx, dy int
		fine   bool
		want   []action
	}{
		{0, 7, true, []action{{mouse: true, flags: mouseWheel, data: -7}}},
		{0, -7, true, []action{{mouse: true, flags: mouseWheel, data: 7}}},
		{40, 0, true, []action{{mouse: true, flags: mouseHWheel, data: 40}}},
		{-5000, 5000, true, []action{{mouse: true, flags: mouseWheel, data: -1200}, {mouse: true, flags: mouseHWheel, data: -1200}}},
		{2, 3, false, []action{{mouse: true, flags: mouseWheel, data: -360}, {mouse: true, flags: mouseHWheel, data: 240}}},
	} {
		r.reset()
		mustInject(t, ctl, session.InputEvent{Kind: "pointer", Action: "scroll", DX: c.dx, DY: c.dy, Fine: c.fine})
		if !reflect.DeepEqual(r.all(), c.want) {
			t.Errorf("%d,%d fine %v sent %+v, want %+v", c.dx, c.dy, c.fine, r.all(), c.want)
		}
	}
}

// The phones say Enter and Backspace by name, and type everything else.
func TestNamedKeys(t *testing.T) {
	r := &recorder{}
	ctl := mustController(t, 1920, 1080, screen{w: 1920, h: 1080, vw: 1920, vh: 1080}, r)
	for _, c := range []struct {
		ev   session.InputEvent
		want []action
	}{
		{session.InputEvent{Kind: "key", Key: "enter"}, []action{{vk: vkReturn}, {vk: vkReturn, flags: keyUp}}},
		{session.InputEvent{Kind: "key", Key: "backspace"}, []action{{vk: vkBack}, {vk: vkBack, flags: keyUp}}},
		{session.InputEvent{Kind: "key", Key: "enter", Action: "down"}, []action{{vk: vkReturn}}},
		{session.InputEvent{Kind: "key", Key: "enter", Action: "up"}, []action{{vk: vkReturn, flags: keyUp}}},
	} {
		r.reset()
		mustInject(t, ctl, c.ev)
		if !reflect.DeepEqual(r.all(), c.want) {
			t.Errorf("%+v sent %+v, want %+v", c.ev, r.all(), c.want)
		}
	}
	r.reset()
	for _, ev := range []session.InputEvent{
		{Kind: "key", Key: "delete"}, {Kind: "key", Key: "Enter"}, {Kind: "key", Key: "home"},
		{Kind: "key", Key: "enter", Text: "a"}, {Kind: "nav", Key: "back"},
	} {
		if err := ctl.inject(ev); err == nil || len(r.all()) != 0 {
			t.Errorf("%+v: error %v, sent %+v", ev, err, r.all())
		}
	}
}

// Host.Stop closes the injector while its input loop may be injecting:
// nothing is sent after close returns, and nothing is left held.
func TestCloseWhileInjecting(t *testing.T) {
	var mu sync.Mutex
	closed := false
	var late []action
	var taken held
	send := func(as []action) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		if closed {
			late = append(late, as...)
		}
		taken.record(as)
		return len(as), nil
	}
	c, err := newController(1920, 1080, fixedScreen(screen{w: 1920, h: 1080, vw: 1920, vh: 1080}), send)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; ; i++ {
				ev := session.InputEvent{Kind: "pointer", Action: "down", Button: buttons[(g+i)%len(buttons)].name, X: i % 1920, Y: g}
				if i%3 == 1 {
					ev = session.InputEvent{Kind: "key", Action: "down", Text: string(rune('a' + (g+i)%26))}
				}
				if err := c.inject(ev); errors.Is(err, errClosed) {
					return
				}
			}
		}()
	}
	time.Sleep(20 * time.Millisecond)
	if err := c.close(); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	closed = true
	mu.Unlock()
	wg.Wait()
	if len(late) != 0 {
		t.Errorf("sent after close: %+v", late)
	}
	if rest := taken.releases(); len(rest) != 0 {
		t.Errorf("still held after close: %+v", rest)
	}
}

// recorder stands in for SendInput. limit > 0 takes only that many entries
// of a batch; limit < 0 takes none.
type recorder struct {
	batches [][]action
	limit   int
}

func (r *recorder) send(as []action) (int, error) {
	r.batches = append(r.batches, append([]action(nil), as...))
	switch {
	case r.limit < 0:
		return 0, errors.New("refused")
	case r.limit > 0 && r.limit < len(as):
		return r.limit, nil
	}
	return len(as), nil
}

func (r *recorder) all() []action {
	var out []action
	for _, b := range r.batches {
		out = append(out, b...)
	}
	return out
}

func (r *recorder) reset() { r.batches = nil }

func fixedScreen(s screen) func() (screen, error) {
	return func() (screen, error) { return s, nil }
}

func mustController(t *testing.T, fw, fh int, s screen, r *recorder) *controller {
	t.Helper()
	c, err := newController(fw, fh, fixedScreen(s), r.send)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func mustInject(t *testing.T, c *controller, ev session.InputEvent) {
	t.Helper()
	if err := c.inject(ev); err != nil {
		t.Fatalf("%+v: %v", ev, err)
	}
}
