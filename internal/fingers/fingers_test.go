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
				case o.Action == "down", o.Action == "up", held != "" && (o.Action == "click" || o.Action == "scroll"), o.ID != 0, o.FW != 0, o.FH != 0:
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
