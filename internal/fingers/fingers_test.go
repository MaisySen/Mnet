package fingers

import (
	"fmt"
	"math"
	"math/rand"
	"slices"
	"testing"
	"time"

	"fintex.au/mnet/internal/session"
)

// What each gesture does is tested through a real session in
// internal/deskhost. These tests are about any stream at all.

// Whatever fingers do, in whatever order, a button that is down is let go by
// the time they are all up, and no other goes down before that.
func TestNothingStaysPressed(t *testing.T) {
	const w, h = 1920, 1080
	for seed := range int64(3000) {
		rnd := rand.New(rand.NewSource(seed))
		r := New(w, h, seed%2 == 0)
		var now time.Duration
		var story []string
		held := ""
		send := func(ev session.InputEvent) {
			t.Helper()
			story = append(story, fmt.Sprintf("%v: %d %s %d,%d of %d", now, ev.ID, ev.Action, ev.X, ev.Y, ev.FW))
			if r.Silent(now) {
				held = ""
				r.Forget()
			}
			out, letGo := r.Take(ev, now)
			if letGo {
				held = ""
			}
			for _, o := range out {
				story = append(story, fmt.Sprintf("    %s %s %d,%d by %d,%d", o.Action, o.Button, o.X, o.Y, o.DX, o.DY))
				switch {
				case o.Action == "down" && held == "":
					held = o.Button
				case o.Action == "up" && held == o.Button && held != "":
					held = ""
				case o.Action == "down", o.Action == "up", held != "" && (o.Action == "click" || o.Action == "scroll"), o.ID != 0, o.FW != 0, o.FH != 0, o.Clock != 0:
					t.Fatalf("seed %d: %+v while %q is held\n%v", seed, o, held, story)
				}
			}
		}
		event := func(action string, id int) session.InputEvent {
			ev := session.InputEvent{Kind: "pointer", Action: action, Button: "left", ID: id, X: rnd.Intn(w), Y: rnd.Intn(h), FW: w, FH: h}
			if rnd.Intn(4) > 0 { // close to one another, so that some rest
				ev.X, ev.Y = 500+rnd.Intn(25), 500+rnd.Intn(25)
			}
			if rnd.Intn(12) == 0 {
				ev.FW, ev.FH = h, w
			}
			if seed%3 > 0 { // its times are near the truth, or anything
				ev.Clock = session.ViewerTime(1 + now.Milliseconds() + int64(rnd.Intn(1000)))
			}
			if seed%3 > 1 {
				ev.Clock = session.ViewerTime(rnd.Uint64())
			}
			return ev
		}
		for range 5 + rnd.Intn(40) {
			now += time.Duration(rnd.Intn(300)) * time.Millisecond
			if rnd.Intn(40) == 0 {
				now += Silence
			}
			send(event([]string{"down", "down", "move", "move", "move", "up", "cancel"}[rnd.Intn(7)], rnd.Intn(3)))
		}
		for id := range 3 {
			send(event("up", id))
		}
		if held != "" || r.state != idle {
			t.Fatalf("seed %d: %q is held in state %d\n%v", seed, held, r.state, story)
		}
		out, _ := r.Take(session.InputEvent{Kind: "pointer", Action: "down", Button: "left", X: 5, Y: 6, FW: w, FH: h}, now+time.Hour)
		tap, _ := r.Take(session.InputEvent{Kind: "pointer", Action: "up", Button: "left", X: 5, Y: 6, FW: w, FH: h}, now+time.Hour)
		if len(out) != 0 || len(tap) != 1 || tap[0].Action != "click" || tap[0].X != 5 || tap[0].Y != 6 {
			t.Fatalf("seed %d: the next tap is %+v %+v", seed, out, tap)
		}
	}
}

// The viewer chooses the numbers, and a host may have no picture yet.
func TestStrangeNumbers(t *testing.T) {
	for _, size := range [][2]int{{0, 0}, {1, 1}, {1920, 1080}} {
		r := New(size[0], size[1], true)
		for _, n := range []int{math.MinInt, -1, 0, math.MaxInt} {
			for _, action := range []string{"down", "move", "move", "up", "cancel", "scroll", "", "twist"} {
				for id := -1; id < 3; id++ {
					r.Take(session.InputEvent{Kind: "pointer", Action: action, ID: id, X: n, Y: -n, FW: size[0], FH: size[1]}, 0)
				}
			}
		}
	}
}

// The network can hold up one of two events. Then the viewer's own times say
// how long the finger was down, and when it tapped before.
func TestViewersTimeTellsHowLongAFingerWas(t *testing.T) {
	const ms = time.Millisecond
	ev := func(action string, x int, clock session.ViewerTime) session.InputEvent {
		return session.InputEvent{Kind: "pointer", Action: action, Button: "left", X: x, Y: 50, FW: 1000, FH: 500, Clock: clock}
	}
	for _, c := range []struct {
		name     string
		apart    time.Duration // as they arrive
		from, to session.ViewerTime
		long     bool
	}{
		{"the network held the second", 700 * ms, 10, 110, false},
		{"it held the first", 100 * ms, 10, 710, true},
		{"it held neither", 700 * ms, 10, 710, true},
		{"it held neither, and they are close", 100 * ms, 10, 110, false},
		{"just short of half a second", 700 * ms, 1, 500, false},
		{"half a second", 100 * ms, 1, 501, true},
		{"one moment", 700 * ms, 10, 10, false},
		{"no times", 700 * ms, 0, 0, true},
		{"no times, close", 100 * ms, 0, 0, false},
		{"only the first has one", 700 * ms, 10, 0, true},
		{"only the second has one", 700 * ms, 0, 110, true},
		{"only the second has one, close", 100 * ms, 0, 710, false},
		{"backwards", 700 * ms, 111, 110, true},
		{"backwards, close", 100 * ms, 711, 110, false},
		{"as late as it can be", 100*ms + Silence, 10, 110, false},
		{"later", 101*ms + Silence, 10, 110, true},
		{"as early as it can be", 100 * ms, 10, 2110, true},
		{"earlier", 100 * ms, 10, 2111, false},
		{"as large as it goes", 100 * ms, 1, math.MaxInt64, false},
		{"as large as it goes, slowly", 700 * ms, 1, math.MaxInt64, true},
		{"below nothing", 700 * ms, -10, 90, true},
		{"from one end to the other", 100 * ms, math.MinInt64, math.MaxInt64, false},
	} {
		// How long the finger rests.
		r := New(1000, 500, true)
		r.Take(ev("down", 50, c.from), time.Second)
		out, _ := r.Take(ev("up", 50, c.to), time.Second+c.apart)
		want := "left"
		if c.long {
			want = "right"
		}
		if len(out) != 1 || out[0].Action != "click" || out[0].Button != want || out[0].Clock != 0 {
			t.Errorf("%s: a rest gives %+v, want a %s click", c.name, out, want)
		}
		// How soon after a tap the next one comes, or a drag.
		for _, end := range []int{55, 300} {
			r = New(1000, 500, true)
			r.Take(ev("down", 50, c.from), time.Second)
			r.Take(ev("up", 50, c.from), time.Second)
			r.Take(ev("down", 55, c.to), time.Second+c.apart)
			out, _ = r.Take(ev("up", end, c.to), time.Second+c.apart)
			spot := 50
			if c.long {
				spot = 55
			}
			if len(out) == 0 || out[0].X != spot || out[0].Button != "left" || out[0].Clock != 0 {
				t.Errorf("%s: after a tap at 50, one from 55 to %d gives %+v, want it at %d", c.name, end, out, spot)
			}
		}
	}
	// Whether a second finger may still come is by arrival, whatever they say.
	for _, clock := range []session.ViewerTime{0, 1, 1000} {
		r := New(1000, 500, true)
		r.Take(ev("down", 50, 1), time.Second)
		if out, _ := r.Take(ev("move", 300, clock), time.Second+secondFinger-1); len(out) != 0 {
			t.Errorf("a move at %d: %+v too soon", clock, out)
		}
		if out, _ := r.Take(ev("move", 310, clock), time.Second+secondFinger); len(out) != 3 {
			t.Errorf("a move at %d: %+v, want a drag", clock, out)
		}
	}
	// What goes to an injector has no time.
	r := New(1000, 500, true)
	for _, e := range []session.InputEvent{ev("click", 5, 7), ev("scroll", 5, 7), {Kind: "key", Text: "a", Clock: 7}, {Kind: "key", Key: "left", Action: "down", Clock: 7}} {
		if out, _ := r.Take(e, time.Second); len(out) != 1 || out[0].Clock != 0 {
			t.Errorf("%+v gives %+v", e, out)
		}
	}
}

// A viewer chooses how many moves it sends. What waits for a second finger
// stays short, and ends where the finger is.
func TestFewMovesAreKept(t *testing.T) {
	r := New(1000, 500, true)
	ev := session.InputEvent{Kind: "pointer", Action: "down", Button: "left", X: 1, Y: 50, FW: 1000, FH: 500}
	r.Take(ev, 0)
	for ev.Action = "move"; ev.X < 900; ev.X++ {
		if out, _ := r.Take(ev, time.Millisecond); len(out) != 0 {
			t.Fatalf("too soon: %+v", out)
		}
	}
	ev.Action = "up"
	out, _ := r.Take(ev, 2*time.Millisecond)
	if n := len(out); n < 3 || n > 40 || out[0].Action != "down" || out[0].X != 1 || out[n-2].X != 899 || out[n-1].Action != "up" || out[n-1].X != 900 {
		t.Fatalf("got %+v", out)
	}
}

// Small rules that no phone's stream of today shows.
func TestSmallRules(t *testing.T) {
	ev := func(action, button string, id, x int) session.InputEvent {
		return session.InputEvent{Kind: "pointer", Action: action, Button: button, ID: id, X: x, Y: 50, FW: 1000, FH: 500}
	}
	bare := func(ev session.InputEvent) session.InputEvent {
		ev.FW, ev.FH = 0, 0
		return ev
	}
	low := func(ev session.InputEvent, y int) session.InputEvent {
		ev.Y = y
		return ev
	}
	for _, c := range []struct {
		name string
		do   []session.InputEvent
		want []string
	}{
		{"a finger called off is no first tap", []session.InputEvent{
			ev("down", "left", 0, 50), ev("up", "left", 0, 50),
			ev("down", "left", 0, 52), ev("cancel", "left", 0, 52),
			ev("down", "left", 0, 55), ev("up", "left", 0, 55),
		}, []string{"click left 50", "click left 55"}},
		{"a finger with a number and no size waits", []session.InputEvent{
			bare(ev("down", "left", 1, 50)), bare(ev("up", "left", 1, 50)),
		}, []string{"click left 50"}},
		{"a numbered finger that moves is no mouse", []session.InputEvent{
			ev("move", "", 1, 50), ev("down", "left", 0, 50), ev("up", "left", 0, 50),
		}, []string{"click left 50"}},
		{"two fingers are no first tap", []session.InputEvent{
			ev("down", "left", 0, 50), ev("up", "left", 0, 50),
			ev("down", "left", 0, 52), ev("down", "left", 1, 300), ev("up", "left", 1, 300), ev("up", "left", 0, 52),
			ev("down", "left", 0, 55), ev("up", "left", 0, 55),
		}, []string{"click left 50", "click left 55"}},
		{"as far as a finger may roll", []session.InputEvent{
			ev("down", "left", 0, 50), low(ev("move", "left", 0, 60), 60), low(ev("up", "left", 0, 60), 60),
		}, []string{"click left 50"}},
		{"down a little further", []session.InputEvent{
			ev("down", "left", 0, 50), low(ev("move", "left", 0, 50), 61), low(ev("up", "left", 0, 50), 61),
		}, []string{"down left 50", "move left 50", "up left 50"}},
		{"a whole click during a drag", []session.InputEvent{
			ev("down", "left", 0, 50), ev("move", "left", 0, 90), ev("move", "left", 0, 90), ev("click", "left", 0, 90), ev("up", "left", 0, 95),
		}, []string{"down left 50", "move left 90", "up left 95"}},
		{"a drag is no first tap", []session.InputEvent{
			ev("down", "left", 0, 50), ev("up", "left", 0, 50),
			ev("down", "left", 0, 52), ev("move", "left", 0, 90), ev("up", "left", 0, 95),
			ev("down", "left", 0, 55), ev("up", "left", 0, 55),
		}, []string{"click left 50", "down left 50", "move left 90", "up left 95", "click left 55"}},
		{"a finger that names no button", []session.InputEvent{
			ev("down", "", 0, 50), ev("down", "", 0, 50), ev("down", "", 0, 90), ev("move", "", 0, 95), ev("up", "", 0, 99),
		}, []string{"down left 50", "move left 90", "move left 95", "up left 99"}},
		{"nothing is there to call off", []session.InputEvent{
			ev("cancel", "left", 0, 50), bare(ev("cancel", "left", 0, 50)),
		}, nil},
	} {
		r := New(1000, 500, true)
		var got []string
		for n, e := range c.do {
			out, letGo := r.Take(e, time.Second+time.Duration(n)*50*time.Millisecond)
			if letGo {
				got = append(got, "let go")
			}
			for _, o := range out {
				got = append(got, fmt.Sprintf("%s %s %d", o.Action, o.Button, o.X))
			}
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
